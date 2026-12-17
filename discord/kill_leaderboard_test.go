package discord

import "testing"

func TestIsKillTriggerContentRequiresAnExactPhrase(t *testing.T) {
	tests := []struct {
		content string
		want    bool
	}{
		{"ok garmin kill", true},
		{"OK GARMIN KILL", true},
		{" France Modération guillotine ", true},
		{"FRANCE MODÉRATION GUILLOTINE", true},
		{"ok garmin kill someone", false},
		{"please ok garmin kill", false},
		{"France Moderation guillotine", false},
		{"France Modération guillotine!", false},
		{"", false},
	}
	for _, test := range tests {
		if got := isKillTriggerContent(test.content); got != test.want {
			t.Errorf("isKillTriggerContent(%q) = %v, want %v", test.content, got, test.want)
		}
	}
}

func TestIsKillConfirmationContent(t *testing.T) {
	tests := []struct {
		content string
		want    bool
	}{
		{"Target eliminated.", true},
		{" target ELIMINATED. ", true},
		{"Target eliminated", false},
		{"Target eliminated! ", false},
		{"Someone else: Target eliminated.", false},
	}
	for _, test := range tests {
		if got := isKillConfirmationContent(test.content); got != test.want {
			t.Errorf("isKillConfirmationContent(%q) = %v, want %v", test.content, got, test.want)
		}
	}
}
