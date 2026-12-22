package menu

import (
	"bytes"
	"encoding/base64"
	"image"
	"testing"
)

// Test without the server fixtures, whose PNG encoder also registers a decoder.
func TestUploadDecoders(t *testing.T) {
	for format, encoded := range map[string]string{
		"png":  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
		"webp": "UklGRh4AAABXRUJQVlA4TBEAAAAvAUAAAAfQ//73v/+BiOh/AAA=",
	} {
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := image.Decode(bytes.NewReader(data)); err != nil || got != format {
			t.Errorf("decode %s: got %q, error %v", format, got, err)
		}
	}
}
