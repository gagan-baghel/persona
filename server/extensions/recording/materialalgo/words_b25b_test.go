package materialalgo

import (
	"strings"
	"testing"
)

// upperSanitize is a deterministic stand-in for prompts.ContextBody: it proves
// the callback is invoked on the folded field before clipping.
func upperSanitize(s string) string { return strings.ToUpper(s) }

func TestPhotoWords(t *testing.T) {
	cases := []struct {
		name     string
		p        PhotoText
		clipped  bool
		sanitize func(string) string
		want     string
	}{
		{
			name: "all fields folded and joined",
			p:    PhotoText{Caption: "  Hello   world ", Text: "line one\nline two", Note: "a note"},
			want: "Hello world · line one line two · a note",
		},
		{
			name:     "sanitize applied to every field",
			p:        PhotoText{Caption: "cap", Text: "text", Note: "note"},
			sanitize: upperSanitize,
			want:     "CAP · TEXT · NOTE",
		},
		{
			name: "empty and whitespace-only fields omitted",
			p:    PhotoText{Caption: "   ", Text: "", Note: "only note"},
			want: "only note",
		},
		{
			name: "sanitize can drop a field",
			p:    PhotoText{Caption: "keep", Text: "drop", Note: "note"},
			sanitize: func(s string) string {
				if s == "drop" {
					return ""
				}
				return s
			},
			want: "keep · note",
		},
		{
			name: "unclipped long caption stays whole",
			p:    PhotoText{Caption: strings.Repeat("a", MaxPhotoCaption+50)},
			want: strings.Repeat("a", MaxPhotoCaption+50),
		},
		{
			name:    "clipped caption hits its rune boundary with ellipsis",
			p:       PhotoText{Caption: strings.Repeat("a", MaxPhotoCaption+1)},
			clipped: true,
			want:    strings.Repeat("a", MaxPhotoCaption) + "…",
		},
		{
			name:    "clipped recognized text hits the line rune boundary",
			p:       PhotoText{Text: strings.Repeat("b", MinutesLineRunes+10)},
			clipped: true,
			want:    strings.Repeat("b", MinutesLineRunes) + "…",
		},
		{
			name:    "clipped note hits its rune boundary",
			p:       PhotoText{Note: strings.Repeat("c", MaxPhotoNote+1)},
			clipped: true,
			want:    strings.Repeat("c", MaxPhotoNote) + "…",
		},
		{
			name:     "sanitize expands before clipping counts runes",
			p:        PhotoText{Caption: strings.Repeat("<", MaxPhotoCaption)},
			clipped:  true,
			sanitize: func(s string) string { return strings.ReplaceAll(s, "<", "&lt;") },
			// Every '<' becomes four runes, so the first 200 runes are 50 escaped
			// tags; clipping runs after sanitization, matching the Core order.
			want: strings.Repeat("&lt;", MaxPhotoCaption/4) + "…",
		},
		{
			name: "nothing but empty fields",
			p:    PhotoText{},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PhotoWords(tc.p, tc.clipped, tc.sanitize); got != tc.want {
				t.Fatalf("PhotoWords() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestArtifactWords(t *testing.T) {
	cases := []struct {
		name     string
		a        ArtifactText
		clipped  bool
		sanitize func(string) string
		want     string
	}{
		{
			name: "full shared doc keeps label title sharer url order",
			a: ArtifactText{
				Kind: ArtifactDoc, Source: ArtifactSourceMagicShare, Title: "Spec",
				Sharer: "Alice", URL: "https://docs.example.test/spec", Caption: "cap", Note: "note", Content: "body",
			},
			want: "shared_doc: Spec (by Alice, https://docs.example.test/spec) · cap · note · body",
		},
		{
			name: "chat doc gets chat_doc label",
			a:    ArtifactText{Kind: ArtifactDoc, Source: ArtifactSourceChat, Title: "T"},
			want: "chat_doc: T",
		},
		{
			name: "chat image label with attached fallback",
			a:    ArtifactText{Kind: ArtifactImage, HasImage: true},
			want: "chat_image: · image attached",
		},
		{
			name: "chat file label",
			a:    ArtifactText{Kind: ArtifactFile},
			want: "chat_file:",
		},
		{
			name: "chat link label",
			a:    ArtifactText{Kind: ArtifactLink},
			want: "chat_link:",
		},
		{
			name: "unknown kind gets material label",
			a:    ArtifactText{Kind: ArtifactKind("weird")},
			want: "material:",
		},
		{
			name: "unreadable reason used when content empty",
			a:    ArtifactText{Kind: ArtifactFile, UnreadableReason: "bad pdf"},
			want: "chat_file: · unreadable: bad pdf",
		},
		{
			name: "content takes precedence over reason and image fallback",
			a: ArtifactText{
				Kind: ArtifactImage, HasImage: true, Content: "extracted",
				UnreadableReason: "ignored",
			},
			want: "chat_image: · extracted",
		},
		{
			name: "reason takes precedence over image fallback",
			a: ArtifactText{
				Kind: ArtifactImage, HasImage: true, UnreadableReason: "decode failed",
			},
			want: "chat_image: · unreadable: decode failed",
		},
		{
			name: "whitespace-only raw caption suppresses image fallback even though it cleans empty",
			a:    ArtifactText{Kind: ArtifactImage, HasImage: true, Caption: "   "},
			want: "chat_image:",
		},
		{
			name: "image without attachment has no fallback",
			a:    ArtifactText{Kind: ArtifactImage, HasImage: false},
			want: "chat_image:",
		},
		{
			name: "sharer without url",
			a:    ArtifactText{Kind: ArtifactLink, Sharer: "Bob"},
			want: "chat_link: (by Bob)",
		},
		{
			name: "url without sharer",
			a:    ArtifactText{Kind: ArtifactLink, URL: "https://e.test"},
			want: "chat_link: (https://e.test)",
		},
		{
			name:     "sanitize applied to metadata and fields",
			a:        ArtifactText{Kind: ArtifactDoc, Title: "T", Caption: "c", Content: "x"},
			sanitize: upperSanitize,
			want:     "shared_doc: T · C · X",
		},
		{
			name:    "clipped title boundary",
			a:       ArtifactText{Kind: ArtifactDoc, Title: strings.Repeat("t", MaxArtifactTitle+3)},
			clipped: true,
			want:    "shared_doc: " + strings.Repeat("t", MaxArtifactTitle) + "…",
		},
		{
			name:    "clipped content uses the artifact rune limit",
			a:       ArtifactText{Kind: ArtifactDoc, Content: strings.Repeat("d", MinutesArtifactRunes+1)},
			clipped: true,
			want:    "shared_doc: · " + strings.Repeat("d", MinutesArtifactRunes) + "…",
		},
		{
			name: "unclipped does not truncate",
			a:    ArtifactText{Kind: ArtifactDoc, Title: strings.Repeat("t", MaxArtifactTitle+3)},
			want: "shared_doc: " + strings.Repeat("t", MaxArtifactTitle+3),
		},
		{
			name: "empty artifact keeps just the label",
			a:    ArtifactText{},
			want: "material:",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ArtifactWords(tc.a, tc.clipped, tc.sanitize); got != tc.want {
				t.Fatalf("ArtifactWords() = %q, want %q", got, tc.want)
			}
		})
	}
}
