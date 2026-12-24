package discord

import (
	"errors"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/bot"
	"go.uber.org/zap"
)

// executePrefixCommand applies action and posts the result. args is a reason,
// after a duration for timed actions.
func (b *Bot) executePrefixCommand(s *bot.Client, channelID, callerID, action, args, targetID string) {
	send := func(text string) {
		if _, err := s.Rest.CreateMessage(snowflakeID(channelID), *noPingMessage(text)); err != nil {
			b.Logger.Error("failed to send moderation result", zap.String("action", action), zap.Error(err))
		}
	}
	duration, reason, err := cmd.ParseModerationArgs(action, args)
	if err != nil {
		send(err.Error())
		return
	}
	response, err := cmd.RunModeration(b.Moderation, b.Warn, b.bannerFor(s), callerID, action, targetID, duration, reason)
	var denied errDiscordPermission
	switch {
	case errors.As(err, &denied):
		send(string(denied))
	case err != nil:
		b.Logger.Error(action+" failed", zap.Error(err))
		send("Couldn't execute " + action + ". Check my permissions and role hierarchy.")
	default:
		send(response)
	}
}
