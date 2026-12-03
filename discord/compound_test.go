package discord

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MetrolistGroup/metrobot/config"
	"github.com/MetrolistGroup/metrobot/db"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"go.uber.org/zap"
)

func TestCompoundSigmaCommands(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.SetGSMArenaCache("wolfram:191cm to feet and inches", []byte("6 feet 3.2 inches")); err != nil {
		t.Fatal(err)
	}
	if err := database.SetGSMArenaCache(currencyCacheKey, []byte(testCurrencyRates)); err != nil {
		t.Fatal(err)
	}

	var replies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v10/channels/5/messages" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var message discord.MessageCreate
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			t.Error(err)
		}
		if message.MessageReference == nil || message.MessageReference.MessageID == nil || *message.MessageReference.MessageID != 23 {
			t.Errorf("reply lost original message reference: %+v", message.MessageReference)
		}
		if message.AllowedMentions == nil || len(message.AllowedMentions.Parse) != 0 || len(message.AllowedMentions.Users) != 0 || len(message.AllowedMentions.Roles) != 0 || message.AllowedMentions.RepliedUser {
			t.Errorf("reply allows mentions: %+v", message.AllowedMentions)
		}
		replies = append(replies, message.Content)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"42","channel_id":"5"}`)
	}))
	defer server.Close()
	client := mustTestClient(t)
	client.Rest = testREST(server.Client())
	client.Rest.HTTPClient().Transport = rewriteDiscordTransport{base: client.Rest.HTTPClient().Transport, target: server.URL}
	b := &Bot{DB: database, Config: testConfig(config.Config{DiscordGuildID: "12", WolframAppIDs: []string{"unused"}}), Logger: zap.NewNop()}

	for _, test := range []struct {
		name, content string
		want          []string
	}{
		{"height example", "im actually pretty tall {{>>wa 191cm to feet and inches}} so i am defo not 3ft tall", []string{"6 feet 3.2 inches"}},
		{"multiple blocks", "first {{>>wa 2+2}} then {{>>wa 3+5}} done", []string{"4", "8"}},
		{"whitespace", "before {{ \n >>WA 2+2 \n }} after", []string{"4"}},
		{"unknown block", "{{>>unknown}} then {{>>wa 2+2}}", []string{"4"}},
		{"incomplete trailing block", "{{>>wa 2+2}} and {{>>wa 3+5", []string{"4"}},
		{"another command", "a reminder {{>>rmme}} please", []string{"Usage: `>>rmme <when> [text]` (e.g. `>>rmme 45m pizza out`, `>>rmme 1h30m call mom`, `>>rmme 2d`)"}},
		{"standalone unchanged", ">>wa 2+2", []string{"4"}},
		{"debt leaderboard", ">>dlb", []string{"**Debt leaderboard**\nNobody has any unpaid Kud debt.\n"}},
		{"inline debt leaderboard", "the debt list {{ >>DLB }}", []string{"**Debt leaderboard**\nNobody has any unpaid Kud debt.\n"}},
		{"currency in prose", "I got it for {{40pln}}!", []string{"40 PLN ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"currency whitespace and case", "before {{ \n 40 PlN \n }} after", []string{"40 PLN ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"decimal comma", "{{12,50gbp}}", []string{"12.5 GBP ≈ 15.62 USD · 14.38 EUR\n-# Daily rates · 2026-12-02"}},
		{"USD source", "{{40usd}}", []string{"40 USD ≈ 40.00 USD · 36.80 EUR\n-# Daily rates · 2026-12-02"}},
		{"EUR source", "{{9.2eur}}", []string{"9.2 EUR ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"JPY source", "{{1500jpy}}", []string{"1500 JPY ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"KWD source", "{{3kwd}}", []string{"3 KWD ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"crypto", "{{.0002btc}}", []string{"0.0002 BTC ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"longer currency code", "{{10usdt}}", []string{"10 USDT ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"numeric currency code", "{{40 1inch}}", []string{"40 1INCH ≈ 20.00 USD · 18.40 EUR\n-# Daily rates · 2026-12-02"}},
		{"negative amount", "{{-40pln}}", []string{"-40 PLN ≈ -10.00 USD · -9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"zero amount", "{{0pln}}", []string{"0 PLN ≈ 0.00 USD · 0.00 EUR\n-# Daily rates · 2026-12-02"}},
		{"currency and command order", "{{>>wa 2+2}} then {{40pln}} then {{>>wa 3+5}} and {{8gbp}}", []string{"4", "40 PLN ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02", "8", "8 GBP ≈ 10.00 USD · 9.20 EUR\n-# Daily rates · 2026-12-02"}},
		{"unknown currency", "{{40xyz}}", []string{"Unknown or unsupported currency code: XYZ."}},
		{"amount overflow", "{{" + strings.Repeat("9", 400) + "usd}}", []string{"That amount is too large to convert."}},
		{"conversion overflow", "{{" + strings.Repeat("9", 308) + "btc}}", []string{"That amount is too large to convert."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			replies = nil
			message := &discord.Message{ID: 23, ChannelID: 5, GuildID: ptr(snowflake.ID(12)), Author: discord.User{ID: 56}, Content: test.content}
			b.onMessageCreate(client, message)
			if !slices.Equal(replies, test.want) {
				t.Errorf("replies = %q, want %q", replies, test.want)
			}
			if message.Content != test.content {
				t.Errorf("original message changed to %q", message.Content)
			}
		})
	}
}

func TestCompoundSigmaCommandsIgnoreNonCommands(t *testing.T) {
	for _, content := range []string{
		"ordinary text", "a bare >>wa 2+2 in prose", "{{}}", "{{not a command}}",
		"{{>>unknown}}", "{{>>wa 2+2}", "{>>wa 2+2}}", "{{>>wa 2+2",
		"40pln", "{{40}}", "{{40pln", "{{40..2pln}}", "{{40,00,00pln}}", "{{NaNusd}}", "{{Infusd}}",
	} {
		if testBot().handleCompoundSigmaCommands(nil, &discord.Message{}, content) {
			t.Errorf("handled non-command %q", content)
		}
	}
}
