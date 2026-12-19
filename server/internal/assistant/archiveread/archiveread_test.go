package archiveread

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSettleClearsUnreadMarkersWithoutMutatingSharedWork(t *testing.T) {
	sharedWork := &proto.WorkState{Phase: proto.WorkDone, JustFinished: true, Line: "Done"}
	row := proto.Session{
		SessionID:    "arch-1",
		Archived:     true,
		State:        proto.StateUnread,
		UnseenResult: true,
		AwaitsReply:  true,
		Work:         sharedWork,
	}
	Settle(&row)
	if row.State != proto.StateIdle || row.UnseenResult || row.AwaitsReply {
		t.Fatalf("archived row kept unread state: %+v", row)
	}
	if row.Work == nil || row.Work.JustFinished {
		t.Fatalf("archived row kept JustFinished: %+v", row.Work)
	}
	if !sharedWork.JustFinished {
		t.Fatal("Settle mutated caller's shared WorkState pointer")
	}

	// Non-archived rows stay untouched.
	active := proto.Session{
		SessionID:    "live-1",
		Archived:     false,
		State:        proto.StateUnread,
		UnseenResult: true,
		AwaitsReply:  true,
		Work:         sharedWork,
	}
	Settle(&active)
	if active.State != proto.StateUnread || !active.UnseenResult || !active.AwaitsReply || !active.Work.JustFinished {
		t.Fatalf("Settle altered non-archived row: %+v", active)
	}
}

func TestReceiptTimeAndIDs(t *testing.T) {
	now := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	if got, ok := ReceiptTime(now, now.Add(-time.Minute), time.Time{}); !ok || !got.Equal(now) {
		t.Fatalf("past updatedAt: got (%v, %v), want (%v, true)", got, ok, now)
	}
	// Clock skew: updatedAt slightly ahead of wall clock advances seen_at to cover updatedAt.
	skew := now.Add(30 * time.Second)
	if got, ok := ReceiptTime(now, skew, time.Time{}); !ok || !got.Equal(skew) {
		t.Fatalf("future updatedAt: got (%v, %v), want (%v, true)", got, ok, skew)
	}
	// Monotonic: newer existing seen_at is preserved without redundant writes.
	later := now.Add(5 * time.Minute)
	if got, ok := ReceiptTime(now, skew, later); ok || !got.Equal(later) {
		t.Fatalf("newer existing seen_at: got (%v, %v), want (%v, false)", got, ok, later)
	}

	row := proto.Session{SessionID: "agy-w1-p1"}
	row.SetAliases([]string{"agy-conv1", "agy-w0-p0", "agy-w1-p1", ""})
	gotIDs := ReceiptIDs(row, "agy-conv1")
	wantIDs := []string{"agy-w1-p1", "agy-conv1", "agy-w0-p0"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("ReceiptIDs = %v, want %v", gotIDs, wantIDs)
	}
}

func TestSnapshotKeepsStopCauseWithoutLiveControls(t *testing.T) {
	for _, cause := range []proto.StopCause{
		proto.StopTaskCompleted, proto.StopIdle, proto.StopRestart, proto.StopUser, proto.StopUnknown, "future-cause",
	} {
		t.Run(string(cause), func(t *testing.T) {
			c := proto.Session{
				MachineID: "box", SessionID: "stop0001", Status: proto.StatusOffline, State: proto.StateOffline,
				SourceKind: "codex_history", ReadOnlyReason: "The linked to-do was closed.",
				Capabilities: &proto.SessionCapabilities{
					Read: true, Send: true, Terminal: true, Attach: true, Interrupt: true, Approve: true,
					StopCause: cause, Modes: proto.CanModes(true), Model: proto.CanModes(true),
				},
			}
			snapshot := Snapshot(c)
			want := &proto.SessionCapabilities{Read: true, Terminal: true, StopCause: cause}
			if !reflect.DeepEqual(snapshot.Capabilities, want) || snapshot.Status != proto.StatusOffline || snapshot.Capabilities.Send {
				t.Fatalf("lost stopped provenance or retained live controls: %+v", snapshot.Capabilities)
			}
			if snapshot.ReadOnlyReason != c.ReadOnlyReason {
				t.Fatalf("lost closed-task reason: %q, want %q", snapshot.ReadOnlyReason, c.ReadOnlyReason)
			}
		})
	}
	c := proto.Session{MachineID: "box", SessionID: "stop0001", Capabilities: nil}
	if got := Snapshot(c).Capabilities; !reflect.DeepEqual(got, &proto.SessionCapabilities{Read: true}) {
		t.Fatalf("snapshot inferred capabilities: %+v", got)
	}
	for _, reason := range []string{proto.ReadOnlyAgyTerminal, proto.ReadOnlyAgyTerminalBefore22853} {
		c.ReadOnlyReason = reason
		if got := Snapshot(c).ReadOnlyReason; got != "" {
			t.Fatalf("archived a passing reason: %q", got)
		}
	}
}

func TestOverlayClosed(t *testing.T) {
	row := proto.Session{
		SessionID:    "s1",
		Archived:     true,
		PaneID:       "p1",
		Status:       proto.StatusIdle,
		State:        proto.StateIdle,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopTaskCompleted},
	}
	OverlayClosed(&row, time.Now().UTC(), "Task closed", false)
	if row.Status != proto.StatusOffline || row.State != proto.StateOffline || row.ReadOnlyReason != "Task closed" {
		t.Fatalf("unexpected overlaid row: %+v", row)
	}
	if row.Capabilities == nil || !row.Capabilities.Read || !row.Capabilities.Terminal || row.Capabilities.Send || row.Capabilities.StopCause != proto.StopTaskCompleted {
		t.Fatalf("unexpected overlaid caps: %+v", row.Capabilities)
	}
}

func TestRuntimeListIDMatchesJSONMarshal(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"mac", "claude-11111111-2222-4333-8444-555555555555"},
		{"box-01", "session:with/safe_punct.~@#%^*()+=[]{}|;',?"},
		{`quote"machine`, `back\slash`},
		{"<html&tag>", "a<b&c>d"},
		{"ctrl\x00nul", "line\nbreak\tand\rcarriage"},
		{"unit\x1fsep", "del\x7fchar"},
		{"\u4f1a\u8bdd", "\u6d4b\u8bd5-\U0001f680"},
		{"line\u2028sep", "para\u2029sep"},
		{"bad\xffutf8", "more\xfe\x80bytes"},
		{strings.Repeat("m", 96), strings.Repeat("s", 96)},
		{strings.Repeat("a", 80) + "<", strings.Repeat("b", 80) + `"`},
	}
	for b := range 256 {
		s := string([]byte{'x', byte(b), 'y'})
		cases = append(cases, [2]string{s, "sess"}, [2]string{"mach", s})
	}
	for _, tc := range cases {
		raw, err := json.Marshal([2]string{tc[0], tc[1]})
		if err != nil {
			t.Fatalf("marshal %q %q: %v", tc[0], tc[1], err)
		}
		want := string(raw)
		got := RuntimeListID(tc[0], tc[1])
		if got != want {
			t.Fatalf("RuntimeListID(%q, %q) = %q, want %q", tc[0], tc[1], got, want)
		}
		m := map[string]int{want: 42}
		if v, ok := LookupRuntimeListID(m, tc[0], tc[1]); !ok || v != 42 {
			t.Fatalf("LookupRuntimeListID(%q, %q) = (%d, %v), want (42, true)", tc[0], tc[1], v, ok)
		}
	}
}
