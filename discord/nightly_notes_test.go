package discord

import (
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

func TestNightlyQuestionNote(t *testing.T) {
	for _, test := range []struct{ content, want string }{
		{"what is nightly", "whatsnightly"},
		{"What's a nightly build?", "whatsnightly"},
		{"what does nightly mean?", "whatsnightly"},
		{"WHAT IS METROLIST NIGHTLY?!", "whatsnightly"},
		{"explain nightly please", "whatsnightly"},
		{"how to get nightly", "nightly"},
		{"how do I install the nightly build?", "nightly"},
		{"where can i download metrolist nightly, please?", "nightly"},
		{"where is nightly?", "nightly"},
		{"can someone send me the nightly link?", "nightly"},
		{"nightly download link please", "nightly"},
		{"nightly link please", "nightly"},
		{"Try the nightly and tell us if it works", ""},
		{"nightly finally works for me", ""},
		{"how to get Firefox nightly", ""},
		{"what is nightly and can it recover my deleted library?", ""},
		{"someone asked 'what is nightly'", ""},
		{".nightly", ""},
	} {
		t.Run(test.content, func(t *testing.T) {
			if got := nightlyQuestionNote(test.content); got != test.want {
				t.Fatalf("note = %q, want %q", got, test.want)
			}
		})
	}
}

func TestNightlyQuestionsPostSavedNotesWithoutAI(t *testing.T) {
	for _, test := range []struct{ content, note string }{
		{"what is nightly", "whatsnightly"},
		{"how to get nightly", "nightly"},
		{"garmin, what is nightly?", "whatsnightly"},
		{"metro how do I install nightly?", "nightly"},
	} {
		for _, channel := range []string{garminGeneralID, garminAppSupportID} {
			t.Run(channel+"/"+test.content, func(t *testing.T) {
				b, client, sent := newSupportDecisionTestBot(t)
				if err := b.Notes.AddNote("whatsnightly", "What nightly means", "Exact saved whatsnightly instructions."); err != nil {
					t.Fatal(err)
				}
				b.garminAI, b.garminDecisions = nil, nil
				m := supportTestMessage(20)
				m.ChannelID = snowflakeID(channel)
				m.Content = test.content
				b.onMessageCreate(client, m)
				if sent.count() != 1 || !strings.Contains(sent.bodies[0], "Exact saved "+test.note+" instructions.") {
					t.Fatalf("saved note was not sent: %v", sent.bodies)
				}
			})
		}
	}
}

func TestNightlyNotesRespectHumanHandoffAndMissingNotes(t *testing.T) {
	b, client, sent := newSupportDecisionTestBot(t)
	m := supportTestMessage(20)
	m.Content = "how to get nightly"
	m.ReferencedMessage = &discord.Message{ID: 19, Author: discord.User{ID: 43}}
	b.onMessageCreate(client, m)
	if sent.count() != 0 {
		t.Fatal("answered a question addressed to another person")
	}
	m.ID, m.ReferencedMessage = 21, nil
	b.onMessageCreate(client, m)
	if sent.count() != 0 {
		t.Fatal("answered during the human handoff pause")
	}
	if b.replyNightlyNote(client, m, "what is nightly") {
		t.Fatal("missing note was treated as delivered")
	}
}

func TestNightlyNoteDoesNotInterruptHumanRepliesOutsideSupport(t *testing.T) {
	b, client, sent := newSupportDecisionTestBot(t)
	m := supportTestMessage(20)
	m.ChannelID = snowflakeID(garminGeneralID)
	m.Content = "how to get nightly"
	m.ReferencedMessage = &discord.Message{ID: 19, Author: discord.User{ID: 43}}
	b.onMessageCreate(client, m)
	if sent.count() != 0 {
		t.Fatal("answered a question addressed to another person")
	}
}
