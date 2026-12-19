package transcript

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCompactionTailNoticeAt(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	closedItems := []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "fix bug", TS: now.Add(-2 * time.Minute)},
		{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "done", TS: now.Add(-time.Minute)},
		{ID: "d1", Role: "system", Kind: "turn_duration", TS: now.Add(-50 * time.Second)},
	}
	if key, _, ok := CompactionTailNoticeAt(closedItems); ok || key != "" {
		t.Fatalf("plain closed turn without compaction should not match: key=%q ok=%v", key, ok)
	}

	idleCompactItems := append(append([]proto.Item(nil), closedItems...),
		proto.Item{ID: "c1", Role: "system", Kind: proto.KindNotice, Text: CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: now},
		proto.Item{ID: "c2", Role: "system", Kind: proto.KindNotice, Text: CompactSummaryNotice, TS: now.Add(time.Second)},
	)
	key, at, ok := CompactionTailNoticeAt(idleCompactItems)
	if !ok || key != "d1" || !at.Equal(now.Add(time.Second)) {
		t.Fatalf("idle compaction tail = (key=%q, at=%v, ok=%v), want (d1, %v, true)", key, at, ok, now.Add(time.Second))
	}

	inTurnCompactItems := append(append([]proto.Item(nil), closedItems...),
		proto.Item{ID: "u2", Role: "user", Kind: proto.KindText, Text: "next real task", TS: now.Add(-10 * time.Second)},
		proto.Item{ID: "c3", Role: "system", Kind: proto.KindNotice, Text: CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: now},
		proto.Item{ID: "c4", Role: "system", Kind: proto.KindNotice, Text: CompactSummaryNotice, TS: now.Add(time.Second)},
	)
	if key, _, ok := CompactionTailNoticeAt(inTurnCompactItems); ok || key != "" {
		t.Fatalf("compaction during an open real turn must not match: key=%q ok=%v", key, ok)
	}
}

func TestHasOpenTurn(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	closedItems := []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "fix bug", TS: now.Add(-2 * time.Minute)},
		{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "done", TS: now.Add(-time.Minute)},
		{ID: "d1", Role: "system", Kind: "turn_duration", TS: now.Add(-50 * time.Second)},
	}
	if HasOpenTurn(nil) || HasOpenTurn(closedItems) {
		t.Fatalf("empty or closed items must not report an open turn")
	}
	idleCompact := append(append([]proto.Item(nil), closedItems...),
		proto.Item{ID: "c1", Role: "system", Kind: proto.KindNotice, Text: CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: now},
	)
	if HasOpenTurn(idleCompact) {
		t.Fatalf("compaction notice after closed turn must not report an open turn")
	}
	openPrompt := append(append([]proto.Item(nil), closedItems...),
		proto.Item{ID: "u2", Role: "user", Kind: proto.KindText, Text: "Wait, redo the iPad layout", TS: now},
	)
	if !HasOpenTurn(openPrompt) {
		t.Fatalf("user prompt after closed turn must report an open turn")
	}
	if !HasOpenTurn([]proto.Item{{ID: "t1", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", TS: now}}) {
		t.Fatalf("tool use without turn_duration must report an open turn")
	}
}
