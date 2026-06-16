// Package agentclient is the control plane's HMAC-signed HTTP client for
// dispatching commands to node agents and inspecting their Nix flake manifests.
package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
)

// Client signs and sends requests to a node agent.
type Client struct {
	secret string
	http   *http.Client
}

// New returns a Client signing with secret and using the given per-request timeout.
func New(secret string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{secret: secret, http: &http.Client{Timeout: timeout}}
}

// CommandPayload is the body POSTed to an agent's /command endpoint.
type CommandPayload struct {
	OperationID    string  `json:"operation_id"`
	Service        string  `json:"service"`
	HealthcheckURL *string `json:"healthcheck_url"`
	Flake          string  `json:"flake"`
}

// CommandResult is the agent's /command response.
type CommandResult struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}

// Manifest is the heimdall-manifest payload an agent extracts from a flake.
type Manifest struct {
	Commands       map[string]string `json:"commands"`
	HealthcheckURL *string           `json:"healthcheck_url"`
}

// InspectResult is the agent's /inspect response.
type InspectResult struct {
	Status   string   `json:"status"`
	Manifest Manifest `json:"manifest"`
	Error    string   `json:"error"`
}

// SendCommand signs and POSTs payload to {nodeHost}/command.
func (c *Client) SendCommand(ctx context.Context, nodeHost string, p CommandPayload) (CommandResult, error) {
	var out CommandResult
	if err := c.post(ctx, nodeHost, "/command", p, &out); err != nil {
		return CommandResult{}, err
	}
	return out, nil
}

// Inspect asks the agent to evaluate a flake's heimdall-manifest.
func (c *Client) Inspect(ctx context.Context, nodeHost, flake string) (InspectResult, error) {
	var out InspectResult
	if err := c.post(ctx, nodeHost, "/inspect", map[string]string{"flake": flake}, &out); err != nil {
		return InspectResult{}, err
	}
	return out, nil
}

func (c *Client) post(ctx context.Context, nodeHost, path string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	signature := hmacsig.Sign(c.secret, body, timestamp)

	url := strings.TrimRight(nodeHost, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Timestamp", timestamp)
	req.Header.Set("X-Signature", signature)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("agent %s returned %d: %s", path, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("decode agent response: %w", err)
		}
	}
	return nil
}
