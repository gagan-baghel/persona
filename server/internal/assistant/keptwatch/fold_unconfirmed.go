package keptwatch

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

// SupervisionUnconfirmedOncePrefix scopes folded quiet unconfirmed-supervision notices by receiving conversation (#33163).
const SupervisionUnconfirmedOncePrefix = "supervision-unconfirmed:"

// SupervisionUnconfirmedOnceID returns the stable folding key for unconfirmed supervision notices targeting receiver.
func SupervisionUnconfirmedOnceID(receiver string) string {
	if receiver == "" {
		return ""
	}
	return SupervisionUnconfirmedOncePrefix + receiver
}

// IsSupervisionUnconfirmedOnceID reports whether id is a folded unconfirmed-supervision notice key.
func IsSupervisionUnconfirmedOnceID(id string) bool {
	return strings.HasPrefix(id, SupervisionUnconfirmedOncePrefix)
}

// SupervisionUnconfirmedNoticeText renders the localized title and body for 1 or many folded unconfirmed notices.
func SupervisionUnconfirmedNoticeText(lang i18n.Lang, count int) (title, text string) {
	title = i18n.T(lang, "assistant-conversations.relay_delivery_failed")
	if count <= 1 {
		body := i18n.T(lang, "assistant-conversations.supervision_delivery_unconfirmed")
		return title, title + "\n" + body
	}
	body := i18n.T(lang, "assistant-conversations.supervision_delivery_unconfirmed_many", i18n.Args{"count": count})
	return title, title + "\n" + body
}

// FoldQueueByOnceID removes existing unconfirmed notices for the same (tool, onceID/from) from q,
// returning the remaining slice, positive row IDs to delete, and the accumulated occurrence count.
// Legacy pre-upgrade notices without OnceID that match (tool, from) are folded in as well.
func FoldQueueByOnceID[M any](
	q []M,
	tool, onceID, from string,
	toolOf, onceOf, fromOf func(M) string,
	countOf func(M) int,
	idOf func(M) int64,
) (kept []M, evictIDs []int64, nextCount int) {
	if tool == "" || onceID == "" {
		return q, nil, 1
	}
	prior := 0
	var out []M
	for _, old := range q {
		same := toolOf(old) == tool && (onceOf(old) == onceID || (onceOf(old) == "" && from != "" && fromOf(old) == from))
		if !same {
			if out != nil {
				out = append(out, old)
			}
			continue
		}
		if out == nil {
			out = slices.Clone(q[:0])
			for _, prev := range q {
				if toolOf(prev) == tool && (onceOf(prev) == onceID || (onceOf(prev) == "" && from != "" && fromOf(prev) == from)) {
					break
				}
				out = append(out, prev)
			}
		}
		prior += max(countOf(old), 1)
		if id := idOf(old); id > 0 {
			evictIDs = append(evictIDs, id)
		}
	}
	if out == nil {
		return q, nil, 1
	}
	return out, evictIDs, prior + 1
}
