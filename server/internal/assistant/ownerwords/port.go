package ownerwords

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/utterance/utteranceadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// port serves the queue, its triage and the progress conversation to built-in modules (modapi.OwnerUtterancePort).
// Without a triage (Words.Port) the triage and the progress are unavailable.
type port struct {
	w  Words
	t  *triage.Triage
	pr *progress.Progress
}

var _ modapi.OwnerUtterancePort = port{}

// errNoStore: this manager has no database, so no queue.
var errNoStore = errors.New("no database on this hub")

// Port is the queue as the module contract hands it to built-in modules, without the triage; never to an extension.
func (w Words) Port() modapi.OwnerUtterancePort { return port{w: w} }

// NewPort is the queue of host's manager with its triage (package triage) and its progress conversation (package
// progress), as the module contract hands it to built-in modules; never to an extension. waker is the supervisor path
// for the triage's attached words, nil to tell nobody. Make one for each manager: its triage and its progress run while
// a module runs their loops.
func NewPort(host progress.Host, waker triage.Waker) modapi.OwnerUtterancePort {
	t := triage.New(host, waker)
	return port{w: New(host), t: t, pr: progress.New(host, t)}
}

// OwnerWordsProgress is the progress conversation; without one (Words.Port) every call answers it is unavailable.
func (p port) OwnerWordsProgress() modapi.OwnerWordsProgressPort {
	if p.pr == nil {
		return modapi.NoOwnerWordsProgress{}
	}
	return p.pr
}

// RunOwnerUtteranceTriage runs the triage's loop until ctx ends (triage.Triage.Run).
func (p port) RunOwnerUtteranceTriage(ctx context.Context) error {
	if p.t == nil {
		return modapi.ErrOwnerUtteranceTriageUnavailable
	}
	return p.t.Run(ctx)
}

// TriageOwnerUtterances runs one round now, while a module runs the triage's loop (triage.Triage.Now).
func (p port) TriageOwnerUtterances(ctx context.Context) (modapi.OwnerUtteranceTriageReport, error) {
	if p.t == nil {
		return modapi.OwnerUtteranceTriageReport{}, modapi.ErrOwnerUtteranceTriageUnavailable
	}
	return p.t.Now(ctx)
}

// TriageOwnerUtteranceWindow starts a window run (triage.Triage.Window).
func (p port) TriageOwnerUtteranceWindow(ctx context.Context, w modapi.OwnerUtteranceWindow) (modapi.OwnerUtteranceWindowRun, error) {
	if p.t == nil {
		return modapi.OwnerUtteranceWindowRun{}, modapi.ErrOwnerUtteranceTriageUnavailable
	}
	return p.t.Window(ctx, w)
}

// LatestOwnerUtteranceWindow is the latest window run (triage.Triage.LatestWindow).
func (p port) LatestOwnerUtteranceWindow(ctx context.Context, rows bool) (modapi.OwnerUtteranceWindowRun, bool) {
	if p.t == nil {
		return modapi.OwnerUtteranceWindowRun{}, false
	}
	return p.t.LatestWindow(ctx, rows)
}

// CorrectOwnerUtterance records the owner's correction, at the manager's time, and attaches the line to the task it
// names (or takes it off any task).
func (p port) CorrectOwnerUtterance(ctx context.Context, c modapi.OwnerUtteranceCorrection) error {
	st := p.w.store()
	if st == nil {
		return errNoStore
	}
	r, err := utteranceadapt.Correction(c)
	if err != nil {
		return err
	}
	task := string(c.Task)
	if c.Verdict == modapi.OwnerUtteranceVerdictNotTask {
		task = ""
	}
	err = st.CorrectOwnerUtterance(ctx, db.OwnerUtteranceCorrection{ID: r.ID, Corrected: r.Corrected, TaskID: task, At: time.Now().UTC()})
	if errors.Is(err, db.ErrUtteranceMissing) {
		return modapi.ErrOwnerUtteranceMissing
	}
	return err
}

// TaskOwnerUtterances are the lines attached to task, oldest first.
func (p port) TaskOwnerUtterances(ctx context.Context, task assistantwire.TaskID) ([]modapi.OwnerUtterance, error) {
	st := p.w.store()
	if st == nil {
		return nil, errNoStore
	}
	rows, err := st.TaskOwnerUtterances(ctx, string(task))
	out := make([]modapi.OwnerUtterance, 0, len(rows))
	for _, r := range rows {
		out = append(out, utteranceadapt.Utterance(record(r)))
	}
	return out, err
}

// SeeOwnerWordsTask records that the owner has seen task, at the manager's time.
func (p port) SeeOwnerWordsTask(ctx context.Context, task assistantwire.TaskID) error {
	st := p.w.store()
	if st == nil {
		return errNoStore
	}
	return st.SeeTaskWordsTask(ctx, string(task), time.Now().UTC())
}

// OwnerUtterances reads one page, asking for one line more to tell whether another page follows.
func (p port) OwnerUtterances(ctx context.Context, q modapi.OwnerUtteranceQuery) (modapi.OwnerUtterancePage, error) {
	st := p.w.store()
	if st == nil {
		return modapi.OwnerUtterancePage{}, errNoStore
	}
	q, err := utteranceadapt.Query(q)
	if err != nil {
		return modapi.OwnerUtterancePage{}, err
	}
	read := db.OwnerUtteranceQuery{Since: q.Since, Until: q.Until, Limit: q.Limit + 1}
	for _, x := range q.Sources {
		read.Sources = append(read.Sources, string(x))
	}
	for _, x := range q.States {
		read.States = append(read.States, string(x))
	}
	if q.After != "" {
		at, id, ok := parseCursor(q.After)
		if !ok {
			return modapi.OwnerUtterancePage{}, errors.Join(modapi.ErrOwnerUtteranceInvalid, errors.New("not a cursor"))
		}
		read.AfterAt, read.AfterID = at, id
	}
	rows, err := st.OwnerUtterances(ctx, read)
	if err != nil {
		return modapi.OwnerUtterancePage{}, err
	}
	page := modapi.OwnerUtterancePage{Utterances: make([]modapi.OwnerUtterance, 0, min(len(rows), q.Limit))}
	for i, r := range rows {
		if i == q.Limit {
			last := rows[i-1]
			page.Next = cursor(last.At, last.ID)
			break
		}
		page.Utterances = append(page.Utterances, utteranceadapt.Utterance(record(r)))
	}
	return page, nil
}

// SortOwnerUtterance records a triage's result, at the manager's time.
func (p port) SortOwnerUtterance(ctx context.Context, sort modapi.OwnerUtteranceSort) error {
	st := p.w.store()
	if st == nil {
		return errNoStore
	}
	r, err := utteranceadapt.Triage(sort)
	if err != nil {
		return err
	}
	err = st.SortOwnerUtterance(ctx, db.OwnerUtteranceTriage{ID: r.ID, State: r.State, Triage: r.Triage, Reason: r.Reason,
		Model: r.Model, PromptVersion: r.PromptVersion, At: time.Now().UTC()})
	switch {
	case errors.Is(err, db.ErrUtteranceMissing):
		return modapi.ErrOwnerUtteranceMissing
	case errors.Is(err, db.ErrUtteranceCorrected):
		return modapi.ErrOwnerUtteranceCorrected
	}
	return err
}

// cursor names the line (at, id) a page ended on: "<unix nanoseconds>.<id>"; parseCursor reads it.
func cursor(at time.Time, id int64) modapi.OwnerUtteranceCursor {
	return modapi.OwnerUtteranceCursor(strconv.FormatInt(at.UnixNano(), 10) + "." + strconv.FormatInt(id, 10))
}

func parseCursor(c modapi.OwnerUtteranceCursor) (time.Time, int64, bool) {
	at, id, found := strings.Cut(string(c), ".")
	ns, err := strconv.ParseInt(at, 10, 64)
	n, err2 := strconv.ParseInt(id, 10, 64)
	if !found || err != nil || err2 != nil || n <= 0 {
		return time.Time{}, 0, false
	}
	return time.Unix(0, ns).UTC(), n, true
}
