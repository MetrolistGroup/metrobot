package discord

import (
	"regexp"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

var discordURLPattern = regexp.MustCompile(`https?://[^\s>]+`)

func respondEphemeral(s *bot.Client, i discord.Interaction, content string) {
	message := newDiscordNoteMessage(suppressDiscordEmbeds(content), "")
	message.Flags = discord.MessageFlagEphemeral | discord.MessageFlagSuppressEmbeds
	message.AllowedMentions = &discord.AllowedMentions{Parse: []discord.AllowedMentionType{discord.AllowedMentionTypeUsers}}
	s.Rest.CreateInteractionResponse(i.ID(), i.Token(), discord.InteractionResponse{
		Type: discord.InteractionResponseTypeCreateMessage,
		Data: message,
	})
}

func noPingMessage(content string) *discord.MessageCreate {
	return &discord.MessageCreate{
		Content:         content,
		AllowedMentions: &discord.AllowedMentions{},
	}
}

func deferResponse(s *bot.Client, i discord.Interaction, ephemeral bool) error {
	var flags discord.MessageFlags
	if ephemeral {
		flags = discord.MessageFlagEphemeral
	}

	return s.Rest.CreateInteractionResponse(i.ID(), i.Token(), discord.InteractionResponse{
		Type: discord.InteractionResponseTypeDeferredCreateMessage,
		Data: discord.MessageCreate{
			Flags: flags,
		},
	})
}

func editDeferredResponse(s *bot.Client, i discord.Interaction, content string) error {
	sanitized := suppressDiscordEmbeds(content)
	_, err := s.Rest.UpdateInteractionResponse(i.ApplicationID(), i.Token(), discord.MessageUpdate{Content: &sanitized, AllowedMentions: &discord.AllowedMentions{Parse: []discord.AllowedMentionType{discord.AllowedMentionTypeUsers}}})
	return err
}

func sendReply(s *bot.Client, channelID, messageID, content string, autoDelete bool, logger *zap.Logger) {
	msg, err := s.Rest.CreateMessage(snowflakeID(channelID), discord.MessageCreate{
		Content: suppressDiscordEmbeds(content),
		Flags:   discord.MessageFlagSuppressEmbeds,
		MessageReference: &discord.MessageReference{
			MessageID: snowflakePtr(messageID),
		},
	})
	if err != nil {
		logger.Error("failed to send reply", zap.Error(err))
		return
	}

	if autoDelete {
		time.AfterFunc(15*time.Minute, func() {
			s.Rest.DeleteMessage(snowflakeID(channelID), msg.ID)
		})
	}
}

func dmUser(s *bot.Client, userID, content string) error {
	ch, err := s.Rest.CreateDMChannel(snowflakeID(userID))
	if err != nil {
		return err
	}
	_, err = s.Rest.CreateMessage(ch.ID(), discord.MessageCreate{
		Content: suppressDiscordEmbeds(content),
		Flags:   discord.MessageFlagSuppressEmbeds,
	})
	return err
}

func suppressDiscordEmbeds(content string) string {
	var out strings.Builder
	lines := strings.SplitAfter(content, "\n")
	inCodeFence := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCodeFence = !inCodeFence
			out.WriteString(line)
			continue
		}

		if inCodeFence {
			out.WriteString(line)
			continue
		}

		out.WriteString(suppressDiscordEmbedsLine(line))
	}

	return out.String()
}

func suppressDiscordEmbedsLine(line string) string {
	matches := discordURLPattern.FindAllStringIndex(line, -1)
	if len(matches) == 0 {
		return line
	}

	var out strings.Builder
	last := 0

	for _, match := range matches {
		start, end := match[0], trimDiscordURLEnd(line[match[0]:match[1]])+match[0]
		out.WriteString(line[last:start])

		url := line[start:end]
		alreadyWrapped := start > 0 && end < len(line) && line[start-1] == '<' && line[end] == '>'
		// Inline code shows <> literally, and Discord never previews links there.
		inInlineCode := strings.Count(line[:start], "`")%2 == 1
		if alreadyWrapped || inInlineCode {
			out.WriteString(url)
		} else {
			out.WriteString("<")
			out.WriteString(url)
			out.WriteString(">")
		}

		last = end
	}

	out.WriteString(line[last:])
	return out.String()
}

// trimDiscordURLEnd drops Markdown and sentence punctuation the URL pattern swallows,
// such as the ")" closing "[text](url)" or a trailing period, and returns the URL length.
func trimDiscordURLEnd(url string) int {
	end := len(url)
	for end > 0 {
		switch url[end-1] {
		case '.', ',', ';', ':', '!', '?', '*', '_', '~', '`', '\'', '"':
			end--
			continue
		case ')':
			if strings.Count(url[:end], ")") > strings.Count(url[:end], "(") {
				end--
				continue
			}
		}
		break
	}
	return end
}
