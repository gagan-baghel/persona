package artifactrules

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestParseExpiryDays(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, tc := range []struct {
		days  int
		valid bool
		want  time.Duration
	}{
		{0, true, 0},
		{1, true, 24 * time.Hour},
		{7, true, 7 * 24 * time.Hour},
		{30, true, 30 * 24 * time.Hour},
		{3, false, 0},
		{-1, false, 0},
	} {
		got, ok := ParseExpiryDays(tc.days, now)
		if ok != tc.valid {
			t.Fatalf("days=%d ok=%v, want %v", tc.days, ok, tc.valid)
		}
		if !tc.valid {
			if got != nil {
				t.Fatalf("days=%d got non-nil expiry %v", tc.days, *got)
			}
			continue
		}
		if tc.days == 0 {
			if got != nil {
				t.Fatalf("long-term days=0 must return nil expiry, got %v", *got)
			}
			continue
		}
		if want := now.Add(tc.want); !got.Equal(want) {
			t.Fatalf("days=%d expiry=%v, want %v", tc.days, *got, want)
		}
	}
}

func TestSourceKindSelection(t *testing.T) {
	if got := SourceKindOf(string(assistantwire.ArtifactSourceAgentSession), ""); got != assistantwire.ArtifactSourceAgentSession {
		t.Fatalf("valid stored kind must win, got %q", got)
	}
	if got := SourceKindOf("", "conversation-1"); got != assistantwire.ArtifactSourceAssistantTool {
		t.Fatalf("legacy auto-conversion marker maps to assistant tool, got %q", got)
	}
	if got := SourceKindOf("", ""); got != assistantwire.ArtifactSourceOwnerUpload {
		t.Fatalf("no raw kind or marker defaults to owner upload, got %q", got)
	}
	if got := DefaultSourceKind(""); got != assistantwire.ArtifactSourceAssistantTool {
		t.Fatalf("empty default kind = %q, want assistant tool", got)
	}
	if got := DefaultSourceKind(assistantwire.ArtifactSourceAgentSession); got != assistantwire.ArtifactSourceAgentSession {
		t.Fatalf("non-empty kind must pass through, got %q", got)
	}
}
