package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Proc is a started managed process (a `nix run` of a service flake).
type Proc interface {
	Pid() int          // OS process id
	Stdout() io.Reader // merged stdout+stderr stream
	Wait() int         // blocks until exit; returns the exit code
}

// Runner abstracts the Nix CLI so the agent can be unit-tested without nix
// installed. The default implementation shells out to `nix`.
type Runner interface {
	// FlakeShow validates a flake reference (`nix flake show <ref>`).
	FlakeShow(ctx context.Context, ref, cwd string) error
	// Eval evaluates a flake attribute as JSON (`nix eval <ref> --json`).
	Eval(ctx context.Context, ref, cwd string) ([]byte, error)
	// CurrentSystem returns builtins.currentSystem (e.g. "x86_64-linux").
	CurrentSystem(ctx context.Context) (string, error)
	// Run starts `nix run <flake>` and returns a handle to the process.
	Run(flake, cwd string) (Proc, error)
}

// nixRunner is the production Runner backed by the nix CLI.
type nixRunner struct{}

func (nixRunner) FlakeShow(ctx context.Context, ref, cwd string) error {
	cmd := exec.CommandContext(ctx, "nix", "flake", "show", ref)
	if cwd != "" {
		cmd.Dir = cwd
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (nixRunner) Eval(ctx context.Context, ref, cwd string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "nix", "eval", ref, "--json")
	if cwd != "" {
		cmd.Dir = cwd
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s", strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func (nixRunner) CurrentSystem(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "nix", "eval", "--raw", "--impure", "--expr", "builtins.currentSystem")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (nixRunner) Run(flake, cwd string) (Proc, error) {
	cmd := exec.Command("nix", "run", flake)
	if cwd != "" {
		cmd.Dir = cwd
	}
	// Merge stdout+stderr into a single pipe (matches the Python agent).
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return nil, err
	}
	pw.Close() // child holds its own dup; parent closes so the reader sees EOF on exit
	return &osProc{cmd: cmd, stdout: pr}, nil
}

// osProc adapts an *exec.Cmd to the Proc interface.
type osProc struct {
	cmd    *exec.Cmd
	stdout *os.File
}

func (p *osProc) Pid() int          { return p.cmd.Process.Pid }
func (p *osProc) Stdout() io.Reader { return p.stdout }

func (p *osProc) Wait() int {
	err := p.cmd.Wait()
	p.stdout.Close()
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}
