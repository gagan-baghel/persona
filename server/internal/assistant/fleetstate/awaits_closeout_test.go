package fleetstate

// The closeout / decision-to-others AwaitsReply tables moved here from the
// assistant root package (agents_reply_test.go): they pin the pure projection
// rule and its closeout text source. The root adapter is covered end-to-end by
// the real-Service wiring tests.

import (
	"testing"

	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/proto"
)

func closeoutAsks() AskTextProvider {
	return AskTextFunc(func(_, text string) string { return closeout.AskOf(text) })
}

// An older node sends no asks: the list's last words stand in when they are the whole reply, not when they were cut.
func TestDecorateAwaitsReadsShortLastText(t *testing.T) {
	s := proto.Session{Status: proto.StatusDone, State: proto.StateIdle, LastText: "改好了。要合并吗？"}
	DecorateAwaits(&s, closeoutAsks())
	if !s.AwaitsReply || s.Asks != "要合并吗？" {
		t.Fatalf("short reply: awaits %v asks %q", s.AwaitsReply, s.Asks)
	}
	s = proto.Session{Status: proto.StatusDone, State: proto.StateIdle, LastText: "要合并吗？还有很多…"}
	if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply {
		t.Fatal("a cut reply's beginning is not its close")
	}
	// A node that read the whole reply and found nothing (the user answered after it) is taken at its word.
	s = proto.Session{Status: proto.StatusDone, State: proto.StateIdle, LastText: "改好了。要合并吗？", AsksRead: true}
	if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply || s.Asks != "" {
		t.Fatalf("read by the node: awaits %v asks %q", s.AwaitsReply, s.Asks)
	}
}

// A conversational agent ends every turn on a question (#4110). When its closeout says the turn is done and needs
// nobody, the turn does not await the user's reply, whether the node read the reply (asks) or the manager reads a
// whole last_text itself; the same turn without that closeout still does; a card the agent put up with an ask tool is
// Needs You either way.
func TestAwaitsReplyHonoursCloseout(t *testing.T) {
	const question = "你最在意哪一点？"
	plain := "三个方向都列在上面了。" + question
	settled := "三个方向都列在上面了。<closeout status=\"done\" merged=\"n/a\" deployed=\"n/a\"></closeout> " + question
	for _, c := range []struct {
		name  string
		reply string
		want  bool
	}{
		{"no closeout", plain, true},
		{"closeout: done, needs nobody", settled, false},
		{"closeout: blocked on the user", "三个方向都列在上面了。<closeout status=\"blocked\"> waiting: 你选一个 </closeout> " + question, true},
	} {
		// Read by the node off the whole reply.
		s := proto.Session{Status: proto.StatusDone, State: proto.StateIdle, LastText: c.reply, Asks: closeout.AskOf(c.reply), AsksRead: true}
		if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply != c.want {
			t.Errorf("%s, read by the node: awaits %v asks %q, want %v", c.name, s.AwaitsReply, s.Asks, c.want)
		}
		// An older node: the manager reads the whole last_text.
		s = proto.Session{Status: proto.StatusDone, State: proto.StateUnread, LastText: c.reply}
		if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply != c.want {
			t.Errorf("%s, read by the manager: awaits %v asks %q, want %v", c.name, s.AwaitsReply, s.Asks, c.want)
		}
	}
	// A real ask tool: its card is pending and the session Needs You, with or without the closeout.
	for _, reply := range []string{plain, settled} {
		s := proto.Session{Status: proto.StatusBlocked, State: proto.StateNeedsYou, PendingInteractions: 1, LastText: reply,
			Asks: closeout.AskOf(reply), AsksRead: true}
		DecorateAwaits(&s, closeoutAsks())
		if s.State != proto.StateNeedsYou || s.PendingInteractions != 1 || s.AwaitsReply {
			t.Errorf("card pending, reply %q: state %s pending %d awaits %v; want Needs You from the card alone", reply, s.State, s.PendingInteractions, s.AwaitsReply)
		}
	}
}

// A coding Agent's report that leaves a decision to someone else ("要不要返工，由负责人决定。") does not wait on the
// user; a real question, or a decision left to the user, still does (#22188). Read by the node and by the manager alike.
func TestAwaitsReplyDecisionLeftToOthers(t *testing.T) {
	for _, c := range []struct {
		name, reply string
		want        bool
	}{
		{"left to the person in charge", "它的独立验收判定是「不通过」，报告已经交给负责人。要不要返工，由负责人决定。", false},
		{"real question", "两个方案都整理好了。你要 A 还是 B？", true},
		{"left to the user", "报告已经写好。要不要返工，由你决定。", true},
	} {
		s := proto.Session{Status: proto.StatusDone, State: proto.StateIdle, LastText: c.reply, Asks: closeout.AskOf(c.reply), AsksRead: true}
		if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply != c.want {
			t.Errorf("%s, read by the node: awaits %v asks %q, want %v", c.name, s.AwaitsReply, s.Asks, c.want)
		}
		s = proto.Session{Status: proto.StatusDone, State: proto.StateUnread, LastText: c.reply}
		if DecorateAwaits(&s, closeoutAsks()); s.AwaitsReply != c.want {
			t.Errorf("%s, read by the manager: awaits %v asks %q, want %v", c.name, s.AwaitsReply, s.Asks, c.want)
		}
	}
}
