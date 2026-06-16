package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// commandReq is the body of a /command request from the control plane.
type commandReq struct {
	OperationID    string  `json:"operation_id"`
	Service        string  `json:"service"`
	Flake          *string `json:"flake"`
	HealthcheckURL *string `json:"healthcheck_url"`
}

// receiveCommand runs a service flake under a per-service lock. If the service
// is already running it SIGTERMs the old process and waits (up to lockTimeout)
// to take over, then validates the flake and starts `nix run`. The result map
// is the JSON body returned to the control plane.
func (a *Agent) receiveCommand(cmd commandReq) map[string]any {
	svc := cmd.Service
	lock := a.getLock(svc)

	if lock.locked() {
		if oldPid := a.getPid(svc); oldPid > 0 {
			if err := syscall.Kill(oldPid, syscall.SIGTERM); err == nil {
				a.log.Info("sent SIGTERM to old process for redeploy", "service", svc, "pid", oldPid)
			}
		}
		if !lock.tryAcquire(a.lockTimeout) {
			return map[string]any{"status": "failed", "error": "Old process resisted termination, lock timeout"}
		}
	} else {
		lock.acquire()
	}

	if cmd.Flake == nil || *cmd.Flake == "" {
		lock.release()
		return map[string]any{"status": "failed", "error": "missing flake"}
	}

	flakeRef := splitFlakeRef(*cmd.Flake)
	flakeCwd := resolveFlakeCwd(flakeRef)
	a.log.Info("deploy start", "service", svc, "flake", *cmd.Flake, "flake_ref", flakeRef, "cwd", flakeCwd)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	showErr := a.runner.FlakeShow(ctx, flakeRef, flakeCwd)
	cancel()
	if showErr != nil {
		a.log.Error("flake show failed", "service", svc, "err", showErr)
		lock.release()
		return map[string]any{"status": "failed", "error": "invalid flake"}
	}

	proc, err := a.runner.Run(*cmd.Flake, flakeCwd)
	if err != nil {
		a.log.Error("failed to start process", "service", svc, "err", err)
		lock.release()
		a.sendWebhook(statusWebhook(svc, "failed", err.Error()))
		return map[string]any{"status": "failed"}
	}

	a.setState(svc, &svcState{Pid: proc.Pid(), Status: "booting", HealthURL: deref(cmd.HealthcheckURL)})
	a.saveState()
	a.sendWebhook(statusWebhook(svc, "booting", ""))

	go a.readStream(proc.Stdout(), svc, "stdout")
	go a.waitAndRelease(svc, proc, lock)

	return map[string]any{"status": "accepted"}
}

// splitFlakeRef returns the flake reference without its #attr fragment.
func splitFlakeRef(flake string) string { return strings.SplitN(flake, "#", 2)[0] }

// resolveFlakeCwd derives the working directory for path-style flake references
// (path:..., absolute, or ~/relative), matching the Python _resolve_flake_cwd.
func resolveFlakeCwd(ref string) string {
	var cwd string
	switch {
	case strings.HasPrefix(ref, "path:"):
		cwd = ref[len("path:"):]
	case strings.HasPrefix(ref, "/"), strings.HasPrefix(ref, "./"),
		strings.HasPrefix(ref, "../"), strings.HasPrefix(ref, "~"):
		cwd = ref
	}
	if cwd == "" {
		return ""
	}
	cwd = expandUser(cwd)
	if abs, err := filepath.Abs(cwd); err == nil {
		return abs
	}
	return cwd
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
