package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
)

// logEntry is one buffered log line forwarded to the control plane.
type logEntry struct {
	Service string `json:"service"`
	Stream  string `json:"stream"`
	Log     string `json:"log"`
}

// sendWebhook signs and POSTs a payload to the control plane's /webhook. It is a
// no-op when background tasks are disabled or no control plane URL is configured.
func (a *Agent) sendWebhook(payload map[string]any) {
	if a.cfg.DisableBgTasks || a.cfg.ControlPlaneWebhook == "" {
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequest(http.MethodPost, a.cfg.ControlPlaneWebhook, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Signature", hmacsig.Sign(a.cfg.APIKey, body, ts))

	resp, err := a.httpc.Do(req)
	if err != nil {
		a.log.Warn("send webhook failed", "err", err)
		return
	}
	resp.Body.Close()
}

// statusWebhook builds a {"type":"status",...} payload, including an error field
// only when errStr is non-empty (matching the Python agent).
func statusWebhook(svc, status, errStr string) map[string]any {
	m := map[string]any{"type": "status", "service": svc, "status": status}
	if errStr != "" {
		m["error"] = errStr
	}
	return m
}

// heartbeatLoop periodically pushes the full service-state map as a node_status.
func (a *Agent) heartbeatLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.sendWebhook(map[string]any{"type": "node_status", "services": a.snapshotServices()})
		}
	}
}

// flushLogsLoop periodically ships buffered log lines as a logs_batch.
func (a *Agent) flushLogsLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if logs := a.drainLogs(); len(logs) > 0 {
				a.sendWebhook(map[string]any{"type": "logs_batch", "logs": logs})
			}
		}
	}
}

func (a *Agent) bufferLog(e logEntry) {
	a.logMu.Lock()
	a.logBuf = append(a.logBuf, e)
	a.logMu.Unlock()
}

func (a *Agent) drainLogs() []logEntry {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	if len(a.logBuf) == 0 {
		return nil
	}
	out := a.logBuf
	a.logBuf = nil
	return out
}

// healthCheckLoop periodically reconciles each service's health.
func (a *Agent) healthCheckLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.runHealthChecks()
		}
	}
}

// runHealthChecks mirrors the Python health_check_loop body: a service is healthy
// if its pid is live and/or its healthcheck URL returns 200; consecutive
// healthcheck failures only mark it dead after HealthcheckFailsafe trips.
func (a *Agent) runHealthChecks() {
	for svc, data := range a.snapshotServices() {
		pid := data.Pid
		healthURL := data.HealthURL
		status := ""
		hadFailure := false

		if pid > 0 {
			if processAlive(pid) {
				status = "healthy"
			} else {
				status = "dead"
			}
		}

		if healthURL != "" {
			if a.httpGet200(healthURL) {
				status = "healthy"
			} else {
				hadFailure = true
			}
		}

		if healthURL != "" {
			if hadFailure {
				if a.bumpHealthFail(svc) >= a.cfg.HealthcheckFailsafe {
					status = "dead"
				} else {
					status = "" // keep previous status; avoid flapping
				}
			} else {
				a.resetHealthFail(svc)
			}
		}

		// A dead pid forces dead regardless of healthcheck.
		if pid > 0 && status == "" && !processAlive(pid) {
			status = "dead"
		}

		if status != "" && data.Status != status {
			a.updateState(svc, func(s *svcState) { s.Status = status })
			a.saveState()
			a.sendWebhook(statusWebhook(svc, status, ""))
			if status == "dead" {
				if l := a.getLock(svc); l.locked() {
					l.release()
				}
			}
		}
	}
}

func (a *Agent) bumpHealthFail(svc string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.healthFail[svc]++
	return a.healthFail[svc]
}

func (a *Agent) resetHealthFail(svc string) {
	a.mu.Lock()
	a.healthFail[svc] = 0
	a.mu.Unlock()
}

// httpGet200 reports whether a GET of url returns HTTP 200 within ~2s.
func (a *Agent) httpGet200(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := a.httpc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// readStream copies a process's merged output line-by-line: locally to stdout,
// appended to logs/<svc>.log, and buffered for the control plane.
func (a *Agent) readStream(r io.Reader, svc, streamName string) {
	if r == nil {
		return
	}
	_ = os.MkdirAll(a.cfg.LogDir, 0o755)
	var f *os.File
	if file, err := os.OpenFile(filepath.Join(a.cfg.LogDir, svc+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f = file
		defer f.Close()
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Printf("[%s | %s] %s\n", svc, streamName, line)
		if f != nil {
			fmt.Fprintf(f, "[%s] %s\n", streamName, line)
		}
		a.bufferLog(logEntry{Service: svc, Stream: streamName, Log: line})
	}
}

// waitAndRelease waits for a managed process to exit, updates state, releases the
// service lock, and reports the terminal status to the control plane.
func (a *Agent) waitAndRelease(svc string, proc Proc, lock *svcLock) {
	code := proc.Wait()
	a.updateState(svc, func(s *svcState) {
		if code == 0 {
			s.Pid = 0
			s.Status = "stopped"
		} else {
			s.Status = "dead"
		}
	})
	a.saveState()
	lock.release()

	status := "stopped"
	errStr := ""
	if code != 0 {
		status = "failed"
		errStr = fmt.Sprintf("exit code %d", code)
	}
	a.sendWebhook(statusWebhook(svc, status, errStr))
}
