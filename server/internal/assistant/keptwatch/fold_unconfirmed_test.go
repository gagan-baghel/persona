package keptwatch

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

type foldTestMsg struct {
	id        int64
	tool      string
	from      string
	onceID    string
	foldCount int
}

func TestFoldQueueByOnceID(t *testing.T) {
	toolOf := func(m foldTestMsg) string { return m.tool }
	onceOf := func(m foldTestMsg) string { return m.onceID }
	fromOf := func(m foldTestMsg) string { return m.from }
	countOf := func(m foldTestMsg) int { return m.foldCount }
	idOf := func(m foldTestMsg) int64 { return m.id }

	onceConv2 := SupervisionUnconfirmedOnceID("conv2")
	q := []foldTestMsg{
		{id: 1, tool: "conversation_send", from: "other"},
		{id: 2, tool: "relay_refusal", from: "conv2", onceID: ""}, // pre-upgrade notice without OnceID
		{id: 3, tool: "relay_refusal", from: "conv3", onceID: SupervisionUnconfirmedOnceID("conv3"), foldCount: 1},
		{id: 4, tool: "relay_refusal", from: "conv2", onceID: onceConv2, foldCount: 2},
	}

	kept, evictIDs, nextCount := FoldQueueByOnceID(q, "relay_refusal", onceConv2, "conv2", toolOf, onceOf, fromOf, countOf, idOf)
	if nextCount != 4 {
		t.Fatalf("nextCount = %d, want 4 (1 legacy + 2 folded + 1 new)", nextCount)
	}
	if len(kept) != 2 || kept[0].id != 1 || kept[1].id != 3 {
		t.Fatalf("kept = %+v, want ids [1, 3]", kept)
	}
	if len(evictIDs) != 2 || evictIDs[0] != 2 || evictIDs[1] != 4 {
		t.Fatalf("evictIDs = %v, want [2 4]", evictIDs)
	}

	// No existing match leaves queue untouched with count 1.
	kept2, evict2, count2 := FoldQueueByOnceID(kept, "relay_refusal", SupervisionUnconfirmedOnceID("conv9"), "conv9", toolOf, onceOf, fromOf, countOf, idOf)
	if count2 != 1 || len(evict2) != 0 || len(kept2) != 2 {
		t.Fatalf("no-match fold = (len=%d, evict=%v, count=%d), want (2, [], 1)", len(kept2), evict2, count2)
	}
}

func TestSupervisionUnconfirmedNoticeTextTrilingual(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		title1, text1 := SupervisionUnconfirmedNoticeText(lang, 1)
		title3, text3 := SupervisionUnconfirmedNoticeText(lang, 3)
		if title1 == "" || title1 != title3 {
			t.Fatalf("lang %s titles mismatch: %q vs %q", lang, title1, title3)
		}
		if !strings.HasPrefix(text1, title1+"\n") || !strings.HasPrefix(text3, title3+"\n") {
			t.Fatalf("lang %s unexpected text framing: %q / %q", lang, text1, text3)
		}
		if text1 == text3 || !strings.Contains(text3, "3") {
			t.Fatalf("lang %s folded notice did not include count 3: %q", lang, text3)
		}
	}
}
