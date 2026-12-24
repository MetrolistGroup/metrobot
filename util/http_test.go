package util

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestWithoutURLHidesCredentialsAndKeepsCause(t *testing.T) {
	err := WithoutURL(fmt.Errorf("sending: %w", &url.Error{Op: "Post", URL: "https://api.example/botSECRET/x", Err: context.DeadlineExceeded}))
	if strings.Contains(err.Error(), "SECRET") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WithoutURL() = %v", err)
	}
	if WithoutURL(nil) != nil {
		t.Fatal("WithoutURL(nil) must be nil")
	}
	plain := errors.New("plain")
	if WithoutURL(plain) != plain {
		t.Fatal("unrelated errors must pass through")
	}
}
