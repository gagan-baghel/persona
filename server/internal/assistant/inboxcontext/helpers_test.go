package inboxcontext

import (
	"testing"
)

func TestSettleMessageHelpers(t *testing.T) {
	got := ParseSettleMessages(`{"more":true,"messages":[{"id":"a","pos":"1","mine":true},{"id":"b","pos":"2","text":"trunc`)
	if len(got) != 1 || got[0].ID() != "a" || !got[0].Mine() {
		t.Fatalf("ParseSettleMessages = %+v", got)
	}
	if !PositionAfter("1000", "999") || PositionAfter("999", "1000") || PositionAfter("x", "1") {
		t.Fatal("PositionAfter mismatch")
	}
	if id := ExtractLastContextID("[10:00] A: hi (id=m1)\n[10:01] B: ok (id=m2, reply)"); id != "m2" {
		t.Fatalf("ExtractLastContextID = %q", id)
	}
	if floor := SettleFloor("10", "5"); floor != "10" {
		t.Fatalf("SettleFloor = %q", floor)
	}
	msgs := []SettleMessage{NewSettleMessage("m2", "1056", "", "Me", "done", "m1", "", true)}
	how, at, newest := EvalSettleVerdict("m1", "(id=m1)", "1050", "", "", false, nil, msgs)
	if how != SettledReplied || at != "1056" || newest != "1056" {
		t.Fatalf("EvalSettleVerdict = (%q, %q, %q)", how, at, newest)
	}
}
