package github

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestWholeID(t *testing.T) {
	if got := wholeID(json.RawMessage(" 1234567\n")); got != "1234567" {
		t.Fatalf("wholeID(whitespace-padded) = %q, want 1234567", got)
	}
	for _, badID := range []string{"+123", "0123"} {
		if got := wholeID(json.RawMessage(badID)); got != "" {
			t.Fatalf("wholeID(%q) = %q, want empty", badID, got)
		}
	}
}

func TestWriteRequiresPostAndNeverRetries(t *testing.T) {
	valid := func(repo string) bool { return repo == "example/repo" }
	args := json.RawMessage(`{"repo":"example/repo","number":12,"body":"ok","event":"COMMENT"}`)
	for _, name := range ActionNames() {
		var readonly Post
		if _, err := readonly.DoRef(t.Context(), name, args, valid); err == nil {
			t.Fatalf("read-only source accepted %s", name)
		}
		calls := 0
		lost := errors.New("response lost")
		post := Post(func(context.Context, string, []byte, any) error {
			calls++
			return lost
		})
		got, err := post.DoRef(t.Context(), name, args, valid)
		if err != lost || calls != 1 || got != (WriteResult{}) {
			t.Fatalf("%s: result=%+v err=%v attempts=%d", name, got, err, calls)
		}
	}
}
