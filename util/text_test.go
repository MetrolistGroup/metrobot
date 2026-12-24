package util

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUTF16Len(t *testing.T) {
	for _, test := range []struct {
		text string
		want int
	}{{"", 0}, {"a\r\nb", 4}, {"你好é", 3}, {"𝄞界\n", 4}} {
		if got := UTF16Len(test.text); got != test.want {
			t.Errorf("UTF16Len(%q) = %d, want %d", test.text, got, test.want)
		}
	}
}

func TestChunkTextKeepsCharactersWholeAndPrefersLineBreaks(t *testing.T) {
	if got := ChunkText("aaaa\nbbbb", 6); !slices.Equal(got, []string{"aaaa", "bbbb"}) {
		t.Errorf("line break chunks = %q", got)
	}
	text := strings.Repeat("é你𝄞", 20)
	chunks := ChunkText(text, 10)
	for _, chunk := range chunks {
		if len(chunk) > 10 || !utf8.ValidString(chunk) {
			t.Errorf("bad chunk %q", chunk)
		}
	}
	if strings.Join(chunks, "") != text {
		t.Error("chunks lost text")
	}
	if ChunkText("", 10) != nil {
		t.Error("empty text must give no chunks")
	}
}
