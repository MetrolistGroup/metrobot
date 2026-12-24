package cmd

import (
	"regexp"
	"strings"
)

var garminWakePattern = regexp.MustCompile(`(?i)^(garmin)\s+`)
var garminAddressPattern = regexp.MustCompile(`(?i)^((?:(?:hey|hi|hello|yo)[,!]?\s+)?(?:garmin|metrobot|metro))(?:\s*[:,]\s*|\s+(?:(?:can|could|would|will|do|did|are|have)\s+you\b|(?:what|why|how|when|where|which|who)\b|(?:please|tell|show|explain|help|stop|hello|hi|hey)\b)|[.!?]*$)`)
var garminTrailingAddressPattern = regexp.MustCompile(`(?i),\s*(?:garmin|metrobot|metro)[.!?]*$`)
var garminModerationTriggers = []string{"ok garmin", "france modération"}

// ExtractGarminPrompt returns the prompt from a supported case-insensitive text trigger.
func ExtractGarminPrompt(content string) (string, bool) {
	content = strings.TrimSpace(content)
	match := garminWakePattern.FindStringSubmatchIndex(content)
	if match == nil {
		match = garminAddressPattern.FindStringSubmatchIndex(content)
	}
	if match != nil {
		return strings.TrimSpace(strings.TrimLeft(content[match[3]:], ",: ")), true
	}
	if match := garminTrailingAddressPattern.FindStringIndex(content); match != nil {
		return strings.TrimSpace(content[:match[0]]), true
	}
	return "", false
}

var garminPrefixCommands = map[string]bool{
	"ban": true, "dban": true, "tban": true, "sban": true, "kick": true, "mute": true,
	"timeout": true, "warn": true, "notes": true, "note": true,
}

// ExpandGarminCommand turns "ok garmin ban @user spam" into "!ban @user spam".
// Other text comes back unchanged.
func ExpandGarminCommand(content string) string {
	lower := strings.ToLower(content)
	for _, trigger := range garminModerationTriggers {
		if !strings.HasPrefix(lower, trigger) || len(content) <= len(trigger) {
			continue
		}
		command := strings.TrimLeft(content[len(trigger):], ", \t")
		if words := strings.Fields(command); len(words) > 0 && garminPrefixCommands[strings.ToLower(words[0])] {
			return "!" + command
		}
	}
	return content
}
