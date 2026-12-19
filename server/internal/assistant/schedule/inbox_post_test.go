package schedule

import (
	"encoding/json"
	"testing"
)

func TestInboxModeArgs(t *testing.T) {
	for in, want := range map[string]string{"": InboxOff, "off": InboxOff, "worthy": InboxWorthy, "every": InboxEvery} {
		if got, err := inboxArg(in); err != nil || got != want {
			t.Errorf("inboxArg(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := inboxArg("always"); err == nil {
		t.Error("an unknown setting is refused")
	}
	raw := map[string]json.RawMessage{"inbox": json.RawMessage(`"worthy"`)}
	if m, has, err := inboxIn(raw); err != nil || !has || m != InboxWorthy {
		t.Errorf("inboxIn: %q %v %v", m, has, err)
	}
	if _, has, err := inboxIn(map[string]json.RawMessage{}); has || err != nil {
		t.Errorf("a body without it leaves it: %v %v", has, err)
	}
	if _, _, err := inboxIn(map[string]json.RawMessage{"inbox": json.RawMessage(`null`)}); err == nil {
		t.Error("null is refused")
	}
	if err := checkInbox("sometimes"); err == nil {
		t.Error("checkInbox")
	}
}
