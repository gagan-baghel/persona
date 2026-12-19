package cardreport

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/visualevidence"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/proto"
)

// MaxViewLinks is the visual-evidence card link budget (visualEvidenceMaxLinks in the root).
const MaxViewLinks = 4

// LabelMax is the card label rune budget for evidence links.
const LabelMax = 60

// ViewLink is the sanitized client-facing card link.
type ViewLink = proto.TodoCardLink

// ToViewLinks runs the render-time link policy previously inline in
// visualEvidence.ToTodoView: strict http(s) normalization, dedup and label clipping. Links are
// already materialized to hub http(s) URLs by task_review, so local references never reach here.
func ToViewLinks(in []ViewLink) []ViewLink {
	out := make([]ViewLink, 0, len(in))
	seen := map[string]bool{}
	for _, lk := range in {
		if len(out) >= MaxViewLinks {
			break
		}
		u, ok := botcard.NormalizeVisualURL(strings.TrimSpace(lk.URL))
		if !ok || seen[u] {
			continue
		}
		seen[u] = true
		label := clipLabelN(lk.Label, LabelMax)
		if label == "" {
			label = visualevidence.LinkFallbackLabel(u)
		}
		out = append(out, ViewLink{Label: label, URL: u, Kind: visualevidence.NormalizeLinkKind(lk.Kind)})
	}
	return out
}
