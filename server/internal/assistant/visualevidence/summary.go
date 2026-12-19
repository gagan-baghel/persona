package visualevidence

import (
	"strings"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Summary renders the compact evidence cue. Zero counts produce "".
func Summary(l i18n.Lang, screenshots, metrics, links int) string {
	var parts []string
	if screenshots > 0 {
		parts = append(parts, i18n.T(l, "assistant-reports.decision_visual_count_screenshots", i18n.Args{"count": screenshots}))
	}
	if metrics > 0 {
		parts = append(parts, i18n.T(l, "assistant-reports.decision_visual_count_metrics", i18n.Args{"count": metrics}))
	}
	if links > 0 {
		parts = append(parts, i18n.T(l, "assistant-reports.decision_visual_count_links", i18n.Args{"count": links}))
	}
	return strings.Join(parts, " · ")
}

func MetaCue(l i18n.Lang, summary string) string {
	if summary == "" {
		return ""
	}
	return i18n.T(l, "assistant-reports.decision_visual_cue", i18n.Args{"summary": summary})
}

func PanelTitle(l i18n.Lang, summary string, hasFollowUp bool) string {
	if hasFollowUp {
		return i18n.T(l, "assistant-reports.decision_details_visual_with_send_title")
	}
	if summary == "" {
		return i18n.T(l, "assistant-reports.decision_details_title")
	}
	return i18n.T(l, "assistant-reports.decision_details_visual_title", i18n.Args{"summary": summary})
}

func LinkKindLabel(l i18n.Lang, kind proto.TodoCardLinkKind) string {
	switch NormalizeLinkKind(kind) {
	case "preview":
		return i18n.T(l, "assistant-reports.decision_visual_link_kind_preview")
	case "recording":
		return i18n.T(l, "assistant-reports.decision_visual_link_kind_recording")
	case "report":
		return i18n.T(l, "assistant-reports.decision_visual_link_kind_report")
	case "dashboard":
		return i18n.T(l, "assistant-reports.decision_visual_link_kind_dashboard")
	case "diff":
		return i18n.T(l, "assistant-reports.decision_visual_link_kind_diff")
	default:
		return ""
	}
}

// UniqueLinkCount counts distinct normalized URLs up to maxLinks, stopping after maxLinks entries.
func UniqueLinkCount(urls []string, maxLinks int) int {
	seen := map[string]bool{}
	n := 0
	for _, raw := range urls {
		if n >= maxLinks {
			break
		}
		u, ok := botcard.NormalizeVisualURL(strings.TrimSpace(raw))
		if ok && !seen[u] {
			seen[u] = true
			n++
		}
	}
	return n
}
