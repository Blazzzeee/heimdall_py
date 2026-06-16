package bot

import (
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

// commandDefs is the set of slash commands registered with Discord.
var commandDefs = []*discordgo.ApplicationCommand{
	{
		Name:        "register-node",
		Description: "Register a new infrastructure node (agent).",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "name", Description: "Display name for the node", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "node_id", Description: "Unique identifier for the node", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "host", Description: "Agent host or IP (e.g. nixos or 10.0.0.5)", Required: true},
		},
	},
	{
		Name:        "register",
		Description: "Declare a new service configuration.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "node_name", Description: "Target node name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "flake", Description: "Nix flake reference", Required: false},
		},
	},
	{
		Name:        "deploy",
		Description: "Trigger a project deployment.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "node_name", Description: "Override node", Required: false},
			{Type: discordgo.ApplicationCommandOptionString, Name: "version", Description: "Version tag/branch", Required: false},
		},
	},
	{
		Name:        "teardown",
		Description: "Decommission a service from its node.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service name to teardown", Required: true},
		},
	},
	{
		Name:        "command",
		Description: "Run a manifest command for a service.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "command", Description: "Manifest command name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "node_name", Description: "Override node", Required: false},
		},
	},
	{
		Name:        "rollback",
		Description: "Roll back a service.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "target_version", Description: "Version to roll back to", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "reason", Description: "Reason", Required: false},
		},
	},
	{
		Name:        "status",
		Description: "Get operation status.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "operation_id", Description: "Operation id", Required: true},
		},
	},
	{Name: "nodes", Description: "List registered nodes."},
	{Name: "services", Description: "List all registered services and their status."},
	{
		Name:        "health",
		Description: "Live health monitor.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "service", Description: "Service to monitor (omit for API monitor)", Required: false},
		},
	},
	{Name: "deploy-all", Description: "Trigger a full deployment for ALL registered services."},
	{
		Name:        "audit",
		Description: "View recent infrastructure audit logs.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionInteger, Name: "limit", Description: "Number of logs to show (max 50)", Required: false},
		},
	},
	{
		Name:        "alerts",
		Description: "Configure where Heimdall posts down-alerts (node OFFLINE / service dead).",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionChannel, Name: "channel", Description: "Channel to post alerts to (omit to use this channel)", Required: false},
		},
	},
	{
		Name:        "add-node",
		Description: "Alias for /register-node.",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "name", Description: "Display name", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "node_id", Description: "Unique ID", Required: true},
			{Type: discordgo.ApplicationCommandOptionString, Name: "host", Description: "Agent URL", Required: true},
		},
	},
}

// onInteraction routes an application-command interaction to its handler.
func (b *Bot) onInteraction(_ *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	opts := optionMap(data.Options)

	switch data.Name {
	case "register-node", "add-node":
		b.cmdRegisterNode(i, opts)
	case "register":
		b.cmdRegister(i, opts)
	case "deploy":
		b.cmdDeploy(i, opts)
	case "teardown":
		b.cmdTeardown(i, opts)
	case "command":
		b.cmdCommand(i, opts)
	case "rollback":
		b.cmdRollback(i, opts)
	case "status":
		b.cmdStatus(i, opts)
	case "nodes":
		b.cmdNodes(i)
	case "services":
		b.cmdServices(i)
	case "health":
		b.cmdHealth(i, opts)
	case "deploy-all":
		b.cmdDeployAll(i)
	case "audit":
		b.cmdAudit(i, opts)
	case "alerts":
		b.cmdAlerts(i, opts)
	}
}

// ── option + response helpers ────────────────────────────────────────────────

type optMap map[string]*discordgo.ApplicationCommandInteractionDataOption

func optionMap(opts []*discordgo.ApplicationCommandInteractionDataOption) optMap {
	m := make(optMap, len(opts))
	for _, o := range opts {
		m[o.Name] = o
	}
	return m
}

func (m optMap) str(key string) string {
	if o, ok := m[key]; ok {
		return o.StringValue()
	}
	return ""
}

func (m optMap) strDefault(key, def string) string {
	if v := m.str(key); v != "" {
		return v
	}
	return def
}

func (m optMap) intDefault(key string, def int64) int64 {
	if o, ok := m[key]; ok {
		return o.IntValue()
	}
	return def
}

func (m optMap) channelID(key string) string {
	if o, ok := m[key]; ok {
		if s, ok := o.Value.(string); ok {
			return s
		}
	}
	return ""
}

func interactionUser(i *discordgo.InteractionCreate) string {
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User.Username
	}
	if i.User != nil {
		return i.User.Username
	}
	return "unknown"
}

func (b *Bot) ack(i *discordgo.InteractionCreate) {
	if err := b.session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
	}); err != nil {
		b.log.Warn("ack interaction", "err", err)
	}
}

func (b *Bot) followupContent(i *discordgo.InteractionCreate, content string) {
	if _, err := b.session.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{Content: content}); err != nil {
		b.log.Warn("followup content", "err", err)
	}
}

func (b *Bot) followupEmbed(i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) *discordgo.Message {
	msg, err := b.session.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{Embeds: []*discordgo.MessageEmbed{embed}})
	if err != nil {
		b.log.Warn("followup embed", "err", err)
	}
	return msg
}

func (b *Bot) editFollowupEmbed(i *discordgo.InteractionCreate, messageID string, embed *discordgo.MessageEmbed) {
	embeds := []*discordgo.MessageEmbed{embed}
	if _, err := b.session.FollowupMessageEdit(i.Interaction, messageID, &discordgo.WebhookEdit{Embeds: &embeds}); err != nil {
		b.log.Warn("edit followup", "err", err)
	}
}

func isConnError(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") || strings.Contains(s, "no such host") ||
		strings.Contains(s, "dial ") || strings.Contains(s, "timeout")
}

func (b *Bot) sendError(i *discordgo.InteractionCreate, err error) {
	embed := &discordgo.MessageEmbed{
		Title:       "❌ Heimdall API — Error",
		Description: "```" + err.Error() + "```",
		Color:       colorRed,
	}
	if isConnError(err) {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  "\U0001f4a1 Troubleshooting",
			Value: "The Control Plane seems offline. Ensure the control plane is running on port 8000.",
		})
	}
	if _, e := b.session.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{Embeds: []*discordgo.MessageEmbed{embed}}); e != nil {
		b.log.Warn("send error embed", "err", e)
	}
}

func queuedEmbed(title, desc, opID string, color int) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{
		Title:       title,
		Description: desc,
		Color:       color,
		Footer:      &discordgo.MessageEmbedFooter{Text: "op_id: " + opID},
	}
}

// sendLiveHealthMonitor starts (or moves) the durable per-service monitor here.
func (b *Bot) sendLiveHealthMonitor(i *discordgo.InteractionCreate, service string) {
	if _, err := b.startOrMoveServiceMonitor(service, i.ChannelID); err != nil {
		b.followupContent(i, "Failed to create the monitor message (missing permissions or invalid channel).")
	}
}

func normalizeAgentHost(host string) string {
	raw := strings.TrimSpace(host)
	if raw == "" {
		return raw
	}
	if strings.Contains(raw, "://") {
		return raw
	}
	if strings.Contains(raw, ":") {
		return "http://" + raw
	}
	return "http://" + raw + ":8001"
}

// ── command handlers ────────────────────────────────────────────────────────

func (b *Bot) cmdRegisterNode(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	payload := map[string]any{
		"name": opts.str("name"),
		"uuid": opts.str("node_id"),
		"host": normalizeAgentHost(opts.str("host")),
	}
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/nodes", payload, &resp); err != nil {
		b.sendError(i, err)
		return
	}
	msg := getString(resp, "message")
	if msg == "" {
		msg = "Node registered."
	}
	b.followupContent(i, "✅ "+msg)
}

func (b *Bot) cmdRegister(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	service := opts.str("service")
	payload := map[string]any{"service": service, "node_name": opts.str("node_name"), "triggered_by": interactionUser(i)}
	if flake := opts.str("flake"); flake != "" {
		payload["flake"] = flake
	}
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/services", payload, &resp); err != nil {
		b.sendError(i, err)
		if isConnError(err) {
			b.sendLiveHealthMonitor(i, service)
		}
		return
	}
	msg := getString(resp, "message")
	if msg == "" {
		msg = "Service declared."
	}
	b.followupContent(i, "✅ "+msg)
	b.sendLiveHealthMonitor(i, service)
}

func (b *Bot) cmdDeploy(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	service := opts.str("service")
	payload := map[string]any{"service": service, "version": opts.strDefault("version", "latest"), "triggered_by": interactionUser(i)}
	if n := opts.str("node_name"); n != "" {
		payload["node_name"] = n
	}
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/deploy", payload, &resp); err != nil {
		b.sendError(i, err)
		if isConnError(err) {
			b.sendLiveHealthMonitor(i, service)
		}
		return
	}
	opID := getString(resp, "operation_id")
	msg := b.followupEmbed(i, queuedEmbed("⏳ Deploy queued", getString(resp, "message"), opID, colorBlurple))
	op := b.pollOperation(b.baseCtx, opID, func(o map[string]any) {
		if msg != nil {
			b.editFollowupEmbed(i, msg.ID, opEmbed(o))
		}
	})
	if msg != nil {
		b.editFollowupEmbed(i, msg.ID, opEmbed(op))
	}
	b.sendLiveHealthMonitor(i, service)
}

func (b *Bot) cmdTeardown(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	service := opts.str("service")
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/teardown", map[string]any{"service": service, "triggered_by": interactionUser(i)}, &resp); err != nil {
		b.sendError(i, err)
		return
	}
	opID := getString(resp, "operation_id")
	b.followupEmbed(i, &discordgo.MessageEmbed{Title: "\U0001f5d1️ Teardown — " + service, Description: "Queued...", Color: colorOrange})
	op := b.pollOperation(b.baseCtx, opID, nil)
	b.followupEmbed(i, opEmbed(op))
}

func (b *Bot) cmdCommand(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	service := opts.str("service")
	command := opts.str("command")
	payload := map[string]any{"service": service, "command": command, "triggered_by": interactionUser(i)}
	if n := opts.str("node_name"); n != "" {
		payload["node_name"] = n
	}
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/command", payload, &resp); err != nil {
		b.sendError(i, err)
		return
	}
	opID := getString(resp, "operation_id")
	msg := b.followupEmbed(i, queuedEmbed("⏳ Command queued", getString(resp, "message"), opID, colorBlurple))
	op := b.pollOperation(b.baseCtx, opID, func(o map[string]any) {
		if msg != nil {
			b.editFollowupEmbed(i, msg.ID, opEmbed(o))
		}
	})
	if msg != nil {
		b.editFollowupEmbed(i, msg.ID, opEmbed(op))
	}
}

func (b *Bot) cmdRollback(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	service := opts.str("service")
	target := opts.str("target_version")
	payload := map[string]any{"service": service, "target_version": target, "triggered_by": interactionUser(i)}
	if r := opts.str("reason"); r != "" {
		payload["reason"] = r
	}
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/rollback", payload, &resp); err != nil {
		b.sendError(i, err)
		return
	}
	opID := getString(resp, "operation_id")
	b.followupEmbed(i, queuedEmbed("⏳ Rollback queued", getString(resp, "message"), opID, colorGold))
	op := b.pollOperation(b.baseCtx, opID, nil)
	b.followupEmbed(i, opEmbed(op))
}

func (b *Bot) cmdStatus(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	var op map[string]any
	if err := b.apiGet(b.baseCtx, "/operations/"+opts.str("operation_id"), &op); err != nil {
		b.sendError(i, err)
		return
	}
	b.followupEmbed(i, opEmbed(op))
}

func (b *Bot) cmdNodes(i *discordgo.InteractionCreate) {
	b.ack(i)
	var nodes []map[string]any
	if err := b.apiGet(b.baseCtx, "/nodes", &nodes); err != nil {
		b.sendError(i, err)
		return
	}
	embed := &discordgo.MessageEmbed{Title: fmt.Sprintf("\U0001f5a5️ Registered Nodes (%d)", len(nodes)), Color: colorTeal}
	for _, n := range nodes {
		st := getString(n, "status")
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:   fmt.Sprintf("%s %s", nodeEmoji(st), getString(n, "name")),
			Value:  fmt.Sprintf("Host: `%s`", getString(n, "host")),
			Inline: true,
		})
	}
	b.followupEmbed(i, embed)
}

func (b *Bot) cmdServices(i *discordgo.InteractionCreate) {
	b.ack(i)
	var services []map[string]any
	if err := b.apiGet(b.baseCtx, "/services", &services); err != nil {
		b.sendError(i, err)
		return
	}
	if len(services) == 0 {
		b.followupContent(i, "No services registered.")
		return
	}
	embed := &discordgo.MessageEmbed{Title: fmt.Sprintf("\U0001f4e6 Registered Services (%d)", len(services)), Color: colorBlue}
	for _, s := range services {
		st := getString(s, "status")
		node := getString(s, "node_name")
		if node == "" {
			node = "—"
		}
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:   fmt.Sprintf("%s %s", statusEmoji(st), getString(s, "name")),
			Value:  fmt.Sprintf("Node: `%s`\nStatus: **%s**", node, st),
			Inline: true,
		})
	}
	b.followupEmbed(i, embed)
}

func (b *Bot) cmdHealth(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	if service := opts.str("service"); service != "" {
		msg, err := b.startOrMoveServiceMonitor(service, i.ChannelID)
		if err != nil || msg == nil {
			b.followupContent(i, "Failed to create the monitor message (missing permissions or invalid channel).")
			return
		}
		b.followupContent(i, fmt.Sprintf("Monitoring `%s` here. (Message id: `%s`)", service, msg.ID))
		return
	}
	// Global API monitor (informational, not persisted).
	msg := b.followupEmbed(i, &discordgo.MessageEmbed{Title: "\U0001f50d Initializing Heimdall API monitor...", Color: colorGrey})
	if msg != nil {
		go b.globalHealthMonitor(i, msg.ID)
	}
}

func (b *Bot) globalHealthMonitor(i *discordgo.InteractionCreate, messageID string) {
	updates := 0
	for {
		updates++
		var data map[string]any
		if err := b.apiGet(b.baseCtx, "/health", &data); err != nil {
			embed := &discordgo.MessageEmbed{
				Title:       "\U0001f534 Heimdall API — Unreachable",
				Description: fmt.Sprintf("Failed to connect to Control Plane.\n\n**Error:**\n```%s```", err.Error()),
				Color:       colorRed,
				Footer:      &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Live monitoring active • Updates: %d • Last update: %s", updates, nowZ())},
			}
			b.editFollowupEmbed(i, messageID, embed)
		} else {
			status := getString(data, "status")
			color, dot := colorGreen, "\U0001f7e2"
			if status != "ok" {
				color, dot = colorRed, "\U0001f534"
			}
			embed := &discordgo.MessageEmbed{
				Title:       fmt.Sprintf("%s Heimdall API — Healthy", dot),
				Description: fmt.Sprintf("Status: **%s**\nURL: `%s`", status, b.cfg.APIURL),
				Color:       color,
				Footer:      &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Live monitoring active • Updates: %d • Last update: %s", updates, nowZ())},
			}
			b.editFollowupEmbed(i, messageID, embed)
		}
		select {
		case <-b.baseCtx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (b *Bot) cmdDeployAll(i *discordgo.InteractionCreate) {
	b.ack(i)
	var resp map[string]any
	if err := b.apiPost(b.baseCtx, "/deploy-all", map[string]any{"triggered_by": interactionUser(i)}, &resp); err != nil {
		b.sendError(i, err)
		return
	}
	ids, _ := resp["operation_ids"].([]any)
	embed := &discordgo.MessageEmbed{
		Title:       "\U0001f680 Bulk Deploy Initiated",
		Description: fmt.Sprintf("Queued **%d** deployments.\n\n%s", len(ids), getString(resp, "message")),
		Color:       colorPurple,
		Footer:      &discordgo.MessageEmbedFooter{Text: "Triggered by: " + interactionUser(i)},
	}
	b.followupEmbed(i, embed)
}

func (b *Bot) cmdAudit(i *discordgo.InteractionCreate, opts optMap) {
	b.ack(i)
	limit := opts.intDefault("limit", 15)
	var logs []map[string]any
	if err := b.apiGet(b.baseCtx, fmt.Sprintf("/operations/audit?limit=%d", limit), &logs); err != nil {
		b.sendError(i, err)
		return
	}
	if len(logs) == 0 {
		b.followupContent(i, "No audit logs found.")
		return
	}
	embed := &discordgo.MessageEmbed{Title: "\U0001f6e1️ Infrastructure Audit Logs", Color: 0x607D8B}
	for _, l := range logs {
		st := getString(l, "status")
		created := getString(l, "created_at")
		timeStr := "???"
		if idx := strings.Index(created, "T"); idx >= 0 && len(created) >= idx+9 {
			timeStr = created[idx+1 : idx+9]
		}
		service := getString(l, "service")
		if service == "" {
			service = "General"
		}
		by := getString(l, "triggered_by")
		if by == "" {
			by = "System"
		}
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  fmt.Sprintf("%s %s — %s", statusEmoji(st), strings.ToUpper(getString(l, "type")), service),
			Value: fmt.Sprintf("By: **%s** at `%s`\nStatus: `%s`", by, timeStr, st),
		})
	}
	b.followupEmbed(i, embed)
}

func (b *Bot) cmdAlerts(i *discordgo.InteractionCreate, opts optMap) {
	// Require the Manage Server permission (computed for the invoking member).
	if i.Member == nil || i.Member.Permissions&discordgo.PermissionManageGuild == 0 {
		_ = b.session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{Content: "Missing permission: Manage Server.", Flags: discordgo.MessageFlagsEphemeral},
		})
		return
	}
	b.ack(i)

	channelID := opts.channelID("channel")
	if channelID == "" {
		channelID = i.ChannelID
	}

	b.alertMu.Lock()
	b.alertChannelID = channelID
	b.alertMu.Unlock()
	b.saveAlertChannelID(channelID)
	b.restartAlertLoop()

	b.followupContent(i, fmt.Sprintf("Alerts channel set to <#%s>.", channelID))
}
