package visualevidence

import (
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/decisionformat"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	MetricValueMaxRunes = 36
	MetricDeltaMaxRunes = 24
)

// NormalizeMetricStatus returns the closed metric-status enum, or "" for an unknown value.
func NormalizeMetricStatus(raw string) string {
	status := strings.ToLower(strings.TrimSpace(raw))
	switch status {
	case "improved", "regressed", "unchanged", "pass", "fail", "warn":
		return status
	default:
		return ""
	}
}

// NormalizeLinkKind returns a valid card-link kind, or "".
func NormalizeLinkKind(raw proto.TodoCardLinkKind) proto.TodoCardLinkKind {
	kind := proto.TodoCardLinkKind(strings.ToLower(strings.TrimSpace(string(raw))))
	if kind.Valid() {
		return kind
	}
	return ""
}

// LinkFallbackLabel names a URL by its host, clipped to the card label budget.
func LinkFallbackLabel(raw string) string {
	if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
		return decisionformat.ClipWordSafe(parsed.Hostname(), LabelMaxRunes)
	}
	return decisionformat.ClipWordSafe(raw, LabelMaxRunes)
}

// FormatMetricDelta prefixes a metric delta with its status badge and clips it.
func FormatMetricDelta(delta, status string) string {
	d := decisionformat.ClipWordSafe(textfmt.OneLine(delta), MetricDeltaMaxRunes)
	var badge string
	switch NormalizeMetricStatus(status) {
	case "improved", "pass":
		badge = "✅"
	case "regressed", "fail":
		badge = "❌"
	case "warn":
		badge = "⚠️"
	case "unchanged":
		badge = "➖"
	}
	switch {
	case badge != "" && d != "":
		return badge + " " + d
	case badge != "":
		return badge
	default:
		return d
	}
}
