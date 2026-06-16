package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

func nowZ() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// restartAlertLoop (re)starts the polling alert loop, resetting baselines so a
// channel change doesn't replay stale transitions.
func (b *Bot) restartAlertLoop() {
	b.alertMu.Lock()
	if b.alertCancel != nil {
		b.alertCancel()
		b.alertCancel = nil
	}
	b.lastServiceStatus = make(map[string]string)
	b.lastNodeStatus = make(map[string]string)
	channel := b.alertChannelID
	if channel == "" {
		b.alertMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(b.baseCtx)
	b.alertCancel = cancel
	b.alertMu.Unlock()

	go b.alertLoop(ctx)
}

// alertLoop polls nodes/services and announces OFFLINE/dead transitions.
func (b *Bot) alertLoop(ctx context.Context) {
	interval := time.Duration(b.cfg.AlertPollSeconds * float64(time.Second))
	for {
		b.pollAlerts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (b *Bot) alertChannel() string {
	b.alertMu.Lock()
	defer b.alertMu.Unlock()
	return b.alertChannelID
}

func (b *Bot) pollAlerts(ctx context.Context) {
	channel := b.alertChannel()
	if channel == "" {
		return
	}

	var nodes []map[string]any
	if err := b.apiGet(ctx, "/nodes", &nodes); err == nil {
		for _, n := range nodes {
			name := getString(n, "name")
			status := getString(n, "status")
			b.alertMu.Lock()
			prev, had := b.lastNodeStatus[name]
			b.lastNodeStatus[name] = status
			b.alertMu.Unlock()
			if had && prev != status && status == "OFFLINE" {
				embed := &discordgo.MessageEmbed{
					Title: "\U0001f534 Node Offline",
					Color: colorRed,
					Fields: []*discordgo.MessageEmbedField{
						{Name: "Node", Value: "`" + name + "`", Inline: true},
						{Name: "Status", Value: "`OFFLINE`", Inline: true},
					},
				}
				b.sendAlert(channel, embed)
			}
		}
	}

	var services []map[string]any
	if err := b.apiGet(ctx, "/services", &services); err == nil {
		for _, s := range services {
			name := getString(s, "name")
			status := getString(s, "status")
			nodeName := getString(s, "node_name")
			b.alertMu.Lock()
			prev, had := b.lastServiceStatus[name]
			b.lastServiceStatus[name] = status
			b.alertMu.Unlock()
			if had && prev != status && status == "dead" {
				b.sendAlert(channel, b.serviceDownEmbed(ctx, name, nodeName))
			}
		}
	}
}

func (b *Bot) serviceDownEmbed(ctx context.Context, name, nodeName string) *discordgo.MessageEmbed {
	embed := &discordgo.MessageEmbed{
		Title: "\U0001f534 Service Down",
		Color: colorRed,
		Fields: []*discordgo.MessageEmbedField{
			{Name: "Service", Value: "`" + name + "`", Inline: true},
			{Name: "Status", Value: "`dead`", Inline: true},
		},
	}

	var detail map[string]any
	if err := b.apiGet(ctx, "/services/"+name, &detail); err == nil && detail != nil {
		node := getString(detail, "node")
		if node == "" {
			node = nodeName
		}
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Node", Value: "`" + node + "`", Inline: true})
		if v := getString(detail, "triggered_by"); v != "" {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Triggered By", Value: v})
		}
		if v := getString(detail, "healthcheck_url"); v != "" {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Healthcheck", Value: "`" + v + "`"})
		}
		if v := getString(detail, "flake"); v != "" {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Flake", Value: "`" + v + "`"})
		}
		if v := getString(detail, "repo_url"); v != "" {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Repo", Value: "`" + v + "`"})
		}
		if v := getString(detail, "created_at"); v != "" {
			embed.Footer = &discordgo.MessageEmbedFooter{Text: "Declared at: " + v}
		}
	} else {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Node", Value: "`" + nodeName + "`", Inline: true})
	}
	return embed
}

func (b *Bot) sendAlert(channelID string, embed *discordgo.MessageEmbed) {
	if _, err := b.session.ChannelMessageSendEmbed(channelID, embed); err != nil {
		b.log.Warn("send alert", "err", err)
	}
}

// ── per-service live monitors ─────────────────────────────────────────────────

func (b *Bot) createMonitorMessage(channelID, svc string) (*discordgo.Message, error) {
	embed := &discordgo.MessageEmbed{
		Title: fmt.Sprintf("\U0001f50d Initializing %s monitor...", svc),
		Color: colorGrey,
	}
	return b.session.ChannelMessageSendEmbed(channelID, embed)
}

// startOrMoveServiceMonitor creates a fresh monitor message in channelID,
// supersedes any prior one, persists the target, and (re)starts its loop.
func (b *Bot) startOrMoveServiceMonitor(svc, channelID string) (*discordgo.Message, error) {
	msg, err := b.createMonitorMessage(channelID, svc)
	if err != nil {
		return nil, err
	}

	b.monMu.Lock()
	existing, had := b.monitorTargets[svc]
	b.monitorTargets[svc] = monitorTarget{ChannelID: channelID, MessageID: msg.ID}
	if cancel, ok := b.monitorCancels[svc]; ok {
		cancel()
		delete(b.monitorCancels, svc)
	}
	b.monMu.Unlock()

	if had {
		b.supersedeMonitor(existing, svc, msg.ID)
	}
	b.saveMonitors()
	b.startMonitor(svc)
	return msg, nil
}

func (b *Bot) supersedeMonitor(old monitorTarget, svc, newID string) {
	if _, err := b.session.ChannelMessage(old.ChannelID, old.MessageID); err != nil {
		return
	}
	embed := &discordgo.MessageEmbed{
		Title:       fmt.Sprintf("ℹ️ Monitor Superseded: %s", svc),
		Description: fmt.Sprintf("This monitor is no longer active.\n\nNew monitor message: `%s`", newID),
		Color:       0x4F545C,
		Footer:      &discordgo.MessageEmbedFooter{Text: "Superseded at: " + nowZ()},
	}
	_, _ = b.session.ChannelMessageEditEmbed(old.ChannelID, old.MessageID, embed)
}

func (b *Bot) startMonitor(svc string) {
	b.monMu.Lock()
	if cancel, ok := b.monitorCancels[svc]; ok {
		cancel()
	}
	ctx, cancel := context.WithCancel(b.baseCtx)
	b.monitorCancels[svc] = cancel
	b.monMu.Unlock()
	go b.monitorLoop(ctx, svc)
}

// monitorLoop edits a per-service status embed every 5s, recreating the message
// if it was deleted.
func (b *Bot) monitorLoop(ctx context.Context, svc string) {
	updates := 0
	for {
		b.monMu.Lock()
		target, ok := b.monitorTargets[svc]
		b.monMu.Unlock()
		if !ok {
			return
		}

		msg, err := b.session.ChannelMessage(target.ChannelID, target.MessageID)
		if err != nil {
			newMsg, cerr := b.createMonitorMessage(target.ChannelID, svc)
			if cerr != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Second):
				}
				continue
			}
			target.MessageID = newMsg.ID
			b.monMu.Lock()
			b.monitorTargets[svc] = target
			b.monMu.Unlock()
			b.saveMonitors()
			msg = newMsg
		}

		updates++
		b.session.ChannelMessageEditEmbed(target.ChannelID, msg.ID, b.monitorEmbed(ctx, svc, updates))

		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (b *Bot) monitorEmbed(ctx context.Context, svc string, updates int) *discordgo.MessageEmbed {
	var detail map[string]any
	if err := b.apiGet(ctx, "/services/"+svc, &detail); err != nil {
		return &discordgo.MessageEmbed{
			Title:       fmt.Sprintf("\U0001f534 %s — Unreachable", svc),
			Description: fmt.Sprintf("Failed to connect to Control Plane.\n\n**Error:**\n```%s```", err.Error()),
			Color:       colorRed,
			Footer:      &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Live monitoring active • Updates: %d • Last update: %s", updates, nowZ())},
		}
	}

	status := getString(detail, "status")
	color, emoji := colorRed, "\U0001f534"
	switch status {
	case "healthy":
		color, emoji = colorGreen, "\U0001f7e2"
	case "booting":
		color, emoji = colorOrange, "\U0001f7e1"
	}
	url := getString(detail, "healthcheck_url")
	if url == "" {
		url = "None"
	}
	return &discordgo.MessageEmbed{
		Title:       fmt.Sprintf("%s Service: %s", emoji, svc),
		Description: fmt.Sprintf("Status: **%s**\nNode: `%s`\nURL: %s", status, getString(detail, "node"), url),
		Color:       color,
		Footer:      &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Live monitoring active • Updates: %d • Last update: %s", updates, nowZ())},
	}
}
