package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	_ "image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

func TestQuoteUsesServerDisplayNames(t *testing.T) {
	session, err := newTestClient(t)

	if err != nil {
		t.Fatal(err)
	}
	cacheTestGuild(session, discord.GatewayGuild{RestGuild: discord.RestGuild{Guild: discord.Guild{ID: snowflakeID("100000000000000012")}}})

	author := &discord.User{ID: snowflakeID("123456789012345678"), Username: "author-account", GlobalName: ptr("Author Global")}
	mentioned := &discord.User{ID: snowflakeID("234567890123456789"), Username: "mentioned-account", GlobalName: ptr("Mention Global")}
	replied := &discord.User{ID: snowflakeID("345678901234567890"), Username: "replied-account", GlobalName: ptr("Replied Global")}
	for _, member := range []*discord.Member{{GuildID: snowflakeID("100000000000000012"), Nick: ptr("Author Server"), User: *author}, {GuildID: snowflakeID("100000000000000012"), Nick: ptr("Mention Server"), User: *mentioned}, {GuildID: snowflakeID("100000000000000012"), Nick: ptr("Replied Server"), User: *replied}} {
		session.Caches.AddMember(*member)

	}
	message := &discord.Message{
		GuildID: snowflakePtr("100000000000000012"), Author: *author, Mentions: []discord.User{*mentioned},
		Content: "hello <@234567890123456789> and <@!234567890123456789>", MessageReference: &discord.MessageReference{MessageID: snowflakePtr("100000000000000038")},
		ReferencedMessage: &discord.Message{ID: snowflakeID("100000000000000038"), Author: *replied},
	}

	if name, _ := quoteAuthor(session, message); name != "Author Server" {
		t.Fatalf("quote author = %q", name)
	}
	if got := resolveQuoteMentions(session, message, message.Content); got != "hello @Mention Server and @Mention Server" {
		t.Fatalf("quote text = %q", got)
	}
	if got := quoteReplyName(session, message); got != "@Replied Server" {
		t.Fatalf("quote reply name = %q", got)
	}

	outsider := &discord.User{ID: snowflakeID("456789012345678901"), Username: "account-name", GlobalName: ptr("Global Name")}
	name, _ := quoteAuthor(session, &discord.Message{GuildID: snowflakePtr("100000000000000012"), Author: *outsider})
	if name != "account-name" {
		t.Fatalf("quote fallback author = %q", name)
	}
}

func TestQuoteMarkdownStylesAndNewlines(t *testing.T) {
	spans := parseQuoteMarkdown("**bold** and *italic*\n\n__under__ `code` ~~gone~~ [site](https://example.com) ||hidden `secret`||")
	var plain strings.Builder
	styles := make(map[string]quoteTextStyle)
	for _, span := range spans {
		plain.WriteString(span.text)
		styles[span.text] |= span.style
	}
	if got := plain.String(); got != "bold and italic\n\nunder code gone site hidden secret" {
		t.Fatalf("rendered markdown text = %q", got)
	}
	for text, style := range map[string]quoteTextStyle{
		"bold": quoteBold, "italic": quoteItalic, "under": quoteUnderline,
		"code": quoteCode, "gone": quoteStrike, "site": quoteLink | quoteUnderline,
		"hidden ": quoteSpoiler, "secret": quoteCode | quoteSpoiler,
	} {
		if styles[text]&style != style {
			t.Errorf("style for %q = %08b, want %08b", text, styles[text], style)
		}
	}

	faces, err := newQuoteFaceSet(32)
	if err != nil {
		t.Fatal(err)
	}
	defer faces.Close()
	lines := wrapQuoteText(faces, parseQuoteMarkdown("first\n\nsecond"), quoteTextWidth)
	if len(lines) != 3 || len(lines[1]) != 0 {
		t.Fatalf("explicit newlines produced %#v", lines)
	}
}

func TestQuoteMessageCommandClipsSelectedMessage(t *testing.T) {
	deferred, clipped := false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/interactions/100000000000000017/token/callback"):
			deferred = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && (strings.Contains(r.URL.Path, "/embed/avatars/") || strings.Contains(r.URL.Path, "/guilds/100000000000000012/members/")):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/webhooks/100000000000000001/token/messages/@original"):
			clipped = strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"100000000000000037"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	session, err := newTestClient(t)

	if err != nil {
		t.Fatal(err)
	}
	session.Rest = testREST(server.Client())
	session.Rest.HTTPClient().Transport = rewriteDiscordTransport{base: session.Rest.HTTPClient().Transport, target: server.URL}
	bot := &Bot{Logger: zap.NewNop()}
	interaction := testCommandInteraction(t, session, `{
		"id":"100000000000000017","application_id":"100000000000000001","token":"token","type":2,
		"guild_id":"100000000000000012","channel":{"id":"100000000000000005","type":0},
		"data":{"name":"Clip","type":3,"target_id":"100000000000000045","resolved":{"messages":{
			"100000000000000045":{"id":"100000000000000045","content":"selected message","author":{"id":"123456789012345678","username":"author"}}
		}}}
	}`)
	bot.handleQuoteInteraction(session, interaction)

	if !deferred || !clipped {
		t.Fatalf("message command deferred=%v, clipped selected message=%v", deferred, clipped)
	}
}

func TestQuoteTriggersAndImageOutput(t *testing.T) {
	for _, trigger := range []string{"ogc", " OGC ", "garmin clip that", "garmin clip this", "ok garmin video speichern", "garmin quote", "garmin quote this", " Garmin quote this ", "Garmin paperclip that", "garmin 📎 dat"} {
		if !isQuoteTrigger(trigger) {
			t.Errorf("isQuoteTrigger(%q) = false", trigger)
		}
	}
	for _, other := range []string{"ogc now", "quote", "garmin clip these"} {
		if isQuoteTrigger(other) {
			t.Errorf("isQuoteTrigger(%q) = true", other)
		}
	}

	avatar := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			avatar.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 90, A: 255})
		}
	}
	data, err := renderQuote(strings.Repeat("a quoted message ", 80), "Quote Author", "@Original Author", avatar)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" || cfg.Width != quoteWidth || cfg.Height != quoteHeight {
		t.Fatalf("quote image = %s %dx%d", format, cfg.Width, cfg.Height)
	}
}

func TestGarminQuoteAction(t *testing.T) {
	for _, test := range []struct {
		name, args, wantID, clipPrompt                                                           string
		reply, deleted, reset, ambient, expired, missing, empty, sendFailure, noHistory, clarify bool
	}{
		{name: "current message without a quote request", args: `{}`, wantID: "1000"},
		{name: "replied message", args: `{}`, reply: true, wantID: "999"},
		{name: "selected bot message", args: `{"message_id":"998"}`, wantID: "998"},
		{name: "explicit target overrides reply", args: `{"message_id":"998"}`, reply: true, wantID: "998"},
		{name: "active ambient conversation", args: `{}`, ambient: true, wantID: "1000"},
		{name: "direct paperclip reply", clipPrompt: "📎 dat", reply: true, wantID: "999"},
		{name: "follow prior paperclip reply", clipPrompt: "paperclip that", args: `{"message_id":"990"}`, wantID: "990"},
		{name: "select specific history message", clipPrompt: "clip the one about spoilers", args: `{"message_id":"997"}`, wantID: "997"},
		{name: "select earlier assistant turn", clipPrompt: "quote your first answer", args: `{"message_id":"901"}`, wantID: "901"},
		{name: "missing clip target", clipPrompt: "clip that", args: `{}`, clarify: true},
		{name: "explicit self clip", clipPrompt: "📎 dat", args: `{"message_id":"1000"}`, clarify: true},
		{name: "invented clip target", clipPrompt: "can you clip that", args: `{"message_id":"800"}`, clarify: true},
		{name: "invalid ID", args: `{"message_id":"bogus"}`},
		{name: "invalid arguments", args: `{`},
		{name: "deleted target", args: `{"message_id":"999"}`, deleted: true},
		{name: "target before reset", args: `{"message_id":"999"}`, reset: true},
		{name: "expired ambient request", args: `{}`, expired: true},
		{name: "missing message", args: `{"message_id":"999"}`, missing: true},
		{name: "missing history permission", args: `{"message_id":"999"}`, noHistory: true},
		{name: "message without text", args: `{"message_id":"999"}`, empty: true},
		{name: "upload failure", args: `{}`, sendFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			message := garminHistoryTestMessage()
			message.Content = "garmin, that's hilarious"
			prompt := "that's hilarious"
			if test.reply {
				message.MessageReference = &discord.MessageReference{MessageID: snowflakePtr("999")}
			}
			b := lifecycleBot(nil)
			if test.clipPrompt != "" {
				prompt = test.clipPrompt
				message.Content = "Garmin " + prompt
				previous := *message
				previous.ID = snowflakeID("900")
				b.rememberGarminAIContext("901", &previous, []cmd.GarminAIMessage{
					garminAIUserMessage(&previous, "a question"), {Role: "assistant", Content: "my first answer"},
				})
			}
			if test.deleted {
				b.garminDeletedMessages = map[string]time.Time{message.ChannelID.String() + "\x00999": time.Now().Add(time.Hour)}
			}
			if test.reset {
				b.garminContextCutoffs = map[string]string{message.ChannelID.String(): "999"}
			}
			if test.ambient {
				seedGarminAmbientExchange(b, message, "that was funny.")
				message.ID = snowflakeID("1000")
				message.Content = "can you explain that"
				prompt = message.Content
				b.garminAIAmbientBusy = map[string]uint64{garminAIUserContextKey(message): 1}
			}
			uploaded := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/typing"):
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/members/"+message.Author.ID.String()):
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"user": message.Author, "roles": []string{}})
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages"):
					if test.clipPrompt == "" || r.URL.Query().Get("before") != "1000" {
						t.Errorf("unexpected history request: %s", r.URL)
					}
					history := garminHistoryTestMessages(3, "other chatter")
					history[1]["content"] = "garmin 📎 dat"
					history[1]["message_reference"] = map[string]string{"message_id": "990"}
					history[2]["content"] = "no spoilers"
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(history)
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages/"):
					if test.missing {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					content := "a message from another author"
					if test.empty {
						content = ""
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"id": r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:], "channel_id": message.ChannelID.String(), "content": content,
						"author": map[string]any{"id": "123456789012345678", "username": "another-bot", "bot": true},
					})
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/channels/"+message.ChannelID.String()+"/messages"):
					if test.sendFailure {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					if err := r.ParseMultipartForm(4 << 20); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					defer r.MultipartForm.RemoveAll()
					var payload discord.MessageCreate
					if err := json.Unmarshal([]byte(r.FormValue("payload_json")), &payload); err != nil {
						t.Error(err)
					}
					file, header, err := r.FormFile("files[0]")
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					defer file.Close()
					cfg, format, err := image.DecodeConfig(file)
					if err != nil || format != "png" || cfg.Width != quoteWidth || cfg.Height != quoteHeight || header.Filename != "quote.png" {
						t.Errorf("invalid quote upload: %s %dx%d, err=%v", format, cfg.Width, cfg.Height, err)
					}
					if payload.Content != "" || payload.AllowedMentions == nil || payload.AllowedMentions.RepliedUser {
						t.Errorf("unexpected quote text or mentions: %+v", payload)
					}
					uploaded <- snowflakeString(payload.MessageReference.MessageID)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"1001"}`))
				case r.Method == http.MethodGet && (strings.Contains(r.URL.Path, "/avatars/") || strings.Contains(r.URL.Path, "/members/")):
					w.WriteHeader(http.StatusNotFound)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			session := mustTestClient(t)
			permissions := discord.PermissionViewChannel | discord.PermissionReadMessageHistory
			if test.noHistory {
				permissions = discord.PermissionViewChannel
			}
			cacheTestGuild(session, discord.GatewayGuild{RestGuild: discord.RestGuild{
				Guild: discord.Guild{ID: *message.GuildID},
				Roles: []discord.Role{{ID: *message.GuildID, Name: "@everyone", Permissions: permissions}},
			}})
			session.Caches.AddChannel(testChannel(t, map[string]any{"id": message.ChannelID.String(), "guild_id": message.GuildID.String(), "name": "chat"}))
			session.Rest = testREST(server.Client())
			session.Rest.HTTPClient().Transport = rewriteDiscordTransport{base: session.Rest.HTTPClient().Transport, target: server.URL}
			calls := 0
			b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
				calls++
				if !garminToolAvailable(request.Tools, "quote_message") || !strings.Contains(request.Context, `"message_id":"1000"`) {
					t.Fatal("quote action or current message ID is missing")
				}
				if test.clipPrompt != "" {
					last := request.Messages[len(request.Messages)-1]
					if len(request.Tools) != 2 || last.Role != "tool" || !strings.Contains(last.Content, `"reply_to_message_id":"990"`) || !strings.Contains(last.Content, "no spoilers") || !strings.Contains(request.Context, `"tracked_message_ids":{"0":"900","1":"901"}`) {
						t.Fatalf("missing clip context: %s, %s", request.Context, last.Content)
					}
				}
				return garminHistoryTestCall("quote_message", test.args), nil
			})
			if isQuoteTrigger(message.Content) && test.wantID != "" {
				b.handleQuoteReply(session, message)
				if (calls == 0) != test.reply || len(uploaded) != 1 || <-uploaded != test.wantID {
					t.Fatalf("wrong clip delivery for %q, model calls = %d", message.Content, calls)
				}
				return
			}
			var result *garminAIResult
			var err error
			if test.expired {
				visible, handled, actionErr := b.handleGarminAIMessageActionIfVisible(session, message, garminHistoryTestCall("quote_message", test.args).Message.ToolCalls[0], 1)
				if visible || handled || actionErr != nil {
					t.Fatalf("expired action visible=%v handled=%v error=%v", visible, handled, actionErr)
				}
			} else {
				var ambientToken uint64
				if test.ambient {
					ambientToken = 1
				}
				result, err = b.runGarminAIWithMode(context.Background(), session, message, b.garminAITriggeredConversation(message, prompt), test.ambient, ambientToken)
				if calls != 1 {
					t.Fatalf("model calls = %d, want 1", calls)
				}
			}
			if test.clarify {
				if err != nil || result == nil || result.Silent || result.Interacted || !strings.Contains(result.Answer, "which message") {
					t.Fatalf("expected clarification, got %+v err=%v", result, err)
				}
			} else if test.wantID != "" {
				wantCalls := 1
				if test.clipPrompt != "" {
					wantCalls++
				}
				if err != nil || result == nil || !result.Silent || !result.Interacted || result.ToolCalls != wantCalls {
					t.Fatalf("quote action result=%+v err=%v", result, err)
				}
				select {
				case got := <-uploaded:
					if got != test.wantID {
						t.Fatalf("quoted message = %s, want %s", got, test.wantID)
					}
				default:
					t.Fatal("quote was not uploaded")
				}
			} else if !test.expired && err == nil {
				t.Fatal("invalid quote action succeeded")
			}
			if len(uploaded) != 0 {
				t.Fatal("unexpected quote upload")
			}
		})
	}
}
