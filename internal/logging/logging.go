// Package logging provides structured JSON logging (via log/slog) and a gin
// middleware that stamps each request with a request id and logs a single
// structured line per request — mirroring the Python control plane's
// logging_utils + request-id middleware.
package logging

import (
	"log/slog"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const requestIDHeader = "X-Request-ID"
const ctxRequestIDKey = "request_id"

// New returns a JSON logger writing to stdout, tagged with the given logger name.
func New(name string) *slog.Logger {
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			// Match the Python logger's "ts" timestamp key.
			if a.Key == slog.TimeKey {
				a.Key = "ts"
			}
			return a
		},
	})
	return slog.New(h).With("logger", name)
}

// RequestID returns the request id bound to the current gin context, if any.
func RequestID(c *gin.Context) string {
	if v, ok := c.Get(ctxRequestIDKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Middleware returns a gin middleware that binds a request id (honoring an
// inbound X-Request-ID), echoes it on the response, and logs the request.
func Middleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := c.GetHeader(requestIDHeader)
		if rid == "" {
			rid = uuid.NewString()
		}
		c.Set(ctxRequestIDKey, rid)
		c.Header(requestIDHeader, rid)

		start := time.Now()
		c.Next()
		durationMS := time.Since(start).Milliseconds()

		logger.Info("request",
			"request_id", rid,
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status_code", c.Writer.Status(),
			"duration_ms", durationMS,
		)
	}
}
