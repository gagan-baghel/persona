package durablehistory

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func bgClose(seq int) proto.Item {
	return proto.Item{ID: "d" + itoaTest(seq), Seq: seq, Kind: "turn_duration", TS: time.Unix(1700000000+int64(seq), 0),
		TurnDuration: &proto.TurnDuration{DurationMS: 100, Source: "test"}}
}

func bgSourceUser(seq int, text string, kind string) proto.Item {
	return proto.Item{ID: "u" + itoaTest(seq), Seq: seq, Role: "user", Kind: proto.KindText, Text: text,
		Source: &proto.MessageSource{Kind: kind, Title: "routine"}}
}

func bgText(seq int, text string) proto.Item {
	return proto.Item{ID: "a" + itoaTest(seq), Seq: seq, Role: "assistant", Kind: proto.KindText, Text: text}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// TestFinalizeItemsBackgroundThenWork proves the two folds compose cleanly: a whole background run becomes one
// scope=background placeholder without nested work folds, while ordinary real turns still get FoldWork.
func TestFinalizeItemsBackgroundThenWork(t *testing.T) {
	items := []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "real question"},
		bgText(2, "real answer"),
		bgClose(3),
		bgSourceUser(10, "patrol", proto.SourcePatrol),
		bgText(11, "patrol answer"),
		bgClose(12),
		bgSourceUser(20, "relay", proto.SourceConversation),
		bgText(21, "relay answer"),
		bgClose(22),
	}
	p := Params{FoldWork: true, FoldBackground: true, Turns: 2}
	got := FinalizeItems(items, p)
	var bgFolds int
	for _, it := range got {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			bgFolds++
			if it.Fold.Rounds != 2 {
				t.Fatalf("Rounds=%d want 2", it.Fold.Rounds)
			}
		}
	}
	if bgFolds != 1 {
		t.Fatalf("want one merged background fold, got %d: %+v", bgFolds, got)
	}
	// Raw input must remain untouched (persistence stores originals).
	if len(items) != 9 || items[2].Kind != "turn_duration" || items[3].Kind != proto.KindText {
		t.Fatal("FinalizeItems mutated its input")
	}
}

// TestFinalizeItemsBackgroundInactiveDefaultsKeepsOldBehavior ensures omitting the flag changes nothing.
func TestFinalizeItemsBackgroundInactiveKeepsOldBehavior(t *testing.T) {
	items := []proto.Item{
		bgSourceUser(10, "patrol", proto.SourcePatrol),
		bgText(11, "patrol answer"),
	}
	got := FinalizeItems(items, Params{FoldWork: true})
	for _, it := range got {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			t.Fatalf("background fold without flag: %+v", it.Fold)
		}
	}
}

// TestFinalizeItemsBackgroundRespectsPendingIDs verifies the manager-provided active set reaches the pure fold.
func TestFinalizeItemsBackgroundRespectsPendingIDs(t *testing.T) {
	items := []proto.Item{
		bgSourceUser(10, "review", proto.SourceSupervision),
		{ID: "c11", Seq: 11, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "ask-9", ToolName: "ask_user"},
		{ID: "r12", Seq: 12, Role: "user", Kind: proto.KindToolResult, ToolUseID: "ask-9", Text: "asked"},
		bgClose(13),
	}
	got := FinalizeItems(items, Params{FoldBackground: true, PendingToolUseIDs: []string{"ask-9"}})
	for _, it := range got {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			t.Fatalf("active pending card must not fold: %+v", it.Fold)
		}
	}
}

// TestWithPendingInteractionsResolvesLiveCardIDs proves the root-injected fleet callback reaches the fold's O(1)
// active set without a database or a host interface method.
func TestWithPendingInteractionsResolvesLiveCardIDs(t *testing.T) {
	var gotMachine, gotSession string
	c := New(nil, WithPendingInteractions(func(machine, sid string) []proto.Interaction {
		gotMachine, gotSession = machine, sid
		return []proto.Interaction{{ToolUseID: "ask-1"}, {ToolUseID: "ask-1"}, {ToolUseID: "ask-2"}}
	}))
	ids := c.backgroundPendingIDs("pc", "s1")
	if gotMachine != "pc" || gotSession != "s1" {
		t.Fatalf("callback args=%q,%q want pc,s1", gotMachine, gotSession)
	}
	if len(ids) != 2 || ids[0] != "ask-1" || ids[1] != "ask-2" {
		t.Fatalf("ids=%v want [ask-1 ask-2]", ids)
	}
	if ids := New(nil).backgroundPendingIDs("pc", "s1"); ids != nil {
		t.Fatalf("without injection ids=%v want nil", ids)
	}
}
