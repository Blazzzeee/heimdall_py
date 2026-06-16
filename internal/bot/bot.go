// Package bot implements the Heimdall Discord ChatOps bot: slash commands that
// drive the control plane API, a polling alert loop (node OFFLINE / service
// dead), and durable per-service live health monitors. It is the Go port of
// discord_bot/bot.py, built on bwmarrin/discordgo.
package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/bwmarrin/discordgo"
)

// Config holds the bot's runtime configuration.
type Config struct {
	Token            string
	APIURL           string
	APIKey           string
	AlertPollSeconds float64
	StateDir         string // directory for alert_config.json + health_monitors.json
	AlertChannelID   string // env fallback for the alert channel
}

// monitorTarget is a persisted per-service live monitor (its message location).
type monitorTarget struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}

// Bot is the Discord ChatOps client.
type Bot struct {
	cfg     Config
	log     *slog.Logger
	session *discordgo.Session
	http    *http.Client

	readyOnce sync.Once

	alertMu           sync.Mutex
	alertChannelID    string
	lastServiceStatus map[string]string
	lastNodeStatus    map[string]string
	alertCancel       context.CancelFunc

	monMu          sync.Mutex
	monitorTargets map[string]monitorTarget
	monitorCancels map[string]context.CancelFunc

	baseCtx context.Context
}

// New creates a Bot and its underlying Discord session.
func New(cfg Config, log *slog.Logger) (*Bot, error) {
	if cfg.AlertPollSeconds <= 0 {
		cfg.AlertPollSeconds = 10
	}
	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return nil, err
	}
	session.Identify.Intents = discordgo.IntentsGuilds

	b := &Bot{
		cfg:               cfg,
		log:               log,
		session:           session,
		http:              newHTTPClient(),
		lastServiceStatus: make(map[string]string),
		lastNodeStatus:    make(map[string]string),
		monitorTargets:    make(map[string]monitorTarget),
		monitorCancels:    make(map[string]context.CancelFunc),
		baseCtx:           context.Background(),
	}
	return b, nil
}

// Run opens the gateway connection, registers slash commands, starts the alert
// loop and restores monitors, then blocks until ctx is cancelled.
func (b *Bot) Run(ctx context.Context) error {
	b.baseCtx = ctx
	b.session.AddHandler(b.onReady)
	b.session.AddHandler(b.onInteraction)

	if err := b.session.Open(); err != nil {
		return fmt.Errorf("open discord session: %w", err)
	}
	defer b.session.Close()

	<-ctx.Done()
	return nil
}

// onReady runs once after the gateway is ready: register commands, restore the
// alert channel + monitors. Guarded by readyOnce so reconnects don't duplicate.
func (b *Bot) onReady(s *discordgo.Session, _ *discordgo.Ready) {
	b.readyOnce.Do(func() {
		b.log.Info("discord bot ready", "user", s.State.User.String())

		if _, err := s.ApplicationCommandBulkOverwrite(s.State.User.ID, "", commandDefs); err != nil {
			b.log.Error("register slash commands", "err", err)
		}

		b.alertMu.Lock()
		b.alertChannelID = b.loadAlertChannelID()
		b.alertMu.Unlock()
		b.restartAlertLoop()

		for svc, target := range b.loadMonitors() {
			b.monMu.Lock()
			b.monitorTargets[svc] = target
			b.monMu.Unlock()
			b.startMonitor(svc)
		}
	})
}

// ── persistence ────────────────────────────────────────────────────────────────

func (b *Bot) alertCfgPath() string { return filepath.Join(b.cfg.StateDir, "alert_config.json") }
func (b *Bot) monitorsPath() string { return filepath.Join(b.cfg.StateDir, "health_monitors.json") }

// loadAlertChannelID prefers the config file, falling back to the env default.
func (b *Bot) loadAlertChannelID() string {
	if raw, err := os.ReadFile(b.alertCfgPath()); err == nil {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			if id := coerceID(m["channel_id"]); id != "" {
				return id
			}
		}
	}
	return b.cfg.AlertChannelID
}

func (b *Bot) saveAlertChannelID(id string) {
	if id == "" {
		_ = os.Remove(b.alertCfgPath())
		return
	}
	data, _ := json.MarshalIndent(map[string]string{"channel_id": id}, "", "  ")
	if err := os.WriteFile(b.alertCfgPath(), append(data, '\n'), 0o644); err != nil {
		b.log.Error("write alert config", "err", err)
	}
}

func (b *Bot) loadMonitors() map[string]monitorTarget {
	out := make(map[string]monitorTarget)
	raw, err := os.ReadFile(b.monitorsPath())
	if err != nil {
		return out
	}
	var m map[string]monitorTarget
	if err := json.Unmarshal(raw, &m); err != nil {
		b.log.Error("load health monitors", "err", err)
		return out
	}
	for svc, t := range m {
		if t.ChannelID != "" && t.MessageID != "" {
			out[svc] = t
		}
	}
	return out
}

func (b *Bot) saveMonitors() {
	b.monMu.Lock()
	snapshot := make(map[string]monitorTarget, len(b.monitorTargets))
	maps.Copy(snapshot, b.monitorTargets)
	b.monMu.Unlock()

	data, _ := json.MarshalIndent(snapshot, "", "  ")
	if err := os.WriteFile(b.monitorsPath(), append(data, '\n'), 0o644); err != nil {
		b.log.Error("write health monitors", "err", err)
	}
}

// coerceID normalizes a JSON channel id (string or number) into a string.
func coerceID(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprintf("%d", int64(t))
	case json.Number:
		return t.String()
	default:
		return ""
	}
}
