package discord

import (
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MetrolistGroup/metrobot/db"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

// DiscordCaseLogger implements the CaseLogger interface for logging cases to Discord
type DiscordCaseLogger struct {
	session   *bot.Client
	channelID string
	logger    *zap.Logger
}

// NewDiscordCaseLogger creates a new Discord case logger
func NewDiscordCaseLogger(session *bot.Client, channelID string, logger *zap.Logger) *DiscordCaseLogger {
	return &DiscordCaseLogger{
		session:   session,
		channelID: channelID,
		logger:    logger,
	}
}

// LogCaseToDiscord logs a case to the configured Discord channel as an embed
func (d *DiscordCaseLogger) LogCaseToDiscord(c *db.Case, targetName, moderatorName string) error {
	if d.channelID == "" {
		return nil // No log channel configured
	}

	// Build the embed
	embed := &discord.Embed{
		Title:       fmt.Sprintf("Case #%d", c.CaseNumber),
		Color:       getCaseColor(c.ActionType),
		Timestamp:   ptr(time.Unix(c.Timestamp, 0)),
		Description: fmt.Sprintf("Action: %s", capitalize(c.ActionType)),
		Fields: []discord.EmbedField{
			{
				Name:   "Platform",
				Value:  capitalize(c.Platform),
				Inline: ptr(true),
			},
			{
				Name:   "Target",
				Value:  fmt.Sprintf("%s (%s)", targetName, c.TargetID),
				Inline: ptr(true),
			},
			{
				Name:   "Moderator",
				Value:  moderatorName,
				Inline: ptr(true),
			},
		},
	}

	// Add reason field if provided
	if c.Reason != "" {
		embed.Fields = append(embed.Fields, discord.EmbedField{
			Name:  "Reason",
			Value: c.Reason,
		})
	}

	// Send the embed
	_, err := d.session.Rest.CreateMessage(snowflakeID(d.channelID), discord.MessageCreate{Embeds: []discord.Embed{*embed}})
	if err != nil {
		d.logger.Error("failed to log case to Discord", zap.Error(err), zap.Int64("case_number", c.CaseNumber))
		return err
	}

	d.logger.Debug("case logged to Discord", zap.Int64("case_number", c.CaseNumber))
	return nil
}

// getCaseColor returns the appropriate color for an action type
func getCaseColor(actionType string) int {
	switch actionType {
	case "ban":
		return 0xFF0000 // Red
	case "dban":
		return 0xFF4500 // Orange-Red
	case "tban":
		return 0xFFA500 // Orange
	case "sban":
		return 0xFFD700 // Gold
	case "mute":
		return 0x800080 // Purple
	case "warn":
		return 0xFFFF00 // Yellow
	case "unwarn":
		return 0x00FF00 // Green
	default:
		return 0x808080 // Gray
	}
}

func capitalize(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(first)) + s[size:]
}
