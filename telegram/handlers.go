package telegram

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/MetrolistGroup/metrobot/util"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"go.uber.org/zap"
)

var chatModPattern = regexp.MustCompile(`(?is)^!(ban|dban|tban|sban|mute|warn)(?:\s+(.*))?$`)
var telegramBoldPattern = regexp.MustCompile(`\*\*([^*\n][^\n]*?)\*\*`)
var telegramInlineCodePattern = regexp.MustCompile("`([^`\\n]+)`")
var telegramMarkdownLinkPattern = regexp.MustCompile(`\[([^\]\n]+)\]\(<?(https?://[^>\s)]+)>?\)`)
var telegramSuppressedURLPattern = regexp.MustCompile(`<https?://[^>\s]+>`)
var telegramURLPattern = regexp.MustCompile(`https?://[^>\s]+`)

func (b *Bot) handleMessage(msg *tgbotapi.Message) {
	callerID := telegramSenderID(msg)

	if msg.IsCommand() {
		if _, username, directed := strings.Cut(msg.CommandWithAt(), "@"); directed && !strings.EqualFold(username, b.API.Self.UserName) {
			return
		}
		b.handleCommand(msg, callerID)
		return
	}

	content := strings.TrimSpace(msg.Text)

	// Check for "Ok Garmin" trigger (case insensitive, comma optional)
	content = cmd.ExpandGarminCommand(content)

	if noteName := extractTriggeredNoteName(content, b.API.Self.UserName); noteName != "" {
		if err := b.sendNote(msg.Chat.ID, msg.MessageID, noteName, false); err != nil {
			b.Logger.Debug("note not found", zap.String("note", noteName), zap.Error(err))
		}
		return
	}

	if noteName := cmd.InlineNoteName(content); noteName != "" {
		if err := b.sendNote(msg.Chat.ID, msg.MessageID, noteName, false); err == nil {
			return
		}
	}

	matches := chatModPattern.FindStringSubmatch(content)
	if matches == nil {
		// No action triggered, so don't log this message
		return
	}

	// Log moderation command attempt since it's an action
	action := strings.ToLower(matches[1])
	b.Logger.Info("moderation command attempted",
		zap.String("user", callerID),
		zap.String("action", action),
	)

	args := strings.TrimSpace(matches[2])

	if !b.hasNativeRight(callerID, canRestrictMembers) {
		return
	}

	if args == "" {
		b.reply(msg, cmd.ModerationUsage(action))
		return
	}
	targetID, commandArgs := splitTelegramTarget(msg, args)
	if targetID == "" {
		b.reply(msg, "Could not resolve target user.")
		return
	}

	// The shared handler checks the caller's and target's current group status.
	b.replyModeration(msg, callerID, action, commandArgs, targetID)
}

// reply sends plain text that stays in the chat.
func (b *Bot) reply(msg *tgbotapi.Message, text string) {
	sendPublicReply(b.API, msg.Chat.ID, msg.MessageID, text, "", false, b.Logger)
}

func (b *Bot) replyHTML(msg *tgbotapi.Message, text string) {
	sendPublicReply(b.API, msg.Chat.ID, msg.MessageID, text, "HTML", false, b.Logger)
}

// replyModeration applies action. args is a reason, after a duration for timed actions.
func (b *Bot) replyModeration(msg *tgbotapi.Message, callerID, action, args, targetID string) {
	duration, reason, err := cmd.ParseModerationArgs(action, args)
	if err != nil {
		b.reply(msg, err.Error())
		return
	}
	response, err := cmd.RunModeration(b.Moderation, b.Warn, b.NewBanner(), callerID, action, targetID, duration, reason)
	if err != nil {
		b.Logger.Error(action+" failed", zap.Error(err))
		b.reply(msg, err.Error())
		return
	}
	sendPublicModerationReply(b.API, msg.Chat.ID, msg.MessageID, response, b.Logger)
}

// splitTelegramTarget separates the target from the remaining arguments.
// A reply targets the replied-to sender, so all of args remains.
func splitTelegramTarget(msg *tgbotapi.Message, args string) (targetID, rest string) {
	args = strings.TrimSpace(args)
	if msg.ReplyToMessage != nil {
		return extractTelegramUserID(msg, ""), args
	}
	parts := strings.Fields(args)
	if len(parts) == 0 {
		return "", ""
	}
	return extractTelegramUserID(msg, parts[0]), strings.Join(parts[1:], " ")
}

func (b *Bot) handleCommand(msg *tgbotapi.Message, callerID string) {
	command := msg.Command()
	args := msg.CommandArguments()
	stay := false
	switch command {
	case "notes", "version", "latest", "actions":
		stay = (args == "stay" || strings.HasSuffix(args, " stay")) && b.isGroupAdmin(callerID)
	case "note":
		stay = strings.HasSuffix(args, " stay") && b.isGroupAdmin(callerID)
	}
	if stay {
		args = strings.TrimSpace(strings.TrimSuffix(args, "stay"))
	}

	b.Logger.Info("command",
		zap.String("command", command),
		zap.String("user", callerID),
		zap.String("args", args),
	)

	switch command {
	case "help":
		b.tgHandleHelp(msg)
	case "notes":
		b.tgHandleNotes(msg, stay)
	case "note":
		b.tgHandleNote(msg, args, stay)
	case "addnote", "editnote":
		b.tgHandleSaveNote(msg, command, args, callerID)
	case "renamenote":
		b.tgHandleRenameNote(msg, args, callerID)
	case "delnote":
		b.tgHandleDelNote(msg, args, callerID)
	case "version":
		b.tgHandleVersion(msg, args, stay)
	case "latest":
		b.tgHandleVersion(msg, "latest", stay)
	case "actions":
		b.tgHandleActions(msg, stay)
	case "ban", "dban", "tban", "sban", "mute", "warn":
		b.tgHandleModeration(msg, command, args, callerID)
	case "warnings", "warns":
		b.tgHandleWarnings(msg, args)
	case "unwarn":
		b.tgHandleUnwarn(msg, args, callerID)
	case "dehoist":
		b.tgHandleDehoist(msg, args, callerID)
	case "ping":
		b.tgHandlePing(msg)
	}
}

func (b *Bot) tgHandleHelp(msg *tgbotapi.Message) {
	help := `<b>Available commands:</b>

<b>Notes:</b>
• /notes - List all available notes
• /note - Show a specific note
• /addnote name | short description | content - Add a note
• /editnote name | short description | content - Edit a note
• /renamenote old_name new_name - Rename a note
• /delnote - Delete a note
Managing notes needs the Change group info permission.

<b>Bot info:</b>
• /version - Show release info
• /latest - Show the latest release
• /actions - Metrolist nightly downloads
• /ping - Check latency to services

<b>Moderation (needs the Ban users permission):</b>
• /ban - Permanently ban a user
• /dban - Ban and delete messages
• /tban - Temporarily ban a user
• /sban - Softban a user
• /mute - Mute a user
• /warn - Warn a user
• /unwarn - Remove a warning from a user
• /dehoist - Remove hoisting characters from name

<b>Warnings (anyone):</b>
• /warnings - Show warnings for a user
• /warns - Show warnings (alias)

<b>Prefix commands:</b>
You can also use !<code>action</code> [user] [args] for moderation.
Example: <code>!ban @user spam</code>`
	sendEphemeralReply(b.API, msg.Chat.ID, msg.MessageID, help, "HTML", false, b.Logger)
}

func (b *Bot) tgHandleNotes(msg *tgbotapi.Message, stay bool) {
	text, err := b.Notes.ListNotes()
	if err != nil {
		b.Logger.Error("notes error", zap.Error(err))
		return
	}
	sendEphemeralNoteReply(b.API, msg.Chat.ID, msg.MessageID, text, stay, b.Logger)
}

func (b *Bot) tgHandleNote(msg *tgbotapi.Message, args string, stay bool) {
	name := strings.TrimSpace(args)
	if name == "" {
		b.reply(msg, "Usage: /note [name]")
		return
	}
	if err := b.sendNote(msg.Chat.ID, msg.MessageID, name, !stay); err != nil {
		b.Logger.Error("note error", zap.Error(err))
	}
}

// tgHandleSaveNote serves /addnote and /editnote.
func (b *Bot) tgHandleSaveNote(msg *tgbotapi.Message, command, args, callerID string) {
	verb, done, save := "add", "added", b.Notes.AddNote
	if command == "editnote" {
		verb, done, save = "edit", "updated", b.Notes.EditNote
	}
	if !b.hasNativeRight(callerID, canChangeInfo) {
		b.reply(msg, fmt.Sprintf("You need the Change group info permission to %s notes.", verb))
		return
	}
	name, shortDesc, content, ok := parseTelegramNoteArgs(args)
	if !ok {
		b.reply(msg, fmt.Sprintf("Usage: /%s name | short description | content", command))
		return
	}
	if err := save(name, shortDesc, content); err != nil {
		b.reply(msg, fmt.Sprintf("Error: %s", err))
		return
	}
	b.replyHTML(msg, fmt.Sprintf("Note <code>%s</code> %s.", html.EscapeString(strings.ToLower(name)), done))
}

func parseTelegramNoteArgs(args string) (name, shortDesc, content string, ok bool) {
	parts := strings.SplitN(args, "|", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]), true
}

func (b *Bot) tgHandleRenameNote(msg *tgbotapi.Message, args string, callerID string) {
	if !b.hasNativeRight(callerID, canChangeInfo) {
		b.reply(msg, "You need the Change group info permission to rename notes.")
		return
	}
	parts := strings.Fields(args)
	if len(parts) != 2 {
		b.reply(msg, "Usage: /renamenote old_name new_name")
		return
	}
	if err := b.Notes.RenameNote(parts[0], parts[1]); err != nil {
		b.reply(msg, fmt.Sprintf("Error: %s", err))
		return
	}
	b.replyHTML(msg, fmt.Sprintf("Note <code>%s</code> renamed to <code>%s</code>.", html.EscapeString(strings.ToLower(parts[0])), html.EscapeString(strings.ToLower(parts[1]))))
}

func (b *Bot) tgHandleDelNote(msg *tgbotapi.Message, args string, callerID string) {
	if !b.hasNativeRight(callerID, canChangeInfo) {
		b.reply(msg, "You need the Change group info permission to delete notes.")
		return
	}
	name := strings.TrimSpace(args)
	if name == "" {
		b.reply(msg, "Usage: /delnote [name]")
		return
	}
	if err := b.Notes.DeleteNote(name); err != nil {
		b.reply(msg, fmt.Sprintf("Error: %s", err))
		return
	}
	b.replyHTML(msg, fmt.Sprintf("Note <code>%s</code> deleted.", html.EscapeString(strings.ToLower(name))))
}

func (b *Bot) tgHandleVersion(msg *tgbotapi.Message, args string, stay bool) {
	text, err := b.Version.GetVersion(context.Background(), args, true)
	if err != nil {
		b.Logger.Error("version error", zap.Error(err))
		return
	}
	sendEphemeralReply(b.API, msg.Chat.ID, msg.MessageID, text, "HTML", stay, b.Logger)
}

func (b *Bot) tgHandleActions(msg *tgbotapi.Message, stay bool) {
	text, err := b.Actions.GetActions(context.Background(), true)
	if err != nil {
		b.Logger.Error("actions error", zap.Error(err))
		return
	}
	sendEphemeralReply(b.API, msg.Chat.ID, msg.MessageID, text, "HTML", stay, b.Logger)
}

func (b *Bot) tgHandleModeration(msg *tgbotapi.Message, action, args, callerID string) {
	if !b.hasNativeRight(callerID, canRestrictMembers) {
		b.reply(msg, noRestrictRights)
		return
	}
	targetID, rest := splitTelegramTarget(msg, args)
	switch {
	case targetID == "" && (msg.ReplyToMessage != nil || strings.TrimSpace(args) != ""):
		b.reply(msg, "Could not resolve user.")
	case rest == "":
		b.reply(msg, cmd.ModerationUsage(action))
	default:
		b.replyModeration(msg, callerID, action, rest, targetID)
	}
}

func (b *Bot) tgHandleWarnings(msg *tgbotapi.Message, args string) {
	parts := strings.Fields(args)
	if len(parts) == 0 {
		b.reply(msg, "Usage: /warnings [user]")
		return
	}
	targetID := extractTelegramUserID(msg, parts[0])
	if targetID == "" {
		b.reply(msg, "Could not resolve user.")
		return
	}
	banner := b.NewBanner()
	resp, err := b.Warn.Warnings(banner, targetID)
	if err != nil {
		b.Logger.Error("warnings error", zap.Error(err))
		return
	}
	sendPublicModerationReply(b.API, msg.Chat.ID, msg.MessageID, resp, b.Logger)
}

func (b *Bot) tgHandleUnwarn(msg *tgbotapi.Message, args string, callerID string) {
	if !b.hasNativeRight(callerID, canRestrictMembers) {
		b.reply(msg, noRestrictRights)
		return
	}
	usage := "Usage: /unwarn [user] [id]"
	if msg.ReplyToMessage != nil {
		usage = "Usage: reply to a message and use /unwarn [id]"
	}
	targetID, rest := splitTelegramTarget(msg, args)
	if rest == "" {
		b.reply(msg, usage)
		return
	}
	if targetID == "" {
		b.reply(msg, "Could not resolve user.")
		return
	}
	index, err := strconv.Atoi(strings.Fields(rest)[0])
	if err != nil {
		b.reply(msg, "Invalid warning index.")
		return
	}
	banner := b.NewBanner()
	resp, _, err := b.Warn.Unwarn("telegram", callerID, targetID, index, banner)
	if err != nil {
		b.Logger.Error("unwarn error", zap.Error(err))
		b.reply(msg, fmt.Sprintf("Error: %s", err))
		return
	}
	sendPublicModerationReply(b.API, msg.Chat.ID, msg.MessageID, resp, b.Logger)
}

func (b *Bot) tgHandleDehoist(msg *tgbotapi.Message, args string, callerID string) {
	if !b.hasNativeRight(callerID, canRestrictMembers) {
		b.reply(msg, noRestrictRights)
		return
	}

	parts := strings.Fields(args)
	dry := false
	var targetID string
	for _, p := range parts {
		if strings.ToLower(p) == "dry" {
			dry = true
		} else if targetID == "" {
			if targetID = extractTelegramUserID(msg, p); targetID == "" {
				b.reply(msg, "Could not resolve user.")
				return
			}
		}
	}

	banner := b.NewBanner()
	resp, err := b.Moderation.Dehoist(banner, callerID, targetID, dry)
	if err != nil {
		b.Logger.Error("dehoist error", zap.Error(err))
		b.reply(msg, fmt.Sprintf("Error: %s", err))
		return
	}

	if dry && len(resp) > 4096 {
		chunks := util.ChunkText(resp, 4096)
		uid, _ := strconv.ParseInt(callerID, 10, 64)
		for _, chunk := range chunks {
			dmUser(b.API, uid, chunk)
		}
		sendEphemeralReply(b.API, msg.Chat.ID, msg.MessageID, "The output is too long, so I sent it to your DMs.", "", false, b.Logger)
		return
	}

	sendPublicReply(b.API, msg.Chat.ID, msg.MessageID, resp, "", dry, b.Logger)
}

func (b *Bot) tgHandlePing(msg *tgbotapi.Message) {
	text, err := b.Ping.Ping()
	if err != nil {
		b.Logger.Error("ping error", zap.Error(err))
		b.reply(msg, "Error checking ping.")
		return
	}
	b.replyHTML(msg, formatTelegramNoteHTML(text))
}

// extractTelegramUserID resolves a moderation target. A reply targets the
// replied-to sender. Otherwise the token must be a numeric ID or start at a
// text_mention entity; the entity is matched by its UTF-16 offset so mentions
// later in the reason never become the target. Plain @usernames cannot be
// resolved by the Bot API and return "".
func extractTelegramUserID(msg *tgbotapi.Message, mention string) string {
	if reply := msg.ReplyToMessage; reply != nil {
		if reply.SenderChat != nil || reply.From == nil || reply.From.ID <= 0 {
			return ""
		}
		return strconv.FormatInt(reply.From.ID, 10)
	}

	if id, err := strconv.ParseInt(strings.TrimPrefix(mention, "@"), 10, 64); err == nil && id > 0 {
		return strconv.FormatInt(id, 10)
	}

	offset, ok := telegramArgumentOffset(msg.Text, mention)
	if !ok {
		return ""
	}
	for _, entity := range msg.Entities {
		if entity.Type == "text_mention" && entity.User != nil && entity.Offset == offset {
			return strconv.FormatInt(entity.User.ID, 10)
		}
	}
	return ""
}

// telegramArgumentOffset returns the UTF-16 offset of the first
// whitespace-separated field after the command that equals token.
func telegramArgumentOffset(text, token string) (int, bool) {
	if token == "" {
		return 0, false
	}
	offset, fieldStart, fieldIndex := 0, -1, 0
	start := 0
	for index, r := range text + " " {
		if unicode.IsSpace(r) {
			if fieldStart >= 0 {
				if fieldIndex > 0 && text[start:index] == token {
					return fieldStart, true
				}
				fieldIndex++
				fieldStart = -1
			}
		} else if fieldStart < 0 {
			fieldStart, start = offset, index
		}
		offset += utf16.RuneLen(r)
	}
	return 0, false
}

// telegramSenderID returns the real user who sent msg, or "" when the sender
// cannot be attributed: anonymous admins and channels post as a sender chat,
// and bots never act with group rights.
func telegramSenderID(msg *tgbotapi.Message) string {
	if msg.SenderChat != nil || msg.From == nil || msg.From.IsBot {
		return ""
	}
	return strconv.FormatInt(msg.From.ID, 10)
}

const noRestrictRights = "You need the Ban users permission in this group."

// hasNativeRight checks userID's current rights in the configured group.
// Lookup failures, unattributed senders and non-admin statuses all deny.
func (b *Bot) hasNativeRight(userID string, right func(tgbotapi.ChatMember) bool) bool {
	member, err := b.NewBanner().member(userID)
	if err != nil {
		b.Logger.Warn("telegram permission check failed", zap.String("user", userID), zap.Error(err))
		return false
	}
	return hasRight(member, right)
}

func (b *Bot) isGroupAdmin(userID string) bool {
	return b.hasNativeRight(userID, func(tgbotapi.ChatMember) bool { return true })
}

func extractTriggeredNoteName(content, botUsername string) string {
	if !strings.HasPrefix(content, ".") {
		return ""
	}

	// Count leading '.' characters
	i := 0
	for i < len(content) && content[i] == '.' {
		i++
	}

	if i >= len(content) {
		return "" // Only dots, no note name
	}

	// If there's whitespace immediately after dots, it's not a valid note
	if content[i] == ' ' || content[i] == '\t' {
		return ""
	}

	// Extract the first word as note name
	remainder := content[i:]
	fields := strings.Fields(remainder)
	if len(fields) == 0 {
		return ""
	}

	noteName := fields[0]
	if botUsername != "" {
		suffix := "@" + strings.ToLower(botUsername)
		lowerName := strings.ToLower(noteName)
		if strings.HasSuffix(lowerName, suffix) && len(noteName) > len(suffix) {
			noteName = noteName[:len(noteName)-len(suffix)]
		}
	}

	return noteName
}

func formatTelegramNoteHTML(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	formatted := make([]string, 0, len(lines))

	for _, line := range lines {
		formatted = append(formatted, formatTelegramNoteLine(line))
	}

	return strings.Join(formatted, "\n")
}

func formatTelegramNoteLine(line string) string {
	trimmed := strings.TrimSpace(line)

	switch {
	case strings.HasPrefix(trimmed, "## "):
		return "<b>" + formatTelegramInlineHTML(strings.TrimSpace(trimmed[3:])) + "</b>"
	case strings.HasPrefix(trimmed, "# "):
		return "<b>" + formatTelegramInlineHTML(strings.TrimSpace(trimmed[2:])) + "</b>"
	case strings.HasPrefix(trimmed, "- "):
		return "• " + formatTelegramInlineHTML(strings.TrimSpace(trimmed[2:]))
	case strings.HasPrefix(trimmed, "* "):
		return "• " + formatTelegramInlineHTML(strings.TrimSpace(trimmed[2:]))
	default:
		return formatTelegramInlineHTML(line)
	}
}

func formatTelegramInlineHTML(text string) string {
	var spans telegramSpans
	text = spans.protect(telegramInlineCodePattern, text, func(match []string) string {
		return "<code>" + html.EscapeString(match[1]) + "</code>"
	})
	// Turns [label](url) and [label](<url>) into anchors.
	text = spans.protect(telegramMarkdownLinkPattern, text, func(match []string) string {
		return `<a href="` + html.EscapeString(match[2]) + `">` + html.EscapeString(match[1]) + `</a>`
	})
	text = spans.protect(telegramSuppressedURLPattern, text, func(match []string) string {
		return "&lt;<code>" + html.EscapeString(strings.Trim(match[0], "<>")) + "</code>&gt;"
	})
	text = telegramBoldPattern.ReplaceAllString(html.EscapeString(text), "<b>$1</b>")
	return spans.restore(text)
}

// telegramSpans holds finished HTML while the rest of the line is escaped.
type telegramSpans []string

func telegramSpanPlaceholder(index int) string {
	// Private-use characters end the number, so span 1 never matches inside span 10.
	return fmt.Sprintf("\uE000%d\uE001", index)
}

func (s *telegramSpans) protect(pattern *regexp.Regexp, text string, render func(match []string) string) string {
	return pattern.ReplaceAllStringFunc(text, func(match string) string {
		*s = append(*s, render(pattern.FindStringSubmatch(match)))
		return telegramSpanPlaceholder(len(*s) - 1)
	})
}

// restore goes newest first because later spans can contain earlier ones.
func (s telegramSpans) restore(text string) string {
	for index, span := range slices.Backward(s) {
		text = strings.ReplaceAll(text, telegramSpanPlaceholder(index), span)
	}
	return text
}

func hasEmbeddableDiscordURL(text string) bool {
	matches := telegramURLPattern.FindAllStringIndex(text, -1)
	for _, match := range matches {
		start, end := match[0], match[1]
		if start > 0 && text[start-1] == '<' && end < len(text) && text[end] == '>' {
			continue
		}
		return true
	}
	return false
}
