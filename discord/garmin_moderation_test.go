package discord

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/discord"
)

func TestGarminSlurDoesNotAutomaticallyWarn(t *testing.T) {
	b, client, sent := newSupportDecisionTestBot(t)
	b.Warn = &cmd.WarnHandler{DB: b.DB}
	seen := make(chan cmd.GarminAIRequest, 1)
	b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
		seen <- request
		return garminHistoryTestCall("do_not_respond", `{}`), nil
	})
	m := supportTestMessage(20)
	m.Content = "garmin, stupid r3tard"
	b.onMessageCreate(client, m)
	select {
	case request := <-seen:
		if !strings.Contains(request.SystemPrompt, garminModerationInstructions) || !garminToolAvailable(request.Tools, "warn_user") {
			t.Fatal("AI did not receive discretionary moderation instructions and action")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slur was intercepted before the AI could decide how to respond")
	}
	count, err := b.DB.GetWarningCount("discord", m.Author.ID.String())
	if err != nil || count != 0 || sent.count() != 0 {
		t.Fatalf("isolated slur caused a warning: count=%d sent=%d err=%v", count, sent.count(), err)
	}
}

func TestGarminWarningAction(t *testing.T) {
	for _, test := range []struct {
		name, reason string
		roles        []string
		deleted      bool
		ambient      bool
		noPermission bool
		crowd        bool
		wantWarn     bool
	}{
		{name: "discretionary warning", reason: "Repeated abusive disruption", wantWarn: true},
		{name: "crowd control", reason: "Repeated abuse", crowd: true},
		{name: "administrator", reason: "Repeated abusive disruption", roles: []string{testAdminRoleID}},
		{name: "higher role", reason: "Repeated abusive disruption", roles: []string{testHighRoleID}},
		{name: "missing bot permission", reason: "Repeated abusive disruption", noPermission: true},
		{name: "deleted message", reason: "Repeated abusive disruption", deleted: true},
		{name: "expired ambient request", reason: "Repeated abusive disruption", ambient: true},
		{name: "missing reason"},
		{name: "oversized reason", reason: strings.Repeat("a", 513)},
	} {
		t.Run(test.name, func(t *testing.T) {
			b, client, _ := newSupportDecisionTestBot(t)
			scheduler := &heldTimeouts{}
			b.Warn = &cmd.WarnHandler{DB: b.DB, Moderation: &cmd.ModerationHandler{DB: b.DB, Scheduler: scheduler}}
			authority := testModerationAuthority()
			if test.roles != nil {
				authority.members["56"] = test.roles
			}
			if test.noPermission {
				authority.members[testBotUserID] = []string{testPlainRoleID}
			}
			var roles []discord.Role
			for _, role := range authority.roles {
				roles = append(roles, discord.Role{ID: snowflakeID(role.id), Permissions: role.permissions, Position: role.position})
			}
			cacheTestGuild(client, testGuild{RestGuild: discord.RestGuild{Guild: discord.Guild{ID: 12, OwnerID: 99}, Roles: roles}})
			client.Caches.SetSelfUser(discord.OAuth2User{User: discord.User{ID: snowflakeID(testBotUserID)}})
			client.Caches.AddChannel(testChannel(t, map[string]any{"id": "5", "guild_id": "12", "name": "chat"}))
			var until time.Time
			var notice string
			client.Rest = testREST(&http.Client{Transport: garminRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if response, ok := authority.response(r); ok {
					return response, nil
				}
				body := `{"id":"600","channel_id":"5"}`
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v10/channels/5":
					body = `{"id":"5","guild_id":"12","type":0,"name":"chat"}`
				case "PATCH /api/v10/guilds/12/members/56":
					var payload struct {
						Until time.Time `json:"communication_disabled_until"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Error(err)
					}
					until = payload.Until
				case "POST /api/v10/channels/5/messages":
					var payload discord.MessageCreate
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Error(err)
					}
					notice = payload.Content
					if payload.AllowedMentions == nil || len(payload.AllowedMentions.Parse) != 0 || len(payload.AllowedMentions.Users) != 0 {
						t.Error("warning notice can ping users")
					}
				case "POST /api/v10/users/@me/channels", "POST /api/v10/channels/600/messages":
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})})
			m := &discord.Message{ID: 100, ChannelID: 5, GuildID: snowflakePtr("12"), Author: discord.User{ID: 56}, Content: "garmin, repeated disruptive abuse"}
			if test.crowd {
				b.crowds.Store("5", &crowdSession{})
				if garminToolAvailable(b.garminToolsForRequest(client, m, nil, false), "warn_user") {
					t.Fatal("warn tool available in crowd mode")
				}
			}
			if test.deleted {
				b.cancelDeletedGarminMessage(m.ChannelID.String(), m.ID.String())
			}
			call := cmd.GarminAIToolCall{ID: "warn", Function: cmd.GarminAIFunctionCall{Name: "warn_user", Arguments: mustJSON(map[string]string{"reason": test.reason, "user_id": "99"})}}
			var ambientToken uint64
			if test.ambient {
				ambientToken = 1
			}
			var handled bool
			var err error
			if test.wantWarn {
				b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
					if !garminToolAvailable(request.Tools, "warn_user") || !strings.Contains(request.SystemPrompt, garminModerationInstructions) {
						t.Fatal("moderation action or policy is unavailable")
					}
					return &cmd.GarminAICompletion{Message: cmd.GarminAIMessage{ToolCalls: []cmd.GarminAIToolCall{call, call}}}, nil
				})
				var result *garminAIResult
				result, err = b.runGarminAI(context.Background(), client, m, []cmd.GarminAIMessage{{Role: "user", Content: m.Content}})
				handled = result != nil && result.Silent && result.Interacted
			} else {
				_, handled, err = b.handleGarminAIMessageActionIfVisible(client, m, call, ambientToken)
			}
			count, countErr := b.DB.GetWarningCount("discord", "56")
			if countErr != nil {
				t.Fatal(countErr)
			}
			if test.wantWarn {
				if err != nil || !handled || count != 1 || len(scheduler.callbacks) != 1 || time.Until(until) < 14*time.Minute || time.Until(until) > 15*time.Minute || !strings.Contains(notice, "15m") {
					t.Fatalf("warning failed: handled=%v count=%d timeout=%v notice=%q err=%v", handled, count, until, notice, err)
				}
				warnings, _ := b.DB.GetWarnings("discord", "56")
				if len(warnings) != 1 || warnings[0].WarnedBy != testBotUserID {
					t.Fatalf("warning was not attributed to the bot: %+v", warnings)
				}
			} else if handled || count != 0 || !until.IsZero() || notice != "" {
				t.Fatalf("protected or invalid request caused a warning: handled=%v count=%d timeout=%v notice=%q err=%v", handled, count, until, notice, err)
			}
			otherCount, _ := b.DB.GetWarningCount("discord", "99")
			if otherCount != 0 {
				t.Fatal("model-supplied user_id redirected the warning")
			}
		})
	}
}
