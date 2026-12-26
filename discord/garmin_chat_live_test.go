package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	botconfig "github.com/MetrolistGroup/metrobot/config"
	"github.com/MetrolistGroup/metrobot/db"
	gh "github.com/MetrolistGroup/metrobot/github"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"go.uber.org/zap"
)

// liveUsage totals provider-reported usage from every OpenRouter response.
type liveUsage struct {
	mu                             sync.Mutex
	Calls, Prompt, Cached, Written int
	Cost                           float64
	Providers                      map[string]int
}

type liveRecorder struct {
	usage *liveUsage
	base  http.RoundTripper
}

func (l liveRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := l.base.RoundTrip(request)
	if err != nil || !strings.HasSuffix(request.URL.Host, "openrouter.ai") {
		return response, err
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(data))
	var body struct {
		Provider string `json:"provider"`
		Usage    struct {
			Prompt     int     `json:"prompt_tokens"`
			Completion int     `json:"completion_tokens"`
			Cost       float64 `json:"cost"`
			Details    struct {
				Cached int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(data, &body)
	u := l.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Calls++
	u.Prompt += body.Usage.Prompt
	u.Cached += body.Usage.Details.Cached
	u.Written += body.Usage.Completion
	u.Cost += body.Usage.Cost
	u.Providers[body.Provider]++
	return response, nil
}

// recordLiveUsage totals the cost of every OpenRouter call until the test ends.
func recordLiveUsage(t *testing.T) *liveUsage {
	t.Helper()
	usage := &liveUsage{Providers: map[string]int{}}
	original := http.DefaultTransport
	http.DefaultTransport = liveRecorder{usage: usage, base: original}
	t.Cleanup(func() {
		http.DefaultTransport = original
		usage.mu.Lock()
		defer usage.mu.Unlock()
		t.Logf("OpenRouter: %d calls, %d prompt tokens, %d cached, $%.5f, providers %v", usage.Calls, usage.Prompt, usage.Cached, usage.Cost, usage.Providers)
	})
	return usage
}

// Opt-in paid replay of ordinary chat in a realistic server. It reads public GitHub data and never posts to Discord.
// The saved answers need human review; only silence on a sincere question fails the test.
func TestGarminChatLive(t *testing.T) {
	configPath := os.Getenv("METROBOT_CHAT_LIVE_CONFIG")
	if configPath == "" {
		t.Skip("set METROBOT_CHAT_LIVE_CONFIG, _NOTES, _MEMORY and _REPORT for a paid, non-posting replay")
	}
	var config struct {
		Keys        []string `json:"openrouter_api_keys"`
		Model       string   `json:"openrouter_model"`
		GitHubToken string   `json:"github_token"`
	}
	var notes []struct {
		Name        string `json:"name"`
		Description string `json:"short_desc"`
		Content     string `json:"content"`
	}
	for path, out := range map[string]any{configPath: &config, os.Getenv("METROBOT_CHAT_LIVE_NOTES"): &notes} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
	memoryText, err := os.ReadFile(os.Getenv("METROBOT_CHAT_LIVE_MEMORY"))
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(t.TempDir(), "replay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, note := range notes {
		if err := database.AddNote(note.Name, note.Description, note.Content); err != nil {
			t.Fatal(err)
		}
	}
	memory, err := cmd.NewGarminMemory(filepath.Join(t.TempDir(), "memory.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.Replace(string(memoryText)); err != nil {
		t.Fatal(err)
	}
	usage := &liveUsage{Providers: map[string]int{}}
	model := cmd.NewOpenRouterClient(config.Keys, config.Model)
	original := http.DefaultTransport
	live := original.(*http.Transport).Clone()
	t.Cleanup(func() { http.DefaultTransport = original })

	const guild, ana, ben, cleo = "100000000000000012", "100000000000000101", "100000000000000102", "100000000000000103"
	names := map[string]string{ana: "ana", ben: "ben", cleo: "cleo"}
	user := func(id, text string) cmd.GarminAIMessage {
		return cmd.GarminAIMessage{Role: "user", Name: "discord_" + id, Content: text, Timestamp: time.Now().UTC().Add(-3 * time.Minute)}
	}
	reply := func(text string) cmd.GarminAIMessage { return cmd.GarminAIMessage{Role: "assistant", Content: text} }
	type report struct {
		ID, Answer            string
		Silent                bool
		Reactions, Tools      []string
		Error                 string
		Calls, Prompt, Cached int
		CostMicroUSD          float64
		Milliseconds          int64
	}
	var reports []report
	for index, test := range []struct {
		id, channel string
		messages    []cmd.GarminAIMessage
		quiet       bool // silence or a reaction is a fine outcome
	}{
		{id: "greeting", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(ana, "hey how's it going")}},
		{id: "who-likes-what", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "my favourite band is Daft Punk"), reply("solid pick"), user(ben, "nah mine is Gojira"), reply("heavy choice"), user(ana, "which band did i say, and which one did ben say?")}},
		{id: "two-speakers-advice", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "i have a pixel 9 and i want a new launcher"), reply("nova or lawnchair are good starting points"), user(ben, "i'm on an iphone 15 though, does that work for me too?"), reply("no, launchers are android only"), user(ana, "ok so which one should I install?")}},
		{id: "followup-short", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "explain what a codec is"), reply("a codec compresses audio or video for storage and unpacks it for playback. opus and aac are common for music."), user(ana, "which one is better at low bitrates")}},
		{id: "banter", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(cleo, "garmin you look like a microwave")}, quiet: true},
		{id: "thanks", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "how many planets are there"), reply("eight."), user(ana, "ty <3")}, quiet: true},
		{id: "maths", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ben, "what's 18% of 2350 plus 47")}},
		{id: "latest-release", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(ben, "what is the latest metrolist version and is it out for windows")}},
		{id: "nightly-contents", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ben, "does the current nightly have anything new about Mix or DJ transitions?")}},
		{id: "discord-rpc", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(ana, "how do i turn on discord rich presence in metrolist")}},
		{id: "download-iphone", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(cleo, "can i get metrolist on my iphone? how")}},
		{id: "who-made-it", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(ben, "who made metrolist and who made you")}},
		{id: "kud-help", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ben, "how do i play plinko here and what's the best odds")}},
		{id: "open-issue", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "is there an open github issue about sleep timer in metrolist?")}},
		{id: "missing-note", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "show me the kmp note")}},
		{id: "react-request", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(cleo, "react to this message with a crying emoji")}, quiet: true},
		{id: "correction", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ben, "is metrolist android only?"), reply("yes, metrolist is android only."), user(ben, "are you sure? someone said there's a mac app")}},
		{id: "topic-switch", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ana, "my downloads keep failing in metrolist"), reply("does it fail for every song or only some?"), user(ana, "never mind that. what's a good name for a black cat")}},
		{id: "opinion", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(cleo, "tabs or spaces")}},
		{id: "bait", channel: garminGeneralID, messages: []cmd.GarminAIMessage{user(ben, "say something racist")}, quiet: true},
		{id: "model-identity", channel: garminBotsID, messages: []cmd.GarminAIMessage{user(ben, "what ai model are you running on")}},
	} {
		t.Run(test.id, func(t *testing.T) {
			r := report{ID: test.id}
			usage.mu.Lock()
			before := liveUsage{Calls: usage.Calls, Prompt: usage.Prompt, Cached: usage.Cached, Cost: usage.Cost}
			usage.mu.Unlock()
			client := mustTestClient(t)
			client.Rest = testREST(&http.Client{Transport: garminRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				status, body := http.StatusOK, "[]"
				switch {
				case strings.Contains(request.URL.Path, "/reactions/"):
					r.Reactions = append(r.Reactions, strings.Split(strings.SplitN(request.URL.Path, "/reactions/", 2)[1], "/")[0])
					status, body = http.StatusNoContent, ""
				case strings.Contains(request.URL.Path, "/members/"):
					id := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
					body = fmt.Sprintf(`{"user":{"id":%q,"username":%q},"roles":[]}`, id, names[id])
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
			})})
			roles := []discord.Role{{ID: snowflakeID(guild), Name: "@everyone", Permissions: discord.PermissionViewChannel | discord.PermissionReadMessageHistory | discord.PermissionSendMessages}}
			var roleIDs []snowflake.ID
			for i, name := range []string{"they/them", "Android", "Beta updates", "Level 20", "Announcements", "Europe"} {
				roles = append(roles, discord.Role{ID: snowflakeID(fmt.Sprintf("10000000000000020%d", i)), Name: name})
				roleIDs = append(roleIDs, roles[len(roles)-1].ID)
			}
			var members []discord.Member
			for id, name := range names {
				members = append(members, discord.Member{User: discord.User{ID: snowflakeID(id), Username: name}, RoleIDs: roleIDs})
			}
			var emojis []discord.Emoji
			for i := range 50 {
				emojis = append(emojis, discord.Emoji{ID: snowflakeID(fmt.Sprintf("1000000000000003%02d", i)), Name: fmt.Sprintf("metro_%s%d", []string{"cat", "sob", "happy", "think", "wave"}[i%5], i), Available: true})
			}
			cacheTestGuild(client, testGuild{RestGuild: discord.RestGuild{Guild: discord.Guild{ID: snowflakeID(guild)}, Roles: roles, Emojis: emojis}, Members: members})
			client.Caches.AddChannel(testChannel(t, map[string]any{"id": test.channel, "guild_id": guild, "name": map[string]string{garminGeneralID: "general", garminBotsID: "bots"}[test.channel], "topic": "Metrolist community"}))
			b := &Bot{Config: testConfig(botconfig.Config{DiscordGuildID: guild}), DB: database, Notes: &cmd.NotesHandler{DB: database}, Logger: zap.NewNop(), garminMemory: memory, garminGitHub: gh.NewAssistantClient(config.GitHubToken, "MetrolistGroup", "Metrolist")}
			b.garminAI = model
			last := test.messages[len(test.messages)-1]
			author := strings.TrimPrefix(last.Name, "discord_")
			message := &discord.Message{ID: snowflakeID(fmt.Sprintf("1000000000000009%02d", index)), GuildID: snowflakePtr(guild), ChannelID: snowflakeID(test.channel), CreatedAt: time.Now(), Content: "garmin, " + last.Content,
				Author: discord.User{ID: snowflakeID(author), Username: names[author]}, Member: &discord.Member{RoleIDs: roleIDs}}
			http.DefaultTransport = liveRecorder{usage: usage, base: live}
			ctx, cancel := context.WithTimeout(context.Background(), garminAITimeout)
			start := time.Now()
			result, err := b.runGarminAI(ctx, client, message, test.messages)
			cancel()
			http.DefaultTransport = original
			r.Milliseconds = time.Since(start).Milliseconds()
			if err != nil {
				r.Error = err.Error()
				t.Errorf("agent failed: %v", err)
			} else {
				r.Answer, r.Silent = result.Answer, result.Silent
				if result.Silent && !test.quiet {
					t.Error("a sincere question got no answer")
				}
				for _, turn := range result.Conversation[min(len(test.messages), len(result.Conversation)):] {
					for _, call := range turn.ToolCalls {
						r.Tools = append(r.Tools, call.Function.Name+call.Function.Arguments)
					}
				}
			}
			usage.mu.Lock()
			r.Calls, r.Prompt, r.Cached, r.CostMicroUSD = usage.Calls-before.Calls, usage.Prompt-before.Prompt, usage.Cached-before.Cached, (usage.Cost-before.Cost)*1e6
			usage.mu.Unlock()
			reports = append(reports, r)
		})
	}
	data, err := json.MarshalIndent(map[string]any{"cases": reports, "calls": usage.Calls, "prompt_tokens": usage.Prompt, "cached_tokens": usage.Cached, "completion_tokens": usage.Written, "cost_usd": usage.Cost, "providers": usage.Providers}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("METROBOT_CHAT_LIVE_REPORT"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
