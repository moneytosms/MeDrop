package clipboard

import (
	"bytes"
	"image/png"
	"strings"
	"unicode/utf8"
)

// Limits of the clipboard shared between a person's own devices. They are
// separate from the smaller limits of the reviewed, one-time offers.
const (
	SharedTextLimit    = 1 << 20
	SharedPictureLimit = 8 << 20

	// A large screen's screenshot fits; an image built to exhaust the memory
	// of whatever opens it does not.
	sharedMaxDimension = 16384
	sharedMaxPixels    = 40 << 20
)

// SharedKind says what data is: "text", "link" or "picture". It is empty for
// anything that must not be shared. kind is what the sender claims: "text",
// "link" or "picture".
func SharedKind(kind string, data []byte) string {
	switch kind {
	case "text", "link":
		if len(data) == 0 || len(data) > SharedTextLimit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return ""
		}
		if len(data) <= maxURLBytes {
			if s := string(data); strings.HasPrefix(s, "http") {
				if _, err := Describe("url", s); err == nil {
					return "link"
				}
			}
		}
		return "text"
	case "picture":
		if len(data) == 0 || len(data) > SharedPictureLimit {
			return ""
		}
		c, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || c.Width < 1 || c.Height < 1 || c.Width > sharedMaxDimension || c.Height > sharedMaxDimension || c.Width*c.Height > sharedMaxPixels {
			return ""
		}
		return "picture"
	}
	return ""
}
