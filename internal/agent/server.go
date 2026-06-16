// Package agent implements the Heimdall node agent: an HMAC-authenticated gin
// HTTP server that runs service flakes via `nix run`, inspects flake manifests,
// health-checks running services, and streams state/logs back to the control
// plane. It is the Go port of fastapi_agent/main.py.
package agent

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/hmacsig"
	"github.com/Blazzzeee/heimdall_py/internal/logging"
	"github.com/gin-gonic/gin"
)

// Config holds the agent's runtime configuration.
type Config struct {
	APIKey              string        // shared HMAC secret (INFRA_API_KEY)
	Addr                string        // listen address, e.g. ":8001"
	ControlPlaneWebhook string        // {INFRA_API_URL}/webhook ("" disables webhooks)
	StateFile           string        // path to state.json
	LogDir              string        // directory for per-service log files
	AllowInsecureSig    bool          // accept the "default-signature" bypass
	DisableBgTasks      bool          // disable heartbeat/health/log loops + webhooks
	HealthcheckFailsafe int           // consecutive healthcheck failures before "dead"
	SignatureWindow     time.Duration // HMAC timestamp freshness window
}

// Agent is the node agent.
type Agent struct {
	cfg    Config
	log    *slog.Logger
	runner Runner
	httpc  *http.Client
	engine *gin.Engine

	mu         sync.Mutex
	services   map[string]*svcState
	locks      map[string]*svcLock
	healthFail map[string]int

	logMu  sync.Mutex
	logBuf []logEntry

	// lockTimeout bounds how long a redeploy waits for an old process to die.
	lockTimeout time.Duration
}

// New constructs an Agent with default Nix runner and HTTP client.
func New(cfg Config, log *slog.Logger) *Agent {
	if cfg.SignatureWindow <= 0 {
		cfg.SignatureWindow = 30 * time.Second
	}
	if cfg.HealthcheckFailsafe <= 0 {
		cfg.HealthcheckFailsafe = 3
	}
	a := &Agent{
		cfg:         cfg,
		log:         log,
		runner:      nixRunner{},
		httpc:       &http.Client{Timeout: 5 * time.Second},
		services:    make(map[string]*svcState),
		locks:       make(map[string]*svcLock),
		healthFail:  make(map[string]int),
		lockTimeout: 10 * time.Second,
	}
	a.engine = a.buildRouter()
	return a
}

func (a *Agent) buildRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(logging.Middleware(a.log))

	r.GET("/heartbeat", a.handleHeartbeat)

	secured := r.Group("/")
	secured.Use(a.hmacMiddleware())
	{
		secured.POST("/command", a.handleCommand)
		secured.POST("/inspect", a.handleInspect)
	}
	return r
}

// Handler exposes the gin engine (for tests).
func (a *Agent) Handler() http.Handler { return a.engine }

// Run loads persisted state, starts background loops (unless disabled), serves
// HTTP, and shuts down gracefully when ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	a.loadState()

	if !a.cfg.DisableBgTasks {
		go a.heartbeatLoop(ctx)
		go a.healthCheckLoop(ctx)
		go a.flushLogsLoop(ctx)
	}

	srv := &http.Server{Addr: a.cfg.Addr, Handler: a.engine}
	errCh := make(chan error, 1)
	go func() {
		a.log.Info("node agent listening", "addr", a.cfg.Addr)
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

// GET /heartbeat
func (a *Agent) handleHeartbeat(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// POST /command (HMAC-authenticated)
func (a *Agent) handleCommand(c *gin.Context) {
	var cmd commandReq
	if err := c.ShouldBindJSON(&cmd); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, a.receiveCommand(cmd))
}

// POST /inspect (HMAC-authenticated)
func (a *Agent) handleInspect(c *gin.Context) {
	var req struct {
		Flake string `json:"flake" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, a.inspectFlake(req.Flake))
}

// hmacMiddleware enforces X-Timestamp/X-Signature freshness and authenticity.
// Timestamp freshness is checked before the optional insecure bypass, matching
// the Python agent's verify_hmac ordering.
func (a *Agent) hmacMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ts := c.GetHeader("X-Timestamp")
		sig := c.GetHeader("X-Signature")
		if ts == "" || sig == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": "Missing HMAC headers"})
			return
		}

		tsInt, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"detail": "Invalid timestamp"})
			return
		}
		skew := time.Now().Unix() - tsInt
		if skew < 0 {
			skew = -skew
		}
		if skew > int64(a.cfg.SignatureWindow.Seconds()) {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"detail": "Request too old"})
			return
		}

		body, _ := io.ReadAll(c.Request.Body)
		c.Request.Body = io.NopCloser(bytes.NewReader(body)) // restore for the handler

		if a.cfg.AllowInsecureSig && sig == "default-signature" {
			c.Next()
			return
		}
		if !hmacsig.EqualSig(hmacsig.Sign(a.cfg.APIKey, body, ts), sig) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": "Invalid signature"})
			return
		}
		c.Next()
	}
}
