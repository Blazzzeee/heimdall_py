package control

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/agentclient"
	"github.com/Blazzzeee/heimdall_py/internal/store"
)

// resolveCommandFlake maps a manifest command name to the flake reference the
// agent should `nix run`. It returns (commandValue, kind, errMsg); a non-empty
// errMsg means the command cannot be resolved. Mirrors resolve_command_flake.
func resolveCommandFlake(svc store.Service, commandName string) (value, kind, errMsg string) {
	if svc.Flake == nil || *svc.Flake == "" {
		return "", "", "Service has no flake configured."
	}
	commands := svc.Commands
	if commands == nil {
		return "", "", fmt.Sprintf("Command '%s' is not supported by the manifest.", commandName)
	}
	cmd, ok := commands[commandName]
	if !ok {
		return "", "", fmt.Sprintf("Command '%s' is not supported by the manifest.", commandName)
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", "", fmt.Sprintf("Command '%s' is invalid in the manifest.", commandName)
	}
	baseRef := strings.SplitN(*svc.Flake, "#", 2)[0]
	if strings.ContainsAny(cmd, ":/#") {
		return cmd, "flake", ""
	}
	return baseRef + "#" + cmd, "flake", ""
}

// runCommand dispatches a resolved command to a node agent and records the
// outcome on the operation. The final success/failure is delivered later via the
// agent's status webhook, so an accepted command leaves the op in "running".
func (s *Server) runCommand(opID, service, nodeName, nodeHost string, healthcheckURL *string, commandFlake, commandName string) {
	ctx := context.Background()
	label := commandName
	if label == "" {
		label = "command"
	}
	nodeLabel := nodeName
	if nodeLabel == "" {
		nodeLabel = "unknown"
	}
	s.mark(ctx, opID, "running", fmt.Sprintf("Sending %s command to agent on %s...", label, nodeLabel), nil)

	if nodeHost == "" {
		s.markFail(ctx, opID, "Failed to communicate with agent.", "Node host is required to dispatch command to agent.")
		return
	}
	if commandFlake == "" {
		s.markFail(ctx, opID, "Failed to communicate with agent.", "A Nix flake reference is required to hit the agent's /command endpoint.")
		return
	}

	res, err := s.agent.SendCommand(ctx, nodeHost, agentclient.CommandPayload{
		OperationID:    opID,
		Service:        service,
		HealthcheckURL: healthcheckURL,
		Flake:          commandFlake,
	})
	if err != nil {
		s.markFail(ctx, opID, "Failed to communicate with agent.", err.Error())
		return
	}

	switch res.Status {
	case "accepted":
		s.mark(ctx, opID, "running", fmt.Sprintf("Agent accepted %s. Waiting for status...", label), nil)
	case "already running":
		s.mark(ctx, opID, "running", "Service is currently locked/deploying. Waiting...", nil)
	default:
		errMsg := res.Error
		if errMsg == "" {
			errMsg = "Unknown error"
		}
		s.markFail(ctx, opID, fmt.Sprintf("Agent rejected %s: %s", label, errMsg), errMsg)
	}
}

// runRollback simulates a rollback (the agent has no rollback endpoint yet),
// mirroring the original async run_rollback.
func (s *Server) runRollback(opID, service, targetVersion string) {
	ctx := context.Background()
	s.mark(ctx, opID, "running", fmt.Sprintf("Rolling back %s -> %s...", service, targetVersion), nil)
	time.Sleep(2 * time.Second)
	s.mark(ctx, opID, "success", fmt.Sprintf("Rolled back %s to %s.", service, targetVersion), nil)
}

// mark updates an operation's status/message/error, logging any DB error.
func (s *Server) mark(ctx context.Context, opID, status, message string, errStr *string) {
	if err := s.store.MarkOperation(ctx, opID, status, message, errStr); err != nil {
		s.log.Error("failed to mark operation", "op_id", opID, "err", err)
	}
}

// markFail marks an operation failed with both a message and an error string.
func (s *Server) markFail(ctx context.Context, opID, message, errStr string) {
	s.mark(ctx, opID, "failed", message, &errStr)
}
