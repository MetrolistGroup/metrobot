package cmd

import (
	"errors"
	"testing"
	"time"
)

func TestParseModerationArgs(t *testing.T) {
	for _, tt := range []struct {
		action, args string
		duration     time.Duration
		reason       string
		usage        string
	}{
		{action: "ban", args: "1h  spam", reason: "1h  spam"},
		{action: "ban"},
		{action: "tban", args: "1h  too  much spam", duration: time.Hour, reason: "too much spam"},
		{action: "timeout", args: "5m spam", duration: 5 * time.Minute, reason: "spam"},
		{action: "mute", args: "1h", usage: "mute - usage: mute [user] [duration] [reason]"},
		{action: "tban", usage: "tban - usage: tban [user] [duration] [reason]"},
		{action: "mute", args: "soon spam", usage: `Invalid duration: unrecognised duration format: "soon"`},
	} {
		duration, reason, err := ParseModerationArgs(tt.action, tt.args)
		if duration != tt.duration || reason != tt.reason {
			t.Errorf("%s %q = %v, %q", tt.action, tt.args, duration, reason)
		}
		var usage UsageError
		if errors.As(err, &usage); string(usage) != tt.usage {
			t.Errorf("%s %q error = %v, want %q", tt.action, tt.args, err, tt.usage)
		}
	}
}

func TestRunModerationRejectsUnknownAction(t *testing.T) {
	if _, err := RunModeration(nil, nil, nil, "mod", "nuke", "400", 0, ""); err == nil {
		t.Fatal("unknown action was accepted")
	}
}
