package triage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// A dry window run (#28779, docs/assistant/owner-utterances.md "Measuring it"): the dry run's measurement made inside
// the running manager, with the triage's own model (Host.PurposeModel: a launcher run on a computer, or a key the
// command cannot open, as rounds call it). It sorts every line that arrived in the window, whatever its state and the
// owner's corrections, oldest first in batches of batchSize one after another, through the dry run's ground: what
// the batches would write is kept in memory for the later ones and nothing is written, so it takes no lease and opens
// no task. Its rows and counts are kept as a window run's, for the caller; a failed call leaves its batch unsorted
// and the run goes on, until dryStopAfter calls in a row failed.

// dryWindow is a dry window run's work.
func (t *Triage) dryWindow(loop context.Context, st Store, win *window) {
	defer close(win.done)
	w := win.run.Window
	j := judge{model: t.host.PurposeModel(Purpose), lang: t.host.Lang(loop), spent: &spending{}}
	var (
		report  modapi.OwnerUtteranceTriageReport
		batches int
		g       *dryGround
	)
	publish := func(end func(r *modapi.OwnerUtteranceWindowRun)) {
		var rows []modapi.OwnerUtteranceWindowRow
		var opened []modapi.OwnerUtteranceWindowTask
		if g != nil {
			for _, r := range g.rows {
				rows = append(rows, windowRowOf(r))
			}
			for _, s := range g.suggested {
				opened = append(opened, modapi.OwnerUtteranceWindowTask{Title: strings.TrimPrefix(s.Triage, storedSuggest)})
			}
		}
		slices.SortStableFunc(rows, func(a, b modapi.OwnerUtteranceWindowRow) int { return a.At.Compare(b.At) })
		t.wmu.Lock()
		defer t.wmu.Unlock()
		win.run.Batches, win.run.Report, win.run.Opened, win.rows = batches, report, opened, rows
		win.run.Calls, win.run.InputTokens = j.spent.calls, j.spent.usage.InputTokens
		win.run.CacheReadTokens, win.run.OutputTokens = j.spent.usage.CacheReadInputTokens, j.spent.usage.OutputTokens
		if end != nil {
			end(&win.run)
		}
	}
	err := func() error {
		ds, ok := st.(DryStore)
		if !ok {
			return errors.New("this database cannot be read for a dry run")
		}
		tables, err := withTimeout(loop, ds.Tables)
		if err != nil {
			return err
		}
		lines, err := dryWindowLines(loop, st, w)
		if err != nil {
			return err
		}
		g = newDryGround(ds, tables, lines)
		g.logw = io.Discard
		failed := 0
		for from := 0; from < len(lines); from += batchSize {
			part := lines[from:min(from+batchSize, len(lines))]
			g.now = part[len(part)-1].At
			got, err := sortBatch(loop, g, j, part)
			add(&report, got)
			batches++
			if loop.Err() != nil {
				report.Left += len(lines) - from
				return loop.Err()
			}
			if err != nil {
				report.Left += got.Left
				t.host.Logf("assistant: owner words dry window triage: batch %d: %v", batches, err)
				if failed++; failed >= dryStopAfter {
					report.Left += len(lines) - from - len(part)
					return fmt.Errorf("%d model calls in a row failed, the last: %w", failed, err)
				}
			} else {
				failed = 0
			}
			publish(nil)
		}
		return nil
	}()
	state, detail := modapi.OwnerUtteranceWindowDone, ""
	switch {
	case loop.Err() != nil:
		state = modapi.OwnerUtteranceWindowStopped
	case err != nil:
		state, detail = modapi.OwnerUtteranceWindowFailed, err.Error()
		t.host.Logf("assistant: owner words dry window triage: %v", err)
	}
	publish(func(r *modapi.OwnerUtteranceWindowRun) {
		r.State, r.Detail, r.Finished = state, detail, time.Now().UTC()
	})
}

// dryWindowLines are every line that arrived in the window, whatever its state, oldest first by (at, id), each with
// its triage cleared as a round finds a pending line.
func dryWindowLines(ctx context.Context, st Store, w modapi.OwnerUtteranceWindow) ([]db.OwnerUtteranceRow, error) {
	var out []db.OwnerUtteranceRow
	var c windowCursor
	for {
		page, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
			return st.OwnerUtterances(ctx, db.OwnerUtteranceQuery{Since: w.Since, Until: w.Until, AfterAt: c.at, AfterID: c.id,
				Limit: windowCountPage})
		})
		if err != nil {
			return nil, err
		}
		for _, r := range page {
			c.at, c.id = r.At, r.ID
			r.TriageState, r.Triage, r.TriageReason, r.TriageModel, r.TriagePromptVersion, r.TriagedAt =
				db.UtteranceStatePending, "", "", "", 0, time.Time{}
			out = append(out, r)
		}
		if len(page) < windowCountPage {
			return out, nil
		}
	}
}

// windowRowOf is a dry run's row as a window run's.
func windowRowOf(r dryRow) modapi.OwnerUtteranceWindowRow {
	at, _ := time.Parse(time.RFC3339, r.At)
	row := modapi.OwnerUtteranceWindowRow{Line: modapi.OwnerUtteranceID(strings.TrimPrefix(r.Line, lineIDPrefix)), At: at,
		Channel: modapi.OwnerUtteranceChannel(r.Channel), Rule: modapi.OwnerUtteranceRule(r.Rule), Text: r.Text,
		Title: r.Title, Project: r.Project, Reason: cmp.Or(r.Reason, r.Doubt), Standing: r.Standing, StandingReason: r.StandingReason}
	kind, task := verdictOf(r.Triage)
	switch kind {
	case "attach":
		row.Verdict = modapi.OwnerUtteranceVerdictTask
	case "new":
		row.Verdict = modapi.OwnerUtteranceVerdictNewTask
	default:
		row.Verdict = modapi.OwnerUtteranceVerdict(kind)
	}
	if task != "" {
		row.Task = assistantwire.TaskID(task)
	}
	return row
}
