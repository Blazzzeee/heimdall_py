package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// inspectFlake evaluates a flake's `heimdall-manifest` attribute as JSON,
// resolving a per-system manifest to the current system when needed. It always
// returns a result map (status success/failed) rather than erroring out.
func (a *Agent) inspectFlake(flake string) map[string]any {
	flakeRef := splitFlakeRef(flake)
	flakeCwd := resolveFlakeCwd(flakeRef)
	manifestRef := flakeRef + "#heimdall-manifest"

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := a.runner.Eval(ctx, manifestRef, flakeCwd)
	if err != nil {
		return map[string]any{"status": "failed", "error": err.Error()}
	}

	var manifest any
	if err := json.Unmarshal(out, &manifest); err != nil {
		return map[string]any{"status": "failed", "error": fmt.Sprintf("Invalid JSON in manifest: %v", err)}
	}

	manifest = a.resolvePerSystem(ctx, manifest)
	return map[string]any{"status": "success", "manifest": manifest}
}

// resolvePerSystem collapses a per-system manifest ({"x86_64-linux": {...}}) to
// the entry for the current system, or the sole entry if there is exactly one.
func (a *Agent) resolvePerSystem(ctx context.Context, manifest any) any {
	m, ok := manifest.(map[string]any)
	if !ok {
		return manifest
	}
	if _, hasCommands := m["commands"]; hasCommands {
		return manifest
	}
	if system, _ := a.runner.CurrentSystem(ctx); system != "" {
		if v, ok := m[system].(map[string]any); ok {
			return v
		}
	}
	if len(m) == 1 {
		for _, v := range m {
			if vv, ok := v.(map[string]any); ok {
				return vv
			}
		}
	}
	return manifest
}
