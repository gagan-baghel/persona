package schedule

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A follow-up into a conversation whose latest reply filled most of its context window asks the node to compact
// before the text; one with headroom (or an unknown context) sends exactly as before.
func TestFollowupCompactionParams(t *testing.T) {
	for _, tc := range []struct {
		name string
		sess proto.Session
		want bool
	}{
		{"nearly full", proto.Session{MachineID: "mac", SessionID: "chat-1", ContextTokens: 90, ContextWindow: 100}, true},
		{"at the share", proto.Session{MachineID: "mac", SessionID: "chat-1", ContextTokens: 85, ContextWindow: 100}, true},
		{"headroom", proto.Session{MachineID: "mac", SessionID: "chat-1", ContextTokens: 84, ContextWindow: 100}, false},
		{"unknown window", proto.Session{MachineID: "mac", SessionID: "chat-1", ContextTokens: 900_000}, false},
		{"no reply yet", proto.Session{MachineID: "mac", SessionID: "chat-1", ContextWindow: 100}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h, _ := newTransientHarness(t, "task", t.Context(), tc.sess)
			params, err := c.taskSourceParams(t.Context(),
				Task{ID: "task", MachineID: "mac", SessionID: "chat-1"}, "hi", "", h.Lang(t.Context()))
			if err != nil {
				t.Fatalf("taskSourceParams: %v", err)
			}
			if got := params["compact_if_full"] == true; got != tc.want {
				t.Fatalf("source params compact_if_full = %t, want %t (params %+v)", got, tc.want, params)
			}
			resumed := TaskResumeParamsFor(Task{ID: "task", RunSessionID: "chat-1"}, "hi", TaskExecution{}, tc.want)
			if got := resumed["compact_if_full"] == true; got != tc.want {
				t.Fatalf("resume params compact_if_full = %t, want %t (params %+v)", got, tc.want, resumed)
			}
			if TaskResumeParams(Task{ID: "task", RunSessionID: "chat-1"}, "hi", TaskExecution{})["compact_if_full"] != nil {
				t.Fatal("the legacy resume params must not ask for compaction")
			}
		})
	}
}

// A conversation the host does not know cannot be judged nearly full, so the send stays as it was.
func TestFollowupCompactionUnknownSession(t *testing.T) {
	c, h, _ := newTransientHarness(t, "task", t.Context())
	params, err := c.taskSourceParams(t.Context(),
		Task{ID: "task", MachineID: "mac", SessionID: "missing"}, "hi", "", h.Lang(t.Context()))
	if err != nil {
		t.Fatalf("taskSourceParams: %v", err)
	}
	if params["compact_if_full"] != nil {
		t.Fatalf("an unknown conversation asked for compaction: %+v", params)
	}
}
