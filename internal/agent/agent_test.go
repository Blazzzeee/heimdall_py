package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
)

// agentTempDir returns a temp dir whose cleanup retries removal, so per-command
// background goroutines (readStream/waitAndRelease) that may still be writing
// state/log files don't race RemoveAll. Some tests intentionally leave a process
// "running" (Wait blocks forever), so a plain t.TempDir can fail to remove.
func agentTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "heimdall-agent-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 50 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return dir
}

const agentKey = "test-secret"

// fakeProc is an in-memory Proc; Wait blocks forever when block is set so the
// service stays in its post-start state for assertions.
type fakeProc struct {
	pid     int
	out     io.Reader
	exit    int
	block   bool          // Wait blocks forever
	release chan struct{} // Wait blocks until closed (if set)
}

func (p *fakeProc) Pid() int { return p.pid }
func (p *fakeProc) Stdout() io.Reader {
	if p.out == nil {
		return strings.NewReader("")
	}
	return p.out
}
func (p *fakeProc) Wait() int {
	if p.block {
		select {}
	}
	if p.release != nil {
		<-p.release
	}
	return p.exit
}

// fakeRunner is an injectable Runner that never shells out to nix.
type fakeRunner struct {
	showErr error
	eval    []byte
	evalErr error
	system  string
	proc    Proc
	runErr  error
}

func (r fakeRunner) FlakeShow(context.Context, string, string) error      { return r.showErr }
func (r fakeRunner) Eval(context.Context, string, string) ([]byte, error) { return r.eval, r.evalErr }
func (r fakeRunner) CurrentSystem(context.Context) (string, error)        { return r.system, nil }
func (r fakeRunner) Run(string, string) (Proc, error) {
	if r.runErr != nil {
		return nil, r.runErr
	}
	return r.proc, nil
}

func newTestAgent(t *testing.T) *Agent {
	t.Helper()
	tmp := agentTempDir(t)
	a := New(Config{
		APIKey:          agentKey,
		StateFile:       filepath.Join(tmp, "state.json"),
		LogDir:          filepath.Join(tmp, "logs"),
		DisableBgTasks:  true,
		SignatureWindow: 30 * time.Second,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.lockTimeout = 50 * time.Millisecond
	return a
}

func sp(s string) *string { return &s }

// ── receiveCommand ──────────────────────────────────────────────────────────

func TestReceiveCommandSuccess(t *testing.T) {
	a := newTestAgent(t)
	a.runner = fakeRunner{proc: &fakeProc{pid: 1234, block: true}}

	res := a.receiveCommand(commandReq{OperationID: "op-1", Service: "success-svc", Flake: sp("nixpkgs#hello")})
	if res["status"] != "accepted" {
		t.Fatalf("status = %v", res["status"])
	}
	if a.getPid("success-svc") != 1234 {
		t.Fatalf("pid = %d", a.getPid("success-svc"))
	}
}

func TestReceiveCommandAlreadyRunning(t *testing.T) {
	a := newTestAgent(t)
	a.getLock("locked-svc").acquire() // hold the lock; nobody will release it

	res := a.receiveCommand(commandReq{OperationID: "op-3", Service: "locked-svc", Flake: sp("nixpkgs#x")})
	if res["status"] != "failed" {
		t.Fatalf("status = %v (want failed)", res["status"])
	}
}

func TestReceiveCommandMissingFlake(t *testing.T) {
	a := newTestAgent(t)
	res := a.receiveCommand(commandReq{Service: "x"})
	if res["status"] != "failed" || res["error"] != "missing flake" {
		t.Fatalf("res = %v", res)
	}
}

func TestReceiveCommandInvalidFlake(t *testing.T) {
	a := newTestAgent(t)
	a.runner = fakeRunner{showErr: errors.New("not a flake")}
	res := a.receiveCommand(commandReq{Service: "x", Flake: sp("nixpkgs#x")})
	if res["status"] != "failed" || res["error"] != "invalid flake" {
		t.Fatalf("res = %v", res)
	}
}

// ── inspect ───────────────────────────────────────────────────────────────────

func TestInspectFlake(t *testing.T) {
	a := newTestAgent(t)
	a.runner = fakeRunner{eval: []byte(`{"commands":{"deploy":"run-api"},"healthcheck_url":"http://127.0.0.1:5000/"}`)}
	res := a.inspectFlake("path:/svc")
	if res["status"] != "success" {
		t.Fatalf("res = %v", res)
	}
	m := res["manifest"].(map[string]any)
	cmds := m["commands"].(map[string]any)
	if cmds["deploy"] != "run-api" {
		t.Fatalf("commands = %v", cmds)
	}
}

func TestInspectFlakePerSystem(t *testing.T) {
	a := newTestAgent(t)
	a.runner = fakeRunner{
		eval:   []byte(`{"x86_64-linux":{"commands":{"deploy":"run-api"}}}`),
		system: "x86_64-linux",
	}
	res := a.inspectFlake("path:/svc")
	if res["status"] != "success" {
		t.Fatalf("res = %v", res)
	}
	m := res["manifest"].(map[string]any)
	if _, ok := m["commands"]; !ok {
		t.Fatalf("per-system manifest not resolved: %v", m)
	}
}

// ── HMAC middleware over HTTP ───────────────────────────────────────────────────

func serve(a *Agent, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	return w
}

func signedCommand(body string, ts string, sig string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/command", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ts != "" {
		req.Header.Set("X-Timestamp", ts)
	}
	if sig != "" {
		req.Header.Set("X-Signature", sig)
	}
	return req
}

func TestHeartbeat(t *testing.T) {
	a := newTestAgent(t)
	w := serve(a, httptest.NewRequest(http.MethodGet, "/heartbeat", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok"`) {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCommandValidSignature(t *testing.T) {
	a := newTestAgent(t)
	a.runner = fakeRunner{proc: &fakeProc{pid: 1234, block: true}}
	body := `{"operation_id":"op","service":"svc","flake":"nixpkgs#hello"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := hmacsig.Sign(agentKey, []byte(body), ts)
	w := serve(a, signedCommand(body, ts, sig))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "accepted") {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCommandBadSignature(t *testing.T) {
	a := newTestAgent(t)
	body := `{"operation_id":"op","service":"svc","flake":"nixpkgs#hello"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	w := serve(a, signedCommand(body, ts, "deadbeef"))
	if w.Code != 401 {
		t.Fatalf("code = %d, want 401", w.Code)
	}
}

func TestCommandMissingHeaders(t *testing.T) {
	a := newTestAgent(t)
	w := serve(a, signedCommand(`{}`, "", ""))
	if w.Code != 401 {
		t.Fatalf("code = %d, want 401", w.Code)
	}
}

func TestCommandStaleTimestamp(t *testing.T) {
	a := newTestAgent(t)
	body := `{"operation_id":"op","service":"svc","flake":"nixpkgs#hello"}`
	ts := strconv.FormatInt(time.Now().Unix()-100, 10)
	sig := hmacsig.Sign(agentKey, []byte(body), ts)
	w := serve(a, signedCommand(body, ts, sig))
	if w.Code != 400 {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestCommandInsecureBypass(t *testing.T) {
	a := newTestAgent(t)
	a.cfg.AllowInsecureSig = true
	a.runner = fakeRunner{proc: &fakeProc{pid: 1, block: true}}
	body := `{"operation_id":"op","service":"svc","flake":"nixpkgs#hello"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	w := serve(a, signedCommand(body, ts, "default-signature"))
	if w.Code != 200 {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}
