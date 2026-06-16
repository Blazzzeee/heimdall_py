// Package hmacsig implements the two HMAC-SHA256 signing schemes used between
// the Heimdall control plane and node agents:
//
//   - "agent style": signature = hex(HMAC(secret, body || timestamp)), carried in
//     X-Signature with an X-Timestamp header and a freshness window (anti-replay).
//   - "legacy style": signature header "sha256=" + hex(HMAC(secret, body)), no
//     timestamp.
//
// These match the original FastAPI implementation byte-for-byte so existing
// agents and clients keep working.
package hmacsig

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors returned by the Verify* functions so callers can map them to
// the right HTTP status codes.
var (
	ErrBadTimestamp     = errors.New("invalid webhook timestamp")
	ErrExpired          = errors.New("webhook timestamp expired")
	ErrBadSignatureForm = errors.New("invalid signature header")
	ErrInvalidSignature = errors.New("invalid signature")
)

// Sign returns the agent-style signature: hex(HMAC-SHA256(secret, body || timestamp)).
func Sign(secret string, body []byte, timestamp string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	mac.Write([]byte(timestamp))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignLegacy returns the legacy signature header value: "sha256=" + hex(HMAC(secret, body)).
func SignLegacy(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyAgent validates an agent-style signature. timestamp must be a unix-seconds
// string within ttl of now; signature must equal Sign(secret, body, timestamp).
func VerifyAgent(secret string, body []byte, timestamp, signature string, ttl time.Duration) error {
	ts, err := strconv.ParseInt(strings.TrimSpace(timestamp), 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	skew := time.Now().Unix() - ts
	if skew < 0 {
		skew = -skew
	}
	if skew > int64(ttl.Seconds()) {
		return ErrExpired
	}
	expected := Sign(secret, body, timestamp)
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return ErrInvalidSignature
	}
	return nil
}

// EqualSig reports whether two signature strings match in constant time.
func EqualSig(expected, got string) bool {
	return hmac.Equal([]byte(expected), []byte(got))
}

// VerifyLegacy validates a legacy "sha256=<hex>" signature header over body.
func VerifyLegacy(secret string, body []byte, signatureHeader string) error {
	if !strings.HasPrefix(signatureHeader, "sha256=") {
		return ErrBadSignatureForm
	}
	provided := strings.SplitN(signatureHeader, "=", 2)[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	computed := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(computed), []byte(provided)) {
		return ErrInvalidSignature
	}
	return nil
}
