package truth

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type wakeStore struct {
	count int
	rows  []db.MatterWakeRow
	err   error
}

func (s *wakeStore) MatterWakeCount(context.Context, string, string, time.Time) (int, error) {
	return s.count, s.err
}
func (s *wakeStore) MatterWakeDetails(context.Context, string, string, time.Time) ([]db.MatterWakeRow, error) {
	return s.rows, s.err
}

func TestWakeEntryCarriesTheWholeMatter(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	row := db.MatterWakeRow{
		ID: "todo_delivery", Title: "Restore the history import", Supervisor: "conv_direction",
		State: "violation", Minutes: 42,
		DoneWhen: []string{"Import catches up", "Checkpoint verified", "Report attached"},
	}
	st := &wakeStore{count: 1, rows: []db.MatterWakeRow{row}}
	got, ok, retry := WakeEntry(t.Context(), st, row.ID, Unattended, at.Format(time.RFC3339Nano),
		row.Supervisor, "conv_main", "English", WakeOptions{
			Web: "https://hub.example", Name: func(id string) string { return "Platform direction" },
			Route: func(context.Context, string) (string, string, bool, bool) {
				return "conv_main", "", false, true
			},
		})
	if !ok || retry {
		t.Fatalf("ok=%t retry=%t", ok, retry)
	}
	if got.Title != row.Title || got.ID != row.ID || got.Minutes != 42 || len(got.DoneWhen) != 3 {
		t.Fatalf("identity: %+v", got)
	}
	for _, want := range []string{
		row.Title, "Platform direction", row.Supervisor, "https://hub.example/persona/conv_direction",
		"stalled=42 minutes", "Import catches up", "Checkpoint verified", "Report attached",
		"https://hub.example/todos/todo_delivery", "This task has no active next step",
	} {
		if !strings.Contains(got.Detail+"\n"+got.Link, want) {
			t.Errorf("missing %q in %q", want, got.Detail)
		}
	}
	if strings.Contains(got.Title, "no active next step") || got.Title == "任务无人接续，请核实进度并安排下一步。" {
		t.Fatalf("generic placeholder title: %q", got.Title)
	}
}

func TestWakeEntryEscalationListsEveryPublicMatterAndRedactsPrivateOnes(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	st := &wakeStore{count: 2, rows: []db.MatterWakeRow{
		{ID: "todo_private", Title: "Private roadmap secret", Supervisor: "conv_private", Minutes: 70, DoneWhen: []string{"private criterion"}},
		{ID: "todo_public", Title: "Connector backfill", Supervisor: "conv_public", Minutes: 65, DoneWhen: []string{"cursor caught up"}},
	}}
	got, ok, retry := WakeEntry(t.Context(), st, "", Escalated, at.Format(time.RFC3339Nano),
		"conv_main", "conv_main", "", WakeOptions{
			Web: "https://hub.example",
			Route: func(_ context.Context, id string) (string, string, bool, bool) {
				return "conv_main", "", id == "conv_private", false
			},
		})
	if !ok || retry {
		t.Fatalf("ok=%t retry=%t", ok, retry)
	}
	if got.Title != "Connector backfill" {
		t.Fatalf("title=%q", got.Title)
	}
	if !strings.Contains(got.Detail, "Connector backfill") || !strings.Contains(got.Detail, "cursor caught up") ||
		!strings.Contains(got.Detail, "private space matter") {
		t.Fatalf("detail=%q", got.Detail)
	}
	for _, leaked := range []string{"Private roadmap secret", "private criterion", "todo_private", "conv_private"} {
		if strings.Contains(got.Detail, leaked) || strings.Contains(got.Title, leaked) {
			t.Fatalf("private fact %q leaked: %+v", leaked, got)
		}
	}
}

func TestWakeEntryStaleEpisodeIsDroppedAndReadFailureRetries(t *testing.T) {
	at := time.Now().UTC()
	key := at.Format(time.RFC3339Nano)
	if _, ok, retry := WakeEntry(t.Context(), &wakeStore{}, "todo_x", Unattended, key, "conv_lead", "main", ""); ok || retry {
		t.Fatal("stale episode delivered")
	}
	if _, ok, retry := WakeEntry(t.Context(), &wakeStore{err: context.DeadlineExceeded}, "todo_x", Unattended, key, "conv_lead", "main", ""); ok || !retry {
		t.Fatal("read failure must retry")
	}
}

func TestUnattendedToOwnPrivateSupervisorKeepsTheTaskFacts(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	row := db.MatterWakeRow{ID: "todo_private", Title: "Private review", Supervisor: "conv_private",
		State: "violation", Minutes: 31, DoneWhen: []string{"private criterion"}}
	st := &wakeStore{count: 1, rows: []db.MatterWakeRow{row}}
	got, ok, retry := WakeEntry(t.Context(), st, row.ID, Unattended, at.Format(time.RFC3339Nano),
		row.Supervisor, "conv_main", "", WakeOptions{
			Web: "https://hub.example",
			Route: func(context.Context, string) (string, string, bool, bool) {
				return "conv_main", "", true, false
			},
		})
	if !ok || retry {
		t.Fatalf("ok=%t retry=%t", ok, retry)
	}
	if got.ID != row.ID || got.Title != row.Title || len(got.DoneWhen) != 1 ||
		!strings.Contains(got.Detail, "private criterion") || !strings.Contains(got.Detail, "todo_private") {
		t.Fatalf("own-supervisor wake was redacted: %+v", got)
	}
}
