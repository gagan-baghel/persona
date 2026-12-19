package fleetstate

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A reply reminder is keyed by the question it waits on: the same stop of the
// same agent is one key, a new question (a later stop) another.
func TestReplyRelatedKeyedByQuestion(t *testing.T) {
	at := time.Date(2026, 11, 14, 23, 0, 0, 0, time.UTC)
	a := ReplyRelatedKey(proto.Session{SessionID: "s1", UpdatedAt: at})
	if a != ReplyRelatedKey(proto.Session{SessionID: "s1", UpdatedAt: at}) {
		t.Fatal("one question, two keys")
	}
	if a == ReplyRelatedKey(proto.Session{SessionID: "s1", UpdatedAt: at.Add(time.Minute)}) {
		t.Fatal("two questions of one agent share a key")
	}
	if a == ReplyRelatedKey(proto.Session{SessionID: "s2", UpdatedAt: at}) {
		t.Fatal("two agents share a key")
	}
}

func TestAwaitingReplyRows(t *testing.T) {
	rows := []proto.Session{
		{SessionID: "a", State: proto.StateIdle, AwaitsReply: true},
		{SessionID: "b", State: proto.StateUnread, AwaitsReply: true}, // reminder candidates are idle only
		{SessionID: "c", State: proto.StateIdle},
	}
	got := AwaitingReplyRows(rows)
	if len(got) != 1 || got[0].SessionID != "a" {
		t.Fatalf("AwaitingReplyRows = %+v, want only idle awaiting a", got)
	}
}

func TestMayAsk(t *testing.T) {
	for _, c := range []struct {
		name   string
		sess   proto.Session
		triage bool
		want   bool
	}{
		{"working never", proto.Session{Status: proto.StatusWorking}, true, false},
		{"done with asks", proto.Session{Status: proto.StatusDone, Asks: "?"}, false, true},
		{"idle unread last text", proto.Session{Status: proto.StatusIdle, LastText: "?"}, false, true},
		{"done read no asks", proto.Session{Status: proto.StatusDone, AsksRead: true}, false, false},
		{"triage any stopped", proto.Session{Status: proto.StatusIdle}, true, true},
	} {
		if got := MayAsk(&c.sess, c.triage); got != c.want {
			t.Errorf("%s: MayAsk = %v, want %v", c.name, got, c.want)
		}
	}
}
