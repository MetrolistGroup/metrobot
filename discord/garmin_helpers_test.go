package discord

import (
	"context"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
)

func (b *Bot) rememberGarminAIContext(messageID string, m *discord.Message, messages []cmd.GarminAIMessage) {
	b.storeGarminAIContext(messageID, m, messages)
}

func (b *Bot) readGarminChannelMessages(s *bot.Client, channelID, beforeID, query string, limit int) (string, error) {
	return b.readGarminChannelMessagesContext(context.Background(), s, channelID, beforeID, query, min(limit, 25), garminAIToolResultSize)
}

func (b *Bot) executeGarminAITool(ctx context.Context, s *bot.Client, m *discord.Message, call cmd.GarminAIToolCall) (output, skill string, memoryUpdated bool) {
	output, skill, memoryUpdated, _ = b.runGarminAITool(ctx, s, m, call)
	return output, skill, memoryUpdated
}

func garminDiscordContextForMessage(b *Bot, s *bot.Client, m *discord.Message) string {
	return garminDiscordContext(b, s, m, nil)
}
