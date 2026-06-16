package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/control"
	"github.com/Blazzzeee/heimdall_py/internal/store"
)

// TestControlAgentRoundTrip exercises the full HMAC-signed loop across both
// real gin servers: control -> agent (/inspect during declare, /command during
// deploy) and agent -> control (/webhook status updates), driving an operation
// from pending to success via the agent's lifecycle webhooks.
func TestControlAgentRoundTrip(t *testing.T) {
	const key = "heimdall"
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Control plane (real store + handlers).
	st, err := store.Open(filepath.Join(t.TempDir(), "ctl.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InitSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctl := control.New(control.Config{
		APIKey: key, WebhookTTL: time.Minute, FailThreshold: 3,
		MonitorInterval: time.Hour, HeartbeatTimeout: time.Second,
	}, st, log)
	ctlHTTP := httptest.NewServer(ctl.Handler())
	defer ctlHTTP.Close()

	// Node agent, pointed at the control plane for webhooks, with a fake nix.
	release := make(chan struct{})
	agTmp := agentTempDir(t)
	ag := New(Config{
		APIKey:              key,
		ControlPlaneWebhook: ctlHTTP.URL + "/webhook",
		StateFile:           filepath.Join(agTmp, "state.json"),
		LogDir:              filepath.Join(agTmp, "logs"),
		DisableBgTasks:      false, // allow receiveCommand/waitAndRelease webhooks
		SignatureWindow:     time.Minute,
	}, log)
	ag.runner = fakeRunner{
		eval: []byte(`{"commands":{"deploy":"run"},"healthcheck_url":"http://127.0.0.1:9/"}`),
		proc: &fakeProc{pid: 4321, release: release},
	}
	agHTTP := httptest.NewServer(ag.Handler())
	defer agHTTP.Close()

	cli := ctlHTTP.Client()
	apiPost := func(path string, body any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, ctlHTTP.URL+path, bytes.NewReader(raw))
		req.Header.Set("X-API-Key", key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST %s -> %d: %s", path, resp.StatusCode, b)
		}
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		return m
	}

	// 1. Register the agent node (host = agent's test server).
	apiPost("/nodes", map[string]any{"name": "n1", "uuid": "n1", "host": agHTTP.URL})

	// 2. Declare a service -> control calls agent /inspect (signed) -> manifest.
	apiPost("/services", map[string]any{"service": "svc", "node_name": "n1", "flake": "path:/x"})
	svc, err := st.GetServiceByName(context.Background(), "svc")
	if err != nil {
		t.Fatalf("service not stored: %v", err)
	}
	if svc.Commands["deploy"] != "run" {
		t.Fatalf("manifest commands not discovered via signed /inspect: %+v", svc.Commands)
	}
	if svc.HealthcheckURL == nil || *svc.HealthcheckURL != "http://127.0.0.1:9/" {
		t.Fatalf("manifest healthcheck not discovered: %v", svc.HealthcheckURL)
	}

	// 3. Deploy -> control dispatches signed /command -> agent accepts.
	resp := apiPost("/deploy", map[string]any{"service": "svc"})
	opID, _ := resp["operation_id"].(string)
	if opID == "" {
		t.Fatalf("no operation id: %v", resp)
	}

	// The operation should reach "running" once the agent accepts.
	waitForStatus(t, st, opID, "running", 3*time.Second)

	// 4. Let the managed process exit -> agent sends "stopped" -> op success.
	close(release)
	waitForStatus(t, st, opID, "success", 3*time.Second)
}

func waitForStatus(t *testing.T, st *store.Store, opID, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		op, err := st.GetOperationByID(context.Background(), opID)
		if err == nil && op.Status == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	op, _ := st.GetOperationByID(context.Background(), opID)
	t.Fatalf("operation %s did not reach %q in %s (last status %q)", opID, want, timeout, op.Status)
}
