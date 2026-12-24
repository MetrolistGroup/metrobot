package telegram

import (
	"errors"
	"net/http"
	"path"
	"strings"
	"testing"
)

func TestTelegramDBanRevokesMessagesWithNativeBan(t *testing.T) {
	bot, group := newPermissionBot(t, map[int64]string{10: creator, 20: member})
	client := bot.API.Client
	banCalls := 0
	bot.API.Client = telegramNoteHTTPFunc(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "banChatMember" {
			banCalls++
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.FormValue("revoke_messages") != "true" || r.FormValue("user_id") != "20" {
				t.Errorf("ban did not request message deletion for the target")
			}
		}
		return client.Do(r)
	})
	if _, _, err := bot.Moderation.DBan(bot.newBanner(), "10", "20", "spam"); err != nil {
		t.Fatal(err)
	}
	if banCalls != 1 || group.count("banChatMember") != 1 {
		t.Fatalf("native ban calls = %d, want 1", banCalls)
	}
}

func TestTransportErrorsNeverExposeBotToken(t *testing.T) {
	bot, _ := newPermissionBot(t, nil)
	bot.API.Token = "SECRET"
	bot.API.Client = tokenSafeClient{&http.Client{Transport: failingTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection reset")
	})}}
	_, err := bot.newBanner().GetUsername("20")
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("transport error = %v", err)
	}
}

type failingTransport func(*http.Request) (*http.Response, error)

func (f failingTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
