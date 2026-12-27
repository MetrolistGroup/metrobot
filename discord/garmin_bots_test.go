package discord

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

const (
	garminTestBridgeChannelID = "1586361027249963079"
	garminTestSelfID          = snowflake.ID(900)
)

func newGarminBridgeTestBot(t *testing.T) (*Bot, *bot.Client, chan cmd.GarminAIRequest) {
	t.Helper()
	b, client, _ := newSupportDecisionTestBot(t)
	client.Caches.SetSelfUser(discord.OAuth2User{User: discord.User{ID: garminTestSelfID}})
	b.Config.Discord.AI.BotTriggerChannelIDs = []string{garminTestBridgeChannelID}
	b.Warn = &cmd.WarnHandler{DB: b.DB}
	requests := make(chan cmd.GarminAIRequest, 4)
	b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
		requests <- request
		return &cmd.GarminAICompletion{Message: cmd.GarminAIMessage{Content: "use a cauldron."}}, nil
	})
	return b, client, requests
}

func garminBridgeMessage(id int, player, content string) *discord.Message {
	m := supportTestMessage(id)
	m.ChannelID, m.Content = snowflakeID(garminTestBridgeChannelID), content
	m.WebhookID = ptr(snowflake.ID(700))
	m.Author = discord.User{ID: 700, Username: player, Bot: true}
	return m
}

func nextGarminRequest(t *testing.T, requests chan cmd.GarminAIRequest) cmd.GarminAIRequest {
	t.Helper()
	select {
	case request := <-requests:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("message did not reach the AI")
		return cmd.GarminAIRequest{}
	}
}

func TestGarminAnswersBotsAndWebhooksInConfiguredChannel(t *testing.T) {
	for name, change := range map[string]func(*discord.Message){
		"webhook": func(*discord.Message) {},
		"bot":     func(m *discord.Message) { m.WebhookID, m.Author.ID = nil, 701 },
		"mention": func(m *discord.Message) { m.Content = "<@900> how do i farm lava" },
	} {
		t.Run(name, func(t *testing.T) {
			b, client, requests := newGarminBridgeTestBot(t)
			m := garminBridgeMessage(20, "steve", "garmin remember how i farm lava")
			// A managing role must not let a bot's text change shared memory.
			m.Member = &discord.Member{RoleIDs: []snowflake.ID{snowflakeID(garminTestManagerRoleID)}}
			client.Caches.AddRole(discord.Role{ID: snowflakeID(garminTestManagerRoleID), GuildID: 12, Permissions: discord.PermissionManageGuild})
			change(m)
			b.onMessageCreate(client, m)
			request := nextGarminRequest(t, requests)
			for _, tool := range []string{"remember", "warn_user"} {
				if garminToolAvailable(request.Tools, tool) {
					t.Errorf("automated author was offered %s", tool)
				}
			}
			if b.garminCanManageMemory(client, m) {
				t.Error("automated author can manage shared memory")
			}
		})
	}
}

func TestGarminIgnoresOtherAutomatedMessages(t *testing.T) {
	for name, change := range map[string]func(*discord.Message){
		"other channel": func(m *discord.Message) { m.ChannelID = snowflakeID(garminBotsID) },
		"other server":  func(m *discord.Message) { m.GuildID = snowflakePtr("13") },
		"own message":   func(m *discord.Message) { m.WebhookID, m.Author.ID = nil, garminTestSelfID },
		"no wake word":  func(m *discord.Message) { m.Content = "i just need diorite" },
		"note":          func(m *discord.Message) { m.Content = ".nightly" },
		"nightly":       func(m *discord.Message) { m.Content = "how to get nightly" },
		"moderation":    func(m *discord.Message) { m.Content = "ok garmin ban <@42> spam" },
		"bare reply": func(m *discord.Message) {
			m.Content = "thanks"
			m.ReferencedMessage = &discord.Message{ID: 10, ChannelID: m.ChannelID, Author: discord.User{ID: garminTestSelfID, Bot: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, client, requests := newGarminBridgeTestBot(t)
			sent := make(chan struct{}, 1)
			client.Rest.HTTPClient().Transport = garminRoundTripFunc(func(*http.Request) (*http.Response, error) {
				select {
				case sent <- struct{}{}:
				default:
				}
				return nil, errors.New("unexpected request")
			})
			m := garminBridgeMessage(20, "steve", "garmin how do i farm lava")
			change(m)
			b.onMessageCreate(client, m)
			select {
			case <-requests:
				t.Fatal("message reached the AI")
			case <-sent:
				t.Fatal("message caused a Discord request")
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

func TestGarminKeepsBridgedPlayersApart(t *testing.T) {
	b, client, requests := newGarminBridgeTestBot(t)
	ask := func(id int, player, content string) cmd.GarminAIRequest {
		t.Helper()
		m := garminBridgeMessage(id, player, content)
		b.handleGarminAI(client, m, b.garminAITriggeredConversation(m, content))
		return nextGarminRequest(t, requests)
	}
	started := time.Now()
	ask(20, "steve", "how do i farm lava")
	other := ask(2000, "alex", "where is diorite")
	if time.Since(started) >= time.Second {
		t.Error("one player's cooldown delayed another")
	}
	if text := garminRequestText(other); strings.Contains(text, "lava") || !strings.Contains(text, "[alex") {
		t.Fatalf("player conversations were mixed: %s", text)
	}
	delete(b.garminAILastUsed, garminAIAuthorKey(garminBridgeMessage(3000, "steve", "")))
	if text := garminRequestText(ask(3000, "steve", "and how fast")); !strings.Contains(text, "lava") || !strings.Contains(text, "[steve") {
		t.Fatalf("player lost their own conversation: %s", text)
	}
}

func garminRequestText(request cmd.GarminAIRequest) string {
	var text strings.Builder
	for _, message := range request.Messages {
		text.WriteString(message.Content + "\n")
	}
	return text.String()
}
