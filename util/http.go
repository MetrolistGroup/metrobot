package util

import (
	"errors"
	"fmt"
	"net/url"
)

// WithoutURL drops the request URL from an HTTP client error. Some APIs take
// credentials in the URL, so the full error must not reach logs or chats.
func WithoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s request failed: %w", urlErr.Op, urlErr.Err)
	}
	return err
}
