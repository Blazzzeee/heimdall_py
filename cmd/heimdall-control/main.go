// Command heimdall-control runs the Heimdall control plane (REST API + webhook
// ingest + node monitor) backed by a SQLite database.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/config"
	"github.com/Blazzzeee/heimdall_py/internal/control"
	"github.com/Blazzzeee/heimdall_py/internal/logging"
	"github.com/Blazzzeee/heimdall_py/internal/store"
)

func main() {
	config.LoadDotenv()
	log := logging.New("heimdall.control")

	apiKey, err := config.Require("INFRA_API_KEY")
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}

	dbPath := config.String("HEIMDALL_DB", "./heimdall.db")
	st, err := store.Open(dbPath)
	if err != nil {
		log.Error("open database", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	if err := st.InitSchema(context.Background()); err != nil {
		log.Error("init schema", "err", err)
		os.Exit(1)
	}

	cfg := control.Config{
		APIKey:           apiKey,
		Addr:             fmt.Sprintf(":%d", config.Int("HEIMDALL_API_PORT", 8000)),
		WebhookTTL:       time.Duration(config.Int("WEBHOOK_TTL_SECONDS", 60)) * time.Second,
		FailThreshold:    int64(config.Int("FAIL_THRESHOLD", 3)),
		MonitorInterval:  durationSeconds(config.Float("MONITOR_INTERVAL_SECONDS", 5)),
		HeartbeatTimeout: durationSeconds(config.Float("HEARTBEAT_TIMEOUT_SECONDS", 2)),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := control.New(cfg, st, log).Run(ctx); err != nil {
		log.Error("control plane exited", "err", err)
		os.Exit(1)
	}
}

func durationSeconds(s float64) time.Duration {
	return time.Duration(s * float64(time.Second))
}
