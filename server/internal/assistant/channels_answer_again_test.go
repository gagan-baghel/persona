//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// A turn reported over before its last words are in the transcript waits for them (tool calls, then a long answer).
func TestTurnOverBeforeItsWordsAreWrittenWaitsForThem(t *testing.T) {
	s, h, sent, r, clock := endedRunHub(t)
	s.checkChannelRun(r.ID)
	if len(*sent) != 0 || sendOnceText(h.Hub.(*fakeHub)) != "" {
		t.Fatalf("answered before the words were in: %v", *sent)
	}
	h.items = append(h.items, proto.Item{ID: "a4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "长长的结论"})
	clock(2 * time.Second)
	s.checkChannelRun(r.ID)
	if got := sentText(*sent); !strings.Contains(got, "长长的结论") || strings.Contains(got, "没有文字回答") {
		t.Fatalf("answer %q", got)
	}
}

// Still nothing after a few seconds: the conversation is asked once for its answer, and that answer goes out.
func TestNoAnswerAsksTheConversationAgain(t *testing.T) {
	s, h, sent, r, clock := endedRunHub(t)
	s.checkChannelRun(r.ID)
	clock(channel.AnswerSettle + time.Second)
	s.checkChannelRun(r.ID)
	ask := sendOnceText(h.Hub.(*fakeHub))
	if len(*sent) != 0 || !strings.Contains(ask, "最终回答") || !r.Asked() {
		t.Fatalf("not asked again: sent %v, ask %q, run %+v", *sent, ask, r)
	}
	h.items = append(h.items,
		proto.Item{ID: "u5", Seq: 5, Role: "user", Kind: proto.KindText, Text: ask, ClientMsgID: r.MsgIDs[0]},
		proto.Item{ID: "a6", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "补上的回答"})
	clock(30 * time.Second)
	s.checkChannelRun(r.ID)
	if got := sentText(*sent); got != "补上的回答" && !strings.Contains(got, "补上的回答") {
		t.Fatalf("answer %q", got)
	}
}

// A placeholder ("No response requested.") is no answer; asked again and still a placeholder, the owner is told why.
func TestPlaceholderAnswerSaysWhy(t *testing.T) {
	s, h, sent, r, clock := endedRunHub(t)
	h.items = append(h.items, proto.Item{ID: "a4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "No response requested."})
	s.checkChannelRun(r.ID)
	clock(channel.AnswerSettle + time.Second)
	s.checkChannelRun(r.ID)
	if !r.Asked() || len(*sent) != 0 {
		t.Fatalf("placeholder answered: %v", *sent)
	}
	h.items = append(h.items,
		proto.Item{ID: "u5", Seq: 5, Role: "user", Kind: proto.KindText, Text: "请把", ClientMsgID: r.MsgIDs[0]},
		proto.Item{ID: "a6", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "No response requested."})
	clock(30 * time.Second)
	s.checkChannelRun(r.ID)
	clock(channel.AnswerSettle + time.Second)
	s.checkChannelRun(r.ID)
	got := sentText(*sent)
	if !strings.Contains(got, "这一轮没产出回答，原因：") || !strings.Contains(got, "No response requested.") {
		t.Fatalf("answer %q", got)
	}
	if strings.Count(sendOnceText(h.Hub.(*fakeHub)), "最终回答") > 1 {
		t.Fatalf("asked twice")
	}
}

// A normal end (the answer, then the line with the turn's duration) goes out at once, not after the settle wait.
func TestAnswerBeforeTheDurationLineGoesOutAtOnce(t *testing.T) {
	s, h, sent, r, _ := endedRunHub(t)
	h.items = append(h.items,
		proto.Item{ID: "a4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "结论"},
		proto.Item{ID: "d5", Seq: 5, Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{}})
	s.checkChannelRun(r.ID)
	if got := sentText(*sent); !strings.Contains(got, "结论") {
		t.Fatalf("waited: %q", got)
	}
}

// Read as unsettled, then working again: the next end waits afresh rather than counting the old wait.
func TestSettleWaitStartsAgainAfterWorking(t *testing.T) {
	s, h, sent, r, clock := endedRunHub(t)
	s.checkChannelRun(r.ID) // ends on a tool result: waits
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusWorking})
	clock(time.Minute)
	s.checkChannelRun(r.ID)
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true})
	clock(time.Second)
	s.checkChannelRun(r.ID)
	if len(*sent) != 0 || r.Asked() {
		t.Fatalf("the old wait counted: sent %v, asked %v", *sent, r.Asked())
	}
}

// A message another sender put in mid-turn (it carries its own client_msg_id) and a context compaction after it do not end
// the run's turn: the answer is the words after them, not the passing line before, sent in its place before (#31323).
func TestChannelRunAnswersAfterAnAbsorbedMessageAndCompaction(t *testing.T) {
	s, h, sent, r, _ := endedRunHub(t)
	h.items = append(h.items[:1],
		proto.Item{ID: "a2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Checking each machine now."},
		proto.Item{ID: "t3", Seq: 3, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu1", ToolName: "Bash"}, proto.Item{ID: "r4", Seq: 4, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu1"},
		proto.Item{ID: "q5", Seq: 5, Role: "user", Kind: proto.KindText, Text: "from the app, mid-turn", ClientMsgID: "app-7", Queued: true},
		proto.Item{ID: "n6", Seq: 6, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}}, proto.Item{ID: "n7", Seq: 7, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice},
		proto.Item{ID: "a8", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "All three machines are healthy."})
	s.checkChannelRun(r.ID)
	if got := sentText(*sent); got != "All three machines are healthy." || len(s.channelRuns("examplechat")) != 0 {
		t.Fatalf("sent %q, runs %+v", got, s.channelRuns("examplechat"))
	}
}

// Held while the turn is still in a tool call, then read again after the hold: the settle wait starts afresh, not
// with the mark from before the hold (#31662 review).
func TestSettleWaitStartsAgainAfterAnInFlightWait(t *testing.T) {
	s, h, sent, r, clock := endedRunHub(t)
	s.checkChannelRun(r.ID)
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	h.items = append(h.items, proto.Item{ID: "a4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Checking."},
		proto.Item{ID: "t5", Seq: 5, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu2", TS: at},
		proto.Item{ID: "r6", Seq: 6, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu2", TS: at})
	clock(30 * time.Second)
	s.checkChannelRun(r.ID)
	clock(4 * time.Minute)
	s.checkChannelRun(r.ID)
	if len(*sent) != 0 || r.Asked() {
		t.Fatalf("the settle wait from before the hold counted: sent %v, asked %v", *sent, r.Asked())
	}
}
