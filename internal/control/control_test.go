package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/agentclient"
	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
	"github.com/Blazzzeee/heimdall_py/internal/store"
)

const testKey = "heimdall"

// stubAgent is an in-process agentDispatcher: SendCommand reports accepted and
// Inspect reports the node unreachable (so manifest discovery is a no-op),
// matching the original tests where agent hosts were not running.
type stubAgent struct {
	send    func(context.Context, string, agentclient.CommandPayload) (agentclient.CommandResult, error)
	inspect func(context.Context, string, string) (agentclient.InspectResult, error)
}

func (a stubAgent) SendCommand(ctx context.Context, host string, p agentclient.CommandPayload) (agentclient.CommandResult, error) {
	if a.send != nil {
		return a.send(ctx, host, p)
	}
	return agentclient.CommandResult{Status: "accepted"}, nil
}

func (a stubAgent) Inspect(ctx context.Context, host, flake string) (agentclient.InspectResult, error) {
	if a.inspect != nil {
		return a.inspect(ctx, host, flake)
	}
	return agentclient.InspectResult{}, fmt.Errorf("unreachable")
}

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.InitSchema(context.Background()); err != nil {
		t.Fatalf("init schema: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Config{
		APIKey:           testKey,
		WebhookTTL:       60 * time.Second,
		FailThreshold:    3,
		MonitorInterval:  time.Second,
		HeartbeatTimeout: time.Second,
	}, st, log)
	s.agent = stubAgent{} // never touch the network in tests
	return s, st
}

func do(s *Server, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func postRaw(s *Server, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func parse(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	return m
}

func authHdr() map[string]string { return map[string]string{"X-API-Key": testKey} }

// ── meta / auth ───────────────────────────────────────────────────────────────

func TestHealth(t *testing.T) {
	s, _ := newTestServer(t)
	w := do(s, http.MethodGet, "/health", nil, nil)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	if parse(t, w)["status"] != "ok" {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestDeployUnauthorized(t *testing.T) {
	s, _ := newTestServer(t)
	w := do(s, http.MethodPost, "/deploy", map[string]any{"service": "api", "node_name": "n", "version": "v1"}, nil)
	if w.Code != 401 {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// ── nodes ─────────────────────────────────────────────────────────────────────

func TestRegisterAndListNodes(t *testing.T) {
	s, _ := newTestServer(t)
	w := do(s, http.MethodPost, "/nodes", map[string]any{"name": "n1", "uuid": "u1", "host": "http://localhost:8001"}, authHdr())
	if w.Code != 200 {
		t.Fatalf("register status = %d: %s", w.Code, w.Body.String())
	}
	w = do(s, http.MethodGet, "/nodes", nil, authHdr())
	if w.Code != 200 {
		t.Fatalf("list status = %d", w.Code)
	}
	var nodes []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range nodes {
		if n["name"] == "n1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("node n1 not in %s", w.Body.String())
	}
}

// ── webhook ───────────────────────────────────────────────────────────────────

func TestWebhookRegister(t *testing.T) {
	s, st := newTestServer(t)
	body := []byte(`{"action":"register","service":"node-v2","metadata":{"name":"node-v2","host":"http://localhost:8002"}}`)
	sig := hmacsig.SignLegacy(testKey, body)
	w := postRaw(s, "/webhook", body, map[string]string{"X-Signature": sig})
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	node, err := st.GetNodeByName(context.Background(), "node-v2")
	if err != nil {
		t.Fatalf("node not created: %v", err)
	}
	if node.Host != "http://localhost:8002" {
		t.Fatalf("host = %s", node.Host)
	}
}

func TestWebhookDeployCreatesOperation(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	if _, err := st.CreateNode(ctx, "test-node", "test-uuid", "localhost"); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"action":"deploy","service":"api","version":"v1"}`)
	sig := hmacsig.SignLegacy(testKey, body)
	w := postRaw(s, "/webhook", body, map[string]string{"X-Signature": sig})
	if w.Code != 200 || parse(t, w)["status"] != "accepted" {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	ops, _ := st.ListOperations(ctx, 100)
	if len(ops) != 1 || ops[0].Type != "deploy" {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestWebhookInvalidSignature(t *testing.T) {
	s, _ := newTestServer(t)
	w := postRaw(s, "/webhook", []byte(`{"action":"deploy","service":"api"}`), map[string]string{"X-Signature": "sha256=bad"})
	if w.Code != 401 {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestWebhookMissingSignatureHeader(t *testing.T) {
	s, _ := newTestServer(t)
	w := postRaw(s, "/webhook", []byte(`{"action":"deploy","service":"api"}`), nil)
	if w.Code != 422 {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

// ── declarative deploy ──────────────────────────────────────────────────────────

func TestDeclareAndDeployInfersNode(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	if _, err := st.CreateNode(ctx, "declare-node", "uuid-declare", "http://localhost:8004"); err != nil {
		t.Fatal(err)
	}
	w := do(s, http.MethodPost, "/services", map[string]any{
		"service": "declared-svc", "node_name": "declare-node", "flake": "path:/test",
	}, authHdr())
	if w.Code != 200 {
		t.Fatalf("declare status = %d: %s", w.Code, w.Body.String())
	}

	// Attach a deploy command (manifest inspection is unreachable in tests).
	svc, err := st.GetServiceByName(ctx, "declared-svc")
	if err != nil {
		t.Fatal(err)
	}
	flake := "path:/test"
	if err := st.UpdateServiceDeclare(ctx, svc.ID, nil, &flake, map[string]string{"deploy": "default"}, nil, nil); err != nil {
		t.Fatal(err)
	}

	w = do(s, http.MethodPost, "/deploy", map[string]any{"service": "declared-svc", "version": "v2"}, authHdr())
	if w.Code != 200 {
		t.Fatalf("deploy status = %d: %s", w.Code, w.Body.String())
	}
	resp := parse(t, w)
	if resp["status"] != "pending" {
		t.Fatalf("deploy status = %v", resp["status"])
	}
	op, err := st.GetOperationByID(ctx, resp["operation_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if op.Metadata["flake"] != "path:/test" {
		t.Fatalf("op metadata flake = %v", op.Metadata["flake"])
	}
}

// ── command / teardown command path ─────────────────────────────────────────────

func declareServiceWithCommands(t *testing.T, st *store.Store, node, svc, flake string, commands map[string]string) {
	t.Helper()
	ctx := context.Background()
	n, err := st.CreateNode(ctx, node, node+"-uuid", "http://localhost:8001")
	if err != nil {
		t.Fatal(err)
	}
	f := flake
	if _, err := st.CreateService(ctx, store.CreateServiceInput{
		NodeID: n.ID, Name: svc, ServiceUUID: svc, Flake: &f, Commands: commands,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandDeploySuccess(t *testing.T) {
	s, st := newTestServer(t)
	declareServiceWithCommands(t, st, "cmd-node", "cmd-svc", "github:org/repo#app", map[string]string{"deploy": "default"})

	w := do(s, http.MethodPost, "/command", map[string]any{"service": "cmd-svc", "command": "deploy"}, authHdr())
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	resp := parse(t, w)
	if resp["status"] != "pending" {
		t.Fatalf("status = %v", resp["status"])
	}
	op, err := st.GetOperationByID(context.Background(), resp["operation_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if op.Type != "command" || deref(op.ServiceName) != "cmd-svc" {
		t.Fatalf("op = %+v", op)
	}
	if op.Metadata["command"] != "deploy" || op.Metadata["command_flake"] == nil {
		t.Fatalf("metadata = %+v", op.Metadata)
	}
}

func TestCommandMissingInManifest(t *testing.T) {
	s, st := newTestServer(t)
	declareServiceWithCommands(t, st, "cmd-node2", "cmd-svc2", "github:org/repo#app", map[string]string{"deploy": "default"})

	w := do(s, http.MethodPost, "/command", map[string]any{"service": "cmd-svc2", "command": "ci"}, authHdr())
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	resp := parse(t, w)
	if resp["status"] != "failed" {
		t.Fatalf("status = %v", resp["status"])
	}
	if msg, _ := resp["message"].(string); !bytes.Contains([]byte(msg), []byte("ci")) {
		t.Fatalf("message = %v", resp["message"])
	}
	op, err := st.GetOperationByID(context.Background(), resp["operation_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if op.Status != "failed" || op.FinishedAt == nil {
		t.Fatalf("op = %+v", op)
	}
}

func TestTeardownUsesCommandPath(t *testing.T) {
	s, st := newTestServer(t)
	declareServiceWithCommands(t, st, "td-node", "td-svc", "github:org/repo#app", map[string]string{"teardown": "stop"})

	w := do(s, http.MethodPost, "/teardown", map[string]any{"service": "td-svc"}, authHdr())
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	resp := parse(t, w)
	if resp["status"] != "pending" {
		t.Fatalf("status = %v", resp["status"])
	}
	op, err := st.GetOperationByID(context.Background(), resp["operation_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if op.Type != "teardown" || op.Metadata["command"] != "teardown" || op.Metadata["command_flake"] == nil {
		t.Fatalf("op = %+v meta = %+v", op, op.Metadata)
	}
}

func TestRollbackQueued(t *testing.T) {
	s, _ := newTestServer(t)
	w := do(s, http.MethodPost, "/rollback", map[string]any{"service": "api", "target_version": "v1.4.1"}, authHdr())
	if w.Code != 200 || parse(t, w)["status"] != "pending" {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestOperationNotFound(t *testing.T) {
	s, _ := newTestServer(t)
	w := do(s, http.MethodGet, "/operations/nonexistent", nil, authHdr())
	if w.Code != 404 {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestListOperations(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	n, _ := st.CreateNode(ctx, "list-node", "u3", "http://localhost:8003")
	for _, name := range []string{"svc1", "svc2"} {
		f := "github:org/repo#" + name
		if _, err := st.CreateService(ctx, store.CreateServiceInput{
			NodeID: n.ID, Name: name, ServiceUUID: name, Flake: &f, Commands: map[string]string{"deploy": name},
		}); err != nil {
			t.Fatal(err)
		}
		do(s, http.MethodPost, "/deploy", map[string]any{"service": name, "node_name": "list-node", "version": "v1"}, authHdr())
	}
	w := do(s, http.MethodGet, "/operations", nil, authHdr())
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	resp := parse(t, w)
	if total, _ := resp["total"].(float64); total != 2 {
		t.Fatalf("total = %v", resp["total"])
	}
}

func TestAuditRoute(t *testing.T) {
	// Ensures /operations/audit and /operations/:id coexist (no router conflict).
	s, _ := newTestServer(t)
	w := do(s, http.MethodGet, "/operations/audit", nil, authHdr())
	if w.Code != 200 {
		t.Fatalf("audit status = %d: %s", w.Code, w.Body.String())
	}
	if w.Body.String() != "[]" {
		t.Fatalf("audit body = %s", w.Body.String())
	}
}

// ── monitor ───────────────────────────────────────────────────────────────────

func TestMonitorNodeOnline(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	n, _ := st.CreateNode(ctx, "node1", "node1-uuid", "http://localhost:8001")
	_ = st.SetNodeFailAndStatus(ctx, n.ID, 1, "UNKNOWN")
	s.heartbeatFn = func(context.Context, string) (int, error) { return 200, nil }

	s.checkNode(ctx, n.ID)

	got, _ := st.GetNodeByID(ctx, n.ID)
	if got.Status != "ONLINE" || got.FailCount != 0 || got.LastSeen == nil {
		t.Fatalf("node = %+v", got)
	}
}

func TestMonitorNodeOffline(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	n, _ := st.CreateNode(ctx, "node1", "node1-uuid", "http://localhost:8001")
	_ = st.SetNodeFailAndStatus(ctx, n.ID, s.cfg.FailThreshold-1, "UNKNOWN")
	s.heartbeatFn = func(context.Context, string) (int, error) { return 0, fmt.Errorf("unreachable") }

	s.checkNode(ctx, n.ID)

	got, _ := st.GetNodeByID(ctx, n.ID)
	if got.Status != "OFFLINE" || got.FailCount != s.cfg.FailThreshold {
		t.Fatalf("node = %+v", got)
	}
}

func TestMonitorNodeTransition(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	n, _ := st.CreateNode(ctx, "node1", "node1-uuid", "http://localhost:8001")

	s.heartbeatFn = func(context.Context, string) (int, error) { return 200, nil }
	s.checkNode(ctx, n.ID)
	if got, _ := st.GetNodeByID(ctx, n.ID); got.Status != "ONLINE" {
		t.Fatalf("expected ONLINE, got %s", got.Status)
	}

	s.heartbeatFn = func(context.Context, string) (int, error) { return 0, fmt.Errorf("down") }
	for i := int64(0); i < s.cfg.FailThreshold; i++ {
		s.checkNode(ctx, n.ID)
	}
	got, _ := st.GetNodeByID(ctx, n.ID)
	if got.Status != "OFFLINE" || got.FailCount < s.cfg.FailThreshold {
		t.Fatalf("node = %+v", got)
	}
}
