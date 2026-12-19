package lookupload

import (
	"encoding/base64"
	"errors"
	"image/color"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/lookmedia"
)

func TestNames(t *testing.T) {
	for _, tt := range []struct {
		name       string
		inName     string
		inSub      string
		wantName   string
		wantSub    string
		wantStatus int
		wantCode   string
	}{
		{"trims and keeps", "  Doudou  ", "  sub ", "Doudou", "sub", 0, ""},
		{"empty name", "   ", "sub", "", "", http.StatusBadRequest, "no_name"},
		{"long name", strings.Repeat("名", MaxNameLength+1), "", "", "", http.StatusBadRequest, "bad_name"},
		{"control char", "a\x07b", "", "", "", http.StatusBadRequest, "bad_name"},
		{"bidi override", "a‮b", "", "", "", http.StatusBadRequest, "bad_name"},
		{"long subtitle", "a", strings.Repeat("x", MaxSubtitleLength+1), "", "", http.StatusBadRequest, "bad_subtitle"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			name, sub, err := Names(tt.inName, tt.inSub)
			if tt.wantCode != "" {
				r := AsRefusal(err)
				if r == nil || r.Status() != tt.wantStatus || r.Code() != tt.wantCode {
					t.Fatalf("err=%v, want %d %s", err, tt.wantStatus, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if name != tt.wantName || sub != tt.wantSub {
				t.Fatalf("got %q/%q, want %q/%q", name, sub, tt.wantName, tt.wantSub)
			}
		})
	}
}

func TestText(t *testing.T) {
	if !Text("plain 名") {
		t.Error("valid text rejected")
	}
	if Text("bad\x00") {
		t.Error("control char accepted")
	}
	if Text("a‮b") {
		t.Error("bidi control accepted")
	}
	if Text("\xff\xfe") {
		t.Error("invalid utf8 accepted")
	}
}

func TestParseColorChoice(t *testing.T) {
	mode, c, err := ParseColorChoice("", true)
	if err != nil || mode != "auto" {
		t.Fatalf("empty+allowAuto: mode=%q err=%v", mode, err)
	}
	if _, _, err := ParseColorChoice("", false); AsRefusal(err) == nil || AsRefusal(err).Code() != "bad_color" {
		t.Fatalf("empty without allowAuto: %v", err)
	}
	mode, _, err = ParseColorChoice(" auto ", true)
	if err != nil || mode != "auto" {
		t.Fatalf("auto: mode=%q err=%v", mode, err)
	}
	mode, c, err = ParseColorChoice("#e8a054", false)
	if err != nil {
		t.Fatal(err)
	}
	if mode != "#E8A054" || c != (color.NRGBA{R: 0xE8, G: 0xA0, B: 0x54, A: 0xFF}) {
		t.Fatalf("hex: mode=%q c=%v", mode, c)
	}
	if _, _, err := ParseColorChoice("blue", true); AsRefusal(err) == nil || AsRefusal(err).Code() != "bad_color" {
		t.Fatalf("bad color: %v", err)
	}
}

func TestDecodeBase64(t *testing.T) {
	raw := []byte("hello, not a picture")
	b64 := base64.StdEncoding.EncodeToString(raw)
	if got, err := DecodeBase64(b64, true); err != nil || string(got) != string(raw) {
		t.Fatalf("decode: %q %v", got, err)
	}
	if got, err := DecodeBase64("data:image/png;base64,"+b64, true); err != nil || string(got) != string(raw) {
		t.Fatalf("data url: %q %v", got, err)
	}
	if _, err := DecodeBase64(strings.TrimRight(b64, "="), false); err != nil {
		t.Fatalf("unpadded: %v", err)
	}
	if _, err := DecodeBase64("", true); AsRefusal(err) == nil || AsRefusal(err).Code() != "no_image" {
		t.Fatalf("empty required: %v", err)
	}
	if _, err := DecodeBase64("", false); AsRefusal(err) == nil || AsRefusal(err).Code() != "not_image" {
		t.Fatalf("empty optional: %v", err)
	}
	if _, err := DecodeBase64("%%%", true); AsRefusal(err) == nil || AsRefusal(err).Code() != "not_image" {
		t.Fatalf("bad b64: %v", err)
	}
	// Over the per-picture cap: a base64 payload whose decoded length exceeds the limit.
	tooBig := base64.StdEncoding.EncodeToString(make([]byte, lookmedia.MaxImageBytes+1))
	if _, err := DecodeBase64(tooBig, true); AsRefusal(err) == nil || AsRefusal(err).Code() != "too_large" {
		t.Fatalf("too large: %v", err)
	}
}

func TestIsUploadedManifest(t *testing.T) {
	if !IsUploadedManifest([]byte(`{"source":{"kind":"upload"}}`)) {
		t.Error("upload manifest not recognized")
	}
	if IsUploadedManifest([]byte(`{"source":{"kind":"manual"}}`)) {
		t.Error("manual manifest recognized")
	}
	if IsUploadedManifest([]byte(`{not json`)) {
		t.Error("invalid json recognized")
	}
}

func TestMediaErrMapping(t *testing.T) {
	for _, tt := range []struct {
		err    error
		code   string
		status int
	}{
		{lookmedia.ErrTooSmall, "too_small", http.StatusBadRequest},
		{lookmedia.ErrTooManyPixels, "too_many_pixels", http.StatusRequestEntityTooLarge},
		{lookmedia.ErrTooManyFrames, "too_many_frames", http.StatusRequestEntityTooLarge},
		{lookmedia.ErrAnimationTooLong, "animation_too_long", http.StatusBadRequest},
		{lookmedia.ErrBadCrop, "bad_crop", http.StatusBadRequest},
		{errors.New("decode failed"), "not_image", http.StatusBadRequest},
	} {
		r := AsRefusal(MediaErr(tt.err))
		if r == nil || r.Code() != tt.code || r.Status() != tt.status {
			t.Errorf("MediaErr(%v) = %v, want %s/%d", tt.err, r, tt.code, tt.status)
		}
	}
}
