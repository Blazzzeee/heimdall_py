package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Embed colors (Discord brand-ish palette).
const (
	colorGreen   = 0x2ECC71
	colorRed     = 0xE74C3C
	colorYellow  = 0xF1C40F
	colorBlurple = 0x5865F2
	colorOrange  = 0xE67E22
	colorGold    = 0xF39C12
	colorPurple  = 0x9B59B6
	colorTeal    = 0x1ABC9C
	colorBlue    = 0x3498DB
	colorGrey    = 0x95A5A6
)

func statusEmoji(status string) string {
	switch status {
	case "pending":
		return "⏳" // ⏳
	case "running":
		return "\U0001f504" // 🔄
	case "success":
		return "✅" // ✅
	case "failed":
		return "❌" // ❌
	case "booting":
		return "\U0001f7e1" // 🟡
	case "healthy":
		return "\U0001f7e2" // 🟢
	case "dead":
		return "\U0001f534" // 🔴
	default:
		return "❓" // ❓
	}
}

func nodeEmoji(status string) string {
	switch status {
	case "ONLINE":
		return "\U0001f7e2" // 🟢
	case "OFFLINE":
		return "\U0001f534" // 🔴
	default:
		return "⚪" // ⚪
	}
}

func getString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func opStatusColor(status string) int {
	switch status {
	case "success":
		return colorGreen
	case "failed":
		return colorRed
	case "running":
		return colorYellow
	case "pending":
		return colorBlurple
	default:
		return colorGrey
	}
}

// opEmbed renders an operation status payload as a Discord embed (mirrors op_embed).
func opEmbed(op map[string]any) *discordgo.MessageEmbed {
	status := op["status"]
	statusStr, _ := status.(string)

	typeStr := getString(op, "type")
	if typeStr == "" {
		typeStr = "op"
	}
	title := fmt.Sprintf("%s  %s — %s", statusEmoji(statusStr), capitalize(typeStr), strings.ToUpper(statusStr))

	embed := &discordgo.MessageEmbed{
		Title:       title,
		Description: getString(op, "message"),
		Color:       opStatusColor(statusStr),
	}

	service := getString(op, "service")
	if service == "" {
		service = "—"
	}
	embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Service", Value: service, Inline: true})

	if v := getString(op, "version"); v != "" {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Version", Value: "`" + v + "`", Inline: true})
	}
	if url := getString(op, "healthcheck_url"); url != "" {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  "Deployment URL",
			Value: fmt.Sprintf("[Go to Service](%s)\n`%s`", url, url),
		})
	}
	if e := getString(op, "error"); e != "" {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Error", Value: "```" + e + "```"})
	}
	embed.Footer = &discordgo.MessageEmbedFooter{Text: "op_id: " + getString(op, "id")}
	return embed
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// pollOperation polls an operation until it reaches a terminal state (or ~60s),
// invoking onRunning once when it first transitions to "running".
func (b *Bot) pollOperation(ctx context.Context, opID string, onRunning func(map[string]any)) map[string]any {
	last := "pending"
	var op map[string]any
	for range 30 {
		select {
		case <-ctx.Done():
			return op
		case <-time.After(2 * time.Second):
		}
		if err := b.apiGet(ctx, "/operations/"+opID, &op); err != nil {
			continue
		}
		status := getString(op, "status")
		if status != last && status == "running" && onRunning != nil {
			last = status
			onRunning(op)
		}
		if status == "success" || status == "failed" {
			return op
		}
	}
	_ = b.apiGet(ctx, "/operations/"+opID, &op)
	return op
}
