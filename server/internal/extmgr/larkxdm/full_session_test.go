package larkxdm

import (
	"context"
	"encoding/json"
	"testing"
)

func TestParseConfigFullSessionDefaultOffAndToggle(t *testing.T) {
	if cfg := parseConfig(json.RawMessage(`{"guest_dm_enabled":true}`)); cfg.fullSession {
		t.Fatal("guest_dm_full_session must default to false")
	}
	if cfg := parseConfig(json.RawMessage(`{"guest_dm_enabled":true,"guest_dm_full_session":true}`)); !cfg.fullSession {
		t.Fatal("guest_dm_full_session=true was not parsed")
	}
	if cfg := parseConfig(json.RawMessage(`{"guest_dm_full_session":true,`)); cfg.fullSession {
		t.Fatal("invalid JSON must fail closed with fullSession=false")
	}
}

func TestReceiveFullSessionFlagForwarded(t *testing.T) {
	raw := json.RawMessage(`{
		"guest_dm_enabled": true, "guest_dm_mode": "all_confirm",
		"guest_dm_allowed_senders": ["u1"], "guest_dm_allowed_chats": ["oc1"],
		"guest_dm_full_session": true, "guest_dm_review": "model_and_rules"
	}`)
	h := &phase1Host{raw: raw}
	var s Service
	if _, err := s.Receive(context.Background(), h, phase1Message("om_full_1", "u1", "oc1")); err != nil {
		t.Fatal(err)
	}
	if len(h.turns) != 1 || !h.turns[0].FullSession {
		t.Fatalf("FullSession flag not forwarded on admitted turn: %+v", h.turns)
	}
}
