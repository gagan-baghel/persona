package gate_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/matter/gate"
	"github.com/nwverse/persona/server/internal/db"
)

type fixture struct {
	state     string
	decisions []db.TodoDecisionRow
	err       error
}

func (f fixture) MatterContract(context.Context, string) (string, bool, error) {
	return f.state, false, f.err
}
func (f fixture) BindMatterSteps(context.Context, string) error { return f.err }
func (f fixture) ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error) {
	return f.decisions, f.err
}

func TestMatterRecovery(t *testing.T) {
	ctx := t.Context()
	for _, raw := range []string{"ok", "violation", "escalated", ""} {
		h := fixture{state: raw}
		if err := gate.Accept(ctx, h, "root", true, false, "step"); err != nil {
			t.Fatal(err)
		}
		err := gate.Accept(ctx, h, "root", false, false, "step")
		var body struct {
			Status       int
			Code         string
			Recover      bool `json:"can_self_recover"`
			Card         bool `json:"needs_owner_card"`
			Alternatives []string
		}
		if err == nil || json.Unmarshal([]byte(err.Error()), &body) != nil || body.Status != 422 || body.Code != "continuation_required" || !body.Recover || body.Card {
			t.Fatal(err)
		}
		paths := strings.Join(body.Alternatives, " ")
		for _, option := range []string{"todo_id=root", "close the root first", "follow_up_todo_id", "deferred_scope", "parked", "until", "needs_user"} {
			if !strings.Contains(paths, option) {
				t.Fatal(paths)
			}
		}
		for _, invalid := range []string{"covered_by", "matter_disposition", "next_step"} {
			if strings.Contains(paths, invalid) {
				t.Fatal(paths)
			}
		}
	}
	if err := gate.Accept(ctx, nil, "root", false, true, "step"); err == nil || strings.Contains(err.Error(), "parked") || strings.Contains(err.Error(), "follow_up_todo_id") {
		t.Fatalf("restricted leader recovery: %v", err)
	}
	outage := errors.New("offline")
	if !errors.Is(gate.Accept(ctx, fixture{err: outage}, "root", true, false, "step"), outage) {
		t.Fatal("lost database error")
	}
	if !gate.Linked("step", "root", "root", nil) || !gate.Linked("step", "root", "step", nil) || !gate.Linked("step", "root", "other", []string{"step"}) || gate.Linked("step", "", "", nil) || gate.Linked("step", "root", "other", nil) {
		t.Fatal("invalid linkage")
	}
}

func TestMatterDateScope(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	until := now.Add(60 * 24 * time.Hour)
	d := db.TodoDecisionRow{TodoID: "root", ID: "date", Source: db.DecisionManual, Choice: until.Format(time.RFC3339)}
	park := func(row db.TodoDecisionRow, kind string, at time.Time) error {
		_, err := gate.Park(t.Context(), fixture{decisions: []db.TodoDecisionRow{row}}, "root", kind, "date", now, at)
		return err
	}
	if park(d, "date", until) != nil || park(d, "external_event", now.Add(14*24*time.Hour)) != nil {
		t.Fatal("valid wait rejected")
	}
	if park(d, "external_event", until) == nil || park(d, "date", until.Add(time.Second)) == nil || park(d, "date", time.Time{}) == nil {
		t.Fatal("unbound wait")
	}
	for _, edit := range []func(*db.TodoDecisionRow){
		func(d *db.TodoDecisionRow) { d.ID = "other" }, func(d *db.TodoDecisionRow) { d.Source = db.DecisionAgent }, func(d *db.TodoDecisionRow) { d.TodoID = "other" }, func(d *db.TodoDecisionRow) { d.SupersededBy = "later" },
	} {
		bad := d
		edit(&bad)
		if park(bad, "date", until) == nil {
			t.Fatal(bad)
		}
	}
}

func TestMatterDateChoiceUsesUTC(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 3, 1, 23, 0, 0, 0, time.FixedZone("offset", -12*3600))
	for _, choice := range []string{"2026-03-01", "2026-03-02", until.Format(time.RFC3339)} {
		h := fixture{decisions: []db.TodoDecisionRow{{ID: "decision", TodoID: "task", Source: db.DecisionCard, Choice: choice}}}
		permitted, err := gate.Park(t.Context(), h, "task", "date", "decision", now, until)
		want := choice != "2026-03-01"
		if permitted != want || (err == nil) != want {
			t.Fatalf("choice %q allowed=%v err=%v", choice, permitted, err)
		}
	}
}

func TestMatterParkRefusalOnlyShowsCurrentStreak(t *testing.T) {
	prior := []string{"unrelated", "first", "second"}
	next := "third"
	err := gate.StreakExceeded(3, &next, len(prior), func(i int) (time.Time, *string) {
		return time.Unix(int64(i), 0), &prior[i]
	})
	if err == nil || !json.Valid([]byte(err.Error())) || strings.Contains(err.Error(), "unrelated") {
		t.Fatal(err)
	}
	for _, part := range []string{"park_streak_exceeded", "first", "second", "third", "needs_user"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %q in %v", part, err)
		}
	}
}

type jobHost struct {
	fixture
	live bool
}

func (h jobHost) MatterJobContinues(_ context.Context, root, closing string) (bool, error) {
	return h.live && root == "root" && closing == "step", nil
}
func TestMatterJobContinuation(t *testing.T) {
	for _, live := range []bool{false, true} {
		h := jobHost{fixture{state: "violation"}, live}
		if err := gate.Accept(t.Context(), h, "root", false, false, "step"); (err == nil) != live {
			t.Fatalf("live=%v: %v", live, err)
		}
	}
}
