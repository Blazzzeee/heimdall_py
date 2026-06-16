package control

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// monitorLoop polls every registered node's /heartbeat on an interval and
// updates ONLINE/OFFLINE status. It returns when ctx is cancelled.
func (s *Server) monitorLoop(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.MonitorInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ids, err := s.store.ListNodeIDs(ctx)
			if err != nil {
				s.log.Error("monitor: list node ids", "err", err)
				continue
			}
			var wg sync.WaitGroup
			for _, id := range ids {
				wg.Add(1)
				go func(nodeID string) {
					defer wg.Done()
					s.checkNode(ctx, nodeID)
				}(id)
			}
			wg.Wait()
		}
	}
}

// checkNode probes one node's heartbeat and applies status transitions. A node
// goes OFFLINE only after FailThreshold consecutive failures; on the OFFLINE
// transition its services are marked dead (their agent-reported status is stale).
func (s *Server) checkNode(ctx context.Context, nodeID string) {
	node, err := s.store.GetNodeByID(ctx, nodeID)
	if err != nil {
		return
	}
	prevStatus := node.Status

	if code, err := s.heartbeatFn(ctx, node.Host); err == nil && code == http.StatusOK {
		if err := s.store.MarkNodeOnline(ctx, node.ID, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			s.log.Error("monitor: mark online", "node", node.Name, "err", err)
		}
		return
	}

	failCount := node.FailCount + 1
	status := node.Status
	if failCount >= s.cfg.FailThreshold {
		status = "OFFLINE"
		if prevStatus != "OFFLINE" {
			if err := s.store.MarkServicesDeadByNode(ctx, node.ID); err != nil {
				s.log.Error("monitor: mark services dead", "node", node.Name, "err", err)
			}
		}
	}
	if err := s.store.SetNodeFailAndStatus(ctx, node.ID, failCount, status); err != nil {
		s.log.Error("monitor: set fail/status", "node", node.Name, "err", err)
	}
}

// defaultHeartbeat performs a GET {host}/heartbeat and returns the status code.
func (s *Server) defaultHeartbeat(ctx context.Context, host string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"/heartbeat", nil)
	if err != nil {
		return 0, err
	}
	resp, err := s.hbClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
