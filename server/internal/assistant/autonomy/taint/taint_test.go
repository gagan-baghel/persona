package taint

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestExternalDataTurnTaintingAndDetectors(t *testing.T) {
	// Context propagation.
	base := context.Background()
	if IsExternalDataTurnContext(base) {
		t.Fatal("background context should not be tainted")
	}
	if !IsExternalDataTurnContext(WithExternalDataTurnContext(base)) {
		t.Fatal("tagged context must report tainted")
	}

	// Pure detectors.
	if r := DetectExternalDataTurn("hello", nil, true); r != "meeting_turn" {
		t.Fatalf("meeting detector = %q", r)
	}
	if r := DetectExternalDataTurn("hello", &proto.MessageSource{Kind: proto.SourceExtension}, false); r != "extension_event" {
		t.Fatalf("extension detector = %q", r)
	}
	if r := DetectExternalDataTurn("hello", &proto.MessageSource{Kind: proto.SourceNotice, Title: "Inbox"}, false); r != "inbox_notice" {
		t.Fatalf("inbox notice detector = %q", r)
	}
	if r := DetectExternalDataTurn("prefix <persona-untrusted-inbox-event>body</persona-untrusted-inbox-event>", nil, false); r != "inbox_forward_event" {
		t.Fatalf("inbox forward detector = %q", r)
	}
	if r := DetectExternalDataTurn("prefix <persona_inbox_event>body</persona_inbox_event>", nil, false); r != "external_inbox_event" {
		t.Fatalf("external inbox detector = %q", r)
	}
	if r := DetectExternalDataTurn("plain owner request", nil, false); r != "" {
		t.Fatalf("clean owner request unexpectedly tainted: %q", r)
	}
	if r := DetectExternalDataSend("shared link", true); r != "external_share_via" {
		t.Fatalf("viaMarked send detector = %q", r)
	}

	// Tracker taint mark, clear, machine scoping, TTL expiry, and bounded capacity.
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	eng := New(func() time.Time { return now })
	eng.MarkExternalDataTurn("srv", "main-1", "inbox_forward_event", now)
	if !eng.HasExternalDataTurn("srv", "main-1", now) {
		t.Fatal("expected session main-1 on srv to be tainted")
	}
	if eng.HasExternalDataTurn("other-machine", "main-1", now) {
		t.Fatal("taint on srv must not affect other-machine")
	}
	// TTL expiration clears automatically.
	if eng.HasExternalDataTurn("srv", "main-1", now.Add(ExternalDataTurnTTL+time.Second)) {
		t.Fatal("taint should expire after ExternalDataTurnTTL")
	}
	// Explicit clear removes taint.
	eng.MarkExternalDataTurn("srv", "main-1", "extension_event", now)
	eng.ClearExternalDataTurn("srv", "main-1")
	if eng.HasExternalDataTurn("srv", "main-1", now) {
		t.Fatal("ClearExternalDataTurn should clear taint")
	}
	// Bounded map cap does not grow past maxExternalDataMarks.
	for i := range maxExternalDataMarks + 10 {
		eng.MarkExternalDataTurn("srv", fmt.Sprintf("sess-%04d", i), "inbox_notice", now.Add(time.Duration(i)*time.Second))
	}
	if !eng.HasExternalDataTurn("srv", fmt.Sprintf("sess-%04d", maxExternalDataMarks+9), now.Add(time.Hour)) {
		t.Fatal("newest taint mark should survive eviction")
	}
}

func TestExternalDataTurnMultiMachineIsolationAndWildcards(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("distinct machines sharing a session ID keep independent taint marks", func(t *testing.T) {
		eng := New(func() time.Time { return now })
		eng.MarkExternalDataTurn("mac-a", "main", "inbox_forward_event", now)
		eng.MarkExternalDataTurn("mac-b", "main", "extension_event", now.Add(time.Second))

		if !eng.HasExternalDataTurn("mac-a", "main", now.Add(2*time.Second)) {
			t.Fatal("mac-a taint mark was overwritten by mac-b sharing session ID")
		}
		if !eng.HasExternalDataTurn("mac-b", "main", now.Add(2*time.Second)) {
			t.Fatal("mac-b taint mark missing")
		}
		if eng.HasExternalDataTurn("mac-c", "main", now.Add(2*time.Second)) {
			t.Fatal("unrelated mac-c must not appear tainted")
		}
		if !eng.HasExternalDataTurn("", "main", now.Add(2*time.Second)) {
			t.Fatal("wildcard machine query should match active per-machine taint")
		}

		// Clearing mac-a must leave mac-b tainted.
		eng.ClearExternalDataTurn("mac-a", "main")
		if eng.HasExternalDataTurn("mac-a", "main", now.Add(3*time.Second)) {
			t.Fatal("mac-a taint should be cleared")
		}
		if !eng.HasExternalDataTurn("mac-b", "main", now.Add(3*time.Second)) {
			t.Fatal("clearing mac-a must not clear mac-b taint")
		}

		// Wildcard clear removes all remaining marks for that session.
		eng.ClearExternalDataTurn("", "main")
		if eng.HasExternalDataTurn("mac-b", "main", now.Add(4*time.Second)) {
			t.Fatal("wildcard clear should clear mac-b taint")
		}
	})

	t.Run("machine-specific mark does not overwrite wildcard mark and bounded cap holds", func(t *testing.T) {
		eng := New(func() time.Time { return now })
		eng.MarkExternalDataTurn("", "main", "inbox_notice", now)
		eng.MarkExternalDataTurn("mac-b", "main", "extension_event", now.Add(time.Second))

		if !eng.HasExternalDataTurn("mac-a", "main", now.Add(2*time.Second)) {
			t.Fatal("wildcard mark must remain active for mac-a after mac-b mark")
		}
		if !eng.HasExternalDataTurn("mac-b", "main", now.Add(2*time.Second)) {
			t.Fatal("mac-b mark should be active")
		}

		// Clearing mac-a clears the wildcard mark without clearing mac-b's explicit mark.
		eng.ClearExternalDataTurn("mac-a", "main")
		if eng.HasExternalDataTurn("mac-a", "main", now.Add(3*time.Second)) {
			t.Fatal("mac-a clear should clear wildcard mark")
		}
		if !eng.HasExternalDataTurn("mac-b", "main", now.Add(3*time.Second)) {
			t.Fatal("clearing mac-a must not clear mac-b's explicit mark")
		}

		// Fill up to capacity across distinct (machine, session) pairs and verify eviction stays bounded.
		eng2 := New(func() time.Time { return now })
		for i := range maxExternalDataMarks + 5 {
			eng2.MarkExternalDataTurn(fmt.Sprintf("mac-%04d", i), "main", "inbox_notice", now.Add(time.Duration(i)*time.Second))
		}
		if len(eng2.extDataTurns) > maxExternalDataMarks {
			t.Fatalf("extDataTurns grew to %d, exceeding cap %d", len(eng2.extDataTurns), maxExternalDataMarks)
		}
		if eng2.HasExternalDataTurn("mac-0000", "main", now.Add(time.Hour)) {
			t.Fatal("oldest (mac-0000, main) mark should have been evicted")
		}
		if !eng2.HasExternalDataTurn(fmt.Sprintf("mac-%04d", maxExternalDataMarks+4), "main", now.Add(time.Hour)) {
			t.Fatal("newest (machine, main) mark should survive eviction")
		}
	})
}
