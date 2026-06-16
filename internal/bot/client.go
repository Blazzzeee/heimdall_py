package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// apiError carries the control plane's HTTP status and body for error embeds.
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	if e.body != "" {
		return fmt.Sprintf("HTTP %d: %s", e.status, e.body)
	}
	return fmt.Sprintf("HTTP %d", e.status)
}

// apiGet performs an authenticated GET and decodes the JSON body into out.
func (b *Bot) apiGet(ctx context.Context, path string, out any) error {
	return b.do(ctx, http.MethodGet, path, nil, out)
}

// apiPost performs an authenticated POST with a JSON body and decodes the
// response into out (out may be nil).
func (b *Bot) apiPost(ctx context.Context, path string, payload any, out any) error {
	return b.do(ctx, http.MethodPost, path, payload, out)
}

func (b *Bot) do(ctx context.Context, method, path string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}

	url := strings.TrimRight(b.cfg.APIURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", b.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return &apiError{status: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// newHTTPClient returns the bot's HTTP client (20s timeout, like the Python bot).
func newHTTPClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second}
}
