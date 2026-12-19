package memoryapp

import (
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// ProvenanceTail renders the source tail of an unstated-place entry for the
// current conversation. It returns "" for every other mode, for a block with
// no place evidence, and when one named place is the current session or an
// ancestor of it (the locality is already evidenced here).
//
// The main conversation is the system root, so a lower place is its
// descendant and gets a tail. So do a proven conflict and an indeterminate
// comparison: the owner sees where an unstated-reach rule came from. Labels
// use Name and fall back to the stable id, deduped in evidence order.
func ProvenanceTail(w *proto.AssistantEntryWhere, place [4]string, main bool, lang string) string {
	if w == nil || w.Mode != proto.AssistantEntryApplicabilityUnstated || len(w.Places) == 0 {
		return ""
	}
	session := sessionPlaceNode(place, main)
	for _, p := range w.Places {
		switch placeCompare(referencePlaceNode(p, place[PlaceSystem]), session) {
		case placeEqual, placeAncestor:
			return ""
		}
	}
	const maxLabels = 5
	labels := make([]string, 0, min(maxLabels, len(w.Places)))
	seen := map[string]bool{}
	for _, p := range w.Places {
		label := oneLineLabel(p.Name)
		if label == "" {
			label = oneLineLabel(string(p.ID))
		}
		key := strings.ToLower(label)
		if label == "" || seen[key] {
			continue
		}
		seen[key] = true
		labels = append(labels, label)
		if len(labels) == maxLabels {
			break
		}
	}
	if len(labels) == 0 {
		return ""
	}
	l := i18n.Lang(lang)
	sep := i18n.T(l, "assistant-memory.provenance_separator")
	return i18n.T(l, "assistant-memory.provenance_tail", i18n.Args{"places": strings.Join(labels, sep)})
}

// oneLineLabel keeps a place label on the single memory line and collapses
// repeated whitespace.
func oneLineLabel(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}
