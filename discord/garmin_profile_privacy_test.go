package discord

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/MetrolistGroup/metrobot/config"
	"github.com/disgoorg/disgo/discord"
)

func TestGarminDiscordContextDatesTheRequestAndReply(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	previous := now.Add(-6 * time.Hour)
	message := &discord.Message{CreatedAt: now, Author: discord.User{ID: snowflakeID("56"), Username: "speaker"}, ReferencedMessage: &discord.Message{ID: snowflakeID("150"), CreatedAt: previous, Content: "earlier plan", Author: discord.User{ID: snowflakeID("57"), Username: "other"}}}
	_, data, _ := strings.Cut(garminDiscordContext(nil, nil, message, []cmd.GarminAIMessage{garminAIUserMessage(message, "what did we decide?")}), "\n")
	var context struct {
		Now   string `json:"current_utc_time"`
		Reply struct {
			Sent   string         `json:"sent"`
			Author map[string]any `json:"author"`
		} `json:"replied_to_message"`
	}
	if err := json.Unmarshal([]byte(data), &context); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse("Mon 2006-01-02 15:04", context.Now); err != nil {
		t.Fatalf("current time lacks full date: %q", context.Now)
	}
	if context.Reply.Sent != previous.Format("2006-01-02 15:04 UTC") || context.Reply.Author["username"] != "other" {
		t.Fatalf("reply = %#v", context.Reply)
	}
}

func TestGetGarminDiscordProfileUsesOnlyDiscordData(t *testing.T) {
	const targetID = "123456789012345678"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/members/"):
			_, _ = w.Write([]byte(`{"user":{"id":"123456789012345678","username":"target","global_name":"Global Name"},"nick":"Server Name","roles":["100000000000000036"]}`))
		case strings.HasSuffix(r.URL.Path, "/roles"):
			_, _ = w.Write([]byte(`[{"id":"100000000000000036","name":"she/her"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	session, err := newTestClient(t)

	if err != nil {
		t.Fatal(err)
	}
	session.Rest = testREST(server.Client())
	session.Rest.HTTPClient().Transport = rewriteDiscordTransport{base: session.Rest.HTTPClient().Transport, target: server.URL}
	bot := &Bot{Config: testConfig(config.Config{DiscordGuildID: "100000000000000012"})}

	profile, err := bot.getGarminDiscordProfile(session, targetID)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"target", "Server Name", "she/her", "server roles", `"bio":null`} {
		if !strings.Contains(profile, expected) {
			t.Errorf("Discord profile missing %q: %s", expected, profile)
		}
	}
	for _, removed := range []string{"Global Name", "global_name", "remembered_info", "user-saved", "personalization"} {
		if strings.Contains(profile, removed) {
			t.Errorf("Discord profile contains removed field %q: %s", removed, profile)
		}
	}
}
