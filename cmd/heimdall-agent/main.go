// Command heimdall-agent runs a Heimdall node agent: it executes service flakes
// via `nix run`, inspects flake manifests, and streams state/logs to the
// control plane over HMAC-signed webhooks.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/agent"
	"github.com/Blazzzeee/heimdall_py/internal/config"
	"github.com/Blazzzeee/heimdall_py/internal/logging"
)

func main() {
	config.LoadDotenv()
	log := logging.New("heimdall.agent")

	apiKey, err := config.Require("INFRA_API_KEY")
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}
	infraURL, err := config.Require("INFRA_API_URL")
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}

	cfg := agent.Config{
		APIKey:              apiKey,
		Addr:                fmt.Sprintf(":%d", config.Int("HEIMDALL_AGENT_PORT", 8001)),
		ControlPlaneWebhook: strings.TrimRight(infraURL, "/") + "/webhook",
		StateFile:           config.String("HEIMDALL_STATE_FILE", "./agent-state.json"),
		LogDir:              config.String("HEIMDALL_LOG_DIR", "./logs"),
		AllowInsecureSig:    config.Bool("HEIMDALL_ALLOW_INSECURE_SIGNATURES"),
		DisableBgTasks:      config.Bool("HEIMDALL_AGENT_DISABLE_BG"),
		HealthcheckFailsafe: config.Int("HEALTHCHECK_FAILSAFE", 3),
		SignatureWindow:     30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := agent.New(cfg, log).Run(ctx); err != nil {
		log.Error("node agent exited", "err", err)
		os.Exit(1)
	}
}
