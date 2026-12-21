package cardreport

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/decisionformat"
	"github.com/nwverse/persona/server/internal/assistant/visualevidence"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Link is the wire card link the root package aliases to proto.TodoCardLink.
type Link = proto.TodoCardLink

// clipLabel keeps a label inside the card budget without pulling the root package's clippers in.
func clipLabel(s string) string {
	return clipLabelN(s, LabelMaxRunes)
}

// clipLabelN clips one line to n runes word-safely.
func clipLabelN(s string, n int) string {
	return decisionformat.ClipWordSafe(textfmt.OneLine(s), n)
}

// Normalize is the former root normalizedCardLinks policy: accepted http(s) links and local
// report references are kept (local ones carry their cleaned absolute path until materialized),
// duplicates collapse, and every other link is filtered at render time. Callers that must not
// silently drop use Strict/HTTPOnly instead.
func Normalize(legacy string, links []Link) []Link {
	all := append([]Link(nil), links...)
	if strings.TrimSpace(legacy) != "" {
		all = append(all, Link{URL: legacy})
	}
	out := make([]Link, 0, len(all))
	seen := map[string]bool{}
	for _, lk := range all {
		raw := strings.TrimSpace(lk.URL)
		if raw == "" {
			continue
		}
		if local, p, code := Classify(raw); local {
			key := "local:" + p
			if seen[key] {
				continue
			}
			seen[key] = true
			label := clipLabel(lk.Label)
			if label == "" {
				label = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
			}
			kind := visualevidence.NormalizeLinkKind(lk.Kind)
			if kind == "" {
				kind = proto.TodoCardLinkKindReport
			}
			out = append(out, Link{Label: label, URL: p, Kind: kind})
			continue
		} else if code != "" {
			continue
		}
		u, ok := botcard.NormalizeVisualURL(raw)
		if !ok || seen[u] {
			continue
		}
		seen[u] = true
		label := clipLabel(lk.Label)
		if label == "" {
			label = visualevidence.LinkFallbackLabel(u)
		}
		out = append(out, Link{Label: label, URL: u, Kind: visualevidence.NormalizeLinkKind(lk.Kind)})
	}
	if len(out) > MaxLinks {
		out = out[:MaxLinks]
	}
	return out
}

// Strict validates the structured links array at the task_review entry. Unlike Normalize it
// rejects an unsupported/unsafe reference with an actionable error instead of dropping it.
func Strict(links []Link) ([]Link, error) {
	out := make([]Link, 0, len(links))
	seen := map[string]bool{}
	for i, lk := range links {
		raw := strings.TrimSpace(lk.URL)
		if raw == "" {
			continue
		}
		if local, p, code := Classify(raw); local {
			key := "local:" + p
			if seen[key] {
				continue
			}
			seen[key] = true
			label := clipLabel(lk.Label)
			if label == "" {
				label = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
			}
			kind := visualevidence.NormalizeLinkKind(lk.Kind)
			if kind == "" {
				kind = proto.TodoCardLinkKindReport
			}
			out = append(out, Link{Label: label, URL: p, Kind: kind})
			continue
		} else if code != "" {
			return nil, fmt.Errorf("links[%d].url: %s", i, FixEnglish(code))
		}
		u, ok := botcard.NormalizeVisualURL(raw)
		if !ok {
			return nil, fmt.Errorf("links[%d].url: must be a valid http(s) URL without whitespace or control characters", i)
		}
		if seen[u] {
			continue
		}
		seen[u] = true
		label := clipLabel(lk.Label)
		if label == "" {
			label = visualevidence.LinkFallbackLabel(u)
		}
		out = append(out, Link{Label: label, URL: u, Kind: visualevidence.NormalizeLinkKind(lk.Kind)})
	}
	if len(out) > MaxLinks {
		out = out[:MaxLinks]
	}
	return out, nil
}

// StrictWithLegacy validates the structured links and keeps a distinct non-empty legacy
// single `link`, merging it with the same dedup policy the historical root
// normalizedCardLinks applied ("a distinct legacy URL remains available as well"). The legacy
// value is validated first so its error keeps the stable `link:` prefix; it is appended after
// the explicit links so the MaxLinks budget prefers labelled structured links.
func StrictWithLegacy(legacy string, links []Link) ([]Link, error) {
	if err := ValidateLegacy(legacy); err != nil {
		return nil, err
	}
	merged := append([]Link(nil), links...)
	if strings.TrimSpace(legacy) != "" {
		merged = append(merged, Link{URL: legacy})
	}
	return Strict(merged)
}

// ValidateLegacy checks the legacy single `link` field.
func ValidateLegacy(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if local, _, code := Classify(s); local {
		return nil
	} else if code != "" {
		return fmt.Errorf("link: %s", FixEnglish(code))
	}
	if _, ok := botcard.NormalizeVisualURL(s); !ok {
		return errors.New("link: must be a valid http(s) URL without whitespace or control characters")
	}
	return nil
}

// HTTPOnly normalizes links for surfaces that cannot materialize local reports (ask_escalate):
// local references are rejected with guidance rather than silently filtered.
func HTTPOnly(legacy string, links []Link) ([]Link, error) {
	all := append([]Link(nil), links...)
	if strings.TrimSpace(legacy) != "" {
		all = append(all, Link{URL: legacy})
	}
	out := make([]Link, 0, len(all))
	seen := map[string]bool{}
	for i, lk := range all {
		raw := strings.TrimSpace(lk.URL)
		if raw == "" {
			continue
		}
		if IsLocal(raw) {
			return nil, fmt.Errorf("links[%d].url: local report links are supported on task_review (verdict=needs_user/accepted), not ask_escalate; attach the report there", i)
		}
		u, ok := botcard.NormalizeVisualURL(raw)
		if !ok {
			return nil, fmt.Errorf("links[%d].url: must be a valid http(s) URL without whitespace or control characters", i)
		}
		if seen[u] {
			continue
		}
		seen[u] = true
		label := clipLabel(lk.Label)
		if label == "" {
			label = visualevidence.LinkFallbackLabel(u)
		}
		out = append(out, Link{Label: label, URL: u, Kind: visualevidence.NormalizeLinkKind(lk.Kind)})
	}
	if len(out) > MaxLinks {
		out = out[:MaxLinks]
	}
	return out, nil
}

// ReportPagePath builds the in-app report route path for a persisted report.
func ReportPagePath(todoID, reportID string) string {
	return "/report/" + url.PathEscape(todoID) + "/" + url.PathEscape(reportID)
}

// ValidateEvidenceLinks runs the strict visual_evidence.links admission loop (http(s) only,
// closed kind, dedup, label clip) previously inline in validateVisualEvidence. It returns the
// normalized links or an index-stable caller error.
func ValidateEvidenceLinks(in []Link) ([]Link, error) {
	out := make([]Link, 0, len(in))
	seen := map[string]bool{}
	for idx, lk := range in {
		if len(out) >= MaxLinks {
			break
		}
		rawURL := strings.TrimSpace(lk.URL)
		normURL, ok := botcard.NormalizeVisualURL(rawURL)
		if !ok {
			return nil, fmt.Errorf("visual_evidence.links[%d].url: must be a valid http(s) URL without whitespace or control characters", idx)
		}
		kind := visualevidence.NormalizeLinkKind(lk.Kind)
		if strings.TrimSpace(string(lk.Kind)) != "" && kind == "" {
			return nil, fmt.Errorf("visual_evidence.links[%d].kind: must be one of preview, recording, report, dashboard, diff", idx)
		}
		if seen[normURL] {
			continue
		}
		seen[normURL] = true
		label := clipLabelN(lk.Label, visualevidence.LabelMaxRunes)
		if label == "" {
			label = visualevidence.LinkFallbackLabel(normURL)
		}
		out = append(out, Link{Label: label, URL: normURL, Kind: kind})
	}
	return out, nil
}
