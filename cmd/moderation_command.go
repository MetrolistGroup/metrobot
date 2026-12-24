package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/MetrolistGroup/metrobot/util"
)

// UsageError explains malformed command arguments and is safe to show in chat.
type UsageError string

func (e UsageError) Error() string { return string(e) }

func isTimedAction(action string) bool {
	return action == "tban" || action == "mute" || action == "timeout"
}

// ModerationUsage is the reply for a moderation command with missing arguments.
func ModerationUsage(action string) string {
	if isTimedAction(action) {
		return fmt.Sprintf("%s - usage: %s [user] [duration] [reason]", action, action)
	}
	return fmt.Sprintf("%s - usage: %s [user] [reason]", action, action)
}

// ParseModerationArgs splits the text after the target into a duration, for
// timed actions only, and a reason. Every failure is a UsageError.
func ParseModerationArgs(action, args string) (time.Duration, string, error) {
	if !isTimedAction(action) {
		return 0, args, nil
	}
	parts := strings.Fields(args)
	if len(parts) < 2 {
		return 0, "", UsageError(ModerationUsage(action))
	}
	duration, err := util.ParseDuration(parts[0])
	if err != nil {
		return 0, "", UsageError(fmt.Sprintf("Invalid duration: %s", err))
	}
	return duration, strings.Join(parts[1:], " "), nil
}

// RunModeration performs a named moderation action. The action itself checks
// the caller's and target's current permissions.
func RunModeration(moderation *ModerationHandler, warnings *WarnHandler, banner PlatformBanner, callerID, action, targetID string, duration time.Duration, reason string) (string, error) {
	var response string
	var err error
	switch action {
	case "ban":
		response, _, err = moderation.Ban(banner, callerID, targetID, reason)
	case "dban":
		response, _, err = moderation.DBan(banner, callerID, targetID, reason)
	case "tban":
		response, _, err = moderation.TBan(banner, callerID, targetID, duration, reason)
	case "sban":
		response, _, err = moderation.SBan(banner, callerID, targetID, reason)
	case "kick":
		response, _, err = moderation.Kick(banner, callerID, targetID, reason)
	case "mute", "timeout":
		response, _, err = moderation.Mute(banner, callerID, targetID, duration, reason)
	case "warn":
		response, _, err = warnings.Warn(banner, callerID, targetID, reason)
	default:
		err = fmt.Errorf("unknown moderation action %q", action)
	}
	return response, err
}
