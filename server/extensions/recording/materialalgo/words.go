package materialalgo

import (
	"strings"
)

// PhotoWords renders a photo's caption, recognized text and room note on one
// line, joined by " · "; empty fields are omitted. Each field is whitespace
// folded first, then passed through sanitize (the host passes
// prompts.ContextBody so untrusted text cannot close a context block), and
// clipped to its minutes-input rune limit when clipped is true. Ported
// verbatim from internal/kb.photoWords (Wave B2-5b, Tracking #34719).
func PhotoWords(p PhotoText, clipped bool, sanitize func(string) string) string {
	var parts []string
	for _, w := range []struct {
		s string
		n int
	}{{p.Caption, MaxPhotoCaption}, {p.Text, MinutesLineRunes}, {p.Note, MaxPhotoNote}} {
		t := strings.Join(strings.Fields(w.s), " ")
		if sanitize != nil {
			t = sanitize(t)
		}
		if clipped {
			t = clipOneLine(t, w.n)
		}
		if t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " · ")
}

// ArtifactWords renders an artifact's kind label and metadata together with its
// caption, note, content or unreadable reason on one line for artifacts.md and
// the minutes input. The field order, the URL/Sharer grouping and every clip
// boundary are byte-identical to internal/kb.artifactWords; sanitize is the host
// context escaping (prompts.ContextBody). When no content/reason exists, an image
// with an attachment and neither caption nor note gets the "image attached"
// fallback.
func ArtifactWords(a ArtifactText, clipped bool, sanitize func(string) string) string {
	clean := func(s string, maxRunes int) string {
		t := strings.Join(strings.Fields(s), " ")
		if sanitize != nil {
			t = sanitize(t)
		}
		if clipped && maxRunes > 0 {
			t = clipOneLine(t, maxRunes)
		}
		return t
	}
	var head strings.Builder
	head.WriteString(artifactWordsLabel(a))
	if title := clean(a.Title, MaxArtifactTitle); title != "" {
		head.WriteByte(' ')
		head.WriteString(title)
	}
	var meta []string
	if sharer := clean(a.Sharer, MaxArtifactSharer); sharer != "" {
		meta = append(meta, "by "+sharer)
	}
	if u := clean(a.URL, MaxArtifactURL); u != "" {
		meta = append(meta, u)
	}
	if len(meta) > 0 {
		head.WriteString(" (")
		head.WriteString(strings.Join(meta, ", "))
		head.WriteByte(')')
	}

	parts := []string{head.String()}
	if caption := clean(a.Caption, MaxArtifactCaption); caption != "" {
		parts = append(parts, caption)
	}
	if note := clean(a.Note, MaxArtifactNote); note != "" {
		parts = append(parts, note)
	}
	if content := clean(a.Content, MinutesArtifactRunes); content != "" {
		parts = append(parts, content)
	} else if reason := clean(a.UnreadableReason, MaxArtifactReason); reason != "" {
		parts = append(parts, "unreadable: "+reason)
	} else if a.Kind == ArtifactImage && a.HasImage && a.Caption == "" && a.Note == "" {
		parts = append(parts, "image attached")
	}
	return strings.Join(parts, " · ")
}

// artifactWordsLabel names an artifact's kind and source for artifacts.md and
// the minutes input. Ported verbatim from internal/kb.artifactLabel.
func artifactWordsLabel(a ArtifactText) string {
	switch a.Kind {
	case ArtifactDoc:
		if a.Source == ArtifactSourceChat {
			return "chat_doc:"
		}
		return "shared_doc:"
	case ArtifactImage:
		return "chat_image:"
	case ArtifactFile:
		return "chat_file:"
	case ArtifactLink:
		return "chat_link:"
	default:
		return "material:"
	}
}
