package taskworkspace

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnerWordsTriageSetting(t *testing.T) {
	s := ownerWordsTriageSetting(testPrompts{})
	for proposed, want := range map[string]string{" \ttrue\n": "true", "false": "false", "null": ""} {
		if got, err := s.Check(json.RawMessage(proposed)); err != nil || string(got) != want {
			t.Errorf("Check(%q) = %s, %v, want %q", proposed, got, err, want)
		}
	}
	for _, invalid := range []string{"", "0", `"true"`, "{}", "[]", "true false", "\u00a0true"} {
		if _, err := s.Check(json.RawMessage(invalid)); err == nil || !strings.Contains(err.Error(), "true or false") {
			t.Errorf("Check(%q) = %v, want a boolean validation error", invalid, err)
		}
		if got := string(s.Value(json.RawMessage(invalid))); got != "false" {
			t.Errorf("Value(%q) = %s, want false", invalid, got)
		}
	}
	for stored, want := range map[string]string{"": "false", "false": "false", "null": "false", "true": "true"} {
		if got := string(s.Value(json.RawMessage(stored))); got != want {
			t.Errorf("Value(%q) = %s, want %s", stored, got, want)
		}
	}
	// The approval card's line is the catalog's, in the card's language (the words: assistant/settings).
	off, on := s.Describe(s.Value(nil), "zh-Hans"), s.Describe(s.Value(json.RawMessage("true")), "zh-Hans")
	if off != "zh-Hans:assistant-settings_tool.owner_words_triage_off" || on != "zh-Hans:assistant-settings_tool.owner_words_triage_on" {
		t.Errorf("descriptions = %q and %q", off, on)
	}
}

// The triage's interval (#28876): whole minutes from 5 to 240, null for the default (15), which is also what anything
// else stored reads as.
func TestOwnerWordsTriageEverySetting(t *testing.T) {
	s := ownerWordsTriageEverySetting(testPrompts{})
	for proposed, want := range map[string]string{"5": "5", " 30\n": "30", "240": "240", "null": ""} {
		if got, err := s.Check(json.RawMessage(proposed)); err != nil || string(got) != want {
			t.Errorf("Check(%q) = %s, %v, want %q", proposed, got, err, want)
		}
	}
	for _, invalid := range []string{"", "0", "4", "241", "-15", "1.5", "15.0", `"15"`, "true", "{}", "[]"} {
		if _, err := s.Check(json.RawMessage(invalid)); err == nil || !strings.Contains(err.Error(), "whole minutes from 5 to 240") {
			t.Errorf("Check(%q) = %v, want a range validation error", invalid, err)
		}
		if got := string(s.Value(json.RawMessage(invalid))); got != "15" {
			t.Errorf("Value(%q) = %s, want the default 15", invalid, got)
		}
	}
	for stored, want := range map[string]string{"": "15", "null": "15", "5": "5", "60": "60"} {
		if got := string(s.Value(json.RawMessage(stored))); got != want {
			t.Errorf("Value(%q) = %s, want %s", stored, got, want)
		}
	}
	if got := s.Describe(s.Value(nil), "ja"); got != "ja:assistant-settings_tool.owner_words_triage_every_line{minutes=15}" {
		t.Errorf("description = %q", got)
	}
}
