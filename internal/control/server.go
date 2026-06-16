// Package control implements the Heimdall control plane: a gin HTTP API for
// declaring services and running deploy/command/teardown/rollback operations,
// an HMAC-signed webhook ingest for agent updates, and a background node
// heartbeat monitor. It is the Go port of the original FastAPI api.py.
package control

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/agentclient"
	"github.com/Blazzzeee/heimdall_py/internal/logging"
	"github.com/Blazzzeee/heimdall_py/internal/store"
	"github.com/gin-gonic/gin"
)

// Config holds the control plane's runtime configuration.
type Config struct {
	APIKey           string
	Addr             string        // listen address, e.g. ":8000"
	WebhookTTL       time.Duration // freshness window for timestamped webhooks
	FailThreshold    int64         // consecutive heartbeat failures before OFFLINE
	MonitorInterval  time.Duration // node heartbeat poll interval
	HeartbeatTimeout time.Duration // per-heartbeat HTTP timeout
}

// agentDispatcher is the subset of the agent client the control plane uses; it
// is an interface so tests can inject a stub instead of making network calls.
type agentDispatcher interface {
	SendCommand(ctx context.Context, nodeHost string, p agentclient.CommandPayload) (agentclient.CommandResult, error)
	Inspect(ctx context.Context, nodeHost, flake string) (agentclient.InspectResult, error)
}

// Server is the control plane.
type Server struct {
	cfg      Config
	store    *store.Store
	agent    agentDispatcher
	log      *slog.Logger
	engine   *gin.Engine
	hbClient *http.Client

	// heartbeatFn probes a node's heartbeat; overridable in tests.
	heartbeatFn func(ctx context.Context, host string) (int, error)

	opMu sync.Mutex // serializes operation updates from status webhooks
}

// New constructs a Server with its router wired up.
func New(cfg Config, st *store.Store, log *slog.Logger) *Server {
	s := &Server{
		cfg:      cfg,
		store:    st,
		agent:    agentclient.New(cfg.APIKey, 10*time.Second),
		log:      log,
		hbClient: &http.Client{Timeout: cfg.HeartbeatTimeout},
	}
	s.heartbeatFn = s.defaultHeartbeat
	s.engine = s.buildRouter()
	return s
}

func (s *Server) buildRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(logging.Middleware(s.log))
	r.Use(corsMiddleware())

	r.GET("/health", s.handleHealth)
	r.POST("/webhook", s.handleWebhook)

	auth := r.Group("/")
	auth.Use(s.apiKeyMiddleware())
	{
		auth.POST("/services", s.handleDeclareService)
		auth.GET("/services", s.handleListServices)
		auth.GET("/services/:name", s.handleServiceDetail)

		auth.POST("/deploy-all", s.handleDeployAll)
		auth.POST("/deploy", s.handleDeploy)
		auth.POST("/command", s.handleCommand)
		auth.POST("/teardown", s.handleTeardown)
		auth.POST("/rollback", s.handleRollback)

		auth.GET("/operations/audit", s.handleAudit)
		auth.GET("/operations", s.handleListOperations)
		auth.GET("/operations/:operation_id", s.handleGetOperation)

		auth.POST("/nodes", s.handleRegisterNode)
		auth.GET("/nodes", s.handleListNodes)
	}
	return r
}

// Handler exposes the gin engine (useful for tests via httptest).
func (s *Server) Handler() http.Handler { return s.engine }

// Run starts the HTTP server and the background monitor, blocking until ctx is
// cancelled, then shuts the HTTP server down gracefully.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{Addr: s.cfg.Addr, Handler: s.engine}

	go s.monitorLoop(ctx)

	errCh := make(chan error, 1)
	go func() {
		s.log.Info("control plane listening", "addr", s.cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// apiKeyMiddleware enforces the X-API-Key header.
func (s *Server) apiKeyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("X-API-Key") != s.cfg.APIKey {
			abort(c, http.StatusUnauthorized, "Invalid or missing API key.")
			c.Abort()
			return
		}
		c.Next()
	}
}

// corsMiddleware mirrors the original permissive CORS policy (allow all).
func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "*")
		c.Header("Access-Control-Allow-Headers", "*")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
