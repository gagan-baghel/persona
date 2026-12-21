package nodekit

import (
	"errors"
	"testing"
)

func TestRuntimeInterruptParams(t *testing.T) {
	if got := InterruptParams("agy-1", true); got["session_id"] != "agy-1" || got["interactive"] != true {
		t.Fatalf("interactive params = %v", got)
	}
	if got := InterruptParams("agy-1", false); got["session_id"] != "agy-1" || got["interactive"] != nil {
		t.Fatalf("programmatic params = %v, want no interactive field", got)
	}
}

func TestRuntimeInterruptAnswer(t *testing.T) {
	if got := InterruptAnswer(errors.New("no runtime"), false); got != nil {
		t.Fatalf("error answer = %v, want nil", got)
	}
	settled, ok := InterruptAnswer(nil, true).(map[string]any)
	if !ok || settled["ok"] != true || settled["settled"] != true || settled["state"] != nil {
		t.Fatalf("settled answer = %v", settled)
	}
	cancelling, ok := InterruptAnswer(nil, false).(map[string]any)
	if !ok || cancelling["ok"] != true || cancelling["state"] != "cancelling" || cancelling["settled"] != nil {
		t.Fatalf("cancelling answer = %v", cancelling)
	}
}

func TestCancelledTurnEnds(t *testing.T) {
	for _, tc := range []struct {
		name               string
		cancelled, working bool
		want               bool
	}{
		{"no acknowledged cancel", false, true, false},
		{"cancel still working", true, true, false},
		{"cancel on a non-working status", true, false, true},
	} {
		if got := CancelledTurnEnds(tc.cancelled, tc.working); got != tc.want {
			t.Errorf("%s: CancelledTurnEnds(%v, %v) = %v, want %v", tc.name, tc.cancelled, tc.working, got, tc.want)
		}
	}
}
