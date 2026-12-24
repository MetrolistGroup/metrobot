package util

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// UTF16Len counts the code units used by chat API text limits.
func UTF16Len(text string) int {
	length := 0
	for _, r := range text {
		length += utf16.RuneLen(r)
	}
	return length
}

// TruncateBytes returns at most maxBytes of text without splitting a character.
func TruncateBytes(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	end := max(maxBytes, 0)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// ChunkText splits text into pieces of at most maxBytes, preferring line
// breaks and never splitting a character. maxBytes must be at least utf8.UTFMax.
func ChunkText(text string, maxBytes int) []string {
	var chunks []string
	for len(text) > maxBytes {
		chunk := TruncateBytes(text, maxBytes)
		if newline := strings.LastIndexByte(chunk, '\n'); newline > 0 {
			chunk = chunk[:newline]
		}
		chunks = append(chunks, chunk)
		text = strings.TrimPrefix(text[len(chunk):], "\n")
	}
	if text != "" {
		chunks = append(chunks, text)
	}
	return chunks
}
