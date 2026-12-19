package freshness

import (
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// CloneExternalRun copies a binding before it crosses an ownership boundary.
func CloneExternalRun(run *assistantwire.TodoExternalRun) *assistantwire.TodoExternalRun {
	if run == nil {
		return nil
	}
	out := *run
	return &out
}

// ExternalRunChange decides whether next changes the stored binding. A repeated exact update is a no-op; an older
// timestamp and a terminal run never move backwards.
func ExternalRunChange(current *assistantwire.TodoExternalRun, next assistantwire.TodoExternalRun) (bool, error) {
	if current == nil {
		return true, nil
	}
	if current.Source != next.Source || current.RunID != next.RunID {
		return false, db.ErrTodoExternalRunLinked
	}
	terminal := current.Status == assistantwire.TodoExternalRunStatusDone || current.Status == assistantwire.TodoExternalRunStatusFailed ||
		current.Status == assistantwire.TodoExternalRunStatusCancelled
	switch {
	case next.UpdatedAt.Before(current.UpdatedAt):
		return false, db.ErrTodoExternalRunStale
	case next.UpdatedAt.Equal(current.UpdatedAt):
		if *current == next {
			return false, nil
		}
		return false, db.ErrTodoExternalRunConflict
	case terminal:
		return false, db.ErrTodoExternalRunTerminal
	default:
		return true, nil
	}
}

// ReadExternalRunWrite decodes either the to-do or task spelling of the same binding.
func ReadExternalRunWrite(dec *json.Decoder, core bool) (assistantwire.TodoExternalRun, error) {
	if !core {
		var run assistantwire.TodoExternalRun
		err := dec.Decode(&run)
		return run, err
	}
	var run assistantwire.TaskExternalRun
	if err := dec.Decode(&run); err != nil {
		return assistantwire.TodoExternalRun{}, err
	}
	return TodoExternalRunFromTask(run), nil
}

// TodoExternalRunFromTask converts the generated task contract to the equivalent to-do contract.
func TodoExternalRunFromTask(run assistantwire.TaskExternalRun) assistantwire.TodoExternalRun {
	return assistantwire.TodoExternalRun{
		Source: run.Source.String(), RunID: assistantwire.TodoExternalRunID(run.RunID), Status: assistantwire.TodoExternalRunStatus(run.Status),
		UpdatedAt: run.UpdatedAt, Summary: string(run.Summary), URL: string(run.URL),
	}
}

// ExternalRunNotice renders the established supervision text without changing the run or its to-do.
func ExternalRunNotice(run assistantwire.TodoExternalRun) string {
	text := fmt.Sprintf("External run %s/%s is %s", run.Source, textfmt.Clip(textfmt.OneLine(string(run.RunID)), 160), run.Status)
	if run.Summary != "" {
		text += ": " + textfmt.Clip(textfmt.OneLine(run.Summary), 500)
	}
	if run.URL != "" {
		text += " (" + textfmt.Clip(textfmt.OneLine(run.URL), 500) + ")"
	}
	if run.Status == assistantwire.TodoExternalRunStatusDone {
		return text + ". Review its result before accepting the to-do."
	}
	if run.Status == assistantwire.TodoExternalRunStatusWaiting {
		return text + ". It waits for a confirmation: check what it asks, then approve it or ask the owner."
	}
	return text + ". Follow up on why it stopped."
}
