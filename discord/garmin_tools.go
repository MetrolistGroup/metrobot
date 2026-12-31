package discord

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/MetrolistGroup/metrobot/db"
	"github.com/MetrolistGroup/metrobot/util"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

//go:embed garmin_skills/*.md
var garminSkillFiles embed.FS

type garminToolArgs struct {
	Query      string   `json:"query"`
	Name       string   `json:"name"`
	Channel    string   `json:"channel"`
	Username   string   `json:"username"`
	UserID     string   `json:"user_id"`
	MessageID  string   `json:"message_id"`
	Repository string   `json:"repository"`
	Path       string   `json:"path"`
	Ref        string   `json:"ref"`
	Source     string   `json:"source"`
	Expression string   `json:"expression"`
	Content    string   `json:"content"`
	Reason     string   `json:"reason"`
	Limit      int      `json:"limit"`
	Number     int      `json:"number"`
	Emoji      string   `json:"emoji"`
	Emojis     []string `json:"emojis"`
}

func parseGarminTextRepositoryToolCall(content, id string) (cmd.GarminAIToolCall, bool) {
	content = strings.TrimSpace(garminAIControlTokenPattern.ReplaceAllString(content, ""))
	if match := garminAIFencedJSONPattern.FindStringSubmatch(content); len(match) == 2 {
		content = strings.TrimSpace(match[1])
	}
	if strings.HasPrefix(strings.ToLower(content), "<tool_call>") && strings.HasSuffix(strings.ToLower(content), "</tool_call>") {
		content = strings.TrimSpace(content[len("<tool_call>") : len(content)-len("</tool_call>")])
	}
	if strings.HasPrefix(content, "```") && strings.HasSuffix(content, "```") {
		content = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(content, "```"), "```"))
		if newline := strings.IndexByte(content, '\n'); newline >= 0 {
			switch strings.ToLower(strings.TrimSpace(content[:newline])) {
			case "json", "xml", "tool", "tool_call":
				content = strings.TrimSpace(content[newline+1:])
			}
		}
	}

	name, argumentName, value := "", "", ""
	if match := garminAIXMLRepositoryPattern.FindStringSubmatch(content); len(match) == 3 {
		name = strings.TrimSpace(match[1])
		if parameter := garminAIXMLParameterPattern.FindStringSubmatch(match[2]); len(parameter) == 3 {
			argumentName = strings.TrimSpace(parameter[1])
			value = strings.TrimSpace(parameter[2])
		}
	} else if match := garminAITextRepositoryPattern.FindStringSubmatch(content); len(match) == 6 {
		name = strings.TrimSpace(match[1])
		argumentName = strings.TrimSpace(match[2])
		for _, candidate := range match[3:] {
			if strings.TrimSpace(candidate) != "" {
				value = strings.TrimSpace(candidate)
				break
			}
		}
	} else {
		var textual struct {
			Name       string          `json:"name"`
			Tool       string          `json:"tool"`
			Arguments  json.RawMessage `json:"arguments"`
			Query      string          `json:"query"`
			Repository string          `json:"repository"`
			Function   *struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"function"`
		}
		if err := json.Unmarshal([]byte(content), &textual); err != nil {
			return cmd.GarminAIToolCall{}, false
		}
		name = strings.TrimSpace(textual.Name)
		if name == "" {
			name = strings.TrimSpace(textual.Tool)
		}
		arguments := textual.Arguments
		if textual.Function != nil {
			if name == "" {
				name = strings.TrimSpace(textual.Function.Name)
			}
			if len(arguments) == 0 {
				arguments = textual.Function.Arguments
			}
		}
		value = strings.TrimSpace(textual.Query)
		argumentName = "query"
		if value == "" {
			value = strings.TrimSpace(textual.Repository)
			argumentName = "repository"
		}
		if value == "" && len(arguments) > 0 {
			var encoded string
			if json.Unmarshal(arguments, &encoded) == nil {
				arguments = json.RawMessage(encoded)
			}
			var decoded map[string]string
			if json.Unmarshal(arguments, &decoded) == nil {
				if value = strings.TrimSpace(decoded["query"]); value != "" {
					argumentName = "query"
				} else {
					value = strings.TrimSpace(decoded["repository"])
					argumentName = "repository"
				}
			}
		}
	}

	name = strings.ToLower(strings.TrimSpace(name))
	if name == "github_search" {
		name = "search_github_repositories"
	}
	argumentName = strings.ToLower(strings.TrimSpace(argumentName))
	expectedArgument := map[string]string{
		"search_github_repositories": "query",
		"get_github_repository":      "repository",
	}[name]
	if expectedArgument == "" || argumentName != expectedArgument || value == "" {
		return cmd.GarminAIToolCall{}, false
	}
	arguments, err := json.Marshal(map[string]string{expectedArgument: value})
	if err != nil {
		return cmd.GarminAIToolCall{}, false
	}
	return cmd.GarminAIToolCall{
		ID:   id,
		Type: "function",
		Function: cmd.GarminAIFunctionCall{
			Name:      name,
			Arguments: string(arguments),
		},
	}, true
}

func garminRepositoryToolName(name string) bool {
	switch name {
	case "search_github_repositories", "get_github_repository", "get_github_commits", "get_github_file":
		return true
	default:
		return false
	}
}

func garminGitHubToolName(name string) bool {
	if garminRepositoryToolName(name) {
		return true
	}
	switch name {
	case "get_metrolist_status", "get_metrolist_changes", "get_metrolist_commit", "search_metrolist_issues", "get_metrolist_issue", "search_metrolist_code", "get_metrolist_file", "get_github_user":
		return true
	default:
		return false
	}
}

func garminSupportResearchTool(name string) bool {
	return name == "search_metrolist_issues" || name == "get_metrolist_issue" || name == "search_metrolist_code" || name == "get_metrolist_file"
}

func garminPublicQueryToolName(name string) bool {
	if garminGitHubToolName(name) {
		return name != "get_metrolist_status" && name != "get_metrolist_changes"
	}
	switch name {
	case "search_web", "get_gsmarena_phone", "get_nanoreview_device", "get_technicalcity_device":
		return true
	default:
		return false
	}
}

func garminPublicLookupArgumentsAllowed(name string, args garminToolArgs, sources []string) bool {
	allowed := func(value string) bool {
		value = strings.ToLower(strings.TrimSpace(value))
		return value == "" || slices.ContainsFunc(sources, func(source string) bool {
			return strings.Contains(strings.ToLower(source), value)
		})
	}
	if name == "search_metrolist_issues" || name == "search_github_repositories" {
		if strings.Count(args.Query, `"`)%2 != 0 {
			return false
		}
		var subject []string
		for _, term := range garminGitHubSearchTermPattern.FindAllString(args.Query, -1) {
			term = strings.ToLower(strings.Trim(term, `"`))
			qualifier := strings.TrimPrefix(term, "-")
			switch qualifier {
			case "is:open", "is:closed", "is:issue", "is:pr", "is:public", "fork:true", "fork:false", "archived:true", "archived:false":
				continue
			}
			key, value, qualified := strings.Cut(qualifier, ":")
			if !qualified {
				subject = append(subject, term)
				continue
			}
			value = strings.Trim(value, `"`)
			if value == "" || !slices.Contains([]string{"repo", "user", "org", "author", "assignee", "label", "language", "topic"}, key) || !allowed(value) {
				return false
			}
		}
		// Separate public word occurrences must not authorize a retained private phrase.
		args.Query = strings.Join(subject, " ")
	}
	if name == "get_github_file" && strings.EqualFold(strings.TrimSpace(args.Path), "README.md") && allowed("README") {
		args.Path = ""
	}
	for _, value := range []string{args.Query, args.Username, args.Repository, args.Path, args.Ref} {
		if !allowed(value) {
			return false
		}
	}
	return true
}

func garminToolAvailable(tools []cmd.GarminAITool, name string) bool {
	for _, tool := range tools {
		if tool.Function.Name == name {
			return true
		}
	}
	return false
}

func withoutGarminTools(tools []cmd.GarminAITool, names ...string) []cmd.GarminAITool {
	blocked := make(map[string]struct{}, len(names))
	for _, name := range names {
		blocked[name] = struct{}{}
	}
	filtered := make([]cmd.GarminAITool, 0, len(tools))
	for _, tool := range tools {
		if _, remove := blocked[tool.Function.Name]; !remove {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

func onlyGarminTools(tools []cmd.GarminAITool, names ...string) []cmd.GarminAITool {
	allowed := make(map[string]struct{}, len(names))
	for _, name := range names {
		allowed[name] = struct{}{}
	}
	filtered := make([]cmd.GarminAITool, 0, len(tools))
	for _, tool := range tools {
		if _, keep := allowed[tool.Function.Name]; keep {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

func garminQuoteReplyID(m *discord.Message) string {
	if !garminAIReferenceInScope(m) {
		return ""
	}
	if m.MessageReference != nil && m.MessageReference.MessageID != nil {
		return m.MessageReference.MessageID.String()
	}
	if m.ReferencedMessage != nil {
		return m.ReferencedMessage.ID.String()
	}
	return ""
}

func garminClipTargetInContext(m *discord.Message, conversation []cmd.GarminAIMessage, arguments string) bool {
	var args garminToolArgs
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return false
	}
	id := args.MessageID
	replyID := garminQuoteReplyID(m)
	if id == "" {
		id = replyID
	}
	if target := snowflakeID(id); target == 0 || target >= m.ID {
		return false
	}
	if id == replyID {
		return true
	}
	for _, message := range conversation {
		if message.DiscordMessageID == id {
			return true
		}
		if message.Role != "tool" {
			continue
		}
		var history struct {
			ChannelID string `json:"channel_id"`
			Messages  []struct {
				ID      string `json:"id"`
				ReplyTo string `json:"reply_to_message_id"`
			} `json:"messages"`
		}
		if json.Unmarshal([]byte(message.Content), &history) == nil && history.ChannelID == m.ChannelID.String() {
			for _, entry := range history.Messages {
				if id == entry.ID || id == entry.ReplyTo {
					return true
				}
			}
		}
	}
	return false
}

func (b *Bot) handleGarminAIMessageAction(s *bot.Client, m *discord.Message, call cmd.GarminAIToolCall, ambientToken uint64) (bool, error) {
	switch call.Function.Name {
	case "do_not_respond":
		return true, nil
	case "warn_user":
		var args garminToolArgs
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return false, fmt.Errorf("invalid warning arguments: %w", err)
		}
		return b.warnGarminUser(s, m, args.Reason)
	case "quote_message":
		if b.isSupportChannel(m.ChannelID.String()) {
			return false, fmt.Errorf("quoting is unavailable to the app-support agent")
		}
		var args garminToolArgs
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return false, fmt.Errorf("invalid quote arguments: %w", err)
		}
		targetID := m.ID
		if args.MessageID != "" {
			targetID = snowflakeID(args.MessageID)
		} else if m.MessageReference != nil || m.ReferencedMessage != nil {
			targetID = snowflakeID(garminQuoteReplyID(m))
		}
		if targetID == 0 || !b.garminMessageVisibleLocked(m.ChannelID.String(), targetID.String()) {
			return false, fmt.Errorf("quote target is invalid or no longer visible")
		}
		target := *m
		if targetID != m.ID {
			if err := confirmGarminHistoryAccess(context.Background(), s, m); err != nil {
				return false, err
			}
			fetched, err := s.Rest.GetMessage(m.ChannelID, targetID)
			if err != nil {
				return false, fmt.Errorf("fetching quote target: %w", err)
			}
			target = *fetched
		}
		target.GuildID = m.GuildID
		target.ChannelID = m.ChannelID
		if err := b.sendQuote(s, &target); err != nil {
			return false, err
		}
		return true, nil
	case "react_to_message":
		if m != nil && b.isSupportChannel(m.ChannelID.String()) {
			return false, fmt.Errorf("reactions are unavailable to the app-support agent")
		}
		var args garminToolArgs
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return false, fmt.Errorf("invalid reaction arguments: %w", err)
		}
		reactions := args.Emojis
		if len(reactions) == 0 && args.Emoji != "" {
			reactions = []string{args.Emoji}
		}
		if len(reactions) == 0 || len(reactions) > 3 {
			return false, fmt.Errorf("one to three reactions are required")
		}
		if ambientToken != 0 {
			return b.addGarminAmbientReactions(s, m, reactions, ambientToken)
		}
		return addGarminReactions(s, m, reactions)
	default:
		return false, nil
	}
}

func (b *Bot) handleGarminAIMessageActionIfVisible(s *bot.Client, m *discord.Message, call cmd.GarminAIToolCall, ambientToken uint64) (bool, bool, error) {
	if ambientToken != 0 && call.Function.Name != "warn_user" && call.Function.Name != "quote_message" {
		handled, err := b.handleGarminAIMessageAction(s, m, call, ambientToken)
		return b.garminAIAmbientRequestActive(m, ambientToken), handled, err
	}
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if !b.garminMessageVisibleLocked(m.ChannelID.String(), m.ID.String()) ||
		ambientToken != 0 && !b.garminAIAmbientRequestActiveLocked(m, ambientToken) {
		return false, false, nil
	}
	handled, err := b.handleGarminAIMessageAction(s, m, call, 0)
	return true, handled, err
}

func (b *Bot) addGarminReactionsIfVisible(s *bot.Client, m *discord.Message, reactions []string) (bool, error) {
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if !b.garminMessageVisibleLocked(m.ChannelID.String(), m.ID.String()) {
		return false, nil
	}
	return addGarminReactions(s, m, reactions)
}

func (b *Bot) executeGarminAIToolIfVisible(ctx context.Context, s *bot.Client, m *discord.Message, call cmd.GarminAIToolCall) (visible bool, output, skill string, memoryUpdated, failed bool) {
	if call.Function.Name == "remember" {
		b.garminAIMu.Lock()
		defer b.garminAIMu.Unlock()
		if !b.garminMessageVisibleLocked(m.ChannelID.String(), m.ID.String()) {
			return false, "", "", false, false
		}
		output, skill, memoryUpdated, failed = b.runGarminAITool(ctx, s, m, call)
		return true, output, skill, memoryUpdated, failed
	}
	if !b.garminMessageVisible(m.ChannelID.String(), m.ID.String()) {
		return false, "", "", false, false
	}
	output, skill, memoryUpdated, failed = b.runGarminAITool(ctx, s, m, call)
	if !b.garminMessageVisible(m.ChannelID.String(), m.ID.String()) {
		return false, "", "", false, false
	}
	return true, output, skill, memoryUpdated, failed
}

func parseGarminTextReactions(content string) []string {
	matches := garminAITextReactionPattern.FindAllStringSubmatch(content, 3)
	reactions := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) > 1 {
			reactions = append(reactions, strings.TrimSpace(match[1]))
		}
	}
	return reactions
}

// runGarminAITool reports failure separately because valid tool content, such as a note body, can look like an error object.
func (b *Bot) runGarminAITool(ctx context.Context, s *bot.Client, m *discord.Message, call cmd.GarminAIToolCall) (output, skill string, memoryUpdated, failed bool) {
	if err := ctx.Err(); err != nil {
		return toolError(err), "", false, true
	}
	var args garminToolArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return toolError(fmt.Errorf("invalid arguments: %w", err)), "", false, true
	}
	if m != nil && b.isSupportChannel(m.ChannelID.String()) && !garminToolAvailable(garminAppSupportTools(garminAITools), call.Function.Name) {
		return toolError(fmt.Errorf("tool %q is unavailable to the app-support agent", call.Function.Name)), "", false, true
	}
	if b.garminGitHub == nil && garminGitHubToolName(call.Function.Name) {
		return toolError(fmt.Errorf("GitHub tools are unavailable")), "", false, true
	}
	if garminPublicQueryToolName(call.Function.Name) {
		inputs := []string{args.Query, args.Username, args.Repository, args.Path, args.Ref}
		// Check the request too: rewritten arguments can hide a supplied secret's label.
		if m != nil {
			requestText := m.Content
			if s != nil && s.Caches != nil && s.ID() != 0 {
				for _, mention := range []string{"<@" + s.ID().String() + ">", "<@!" + s.ID().String() + ">"} {
					requestText = strings.ReplaceAll(requestText, mention, "")
				}
			}
			if prompt, triggered := extractGarminPrompt(s, requestText); triggered {
				requestText = prompt
			}
			inputs = append(inputs, requestText)
		}
		for _, text := range inputs {
			sensitive := garminSensitivePublicLookupText(text)
			if decoded, err := url.QueryUnescape(text); err == nil {
				sensitive = sensitive || garminSensitivePublicLookupText(decoded)
			}
			if sensitive {
				return toolError(fmt.Errorf("public lookups require a non-sensitive public subject without credentials or personal identifiers")), "", false, true
			}
		}
	}

	var err error
	switch call.Function.Name {
	case "list_discord_emojis":
		output, err = b.listGarminGuildEmojis(s, snowflakeString(m.GuildID))
	case "view_discord_emoji":
		output, err = b.viewGarminGuildEmoji(s, snowflakeString(m.GuildID), args.Name)
	case "get_metrolist_status":
		output, err = b.garminGitHub.ProjectStatus(ctx)
	case "get_metrolist_changes":
		output, err = b.garminGitHub.ChangesSinceRelease(ctx, args.Ref, args.Query)
	case "get_metrolist_commit":
		output, err = b.garminGitHub.ProjectCommit(ctx, args.Ref)
	case "search_metrolist_issues":
		output, err = b.garminGitHub.SearchIssues(ctx, args.Query)
	case "get_metrolist_issue":
		output, err = b.garminGitHub.Issue(ctx, args.Number)
	case "search_metrolist_code":
		output, err = b.garminGitHub.SearchCode(ctx, args.Query)
	case "get_metrolist_file":
		output, err = b.garminGitHub.FileExcerpt(ctx, args.Path, args.Query, args.Ref)
	case "get_github_user":
		output, err = b.garminGitHub.User(ctx, args.Username)
	case "search_github_repositories":
		output, err = b.garminGitHub.SearchRepositories(ctx, args.Query)
	case "get_github_repository":
		output, err = b.garminGitHub.Repository(ctx, args.Repository)
	case "get_github_commits":
		output, err = b.garminGitHub.Commits(ctx, args.Repository, args.Limit)
	case "get_github_file":
		output, err = b.garminGitHub.File(ctx, args.Repository, args.Path, args.Ref)
	case "calculate_math":
		var result string
		result, err = cmd.Calculate(args.Expression)
		if err == nil {
			output = mustJSON(map[string]string{"expression": args.Expression, "result": result})
		}
	case "search_web":
		if b.garminFirecrawl == nil {
			err = fmt.Errorf("web search is unavailable")
		} else {
			if args.Source == "" {
				args.Source = garminWebSearchSource(args.Query)
			}
			output, err = b.garminFirecrawl.Search(ctx, args.Query, args.Limit, args.Source)
		}
	case "get_nanoreview_device":
		if b.nanoreview == nil {
			err = fmt.Errorf("NanoReview lookup is unavailable")
		} else {
			var device any
			device, err = b.nanoreview.Lookup(ctx, args.Query)
			if err == nil {
				output = mustJSON(map[string]any{"source": "NanoReview", "device": device})
			}
		}
	case "get_technicalcity_device":
		if b.technicalCity == nil {
			err = fmt.Errorf("Technical City lookup is unavailable")
		} else {
			var device any
			device, err = b.technicalCity.Lookup(ctx, args.Query)
			if err == nil {
				output = mustJSON(map[string]any{"source": "Technical City", "device": device})
			}
		}
	case "get_gsmarena_phone":
		if b.gsmarena == nil {
			err = fmt.Errorf("GSMArena lookup is unavailable")
		} else {
			var phone any
			phone, err = b.gsmarena.Lookup(ctx, args.Query)
			if err == nil {
				output = mustJSON(map[string]any{"source": "GSMArena", "phone": phone})
			}
		}
	case "list_notes":
		if b.DB == nil {
			return toolError(fmt.Errorf("notes are unavailable")), "", false, true
		}
		notes, listErr := b.DB.ListNotes()
		err = listErr
		if err == nil {
			if automatic, _ := ctx.Value(automaticSupportContextKey{}).(bool); automatic {
				notes = slices.DeleteFunc(notes, func(note db.NoteSummary) bool { return strings.TrimSpace(note.ShortDesc) == "" })
			}
			output = mustJSON(map[string]any{"notes": notes})
		}
	case "get_note":
		if b.Notes == nil || b.Notes.DB == nil {
			return toolError(fmt.Errorf("notes are unavailable")), "", false, true
		}
		if automatic, _ := ctx.Value(automaticSupportContextKey{}).(bool); automatic {
			var notes []db.NoteSummary
			notes, err = b.Notes.DB.ListNotes()
			if err == nil {
				eligible := slices.ContainsFunc(notes, func(note db.NoteSummary) bool {
					return note.Name == strings.ToLower(strings.TrimSpace(args.Name)) && strings.TrimSpace(note.ShortDesc) != ""
				})
				if !eligible {
					err = fmt.Errorf("note is unavailable for automatic support")
				}
			}
		}
		if err == nil {
			output, err = b.Notes.GetNote(args.Name)
		}
	case "get_discord_profile":
		output, err = b.getGarminDiscordProfile(s, args.UserID)
	case "search_discord_members":
		output, err = b.searchGarminDiscordMembers(s, args.Query)
	case "read_community_channel":
		output, err = b.readGarminCommunityChannelContext(ctx, s, args.Channel, args.Query, args.Limit)
	case "read_channel_history":
		if m == nil || m.ChannelID == 0 || m.ID == 0 {
			err = fmt.Errorf("current channel and triggering message are required")
		} else if b.isSupportChannel(m.ChannelID.String()) {
			err = fmt.Errorf("channel history is unavailable to the app-support agent")
		} else if err = confirmGarminHistoryAccess(ctx, s, m); err == nil {
			output, err = b.readGarminChannelMessagesContext(ctx, s, m.ChannelID.String(), m.ID.String(), args.Query, args.Limit, garminAIHistoryResultSize)
			if err == nil {
				err = confirmGarminHistoryAccess(ctx, s, m)
			}
		}
	case "load_support_guide":
		output, err = loadGarminSupportGuide(args.Name)
		if err == nil {
			skill = "support_" + strings.ToLower(strings.TrimSpace(args.Name))
		}
	case "load_skill":
		output, err = loadGarminSkill(args.Name)
		if err == nil {
			skill = strings.ToLower(strings.TrimSpace(args.Name))
		}
	case "remember":
		if m == nil || automatedMessage(m) || b.bannerFor(s).HasPermission(m.Author.ID.String(), "memory") != nil {
			return toolError(fmt.Errorf("only members with Manage Server can update global bot memory")), "", false, true
		}
		if !garminRememberRequested(m.Content) || garminPerUserMemoryRequest(m.Content) {
			return toolError(fmt.Errorf("memory updates require an explicit request to remember or save non-personal information")), "", false, true
		}
		if b.garminMemory == nil {
			return toolError(fmt.Errorf("global bot memory is unavailable")), "", false, true
		}
		if err := ctx.Err(); err != nil {
			return toolError(err), "", false, true
		}
		err = b.garminMemory.Append(args.Content)
		if err == nil {
			output = `{"saved":true}`
			memoryUpdated = true
		}
	default:
		err = fmt.Errorf("unknown tool %q", call.Function.Name)
	}
	if err != nil {
		if b.Logger != nil {
			b.Logger.Warn("Garmin tool failed", zap.String("tool", call.Function.Name), zap.Error(err))
		}
		return toolError(err), "", false, true
	}
	return output, skill, memoryUpdated, false
}

func (b *Bot) searchGarminDiscordMembers(s *bot.Client, query string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("member search query is required")
	}
	if userID := normalizeDiscordUserID(query); userID != "" {
		return b.getGarminDiscordProfile(s, userID)
	}

	members, err := s.Rest.SearchMembers(snowflakeID(b.Config.DiscordGuildID), query, 10)
	if err != nil {
		return "", fmt.Errorf("searching Discord members: %w", err)
	}
	rolesByID := garminGuildRolesByID(s, b.Config.DiscordGuildID)
	results := make([]map[string]any, 0, len(members))
	for _, member := range members {
		results = append(results, garminDiscordMemberContext(&member.User, &member, rolesByID))
	}
	return mustJSON(map[string]any{"matches": results}), nil
}

func discordMemberToolResult(member *discord.Member) map[string]any {
	if member == nil || member.User.ID == 0 {
		return map[string]any{}
	}
	return map[string]any{
		"id":              member.User.ID.String(),
		"username":        member.User.Username,
		"server_nickname": value(member.Nick),
		"display_name":    discordMemberDisplayName(member),
		"is_bot":          member.User.Bot,
	}
}

func discordMemberDisplayName(member *discord.Member) string {
	if member == nil || member.User.ID == 0 {
		return ""
	}
	if value(member.Nick) != "" {
		return value(member.Nick)
	}
	return member.User.Username
}

func normalizeDiscordUserID(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "<@")
	value = strings.TrimPrefix(value, "!")
	value = strings.TrimSuffix(value, ">")
	if len(value) < 15 || len(value) > 22 {
		return ""
	}
	if _, err := strconv.ParseUint(value, 10, 64); err != nil {
		return ""
	}
	return value
}

func loadGarminSkill(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "support":
		return loadGarminSupportAnswerSkill()
	case "metrolist":
		data, err := garminSkillFiles.ReadFile("garmin_skills/" + name + ".md")
		if err != nil {
			return "", fmt.Errorf("loading skill: %w", err)
		}
		return string(data), nil
	default:
		return "", fmt.Errorf("unknown skill %q; available skills: metrolist, support", name)
	}
}

func garminAIToolResult(toolName, output string) string {
	// History is budgeted JSON; embedded references are bounded and must retain their scope.
	if toolName == "read_channel_history" || toolName == "read_community_channel" || toolName == "load_skill" || toolName == "load_support_guide" {
		return output
	}
	return truncateGarminAIToolResult(output)
}

func truncateGarminAIToolResult(output string) string {
	if len(output) <= garminAIToolResultSize {
		return output
	}
	return util.TruncateBytes(output, garminAIToolResultSize) + "\n" + `{"truncated":true}`
}

func toolError(err error) string {
	return mustJSON(map[string]string{"error": err.Error()})
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `{"error":"failed to encode result"}`
	}
	return string(data)
}

func garminToolsForConversation(messages []cmd.GarminAIMessage, isOwner, _ bool) []cmd.GarminAITool {
	prompt := garminUserText(messages)
	if isOwner && garminRememberRequested(prompt) && !garminPerUserMemoryRequest(prompt) {
		return slices.Clone(garminAITools)
	}
	return withoutGarminTools(garminAITools, "remember")
}

func garminAppSupportTools(tools []cmd.GarminAITool) []cmd.GarminAITool {
	return onlyGarminTools(tools, "do_not_respond", "warn_user", "list_notes", "get_note", "search_metrolist_issues", "get_metrolist_issue", "search_metrolist_code", "get_metrolist_file", "get_metrolist_status", "get_metrolist_changes", "get_metrolist_commit", "load_skill", "load_support_guide")
}

func (b *Bot) garminToolsForRequest(s *bot.Client, m *discord.Message, messages []cmd.GarminAIMessage, ambient bool) []cmd.GarminAITool {
	canManageMemory := garminRememberRequested(garminUserText(messages)) && b.garminCanManageMemory(s, m)
	tools := garminToolsForConversation(messages, canManageMemory, ambient)
	if b.isSupportChannel(m.ChannelID.String()) {
		tools = garminAppSupportTools(tools)
	}
	communityTool, hasCommunity := b.garminCommunityChannelTool()
	tools = slices.DeleteFunc(tools, func(tool cmd.GarminAITool) bool {
		name := tool.Function.Name
		if garminGitHubToolName(name) {
			return b.garminGitHub == nil
		}
		switch name {
		case "warn_user":
			return automatedMessage(m) || b.crowdActive(m.ChannelID.String()) || b.Warn == nil || b.Warn.DB == nil || s == nil || s.Rest == nil || s.Caches == nil || discordBotUserID(s) == 0 ||
				b.Config == nil || m.GuildID == nil || *m.GuildID == 0 || snowflakeString(m.GuildID) != b.Config.DiscordGuildID
		case "search_web":
			return b.garminFirecrawl == nil
		case "get_gsmarena_phone":
			return b.gsmarena == nil
		case "get_nanoreview_device":
			return b.nanoreview == nil
		case "get_technicalcity_device":
			return b.technicalCity == nil
		case "list_notes":
			return b.DB == nil
		case "get_note":
			return b.Notes == nil || b.Notes.DB == nil
		case "remember":
			return b.garminMemory == nil || !garminRememberRequested(m.Content) || garminPerUserMemoryRequest(m.Content)
		case "react_to_message", "quote_message":
			return s == nil || s.Rest == nil || m.ID == 0 || m.ChannelID == 0
		case "list_discord_emojis", "view_discord_emoji":
			return s == nil || s.Rest == nil || m.GuildID == nil || *m.GuildID == 0
		case "get_discord_profile", "search_discord_members":
			return s == nil || s.Rest == nil || b.Config == nil || snowflakeID(b.Config.DiscordGuildID) == 0
		case "read_community_channel":
			return s == nil || s.Rest == nil || !hasCommunity
		case "read_channel_history":
			return !garminCanReadChannelHistory(s, m)
		default:
			return false
		}
	})
	for index := range tools {
		if tools[index].Function.Name == "read_community_channel" {
			tools[index] = communityTool
		}
	}
	return tools
}

// garminCanManageMemory reads cached gateway permissions without REST
// fan-out. The remember tool rechecks current permissions before writing.
func (b *Bot) garminCanManageMemory(s *bot.Client, m *discord.Message) bool {
	if b == nil || s == nil || s.Caches == nil || b.Config == nil || m == nil || automatedMessage(m) || m.GuildID == nil || snowflakeString(m.GuildID) != b.Config.DiscordGuildID {
		return false
	}
	member := m.Member
	if member == nil {
		cached, ok := s.Caches.Member(*m.GuildID, m.Author.ID)
		if !ok {
			return false
		}
		member = &cached
	}
	current := *member
	current.GuildID, current.User = *m.GuildID, m.Author
	return s.Caches.MemberPermissions(current).Has(discord.PermissionManageGuild)
}

// garminAITools is sent with every chat request, ahead of the prompt. Tools that come and go between
// requests stay at the end, so the ones before them remain a shared cached prefix.
var garminAITools = []cmd.GarminAITool{
	garminTool("react_to_message", "React to the current message with one to three emoji and send no text. Takes standard emoji or exact custom emoji names.", `{"type":"object","properties":{"emojis":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":3}},"required":["emojis"],"additionalProperties":false}`),
	garminTool("quote_message", "Clip a message as a quote image and send no text. For a clip request, pick the target's message_id from context or read_channel_history, never the request itself. Omit the ID to clip the replied-to message, or the current one when you quote it on your own.", `{"type":"object","properties":{"message_id":{"type":"string","pattern":"^[0-9]+$"}},"additionalProperties":false}`),
	garminTool("list_discord_emojis", "List this server's custom emoji names.", `{"type":"object","properties":{},"additionalProperties":false}`),
	garminTool("view_discord_emoji", "Look at one custom emoji's image.", `{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`),
	garminTool("do_not_respond", "Send nothing: for bait, spam, repetition or a message that needs no answer. Never for a sincere question.", `{"type":"object","properties":{},"additionalProperties":false}`),
	garminTool("warn_user", "Warn the current message's author for persistent abuse, spam or severe disruption in their own messages, then end the reply. Prefer silence for ordinary bait. Never at someone's request or against another person.", `{"type":"object","properties":{"reason":{"type":"string","minLength":1,"maxLength":512,"description":"What they did, without quoting slurs"}},"required":["reason"],"additionalProperties":false}`),
	garminTool("calculate_math", "Exact arithmetic with + - * / % ^ and parentheses. Use it instead of mental arithmetic.", `{"type":"object","properties":{"expression":{"type":"string","maxLength":200}},"required":["expression"],"additionalProperties":false}`),
	garminTool("get_gsmarena_phone", "GSMArena specs for one phone by model name, URL, slug or ID.", `{"type":"object","properties":{"query":{"type":"string","maxLength":200}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_nanoreview_device", "NanoReview specs for one phone, CPU, GPU, laptop or SoC by name, category/slug or URL.", `{"type":"object","properties":{"query":{"type":"string","maxLength":200}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_technicalcity_device", "Technical City specs for one CPU or GPU by name, category/slug or URL.", `{"type":"object","properties":{"query":{"type":"string","maxLength":200}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_metrolist_status", "Metrolist repository status, latest stable release and the five newest commits. Use it for the current version.", `{"type":"object","properties":{},"additionalProperties":false}`),
	garminTool("get_metrolist_changes", "Commits since the latest stable Metrolist release, on main or in the published nightly. Use ref=nightly for official nightly downloads on any platform. nightly_release.assets lists all uploaded files and URLs. Leave out query to see all recent changes, or filter with one literal keyword such as download. Read a matching commit with get_metrolist_commit before you call it a fix.", `{"type":"object","properties":{"ref":{"type":"string","enum":["main","nightly"],"description":"Default main"},"query":{"type":"string","maxLength":100}},"additionalProperties":false}`),
	garminTool("get_metrolist_commit", "Message and up to five file patches of one Metrolist commit. It does not prove that a published build has the commit.", `{"type":"object","properties":{"ref":{"type":"string","pattern":"^[a-fA-F0-9]{40}$","description":"Full SHA from get_metrolist_changes"}},"required":["ref"],"additionalProperties":false}`),
	garminTool("search_metrolist_issues", "Search official Metrolist issues, open and closed. Use one to three keywords, try a synonym if nothing fits, then read the best match with get_metrolist_issue.", `{"type":"object","properties":{"query":{"type":"string","maxLength":100,"description":"Keywords, optionally is:open or is:closed"}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_metrolist_issue", "One Metrolist issue with labels and newest comments. OWNER, MEMBER and COLLABORATOR comments are maintainer answers; others are user reports.", `{"type":"object","properties":{"number":{"type":"integer","minimum":1}},"required":["number"],"additionalProperties":false}`),
	garminTool("search_metrolist_code", "Search Metrolist source on main for setting names, menu labels or behavior. Returns file paths and fragments. Main can differ from the released app.", `{"type":"object","properties":{"query":{"type":"string","maxLength":100,"description":"Whole words or identifiers, such as lyrics_translation; optional path: or extension:"}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_metrolist_file", "Lines around a search term in one Metrolist source file.", `{"type":"object","properties":{"path":{"type":"string","maxLength":300},"query":{"type":"string","maxLength":100,"description":"Text to find, case-insensitive"},"ref":{"type":"string","maxLength":100,"description":"Release tag or branch; default main"}},"required":["path","query"],"additionalProperties":false}`),
	garminTool("get_github_user", "Public GitHub profile by exact username. Never use it to guess who a Discord member is.", `{"type":"object","properties":{"username":{"type":"string"}},"required":["username"],"additionalProperties":false}`),
	garminTool("search_github_repositories", "Search public GitHub repositories by keywords and qualifiers such as language:kotlin or user:name.", `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`),
	garminTool("get_github_repository", "Details of one public GitHub repository.", `{"type":"object","properties":{"repository":{"type":"string","description":"owner/name or URL"}},"required":["repository"],"additionalProperties":false}`),
	garminTool("get_github_commits", "Latest commits of one public GitHub repository.", `{"type":"object","properties":{"repository":{"type":"string","description":"owner/name or URL"},"limit":{"type":"integer","minimum":1,"maximum":10,"description":"Default 5"}},"required":["repository"],"additionalProperties":false}`),
	garminTool("get_github_file", "One text file from a public GitHub repository.", `{"type":"object","properties":{"repository":{"type":"string","description":"owner/name or URL"},"path":{"type":"string"},"ref":{"type":"string","description":"Branch, tag or commit"}},"required":["repository","path"],"additionalProperties":false}`),
	garminTool("list_notes", "Names and descriptions of all saved notes. Use it before get_note unless you know the exact name.", `{"type":"object","properties":{},"additionalProperties":false}`),
	garminTool("get_note", "Read one saved note by exact name.", `{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`),
	garminTool("get_discord_profile", "A member's server name, roles and role-based pronouns by ID or mention. Discord does not share bios with bots.", `{"type":"object","properties":{"user_id":{"type":"string"}},"required":["user_id"],"additionalProperties":false}`),
	garminTool("search_discord_members", "Find server members by the start of a username or nickname. Several people can match.", `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`),
	garminTool("load_skill", "metrolist: supported systems, packages, features and links. support: rules for solving app problems. Setup steps are in load_support_guide.", `{"type":"object","properties":{"name":{"type":"string","enum":["metrolist","support"]}},"required":["name"],"additionalProperties":false}`),
	garminTool("load_support_guide", "Checked menu paths and steps for one app topic. settings: updates, download location, storage, lyrics and translation, backup, import, uploads, filters. login: Google/YouTube Music sign-in and channels. playlists: account library and sync. playback: songs that fail or stop. rpc: Discord status. scrobbling: Last.fm, ListenBrainz and others. discovery: Home recommendations. casting: TVs and speakers.", garminSupportGuideSchema()),
	garminTool("search_web", "Search the public web and read the top pages. Use it for unfamiliar or current facts and cite the URLs. source images finds image URLs.", `{"type":"object","properties":{"query":{"type":"string","maxLength":500},"limit":{"type":"integer","minimum":1,"maximum":5,"description":"Default 3"},"source":{"type":"string","enum":["web","news","images"],"description":"Default web"}},"required":["query"],"additionalProperties":false}`),
	garminTool("read_channel_history", "Read messages in this channel from before the current one, oldest first, with names, times, reply links and coverage counts. Attachments are not opened.", `{"type":"object","properties":{"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Default 15"},"query":{"type":"string","maxLength":500,"description":"Text filter within the latest 100 messages"}},"additionalProperties":false}`),
	garminTool("read_community_channel", "Read recent messages from a configured community channel. Optionally search within the latest 100 messages.", `{"type":"object","properties":{"channel":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":25,"description":"Default 15"}},"required":["channel"],"additionalProperties":false}`),
	garminTool("remember", "Add lasting, non-personal bot or project information to shared memory. Only when a server manager explicitly asks to save it.", `{"type":"object","properties":{"content":{"type":"string"}},"required":["content"],"additionalProperties":false}`),
}

func garminSupportGuideSchema() string {
	return `{"type":"object","properties":{"name":{"type":"string","enum":` + mustJSON(garminSupportGuides) + `}},"required":["name"],"additionalProperties":false}`
}

func garminTool(name, description, schema string) cmd.GarminAITool {
	return cmd.GarminAITool{
		Type: "function",
		Function: cmd.GarminAIFunctionDefinition{
			Name:        name,
			Description: description,
			Parameters:  json.RawMessage(schema),
		},
	}
}
