package rulebooks

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRulebookForLeader(t *testing.T) {
	for _, c := range []struct {
		name             string
		a                assistantwire.RulebookAudience
		session, project string
		want             bool
	}{
		{"any leader", assistantwire.RulebookAudience{Roles: []string{"leader"}}, "lead-1", "", true},
		{"main only", assistantwire.RulebookAudience{Roles: []string{"main"}}, "lead-1", "", false},
		{"no roles", assistantwire.RulebookAudience{}, "lead-1", "alpha", false},
		{"this leader by id", assistantwire.RulebookAudience{Roles: []string{"leader:lead-1"}}, "lead-1", "", true},
		{"another leader", assistantwire.RulebookAudience{Roles: []string{"leader:lead-2"}}, "lead-1", "alpha", false},
		{"leader by project", assistantwire.RulebookAudience{Roles: []string{"leader:alpha"}}, "lead-1", "alpha", true},
		{"project matches", assistantwire.RulebookAudience{Roles: []string{"leader"}, Project: "alpha"}, "lead-1", "alpha", true},
		{"project differs", assistantwire.RulebookAudience{Roles: []string{"leader"}, Project: "alpha"}, "lead-1", "beta", false},
		{"project but none", assistantwire.RulebookAudience{Roles: []string{"leader"}, Project: "alpha"}, "lead-1", "", false},
	} {
		if got := rulebookForLeader(c.a, c.session, c.project); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFitRulebookSnapshotKeepsHardLines(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cfg := exampleRulebook()
	var entries []proto.AssistantEntry
	for i := range 40 {
		entries = append(entries, exampleRule(fmt.Sprintf("e-%02d", i), "style", fmt.Sprintf("soft.%02d", i), i%50,
			fmt.Sprintf("Soft rule %02d with some words to take room in the snapshot.", i)))
	}
	for i := range 3 {
		entries = append(entries, exampleRule(fmt.Sprintf("h-%d", i), "safety", fmt.Sprintf("hard.%d", i), 90+i,
			fmt.Sprintf("Hard line %d never left out.", i)))
	}
	// An expired rule is not active and never counts as left out.
	expired := exampleRule("x-1", "safety", "gone", 99, "Expired hard line.")
	past := now.Add(-time.Minute)
	expired.ExpiresAt = past
	entries = append(entries, expired)

	// Within the size: the whole rendering, nothing left out.
	cfg.SnapshotMaxBytes = 1 << 20
	md, omitted, count := fitRulebookSnapshot(cfg, entries, now)
	if omitted != 0 || count != 43 || md != Render(cfg, entries, now).ActiveMarkdown {
		t.Fatalf("whole: omitted %d count %d", omitted, count)
	}

	// A small size: every hard line stays, soft ones by priority while they fit, and the count says how many went.
	cfg.SnapshotMaxBytes = 700
	md, omitted, count = fitRulebookSnapshot(cfg, entries, now)
	for i := range 3 {
		if !strings.Contains(md, fmt.Sprintf("Hard line %d never left out.", i)) {
			t.Fatalf("hard line %d left out:\n%s", i, md)
		}
	}
	if strings.Contains(md, "Expired hard line") {
		t.Fatal("an expired rule is in the snapshot")
	}
	if len(md) > cfg.SnapshotMaxBytes || omitted == 0 || count != 43 {
		t.Fatalf("fit %d bytes, omitted %d, count %d", len(md), omitted, count)
	}
	kept := strings.Count(md, "\n- ")
	if kept+omitted != count {
		t.Fatalf("kept %d + omitted %d != %d", kept, omitted, count)
	}
	// Soft rules join by priority (0 to 39 here): the highest is kept, the lowest left out.
	if !strings.Contains(md, "Soft rule 39") || strings.Contains(md, "Soft rule 00 ") {
		t.Fatalf("soft rules not by priority:\n%s", md)
	}

	// Hard lines alone past the size: all of them still go, nothing silently dropped.
	cfg.SnapshotMaxBytes = 10
	md, omitted, _ = fitRulebookSnapshot(cfg, entries, now)
	if strings.Count(md, "Hard line") != 3 || omitted != 40 {
		t.Fatalf("tiny size: omitted %d\n%s", omitted, md)
	}

	// No size set: the default.
	cfg.SnapshotMaxBytes = 0
	if md, _, _ = fitRulebookSnapshot(cfg, entries, now); len(md) > rulebookSnapshotMaxBytes {
		t.Fatalf("default size exceeded: %d", len(md))
	}
}
