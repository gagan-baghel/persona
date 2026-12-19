package schedule

import "testing"

func TestRunReplyIsTheRunsOwn(t *testing.T) {
	for format, codex := range chatFormats() {
		t.Run(format, func(t *testing.T) {
			items := twoRunsChat(codex, false, "key-first", "key-second").page(t)
			if reply, found := runReply(items, "key-first"); !found || reply != backfillReply {
				t.Fatalf("first run: %q (found %v), want its own answer", reply, found)
			}
			if reply, found := runReply(items, "key-second"); !found || reply != otherReply {
				t.Fatalf("second run: %q (found %v), want its own answer", reply, found)
			}
			if reply, found := runReply(items, "key-elsewhere"); found || reply != "" {
				t.Fatalf("a run whose prompt is not on the page: %q (found %v)", reply, found)
			}
			if reply, found := runReply(items, ""); found || reply != "" {
				t.Fatalf("a run with no key: %q (found %v)", reply, found)
			}
			chat := twoRunsChat(codex, false, "key-first", "key-second")
			chat.user("what changed since this morning?", false)
			chat.reply("Nothing else changed.")
			if reply, _ := runReply(chat.page(t), "key-second"); reply != otherReply {
				t.Fatalf("the owner's next message took over the run's reply: %q", reply)
			}
		})
	}
	t.Run("claude/queued into one turn", func(t *testing.T) {
		items := twoRunsChat(false, true, "key-first", "key-second").page(t)
		for _, key := range []string{"key-first", "key-second"} {
			if reply, found := runReply(items, key); !found || reply != "" {
				t.Fatalf("%s: %q (found %v): a turn that answered both runs is neither's", key, reply, found)
			}
		}
	})
}
