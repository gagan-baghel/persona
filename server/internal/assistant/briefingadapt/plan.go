package briefingadapt

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

type projection struct {
	At                                                                  time.Time
	Report, Truncated, WaitingUnknown, Incomplete                       bool
	Waiting, Failed, Done, Accept, Later, Topics, Progress              int
	Decisions, Followups, Changes, Captures, Suggestions, Contributions int
	Day, Activity, Confirmations, LeaderUpdate, DirectionUpdate         bool
	DisabledAt                                                          *time.Time
	UndatedDisable                                                      bool
}

func project(f *modapi.BriefSnapshot) projection {
	info := projection{
		At: f.At.UTC(), WaitingUnknown: f.WaitingUnknown, Incomplete: len(f.SourceSync) != 0,
		Waiting: len(f.Waiting), Failed: max(f.FailedTotal, len(f.Failed)), Done: max(f.DoneTotal, len(f.Done)),
		Accept: len(f.Accept), Later: max(f.LaterTotal, len(f.Later)), Topics: len(f.TopicProgress), Progress: max(f.ProgressTotal, len(f.Progress)),
		Decisions: len(f.Changed) + len(f.Asks) + len(f.DeferredSupervision), Followups: len(f.InboxWaiting) + len(f.InboxDue),
		Changes: len(f.Briefs) + len(f.BriefsDone), Captures: len(f.Captures), Contributions: len(f.Contributions), Day: f.Day != nil,
	}
	if f.Setup != nil {
		info.Suggestions = len(f.Setup.Suggestions)
	}
	star := f.NorthStar
	info.Activity = star.Attention || star.Partial || star.Attempts != 0 || star.OK != 0 || star.Availability != nil || star.AvailabilityYesterday != nil ||
		star.Interruptions != nil && *star.Interruptions != 0 || star.InterruptionsYesterday != nil && *star.InterruptionsYesterday != 0
	counts := f.Confirmations
	info.Confirmations = counts.Unknown || counts.UserNotified != 0 || counts.AutoAuthorized != 0 || len(counts.Sources)+len(counts.Lines)+len(f.ConfirmationLines) != 0
	for _, leader := range f.Leaders {
		if leader.Open != 0 || leader.Waiting != 0 || leader.Stuck != 0 || leader.ParkedLong != 0 || leader.NeedsYou != "" || leader.Reached != "" || leader.Doing != "" || leader.StuckWait != "" || leader.ParkedWait != "" {
			info.LeaderUpdate = true
			break
		}
	}
	for _, dir := range f.Directions {
		if dir.Open != 0 || dir.Active != 0 || dir.Undispatched != 0 || dir.More != 0 || len(dir.Waits) != 0 {
			info.DirectionUpdate = true
			break
		}
	}
	for _, routine := range f.DisabledRoutines {
		if routine.DisabledAt == nil {
			info.UndatedDisable = info.UndatedDisable || routine.ID != "evening"
		} else if info.DisabledAt == nil || routine.DisabledAt.After(*info.DisabledAt) {
			at := routine.DisabledAt.UTC()
			info.DisabledAt = &at
		}
	}
	return info
}

type plan struct {
	Summary                         []string
	Quiet, Checkpoint, FallbackOnly bool
	WaitingRows, AcceptRows         int
}

func (call Call) prepare(ctx context.Context, facts *modapi.BriefSnapshot, report, truncated bool) (plan, error) {
	input := project(facts)
	input.Report, input.Truncated = report, truncated
	data, err := json.Marshal(input)
	if err != nil {
		return plan{}, err
	}
	var result plan
	if err := call(ctx, data, &result); err != nil {
		return plan{}, err
	}
	if result.FallbackOnly != report || len(result.Summary) == 0 || len(result.Summary) > 7 ||
		result.WaitingRows < 0 || result.WaitingRows > min(ModelRows, input.Waiting) || result.AcceptRows < 0 || result.AcceptRows > min(ModelRows, input.Accept) ||
		(report || truncated) && (result.Checkpoint || result.Quiet) ||
		slices.Contains(result.Summary, "incomplete") != (input.Incomplete || truncated) {
		return plan{}, errors.New("invalid briefing plan")
	}
	facts.SummarySections, facts.WaitingRows, facts.AcceptRows = result.Summary, result.WaitingRows, result.AcceptRows
	return result, nil
}
