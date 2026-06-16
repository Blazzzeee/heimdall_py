// Command heimdall-bot runs the Heimdall Discord ChatOps bot, which drives the
// control plane API via slash commands and posts live status/alert embeds.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Blazzzeee/heimdall_py/internal/bot"
	"github.com/Blazzzeee/heimdall_py/internal/config"
	"github.com/Blazzzeee/heimdall_py/internal/logging"
)

func main() {
	config.LoadDotenv()
	log := logging.New("heimdall.bot")

	token, err := config.Require("DISCORD_TOKEN")
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}
	apiKey, err := config.Require("INFRA_API_KEY")
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}

	cfg := bot.Config{
		Token:            token,
		APIURL:           config.String("INFRA_API_URL", "http://localhost:8000"),
		APIKey:           apiKey,
		AlertPollSeconds: config.Float("HEIMDALL_ALERT_POLL_SECONDS", 10),
		StateDir:         config.String("HEIMDALL_BOT_STATE_DIR", "."),
		AlertChannelID:   config.String("HEIMDALL_ALERT_CHANNEL_ID", ""),
	}

	b, err := bot.New(cfg, log)
	if err != nil {
		log.Error("create bot", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := b.Run(ctx); err != nil {
		log.Error("bot exited", "err", err)
		os.Exit(1)
	}
}
