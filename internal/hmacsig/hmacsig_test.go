package hmacsig

import (
	"errors"
	"strconv"
	"testing"
	"time"
)

const secret = "heimdall"

func nowTS() string { return strconv.FormatInt(time.Now().Unix(), 10) }

func TestAgentRoundTrip(t *testing.T) {
	body := []byte(`{"type":"status","service":"api","status":"healthy"}`)
	ts := nowTS()
	sig := Sign(secret, body, ts)

	if err := VerifyAgent(secret, body, ts, sig, time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifyAgent(secret, append(body, '!'), ts, sig, time.Minute); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("tampered body err = %v", err)
	}
	if err := VerifyAgent("wrong-key", body, ts, sig, time.Minute); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("wrong key err = %v", err)
	}
}

func TestAgentExpiry(t *testing.T) {
	body := []byte(`{}`)
	old := strconv.FormatInt(time.Now().Unix()-100, 10)
	sig := Sign(secret, body, old)
	if err := VerifyAgent(secret, body, old, sig, 30*time.Second); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected ErrExpired, got %v", err)
	}
	if err := VerifyAgent(secret, body, "not-a-number", "x", time.Minute); !errors.Is(err, ErrBadTimestamp) {
		t.Fatalf("expected ErrBadTimestamp, got %v", err)
	}
}

func TestLegacyRoundTrip(t *testing.T) {
	body := []byte(`{"action":"deploy","service":"api"}`)
	header := SignLegacy(secret, body)

	if err := VerifyLegacy(secret, body, header); err != nil {
		t.Fatalf("valid legacy signature rejected: %v", err)
	}
	if err := VerifyLegacy(secret, body, "deadbeef"); !errors.Is(err, ErrBadSignatureForm) {
		t.Fatalf("missing prefix err = %v", err)
	}
	if err := VerifyLegacy(secret, body, "sha256=bad"); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("bad legacy sig err = %v", err)
	}
}

// TestInterop asserts a signature produced for an agent request verifies on the
// control side with the identical helper (the cross-component contract).
func TestInterop(t *testing.T) {
	body := []byte(`{"operation_id":"op","service":"svc","flake":"nixpkgs#x"}`)
	ts := nowTS()
	clientSig := Sign(secret, body, ts) // produced by agentclient / agent.sendWebhook
	if !EqualSig(Sign(secret, body, ts), clientSig) {
		t.Fatal("deterministic signing mismatch")
	}
	if err := VerifyAgent(secret, body, ts, clientSig, time.Minute); err != nil {
		t.Fatalf("server-side verify failed: %v", err)
	}
}
