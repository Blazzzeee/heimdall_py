package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
	"github.com/Blazzzeee/heimdall_py/internal/store"
	"github.com/gin-gonic/gin"
)

// handleWebhook ingests an HMAC-signed agent/legacy webhook.
func (s *Server) handleWebhook(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		abort(c, http.StatusBadRequest, "Could not read request body")
		return
	}

	// X-Signature is a required header (FastAPI Header(...)); absence -> 422.
	signature := c.GetHeader("X-Signature")
	if signature == "" {
		abort(c, http.StatusUnprocessableEntity, "Missing X-Signature header")
		return
	}
	timestamp := c.GetHeader("X-Timestamp")

	if code, msg, ok := s.verifyWebhookSignature(body, signature, timestamp); !ok {
		abort(c, code, msg)
		return
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		abort(c, http.StatusBadRequest, "Invalid JSON payload")
		return
	}

	s.handleWebhookPayload(c.Request.Context(), payload)
	c.JSON(http.StatusOK, gin.H{"status": "accepted"})
}

// verifyWebhookSignature validates either the timestamped agent-style signature
// or the legacy "sha256=" signature, returning (status, message, ok).
func (s *Server) verifyWebhookSignature(body []byte, signature, timestamp string) (int, string, bool) {
	var err error
	if timestamp != "" {
		err = hmacsig.VerifyAgent(s.cfg.APIKey, body, timestamp, signature, s.cfg.WebhookTTL)
	} else {
		err = hmacsig.VerifyLegacy(s.cfg.APIKey, body, signature)
	}
	if err == nil {
		return 0, "", true
	}
	switch {
	case errors.Is(err, hmacsig.ErrExpired):
		return http.StatusBadRequest, "Webhook timestamp expired", false
	case errors.Is(err, hmacsig.ErrBadTimestamp):
		return http.StatusBadRequest, "Invalid webhook timestamp", false
	case errors.Is(err, hmacsig.ErrBadSignatureForm):
		return http.StatusBadRequest, "Invalid signature header", false
	default:
		return http.StatusUnauthorized, "Invalid webhook signature", false
	}
}

// handleWebhookPayload routes a decoded payload to the legacy or agent handler.
func (s *Server) handleWebhookPayload(ctx context.Context, payload map[string]any) {
	if _, ok := payload["action"]; ok {
		s.handleLegacyWebhook(ctx, payload)
		return
	}
	if _, ok := payload["type"]; ok {
		s.handleAgentWebhook(ctx, payload)
	}
}

// handleLegacyWebhook handles {"action": "register"|<deploy/...>} payloads.
func (s *Server) handleLegacyWebhook(ctx context.Context, payload map[string]any) {
	action, _ := payload["action"].(string)
	service, _ := payload["service"].(string)
	version, _ := payload["version"].(string)
	metadata, _ := payload["metadata"].(map[string]any)

	if action == "register" {
		name := service
		host := "http://localhost:8000"
		if metadata != nil {
			if v, ok := metadata["name"].(string); ok && v != "" {
				name = v
			}
			if v, ok := metadata["host"].(string); ok && v != "" {
				host = v
			}
		}
		if _, err := s.store.GetNodeByName(ctx, name); errors.Is(err, store.ErrNotFound) {
			if _, err := s.store.CreateNode(ctx, name, name, host); err != nil {
				s.log.Error("webhook register: create node", "err", err)
			}
		}
		return
	}

	// Non-register action: fan out an operation to every registered node.
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.log.Error("webhook: list nodes", "err", err)
		return
	}
	for _, node := range nodes {
		svc, err := s.getOrCreateService(ctx, node, service)
		if err != nil {
			s.log.Error("webhook: get/create service", "err", err)
			continue
		}
		var versionPtr *string
		if version != "" {
			versionPtr = &version
		}
		if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
			ServiceID:   &svc.ID,
			Type:        action,
			ServiceName: &service,
			Metadata:    map[string]any{"version": versionPtr},
		}); err != nil {
			s.log.Error("webhook: create operation", "err", err)
		}
	}
}

// getOrCreateService finds (or creates with manifest defaults) a service on node.
func (s *Server) getOrCreateService(ctx context.Context, node store.Node, service string) (store.Service, error) {
	svc, err := s.store.GetServiceByNodeAndName(ctx, node.ID, service)
	if err == nil {
		return svc, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Service{}, err
	}
	defaultFlake := "default"
	return s.store.CreateService(ctx, store.CreateServiceInput{
		NodeID:      node.ID,
		Name:        service,
		ServiceUUID: service,
		Flake:       &defaultFlake,
	})
}

// handleAgentWebhook handles {"type": "node_status"|"status"|"logs_batch"} payloads.
func (s *Server) handleAgentWebhook(ctx context.Context, payload map[string]any) {
	wtype, _ := payload["type"].(string)
	switch wtype {
	case "node_status":
		services, _ := payload["services"].(map[string]any)
		for svcName, raw := range services {
			data, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			status, _ := data["status"].(string)
			if status == "" {
				continue
			}
			if _, err := s.store.GetServiceByName(ctx, svcName); err == nil {
				_ = s.store.SetServiceStatusByName(ctx, svcName, status)
			}
		}

	case "status":
		svcName, _ := payload["service"].(string)
		newStatus, _ := payload["status"].(string)
		errStr, _ := payload["error"].(string)
		s.applyStatusWebhook(ctx, svcName, newStatus, errStr)

	case "logs_batch":
		logs, _ := payload["logs"].([]any)
		for _, raw := range logs {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			svc, _ := entry["service"].(string)
			stream, _ := entry["stream"].(string)
			line, _ := entry["log"].(string)
			if svc == "" {
				svc = "unknown"
			}
			if stream == "" {
				stream = "output"
			}
			fmt.Printf("[Remote %s | %s] %s\n", svc, stream, line)
		}
	}
}

// applyStatusWebhook updates the most recent running operation for a service and
// the service's own status from a "status" webhook. Serialized via opMu.
func (s *Server) applyStatusWebhook(ctx context.Context, svcName, newStatus, errStr string) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	var op store.Operation
	var found bool
	if svc, err := s.store.GetServiceByName(ctx, svcName); err == nil {
		if o, err := s.store.FindRunningOpByServiceID(ctx, svc.ID); err == nil {
			op, found = o, true
		}
	} else if o, err := s.store.FindRunningOpByServiceName(ctx, svcName); err == nil {
		op, found = o, true
	}

	if found {
		switch newStatus {
		case "healthy":
			s.mark(ctx, op.ID, "success", "Agent reported service is healthy.", nil)
		case "stopped":
			s.mark(ctx, op.ID, "success", "Agent reported service exited cleanly.", nil)
		case "failed", "dead":
			var ep *string
			if errStr != "" {
				ep = &errStr
			}
			s.mark(ctx, op.ID, "failed", fmt.Sprintf("Agent reported service is %s.", newStatus), ep)
		}
	}

	// Reflect the latest status on the service row regardless of op state.
	if _, err := s.store.GetServiceByName(ctx, svcName); err == nil && newStatus != "" {
		_ = s.store.SetServiceStatusByName(ctx, svcName, newStatus)
	}
}
