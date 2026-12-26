package discord

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
)

var (
	garminAICustomEmojiPattern     = regexp.MustCompile(`<a?:([A-Za-z0-9_~]+):(\d+)>`)
	garminAICustomShortcodePattern = regexp.MustCompile(`:([A-Za-z_~][A-Za-z0-9_~]{1,63}):`)
	garminAILooseShortcodePattern  = regexp.MustCompile(`(^|[[:space:]]):([A-Za-z_~][A-Za-z0-9_~]{1,63})([[:space:].,!?;]|$)`)
)

const (
	garminAIMaxEmojiImages = 4
	garminAIMaxEmojiInputs = 20
)

type garminEmojiInput struct {
	Source   string `json:"source"`
	Name     string `json:"name"`
	ID       string `json:"id,omitempty"`
	Animated bool   `json:"animated,omitempty"`
	Count    int    `json:"count,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

func (b *Bot) garminEmojiContext(m *discord.Message) map[string][]garminEmojiInput {
	context := make(map[string][]garminEmojiInput)
	if emojis := garminMessageEmojis(m); len(emojis) > 0 {
		context["current_message"] = emojis
	}
	if b.garminAIReferenceVisible(m) {
		if emojis := garminMessageEmojis(m.ReferencedMessage); len(emojis) > 0 {
			context["replied_to_message"] = emojis
		}
	}
	return context
}

func garminMessageEmojis(m *discord.Message) []garminEmojiInput {
	if m == nil {
		return nil
	}
	var inputs []garminEmojiInput
	seen := make(map[string]bool)
	add := func(source string, emoji discord.Emoji, count int) {
		if len(inputs) == garminAIMaxEmojiInputs || len(emoji.Name) > 64 || emoji.Name == "" && emoji.ID == 0 {
			return
		}
		key := source + ":" + emoji.ID.String() + ":" + emoji.Name
		if seen[key] {
			return
		}
		seen[key] = true
		input := garminEmojiInput{Source: source, Name: emoji.Name, Animated: emoji.Animated, Count: count}
		if emoji.ID != 0 {
			input.ID = emoji.ID.String()
			input.ImageURL = garminEmojiPreviewURL(emoji)
		}
		inputs = append(inputs, input)
	}
	for _, match := range garminAICustomEmojiPattern.FindAllStringSubmatch(m.Content, garminAIMaxEmojiInputs) {
		if id := snowflakeID(match[2]); id != 0 {
			add("content", discord.Emoji{ID: id, Name: match[1], Animated: strings.HasPrefix(match[0], "<a:")}, 0)
		}
	}
	for _, reaction := range m.Reactions {
		if reaction.Count > 0 {
			add("reaction", reaction.Emoji, reaction.Count)
		}
		if len(inputs) == garminAIMaxEmojiInputs {
			break
		}
	}
	return inputs
}

func garminEmojiPreviewURL(emoji discord.Emoji) string {
	// Static previews keep animated emojis within the same 128-pixel vision budget.
	emoji.Animated = false
	return garminEmojiImageURL(&emoji)
}

func garminAIEmojiImageURLs(m *discord.Message) []string {
	var images []string
	for _, emoji := range garminMessageEmojis(m) {
		if emoji.ImageURL != "" {
			images = append(images, emoji.ImageURL)
		}
	}
	return uniqueGarminAIImageURLs(images, garminAIMaxEmojiImages)
}

func boundGarminEmojiImages(messages []cmd.GarminAIMessage) {
	seen := make(map[string]bool)
	// Prefer the latest message and its reply over retained emoji images.
	for i := len(messages) - 1; i >= 0; i-- {
		images := messages[i].Images[:0]
		for _, imageURL := range messages[i].Images {
			if strings.HasPrefix(imageURL, "https://cdn.discordapp.com/emojis/") {
				if seen[imageURL] || len(seen) == garminAIMaxEmojiImages {
					continue
				}
				seen[imageURL] = true
			}
			images = append(images, imageURL)
		}
		messages[i].Images = images
	}
}

func garminAIEmojiByName(s *bot.Client, guildID, name string) (*discord.Emoji, bool) {
	emojis, err := garminLiveGuildEmojis(s, guildID)
	if err != nil {
		return nil, false
	}
	return garminEmojiByName(emojis, name)
}

func garminLiveGuildEmojis(s *bot.Client, guildID string) ([]discord.Emoji, error) {
	if s != nil && guildID != "" && s.Rest != nil {
		if emojis, err := s.Rest.GetEmojis(snowflakeID(guildID)); err == nil {
			return emojis, nil
		}
	}
	return garminGuildEmojis(s, guildID)
}

func garminGuildEmojis(s *bot.Client, guildID string) ([]discord.Emoji, error) {
	if s == nil || guildID == "" {
		return nil, fmt.Errorf("Discord guild emojis are unavailable")
	}
	if s.Caches != nil {
		if _, ok := s.Caches.Guild(snowflakeID(guildID)); ok {
			return slices.Collect(s.Caches.Emojis(snowflakeID(guildID))), nil
		}
	}
	if s.Rest == nil {
		return nil, fmt.Errorf("Discord guild emojis are unavailable")
	}
	return s.Rest.GetEmojis(snowflakeID(guildID))
}

func garminEmojiByName(emojis []discord.Emoji, name string) (*discord.Emoji, bool) {
	name = strings.Trim(strings.TrimSpace(name), ":")
	for _, emoji := range emojis {
		if emoji.ID != 0 && emoji.Available && strings.EqualFold(emoji.Name, name) {
			return &emoji, true
		}
	}
	return nil, false
}

func garminEmojiImageURL(emoji *discord.Emoji) string {
	extension := "png"
	if emoji.Animated {
		extension = "gif"
	}
	return fmt.Sprintf("https://cdn.discordapp.com/emojis/%s.%s?size=128&quality=lossless", emoji.ID, extension)
}

func renderGarminGuildEmojis(s *bot.Client, guildID, answer string) string {
	if !garminAICustomEmojiPattern.MatchString(answer) && !garminAICustomShortcodePattern.MatchString(answer) && !garminAILooseShortcodePattern.MatchString(answer) {
		return answer
	}
	emojis, err := garminLiveGuildEmojis(s, guildID)
	if err != nil {
		answer = garminAICustomEmojiPattern.ReplaceAllString(answer, "")
		answer = garminAICustomShortcodePattern.ReplaceAllString(answer, "")
		return strings.TrimSpace(answer)
	}

	placeholders := make([]string, 0)
	replaceEmoji := func(name string) string {
		emoji, ok := garminEmojiByName(emojis, name)
		if !ok {
			return ""
		}
		placeholder := fmt.Sprintf("\x00GARMIN_EMOJI_%d\x00", len(placeholders))
		placeholders = append(placeholders, emoji.Mention())
		return placeholder
	}
	answer = garminAICustomEmojiPattern.ReplaceAllStringFunc(answer, func(markup string) string {
		return replaceEmoji(garminAICustomEmojiPattern.FindStringSubmatch(markup)[1])
	})
	answer = garminAICustomShortcodePattern.ReplaceAllStringFunc(answer, func(shortcode string) string {
		return replaceEmoji(garminAICustomShortcodePattern.FindStringSubmatch(shortcode)[1])
	})
	answer = garminAILooseShortcodePattern.ReplaceAllStringFunc(answer, func(shortcode string) string {
		match := garminAILooseShortcodePattern.FindStringSubmatch(shortcode)
		if replacement := replaceEmoji(match[2]); replacement != "" {
			return match[1] + replacement + match[3]
		}
		return shortcode
	})
	for i, emoji := range placeholders {
		answer = strings.ReplaceAll(answer, fmt.Sprintf("\x00GARMIN_EMOJI_%d\x00", i), emoji)
	}
	for strings.Contains(answer, "  ") {
		answer = strings.ReplaceAll(answer, "  ", " ")
	}
	return strings.TrimSpace(answer)
}

// garminReactionAliases covers shortcodes models write instead of the emoji itself.
var garminReactionAliases = map[string]string{
	"+1": "👍", "thumbsup": "👍", "thumbs_up": "👍", "-1": "👎", "thumbsdown": "👎", "heart": "❤️", "joy": "😂", "rofl": "🤣",
	"sob": "😭", "cry": "😢", "smile": "😄", "grin": "😁", "sunglasses": "😎", "thinking": "🤔", "eyes": "👀", "skull": "💀",
	"fire": "🔥", "tada": "🎉", "100": "💯", "clap": "👏", "wave": "👋", "pray": "🙏", "ok_hand": "👌", "saluting_face": "🫡",
	"white_check_mark": "✅", "check": "✅", "x": "❌", "rocket": "🚀", "musical_note": "🎵", "notes": "🎶", "headphones": "🎧",
	"heart_eyes": "😍", "flushed": "😳", "melting_face": "🫠", "cat": "🐱", "hug": "🫂",
}

// garminUnicodeReaction returns a standard emoji for a reaction. Discord rejects anything it does not know.
func garminUnicodeReaction(reaction string) (string, bool) {
	reaction = strings.TrimSpace(reaction)
	if emoji, ok := garminReactionAliases[strings.ToLower(strings.Trim(reaction, ":"))]; ok {
		return emoji, true
	}
	if reaction == "" || len(reaction) > 40 || strings.ContainsAny(reaction, "🖕🍆🍑💦") {
		return "", false
	}
	symbol := false
	for _, r := range reaction {
		switch {
		// Joiners, variation selectors, skin tones, tags and keycap digits only modify an emoji.
		case r == '\u200d' || r == '\ufe0f' || r == '\u20e3' || r >= 0x1F3FB && r <= 0x1F3FF || r >= 0xE0020 && r <= 0xE007F || r >= '0' && r <= '9' || r == '#' || r == '*':
			symbol = symbol || r == '\u20e3'
		case unicode.Is(unicode.So, r) || unicode.Is(unicode.Sm, r) && r > unicode.MaxLatin1 || r == '‼' || r == '⁉' || r == '〰':
			symbol = true
		default:
			return "", false
		}
	}
	return reaction, symbol
}

func (b *Bot) listGarminGuildEmojis(s *bot.Client, guildID string) (string, error) {
	emojis, err := garminLiveGuildEmojis(s, guildID)
	if err != nil {
		return "", err
	}
	items := make([]map[string]any, 0, len(emojis))
	for _, emoji := range emojis {
		if emoji.ID == 0 || !emoji.Available {
			continue
		}
		items = append(items, map[string]any{
			"name":      emoji.Name,
			"shortcode": ":" + emoji.Name + ":",
			"animated":  emoji.Animated,
		})
	}
	return mustJSON(map[string]any{"emojis": items}), nil
}

func (b *Bot) viewGarminGuildEmoji(s *bot.Client, guildID, name string) (string, error) {
	emoji, ok := garminAIEmojiByName(s, guildID, name)
	if !ok {
		return "", fmt.Errorf("emoji %q is unavailable", name)
	}
	return mustJSON(map[string]any{
		"name":      emoji.Name,
		"shortcode": ":" + emoji.Name + ":",
		"animated":  emoji.Animated,
		"image_url": garminEmojiPreviewURL(*emoji),
	}), nil
}

func addGarminReactions(s *bot.Client, m *discord.Message, reactions []string) (bool, error) {
	if s == nil || s.Rest == nil || m == nil {
		return false, fmt.Errorf("Discord message is unavailable")
	}
	added := false
	for _, reaction := range reactions {
		apiName := ""
		if emoji, ok := garminUnicodeReaction(reaction); ok {
			apiName = emoji
		} else if emoji, ok := garminAIEmojiByName(s, snowflakeString(m.GuildID), reaction); ok {
			apiName = emoji.Reaction()
		}
		if apiName == "" {
			if added {
				return true, nil
			}
			return false, fmt.Errorf("reaction %q is unavailable", reaction)
		}
		if err := s.Rest.AddReaction(m.ChannelID, m.ID, apiName); err != nil {
			if added {
				return true, nil
			}
			return false, fmt.Errorf("adding reaction: %w", err)
		}
		added = true
	}
	return added, nil
}
