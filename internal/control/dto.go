package control

import (
	"time"

	"github.com/gin-gonic/gin"
)

// Request bodies (JSON field names + required-ness mirror the FastAPI models).

type deployRequest struct {
	Service     string   `json:"service" binding:"required"`
	NodeName    string   `json:"node_name"`
	Commands    []string `json:"commands"`
	Version     string   `json:"version"`
	TriggeredBy string   `json:"triggered_by"`
}

type declareServiceRequest struct {
	Service     string `json:"service" binding:"required"`
	NodeName    string `json:"node_name" binding:"required"`
	RepoURL     string `json:"repo_url"`
	Flake       string `json:"flake"`
	TriggeredBy string `json:"triggered_by"`
}

type commandRequest struct {
	Service     string `json:"service" binding:"required"`
	Command     string `json:"command" binding:"required"`
	NodeName    string `json:"node_name"`
	TriggeredBy string `json:"triggered_by"`
}

type teardownRequest struct {
	Service     string `json:"service" binding:"required"`
	TriggeredBy string `json:"triggered_by"`
}

type rollbackRequest struct {
	Service       string `json:"service" binding:"required"`
	TargetVersion string `json:"target_version" binding:"required"`
	Reason        string `json:"reason"`
	TriggeredBy   string `json:"triggered_by"`
}

type registerNodeRequest struct {
	Name string `json:"name" binding:"required"`
	UUID string `json:"uuid" binding:"required"`
	Host string `json:"host" binding:"required"`
}

// operationStatusResponse matches the Python OperationStatus model: started_at
// is always present (0 when unknown); the remaining optionals serialize as null.
type operationStatusResponse struct {
	ID             string   `json:"id"`
	Type           string   `json:"type"`
	Status         string   `json:"status"`
	Service        string   `json:"service"`
	StartedAt      float64  `json:"started_at"`
	FinishedAt     *float64 `json:"finished_at"`
	Message        string   `json:"message"`
	Error          *string  `json:"error"`
	Version        *string  `json:"version"`
	TargetVersion  *string  `json:"target_version"`
	HealthcheckURL *string  `json:"healthcheck_url"`
}

// helpers ----------------------------------------------------------------------

// abort writes a FastAPI-style {"detail": msg} error with the given status code.
func abort(c *gin.Context, code int, msg string) {
	c.JSON(code, gin.H{"detail": msg})
}

// strOrNil returns nil for an empty string, else a pointer to it.
func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// deref returns the string value of p, or "" if nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// epochPtr parses an RFC3339 timestamp into *float64 unix seconds (nil on miss).
func epochPtr(rfc *string) *float64 {
	if rfc == nil || *rfc == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *rfc)
	if err != nil {
		return nil
	}
	f := float64(t.UnixNano()) / 1e9
	return &f
}

// epochOrZero is epochPtr but returns 0 instead of nil.
func epochOrZero(rfc *string) float64 {
	if p := epochPtr(rfc); p != nil {
		return *p
	}
	return 0
}

// metaString extracts a string field from an operation metadata map.
func metaString(m map[string]any, key string) *string {
	if m == nil {
		return nil
	}
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return &s
		}
	}
	return nil
}
