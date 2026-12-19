package outboundcompose

import (
	"html"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// The deterministic airlock guard helpers shared by the hook candidate screen
// and the retained doc-brief path. The legacy Core IM composer and dialect
// engine were removed in Tracking #34534; these guards stay because the
// outboundhook enforce route re-screens every provider candidate through them.

func containsFencedCodeBlock(s string) bool {
	for _, line := range strings.Split(normalizeLF(s), "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) < 3 {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			return true
		}
	}
	return false
}

func hasDisallowedInvisibleOrControl(draft, candidate string) bool {
	isDisallowed := func(r rune) bool {
		if unicode.Is(unicode.Cf, r) {
			return true
		}
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return true
		}
		return false
	}
	var allowed map[rune]struct{}
	for _, r := range draft {
		if isDisallowed(r) {
			if allowed == nil {
				allowed = make(map[rune]struct{}, 4)
			}
			allowed[r] = struct{}{}
		}
	}
	for _, r := range candidate {
		if isDisallowed(r) {
			if _, ok := allowed[r]; !ok {
				return true
			}
		}
	}
	return false
}

func validateSlotAndLinkRetention(prep visiblewrite.PreparedWrite, format visiblewrite.ContentFormat, candidate, rendered string) []visiblewrite.Diagnostic {
	draft := prep.NormalizedDraft()
	containsURL := func(rawURL string) bool {
		if strings.Contains(rendered, rawURL) {
			return true
		}
		if format == visiblewrite.FormatHTML || format == visiblewrite.FormatXMLFragment {
			return strings.Contains(rendered, html.EscapeString(rawURL))
		}
		return false
	}
	var diags []visiblewrite.Diagnostic
	for _, slot := range prep.SlotTable().Slots() {
		tok := visiblewrite.FormatSlotPlaceholder(slot.ID())
		draftCount := strings.Count(draft, tok)
		candCount := strings.Count(candidate, tok)
		if draftCount > 0 && candCount == 0 {
			// If a SlotLink placeholder was expanded verbatim to its authorized URL in rendered, accept it;
			// otherwise silent mention/entity/link deletion fails the integrity guard.
			if slot.Kind() == visiblewrite.SlotLink && slot.Literal() != "" && containsURL(slot.Literal()) {
				continue
			}
			diags = append(diags, visiblewrite.NewDiagnostic(visiblewrite.DiagUnresolvedReference, slot.ID(), "authorized slot dropped from composed output"))
			continue
		}
		if slot.Kind() == visiblewrite.SlotMention && draftCount == 0 && candCount == 0 {
			rawMention := strings.TrimSpace(slot.MentionRef().RawToken())
			atDisplay := ""
			if name := strings.TrimSpace(slot.MentionRef().DisplayName()); name != "" {
				atDisplay = "@" + name
			}
			inDraft := (rawMention != "" && strings.Contains(draft, rawMention)) ||
				(atDisplay != "" && strings.Contains(draft, atDisplay))
			if inDraft {
				inRendered := (rawMention != "" && strings.Contains(rendered, rawMention)) ||
					(atDisplay != "" && strings.Contains(rendered, atDisplay))
				if !inRendered {
					diags = append(diags, visiblewrite.NewDiagnostic(visiblewrite.DiagUnresolvedReference, slot.ID(), "authorized mention dropped from composed output"))
					continue
				}
			}
		}
		maxAllowed := max(2, draftCount+1)
		if candCount > maxAllowed {
			diags = append(diags, visiblewrite.NewDiagnostic(visiblewrite.DiagUnauthorizedSlot, slot.ID(), "authorized slot repeated abnormally in composed output"))
		}
	}
	for _, rawURL := range extractDraftHTTPURLs(draft) {
		if !containsURL(rawURL) {
			diags = append(diags, visiblewrite.NewDiagnostic(visiblewrite.DiagUnresolvedReference, "link", "authorized draft URL dropped from composed output"))
		}
	}
	return diags
}

func extractDraftHTTPURLs(s string) []string {
	var urls []string
	seen := make(map[string]struct{})
	n := len(s)
	for i := 0; i < n; {
		if (i == 0 || !isASCIILetter(s[i-1])) &&
			((n-i >= 8 && strings.EqualFold(s[i:i+8], "https://")) ||
				(n-i >= 7 && strings.EqualFold(s[i:i+7], "http://"))) {
			start := i
			for i < n {
				r, size := utf8.DecodeRuneInString(s[i:])
				if isURLTerminatorRune(r) {
					break
				}
				i += size
			}
			u := strings.TrimRight(s[start:i], ".,;:!?)")
			if u != "" {
				if _, dup := seen[u]; !dup {
					seen[u] = struct{}{}
					urls = append(urls, u)
				}
			}
			continue
		}
		i++
	}
	return urls
}

func effectiveAudienceRegister(env visiblewrite.Envelope, pack ContextPack) visiblewrite.AudienceRegister {
	if pack.AudienceRegister().Valid() && pack.AudienceRegister() == visiblewrite.RegisterExecutive {
		return visiblewrite.RegisterExecutive
	}
	if env.AudienceRegister().Valid() {
		return env.AudienceRegister()
	}
	return visiblewrite.RegisterEngineer
}

func safeSlotLabel(slot visiblewrite.Slot) string {
	switch slot.Kind() {
	case visiblewrite.SlotEntityRef:
		ref := slot.EntityRef()
		if name := strings.TrimSpace(ref.DisplayName()); name != "" {
			return SanitizeSnippetText(name, 64)
		}
		return "entity"
	case visiblewrite.SlotMention:
		if name := strings.TrimSpace(slot.MentionRef().DisplayName()); name != "" {
			return SanitizeSnippetText(name, 64)
		}
		return "person"
	case visiblewrite.SlotLink:
		return safeLinkLabel(slot.Literal())
	default:
		return "reference"
	}
}

func safeLinkLabel(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "authorized_link"
	}
	host := strings.ToLower(u.Host)
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	if len(segs) == 0 {
		return SanitizeSnippetText(host, 64)
	}
	tail := SanitizeSnippetText(segs[len(segs)-1], 32)
	if tail == "" {
		return SanitizeSnippetText(host, 64)
	}
	if len(segs) > 1 {
		return SanitizeSnippetText(host+"/…/"+tail, 64)
	}
	return SanitizeSnippetText(host+"/"+tail, 64)
}

func isURLTerminatorRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '<', '>', '"', '\'', '(', ')', '[', ']', '{', '}', '`', ',', ';',
		'。', '，', '、', '；', '：', '！', '？', '（', '）', '【', '】', '《', '》', '「', '」':
		return true
	}
	return false
}

func closedGuardCodes(diags []visiblewrite.Diagnostic) []string {
	if len(diags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(diags))
	out := make([]string, 0, len(diags))
	for _, d := range diags {
		if !d.Valid() {
			continue
		}
		code := d.Code().String()
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	slices.Sort(out)
	return out
}
