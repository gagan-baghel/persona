package runtimeextras

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestObservedModes(t *testing.T) {
	params := json.RawMessage(`{"sessions":[
		{"session_id":"agy-one","observed_mode":"acceptEdits"},
		{"session_id":"agy-two","observed_mode":" default "},
		{"session_id":"agy-three","observed_mode":""},
		{"session_id":"agy-four"}
	]}`)
	got := ObservedModes(params)
	want := map[string]string{"agy-one": "acceptEdits", "agy-two": "default"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observed modes = %#v, want %#v", got, want)
	}
	for _, raw := range []string{`{}`, `{"sessions":null}`, `{"sessions":{}}`, `[`, `{"sessions":[{"observed_mode":7}]}`} {
		if got := ObservedModes(json.RawMessage(raw)); got != nil {
			t.Errorf("%s: observed modes = %#v, want nil", raw, got)
		}
	}
}

func TestModeBaselineTracksRecoveryBeforeRepeatedDrift(t *testing.T) {
	var b ModeBaseline
	check := func(name, id, requested, observed string, fallback, wantReport bool, wantFrom string) {
		t.Helper()
		from, report := b.Observe(id, requested, observed, fallback)
		if report != wantReport || from != wantFrom {
			t.Fatalf("%s: Observe = (%q, %v), want (%q, %v)", name, from, report, wantFrom, wantReport)
		}
	}
	check("first drift", "s1", "bypassPermissions", "acceptEdits", false, true, "")
	check("unchanged drift", "s1", "bypassPermissions", "acceptEdits", false, false, "acceptEdits")
	check("recovery", "s1", "bypassPermissions", "bypassPermissions", false, false, "acceptEdits")
	check("same value after recovery", "s1", "bypassPermissions", "bypassPermissions", false, false, "bypassPermissions")
	check("repeated drift", "s1", "bypassPermissions", "acceptEdits", false, true, "bypassPermissions")
	check("second recovery", "s1", "bypassPermissions", "bypassPermissions", false, false, "acceptEdits")
	check("different drift after recovery", "s1", "bypassPermissions", "default", false, true, "bypassPermissions")
	check("another session", "s2", "plan", "default", false, true, "")
	check("known auto fallback", "s3", "auto", "bypassPermissions", true, false, "")
	check("unchanged auto fallback", "s3", "auto", "bypassPermissions", true, false, "bypassPermissions")
}

func TestResumeArgvs(t *testing.T) {
	validID := func(id string) bool { return id == "good" }
	params := json.RawMessage(`{"sessions":[
		{"session_id":"good","resume_argv":["pi","--session","one"]},
		{"session_id":"bad-id","resume_argv":["pi"]},
		{"session_id":"good","resume_argv":[]},
		{"session_id":"good","resume_argv":["pi","bad\nword"]}
	]}`)
	got := ResumeArgvs(params, validID)
	want := map[string][]string{"good": {"pi", "--session", "one"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resume argvs = %#v, want %#v", got, want)
	}
	if !Resumable("good", []string{"pi"}, validID) || Resumable("other", []string{"pi"}, validID) {
		t.Fatal("Resumable did not apply the node's session-id rule")
	}
}
