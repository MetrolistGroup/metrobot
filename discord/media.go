package discord

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"net/http"
)

// downloadBounded fetches url and fails when the body is larger than maxBytes.
// kind names the content in errors.
func downloadBounded(ctx context.Context, client *http.Client, kind, url string, maxBytes int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%s returned HTTP %d", kind, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", kind, maxBytes)
	}
	return data, nil
}

// decodeBoundedImage checks dimensions before decoding pixels, because small
// compressed files can declare huge canvases.
func decodeBoundedImage(kind string, data []byte, maxPixels int64) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, fmt.Errorf("invalid %s dimensions %dx%d", kind, config.Width, config.Height)
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	return decoded, err
}
