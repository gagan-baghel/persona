package turnread

import (
	"github.com/nwverse/persona/server/internal/proto"
	"testing"
)

func text(role, value string) proto.Item {
	return proto.Item{Kind: proto.KindText, Role: role, Text: value}
}
func TestSplitLastTurn(t *testing.T) {
	q := text("user", "排队的")
	q.Queued = true
	items := []proto.Item{text("user", "做 A"), text("assistant", "A 做完了"), text("user", "好了吗？"), q, text("assistant", "好了")}
	earlier, last := SplitLastTurn(items)
	if len(earlier) != 2 || len(last) != 3 {
		t.Fatalf("earlier %d, last %d", len(earlier), len(last))
	}
	if earlier, last := SplitLastTurn(items[:2]); earlier != nil || len(last) != 2 {
		t.Fatalf("one turn: %v / %v", earlier, last)
	}
}
