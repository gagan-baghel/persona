package historyread_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionhistory/historyread"
	"github.com/nwverse/persona/server/internal/sessionhistory/historywire"
)

// The two machines have the same node key. The later nanoseconds on mb must not move it ahead of ma.
func TestHistoryMachinesResumeLegacyCursorWithinMillisecond(t *testing.T) {
	const old = "eyJ0IjoxNzAwMDAwMDAwMTIzLCJrIjoibWFcdTAwMDBydW50aW1lXHUwMDAwclx1MDAwMGEifQ"
	at := time.UnixMilli(1700000000123).UTC()
	machine := func(id string, active time.Time) historyread.Machine {
		return historyread.NewMachine(id, func(_ context.Context, params map[string]any) (historywire.Answer, error) {
			if _, ok := params["cursor"]; ok {
				t.Errorf("merged cursor sent to %s", id)
			}
			row := historywire.Row{Session: proto.Session{SessionID: "a"}, Source: historywire.SourceRuntime, Runtime: "r", ActiveAt: active}
			return historywire.Answer{Rows: []historywire.Row{row}, Complete: true}, nil
		})
	}
	machines := []historyread.Machine{machine("mb", at.Add(999999*time.Nanosecond)), machine("ma", at)}
	read := func(cursor string) historywire.Answer {
		t.Helper()
		q, err := historywire.Parse(at.Format(time.RFC3339Nano), "", cursor, 1, at.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return historyread.Machines(t.Context(), q, machines)
	}
	first := read("")
	if len(first.Rows) != 1 || first.Rows[0].Session.MachineID != "ma" || first.NextCursor != old {
		t.Fatalf("first page: %+v", first)
	}
	last := read(old)
	if len(last.Rows) != 1 || last.Rows[0].Session.MachineID != "mb" || last.NextCursor != "" {
		t.Fatalf("resumed page: %+v", last)
	}
}

// A failed continuation invalidates that machine's partial read. A fresh request can recover the whole window.
func TestHistoryMachinesRetryAfterSourceFailure(t *testing.T) {
	at := time.UnixMilli(1700000000123)
	q := historywire.Query{Since: at, Until: at.Add(time.Hour), Limit: 3}
	row := func(id string) historywire.Answer {
		return historywire.Answer{Rows: []historywire.Row{{Session: proto.Session{SessionID: id}, ActiveAt: at}}, Complete: true}
	}
	fail := true
	machines := []historyread.Machine{
		historyread.NewMachine("ma", func(_ context.Context, params map[string]any) (historywire.Answer, error) {
			switch params["cursor"] {
			case nil:
				first := row("a")
				first.NextCursor = "opaque"
				return first, nil
			case "opaque":
				if fail {
					return historywire.Answer{}, errors.New("interrupted")
				}
				return row("b"), nil
			default:
				return historywire.Answer{}, errors.New("unexpected source cursor")
			}
		}),
		historyread.NewMachine("mb", func(context.Context, map[string]any) (historywire.Answer, error) { return row("c"), nil }),
	}
	partial := historyread.Machines(t.Context(), q, machines)
	if partial.Complete || len(partial.Rows) != 1 || partial.Rows[0].Session.SessionID != "c" ||
		len(partial.Sources) != 2 || partial.Sources[0] != (historywire.SourceState{Machine: "ma", Reason: historywire.ReasonFailed}) || !partial.Sources[1].Complete {
		t.Fatalf("partial result: %+v", partial)
	}
	fail = false
	retry := historyread.Machines(t.Context(), q, machines)
	if !retry.Complete || len(retry.Rows) != 3 || retry.NextCursor != "" {
		t.Fatalf("retry: %+v", retry)
	}
	for i, want := range []string{"a", "b", "c"} {
		if retry.Rows[i].Session.SessionID != want {
			t.Fatalf("retry row %d: want %q, got %+v", i, want, retry.Rows[i])
		}
	}
}

func TestHistoryMachinesEmptyWindow(t *testing.T) {
	got := historyread.Machines(t.Context(), historywire.Query{Limit: 1}, nil)
	if got.Rows == nil || len(got.Rows) != 0 || got.Sources == nil || !got.Complete || got.NextCursor != "" {
		t.Fatalf("empty result: %+v", got)
	}
}
