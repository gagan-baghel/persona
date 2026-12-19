package inboxview_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/inboxview"
)

// What a batch's text gives each event: the lines of its messages (an id as a
// word of its own: m1 is not m10; id=<id>, else the last id a line names: an
// answer naming what it answers is still its own), continuation lines with
// them, the heading with new events; a text naming none is the whole text.
func TestEventText(t *testing.T) {
	text := "群：示例\n[1] 甲：一 (m1)\n  接着说\n[2] 乙：二，回 m1 (m10)\n[3] 丙：三 (id=m2, 回复 m10)"
	all := []string{"m1", "m10", "m2"}
	for _, c := range []struct {
		mine []string
		head bool
		want string
	}{
		{[]string{"m1"}, true, "群：示例\n[1] 甲：一 (m1)\n  接着说"},
		{[]string{"m10"}, false, "[2] 乙：二，回 m1 (m10)"},
		{[]string{"m1", "m2"}, false, "[1] 甲：一 (m1)\n  接着说\n[3] 丙：三 (id=m2, 回复 m10)"},
	} {
		if got := inboxview.EventText(text, all, c.mine, c.head); got != c.want {
			t.Errorf("%v: %q", c.mine, got)
		}
	}
	if got := inboxview.EventText("没有 id 的文字", all, []string{"m1"}, true); got != "没有 id 的文字" {
		t.Errorf("no ids: %q", got)
	}
}
