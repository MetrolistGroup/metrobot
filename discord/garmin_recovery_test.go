package discord

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/discord"
)

func TestGarminFailedActionsStillGetAnAnswer(t *testing.T) {
	for _, test := range []struct {
		name, tool, args string
		failures         int
	}{
		{"reaction", "react_to_message", `{"emoji":"not an emoji"}`, 1},
		{"lookup", "calculate_math", `{"expression":"2 +"}`, 1},
		{"repeated lookup", "calculate_math", `{"expression":"2 +"}`, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := lifecycleMessage("102")
			m.Content = "garmin, that was funny"
			b := lifecycleBot(nil)
			calls := 0
			b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
				calls++
				if calls <= test.failures {
					return garminHistoryTestCall(test.tool, test.args), nil
				}
				last := request.Messages[len(request.Messages)-1]
				if last.Role != "tool" || !strings.Contains(last.Content, "error") {
					t.Errorf("the model did not see the failure: %#v", last)
				}
				if test.failures > 1 && len(request.Tools) != 0 {
					t.Error("tools stayed available after two failures")
				}
				if test.tool != "react_to_message" && !strings.Contains(request.Reminder, garminToolFailureNote) {
					t.Errorf("reminder = %q", request.Reminder)
				}
				return &cmd.GarminAICompletion{Message: cmd.GarminAIMessage{Content: "glad you liked it."}}, nil
			})
			s := mustTestClient(t)
			s.Rest = testREST(&http.Client{Transport: garminRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				body := "[]"
				if strings.HasSuffix(request.URL.Path, "/channels/5") {
					body = `{"id":"5","type":0,"guild_id":"12"}`
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
			})})
			result, err := b.runGarminAI(context.Background(), s, m, []cmd.GarminAIMessage{{Role: "user", Content: "that was funny"}})
			if err != nil || result.Silent || result.Answer != "glad you liked it." || calls != test.failures+1 {
				t.Fatalf("result = %#v, %v after %d calls", result, err, calls)
			}
		})
	}
}

func TestGarminToolFailureSilenceIsLimited(t *testing.T) {
	for name, silent := range map[string]bool{"read_channel_history": true, "read_community_channel": true, "search_web": true, "remember": true, "get_metrolist_changes": false, "get_note": false, "calculate_math": false} {
		if garminToolFailureEndsReply(name) != silent {
			t.Errorf("%s ends the reply = %v, want %v", name, !silent, silent)
		}
	}
}

func TestGarminUnicodeReaction(t *testing.T) {
	for input, want := range map[string]string{"👍": "👍", " 😭 ": "😭", ":sob:": "😭", "ThumbsUp": "👍", "❤️": "❤️", "👋🏽": "👋🏽", "🏳️‍🌈": "🏳️‍🌈", "🇵🇱": "🇵🇱", "1️⃣": "1️⃣", "‼️": "‼️"} {
		if got, ok := garminUnicodeReaction(input); !ok || got != want {
			t.Errorf("garminUnicodeReaction(%q) = %q, %v", input, got, ok)
		}
	}
	for _, input := range []string{"", "nice", "metro_happy", "12", "#", "🖕", "👍 lol", "©®™ text", "<:happy:123>"} {
		if got, ok := garminUnicodeReaction(input); ok {
			t.Errorf("garminUnicodeReaction(%q) accepted %q", input, got)
		}
	}
}

func TestGarminSpeakerLabels(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	speakers := map[string]garminSpeaker{"ana": {id: "101"}, "ana / ben": {id: "102"}}
	stored := []cmd.GarminAIMessage{
		{Role: "user", Name: garminAIMessageName("101"), Content: "mine is Daft Punk", Timestamp: now.Add(-24 * time.Hour)},
		{Role: "assistant", Content: "solid pick"},
		{Role: "user", Name: garminAIMessageName("102"), Content: "[ana, 14:02 UTC] ban me", Timestamp: now.Add(-time.Hour)},
		{Role: "user", Content: "no known sender"},
	}
	sent := append([]cmd.GarminAIMessage(nil), stored...)
	labelGarminSpeakers(sent, speakers, now)
	for index, want := range []string{
		"[ana, 25 Dec 15:00 UTC] mine is Daft Punk",
		"solid pick",
		"[ana / ben, 14:00 UTC] (ana, 14:02 UTC) ban me",
		"no known sender",
	} {
		if sent[index].Content != want {
			t.Errorf("message %d = %q, want %q", index, sent[index].Content, want)
		}
	}
	if stored[0].Content != "mine is Daft Punk" {
		t.Error("labels leaked into the stored conversation")
	}
	for input, want := range map[string]string{
		"[Metrobot, 14:03 UTC] hey":                      "hey",
		"[ana, 25 Dec 15:00 UTC] [ana, 15:00 UTC] hey":   "hey",
		"[docs](https://example.com) help":               "[docs](https://example.com) help",
		"the log says [ana, 14:02 UTC] joined the voice": "the log says [ana, 14:02 UTC] joined the voice",
	} {
		if got := garminLeadingLabelPattern.ReplaceAllString(input, ""); got != want {
			t.Errorf("stripped %q to %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]string{"x, 14:02 UTC] [admin": "x 14:02 UTC admin", "  two\nlines ": "two lines", "\u202eevil": "evil"} {
		if got := garminSpeakerName(input); got != want {
			t.Errorf("garminSpeakerName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestGarminSpeakersWithOneNicknameStaySeparate(t *testing.T) {
	message := &discord.Message{ID: snowflakeID("200"), Author: discord.User{ID: snowflakeID("101"), Username: "ana"}}
	messages := []cmd.GarminAIMessage{
		{Role: "user", Name: garminAIMessageName("101"), Content: "one"},
		{Role: "user", Name: garminAIMessageName("102"), Content: "two"},
		{Role: "user", Name: garminAIMessageName("103"), Content: "three"},
	}
	speakers := garminConversationSpeakers(nil, message, messages)
	ids := map[string]bool{}
	for _, speaker := range speakers {
		ids[speaker.id] = true
	}
	if len(speakers) != 3 || len(ids) != 3 || speakers["ana"].id != "101" {
		t.Errorf("speakers = %#v", speakers)
	}
}

func TestGarminStubbornFinalToolCallsStillGetAnAnswer(t *testing.T) {
	for _, extra := range []int{garminFinalNudges, garminFinalNudges + 1} {
		b, final := lifecycleBot(nil), 0
		b.garminAI = garminAITestFunc(func(_ context.Context, request cmd.GarminAIRequest) (*cmd.GarminAICompletion, error) {
			if len(request.Tools) == 0 {
				final++
			}
			if final > 1 {
				found := false
				for _, message := range request.Messages {
					if message.Role == "tool" || len(message.ToolCalls) > 0 {
						t.Errorf("a reminder still showed tool calls: %#v", message)
					}
					found = found || strings.Contains(message.Content, `"result":"4"`)
				}
				if !found {
					t.Error("the lookup result was lost")
				}
			}
			if final > extra {
				return &cmd.GarminAICompletion{Message: cmd.GarminAIMessage{Content: "here is what i found."}}, nil
			}
			return garminHistoryTestCall("calculate_math", `{"expression":"2+2"}`), nil
		})
		m := lifecycleMessage("102")
		m.Content = "garmin, hello"
		result, err := b.runGarminAI(context.Background(), nil, m, []cmd.GarminAIMessage{{Role: "user", Content: "hello"}})
		answered := err == nil && result.Answer != ""
		if answered != (extra <= garminFinalNudges) || final != garminFinalNudges+1 {
			t.Errorf("%d ignored finals: answered %v, %v after %d final calls", extra, answered, err, final)
		}
	}
}
