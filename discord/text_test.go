package discord

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCapitalizeOnlyTouchesLowercaseLetters(t *testing.T) {
	for input, want := range map[string]string{"": "", "ban": "Ban", "Ban": "Ban", "$add": "$add", "éa": "Éa"} {
		if got := capitalize(input); got != want {
			t.Errorf("capitalize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestTruncateGarminAIToolResultKeepsCharactersWhole(t *testing.T) {
	got := truncateGarminAIToolResult("a" + strings.Repeat("é", garminAIToolResultSize))
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "\n{\"truncated\":true}") {
		t.Fatalf("bad truncation: %q", got[len(got)-30:])
	}
}
