package livesnapshot

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

type inventory []db.MatterHealthRow

func (i inventory) MatterHealth(context.Context, time.Time) ([]db.MatterHealthRow, error) {
	return i, nil
}

func TestRadarPrivacyAndProfiles(t *testing.T) {
	now := time.Now()
	rows := inventory{{Kind: "job", ID: "sync", Owner: "lead", State: "ok"}}
	hidden := map[string]bool{"secret": true}
	c := prompts.AssistantContext{Main: true, Direct: true, Language: "English", Directions: []prompts.ContextDirection{{ID: "lead", Name: "Work"}}}
	if text := AddRadar(&prompts.Snapshot{MatterHealth: ReadHealth(t.Context(), rows, now)}, &c, "main", hidden, now); text != "" || c.Directions[0].Name != "Work" {
		t.Fatal(text)
	}
	for _, kind := range []string{"job", "matter", "handoff"} {
		rows = append(rows, db.MatterHealthRow{Kind: kind, ID: "secret-id", Owner: "secret", State: "failed", Title: "sensitive", Reason: "internal-reason"})
	}
	rows = append(rows, db.MatterHealthRow{Kind: "job", ID: "public", Owner: "lead", Title: "Check", State: "stalled", Since: now})
	for _, direct := range []bool{true, false} {
		c.Direct = direct
		text := AddRadar(&prompts.Snapshot{MatterHealth: ReadHealth(t.Context(), rows, now)}, &c, "main", hidden, now)
		if !strings.Contains(text, "violations=1 overdue=1 alerts=1") || !strings.Contains(text, "public") || strings.Contains(text, "secret") || strings.Contains(text, "sensitive") || strings.Contains(text, "internal-reason") {
			t.Fatal(text)
		}
	}
	if text := prompts.RenderAssistantContext(c); strings.Count(text, "jobs=2(ok=1/alert=1)") != 1 || strings.Count(text, "Work matters=") != 1 {
		t.Fatal(text)
	}
}

func TestCachedHealthChecksCurrentPrivacy(t *testing.T) {
	now := time.Now()
	snap := prompts.Snapshot{MatterHealth: []prompts.MatterObservation{{Kind: "job", Owner: "lead", Title: "restricted", State: "failed", Since: now}}}
	c := prompts.AssistantContext{Main: true, Direct: true, SpaceSupervisors: []prompts.BriefLeader{{ID: "space"}}}
	Directions(&c, []string{"lead", "lead", "space", "main", "hidden"}, nil, "main", map[string]bool{"hidden": true})
	if len(c.Directions) != 1 || c.Directions[0].ID != "lead" {
		t.Fatal(c.Directions)
	}
	if text := AddRadar(&snap, &c, "main", map[string]bool{}, now); !strings.Contains(text, "restricted") {
		t.Fatal(text)
	}
	for _, hidden := range []map[string]bool{nil, {"lead": true}} {
		if text := AddRadar(&snap, &c, "main", hidden, now); strings.Contains(text, "restricted") || !strings.Contains(text, "alerts=1") {
			t.Fatal(text)
		}
		if Visible(snap, hidden, nil).MatterHealth != nil {
			t.Fatal("unfiltered inventory")
		}
	}
}

func TestRadarBoundaries(t *testing.T) {
	now := time.Now()
	c := prompts.AssistantContext{Main: true, Direct: true, Language: "English"}
	Directions(&c, []string{"hidden"}, nil, "main", nil)
	if len(c.Directions) > 0 {
		t.Fatal(c.Directions)
	}
	snap := prompts.Snapshot{MatterHealth: []prompts.MatterObservation{{Kind: "job", Owner: "main", State: "unavailable"}}}
	render := func() string { return AddRadar(&snap, &c, "main", map[string]bool{}, now) }
	if text := render(); text != "" {
		t.Fatal(text)
	}
	snap.MatterHealth = append(snap.MatterHealth, prompts.MatterObservation{Kind: "handoff", Owner: "main", Destination: "unknown-seat", Title: "sensitive", State: "overdue"})
	if text := render(); strings.Contains(text, "unknown-seat") || strings.Contains(text, "sensitive") || !strings.Contains(text, "overdue=1") {
		t.Fatal(text)
	}
	for _, word := range []string{"进度", "進捗"} {
		raw := " A\n  " + strings.Repeat(word, 41) + "\xff"
		want := "A " + strings.Repeat(word, 29)
		if got := radarTitle(raw); got != want || !utf8.ValidString(radarTitle("\xff"+raw)) {
			t.Fatal(got)
		}
		snap.MatterHealth = nil
		for range 16 {
			snap.MatterHealth = append(snap.MatterHealth, prompts.MatterObservation{Kind: "job", Owner: "main", Title: raw, State: "stalled", Since: now})
		}
		for _, direct := range []bool{true, false} {
			c.Direct = direct
			if text := render(); !strings.Contains(text, want) || !strings.Contains(text, "alerts 16") || !utf8.ValidString(text) || len(text) > 1200 || strings.Count(text, "- job") > 12 {
				t.Fatal(text)
			}
		}
	}
}

func TestRadarLimitsShortAlerts(t *testing.T) {
	now := time.Now()
	snap := prompts.Snapshot{}
	for range 15 {
		snap.MatterHealth = append(snap.MatterHealth, prompts.MatterObservation{Kind: "job", Owner: "main", State: "paused", Since: now})
	}
	for _, direct := range []bool{false, true} {
		c := prompts.AssistantContext{Main: true, Direct: direct, Language: "English"}
		text := AddRadar(&snap, &c, "main", map[string]bool{}, now)
		if strings.Count(text, "- job") != 12 || !strings.Contains(text, "alerts 15") {
			t.Fatal(text)
		}
	}
}
