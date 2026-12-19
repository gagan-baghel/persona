// validate.go holds the stateless request validation, base64/image decoding, color parsing and manifest
// classification the hub upload/patch handlers share. Every function is a pure function of its arguments: no Hub,
// store, filesystem or HTTP state. The root package keeps the HTTP decoding, locks and disk orchestration and calls
// these entry points.
package lookupload

import (
	"encoding/base64"
	"encoding/json"
	"image/color"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lookmedia"
)

// Name and subtitle bounds (runes, after trimming).
const (
	MaxNameLength     = 40
	MaxSubtitleLength = 80
)

// Names returns the name and subtitle as the package keeps them: trimmed, the name required, both bounded and free
// of control and bidi formatting characters.
func Names(name, subtitle string) (string, string, error) {
	name, subtitle = strings.TrimSpace(name), strings.TrimSpace(subtitle)
	if name == "" {
		return "", "", NewRefusal(http.StatusBadRequest, "no_name")
	}
	if !Text(name) || utf8.RuneCountInString(name) > MaxNameLength {
		return "", "", NewRefusal(http.StatusBadRequest, "bad_name", i18n.Args{"max": MaxNameLength})
	}
	if !Text(subtitle) || utf8.RuneCountInString(subtitle) > MaxSubtitleLength {
		return "", "", NewRefusal(http.StatusBadRequest, "bad_subtitle", i18n.Args{"max": MaxSubtitleLength})
	}
	return name, subtitle, nil
}

// Text reports whether s is valid UTF-8 without control or bidi formatting characters.
func Text(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

// ParseColorChoice parses the requested theme color. An empty value is "auto" when allowEmptyAuto is true (POST),
// otherwise a bad_color refusal (PATCH, where an explicit color is required).
func ParseColorChoice(raw string, allowEmptyAuto bool) (mode string, parsed color.NRGBA, err error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		if allowEmptyAuto {
			return "auto", color.NRGBA{}, nil
		}
		return "", color.NRGBA{}, NewRefusal(http.StatusBadRequest, "bad_color")
	}
	if v == "auto" {
		return "auto", color.NRGBA{}, nil
	}
	c, hex, err := lookmedia.ParseHexColor(v)
	if err != nil {
		return "", color.NRGBA{}, NewRefusal(http.StatusBadRequest, "bad_color")
	}
	return hex, c, nil
}

// DecodeBase64 decodes one base64 (or data: URL) image payload, bounded by the per-picture limit before decoding.
// emptyIsNoImage selects the no_image refusal (the required main picture) versus not_image (an optional state).
func DecodeBase64(b64 string, emptyIsNoImage bool) ([]byte, error) {
	b64 = strings.TrimSpace(b64)
	if i := strings.Index(b64, ";base64,"); strings.HasPrefix(b64, "data:") && i >= 0 { // a data: URL is fine too
		b64 = b64[i+len(";base64,"):]
	}
	if b64 == "" {
		if emptyIsNoImage {
			return nil, NewRefusal(http.StatusBadRequest, "no_image")
		}
		return nil, NewRefusal(http.StatusBadRequest, "not_image")
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > lookmedia.MaxImageBytes+3 {
		return nil, NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": MaxImageMB})
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(b64, "="))
	}
	if err != nil {
		return nil, NewRefusal(http.StatusBadRequest, "not_image")
	}
	if len(raw) > lookmedia.MaxImageBytes {
		return nil, NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": MaxImageMB})
	}
	return raw, nil
}

// DecodeAndNormalize decodes an image and applies the crop/canvas normalization, mapping media errors to refusals.
func DecodeAndNormalize(raw []byte, crop *lookmedia.Crop) ([]lookmedia.Frame, error) {
	anim, err := lookmedia.Decode(raw)
	if err != nil {
		return nil, MediaErr(err)
	}
	frames, err := lookmedia.Normalize(anim, crop)
	if err != nil {
		return nil, MediaErr(err)
	}
	return frames, nil
}

// IsUploadedManifest says whether a persona.json is one the hub wrote for an upload.
func IsUploadedManifest(raw []byte) bool {
	var m struct {
		Source struct {
			Kind string `json:"kind"`
		} `json:"source"`
	}
	return json.Unmarshal(raw, &m) == nil && m.Source.Kind == Kind
}
