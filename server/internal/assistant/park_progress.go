package assistant

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/matter/gate"
	"github.com/nwverse/persona/server/internal/assistant/parkwatch"
	"github.com/nwverse/persona/server/internal/db"
)

// parkWaitReading is immutable once appended to Reviews. It deliberately excludes
// clocks, Agent turns, report prose and supervisor review notes.
type parkWaitReading struct {
	Kind            string   `json:"kind"`
	Target          string   `json:"target"`
	ReportedBlocker bool     `json:"reported_blocker,omitempty"`
	Blocker         string   `json:"blocker"`
	Criteria        []string `json:"criteria,omitempty"`
	Artifacts       []string `json:"artifacts,omitempty"`
	Count           int      `json:"count"`
}

var normalizeParkBlocker = parkwatch.NormalizeBlocker

func reminderOnlyPark(e *ParkEvidence) bool {
	return e != nil && parkwatch.ReminderOnly(e.Kind, e.PREvent)
}

func latestParkReading(v *Supervision) *TaskReview {
	for i := len(v.Reviews) - 1; i >= 0; i-- {
		if v.Reviews[i].Verdict == reviewParked {
			return &v.Reviews[i]
		}
	}
	return nil
}

func (v *Supervision) captureParkReading(p Parked, checks []ReviewCheck) *parkWaitReading {
	prev := latestParkReading(v)
	reading := &parkWaitReading{Blocker: normalizeParkBlocker(p.Reason), Count: 1}
	if p.Evidence != nil {
		reading.Kind, reading.Target = p.Evidence.Kind, strings.TrimSpace(p.Evidence.Target)
	}
	// Apply the incoming checks to a private projection, without changing the ledger
	// until admission succeeds. Only criterion identity/state count, not read times.
	projection := &Supervision{DoneWhen: v.DoneWhen, Criteria: db.AlignTodoCriteria(v.DoneWhen, v.Criteria)}
	projection.applyChecks(checks, v.UpdatedAt, "")
	for _, c := range projection.Criteria {
		reading.Criteria = append(reading.Criteria, c.Criterion+"="+c.State)
	}
	slices.Sort(reading.Criteria)
	if prev != nil && prev.WaitReading != nil {
		reading.Artifacts = slices.Clone(prev.WaitReading.Artifacts)
		if prev.WaitReading.ReportedBlocker {
			reading.Blocker, reading.ReportedBlocker = prev.WaitReading.Blocker, true
		}
	}
	if p := v.Progress; p != nil {
		var blocker string
		blocker, reading.Artifacts = parkwatch.ReadProgress(cmp.Or(p.Detail, p.Text), p.Evidence, reading.Artifacts)
		if blocker != "" {
			reading.Blocker, reading.ReportedBlocker = blocker, true
		}
	}
	slices.Sort(reading.Artifacts)
	reading.Artifacts = slices.Compact(reading.Artifacts)
	if prev == nil || prev.WaitReading == nil {
		return reading
	}
	before := prev.WaitReading
	if reading.Kind == before.Kind && reading.Target == before.Target && reading.Blocker == before.Blocker &&
		slices.Equal(reading.Criteria, before.Criteria) && slices.Equal(reading.Artifacts, before.Artifacts) {
		reading.Count = before.Count + 1
	}
	return reading
}

func (v *Supervision) nextParkReading(p Parked, checks []ReviewCheck) (*parkWaitReading, error) {
	reading := v.captureParkReading(p, checks)
	prev := latestParkReading(v)
	if reading.Count < 2 || reminderOnlyPark(p.Evidence) {
		return reading, nil
	}
	if reading.Count >= 3 {
		return nil, gate.StreakExceeded(reading.Count, reading, len(v.Reviews), func(i int) (time.Time, *parkWaitReading) {
			return v.Reviews[i].At, v.Reviews[i].WaitReading
		})
	}
	if strings.TrimSpace(p.Reason) == strings.TrimSpace(prev.Reason) {
		return nil, fmt.Errorf("parked refused: no progress: %d consecutive identical results; change approach recommended. This task_review parked reason must differ from the previous reason %q; another Agent turn does not reset the reading", reading.Count, prev.Reason)
	}
	return reading, nil
}

func parkProgressWarning(r *TaskReview) string {
	if r.WaitReading == nil || r.WaitReading.Count < 2 {
		return ""
	}
	return parkwatch.ProgressWarning(r.WaitReading.Count, reminderOnlyPark(r.Evidence))
}
