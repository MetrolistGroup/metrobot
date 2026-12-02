package discord

import (
	"regexp"
	"strings"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
)

const nightlyNoteSubject = `(?:(?:the|a) )?(?:metrolist )?nightl(?:y|ies)(?: builds?| versions?| releases?)?`

var nightlyNoteQuestions = []struct {
	pattern *regexp.Regexp
	name    string
}{
	{regexp.MustCompile(`^(?:what(?:'s| is| are)|explain) ` + nightlyNoteSubject + `(?: (?:mean|about))?$`), "whatsnightly"},
	{regexp.MustCompile(`^what does ` + nightlyNoteSubject + ` mean$`), "whatsnightly"},
	{regexp.MustCompile(`^(?:how (?:to|do i|can i)|where (?:to|do i|can i)) (?:get|download|install|find|try|access) ` + nightlyNoteSubject + `$`), "nightly"},
	{regexp.MustCompile(`^(?:where(?:'s| is)|(?:can|could) (?:you|someone|anyone) (?:send|share|link)(?: me)?) ` + nightlyNoteSubject + `(?: (?:downloads?|links?))?$`), "nightly"},
	{regexp.MustCompile(`^` + nightlyNoteSubject + ` (?:downloads?(?: links?)?|links?)$`), "nightly"},
}

func nightlyQuestionNote(content string) string {
	content = strings.ToLower(strings.Join(strings.Fields(content), " "))
	content = strings.TrimRight(content, "?!. ")
	content = strings.TrimSuffix(content, ", please")
	content = strings.TrimSuffix(content, " please")
	for _, question := range nightlyNoteQuestions {
		if question.pattern.MatchString(content) {
			return question.name
		}
	}
	return ""
}

func (b *Bot) replyNightlyNote(s *bot.Client, m *discord.Message, content string) bool {
	name := nightlyQuestionNote(content)
	if name == "" || b.Notes == nil || b.Notes.DB == nil || len(m.Attachments) > 0 || !b.garminMessageVisible(m.ChannelID.String(), m.ID.String()) {
		return false
	}
	note, err := b.Notes.GetNoteDocument(name)
	if err != nil {
		return false
	}
	b.sendNoteReply(s, m.ChannelID.String(), m.ID.String(), name, note.Render())
	return true
}
