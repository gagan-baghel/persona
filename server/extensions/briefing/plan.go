package briefing

import "time"

type snapshot struct {
	At                                                                  time.Time
	Report, Truncated, WaitingUnknown, Incomplete                       bool
	Waiting, Failed, Done, Accept, Later, Topics, Progress              int
	Decisions, Followups, Changes, Captures, Suggestions, Contributions int
	Day, Activity, Confirmations, LeaderUpdate, DirectionUpdate         bool
	DisabledAt                                                          *time.Time
	UndatedDisable                                                      bool
}

type plan struct {
	Summary                         []string
	Quiet, Checkpoint, FallbackOnly bool
	WaitingRows, AcceptRows         int
}

func prepare(facts snapshot) plan {
	const modelRows = 30
	result := plan{FallbackOnly: facts.Report, Checkpoint: !facts.Report && !facts.Truncated,
		WaitingRows: min(facts.Waiting, modelRows), AcceptRows: min(facts.Accept, modelRows)}
	add := func(section string, total int) {
		if total > 0 {
			result.Summary = append(result.Summary, section)
		}
	}
	if !facts.WaitingUnknown {
		add("waiting", facts.Waiting)
	}
	add("failed", facts.Failed)
	add("done", facts.Done)
	add("accept", facts.Accept)
	add("later", facts.Later)
	add("topics", facts.Topics)
	if facts.Incomplete || facts.Truncated {
		result.Summary = append(result.Summary, "incomplete")
	}
	recentDisable := facts.UndatedDisable || facts.DisabledAt != nil && !facts.DisabledAt.Before(facts.At.Add(-12*time.Hour))
	result.Quiet = !facts.Report && !facts.WaitingUnknown && len(result.Summary) == 0 &&
		facts.Progress == 0 && facts.Decisions == 0 && facts.Followups == 0 && facts.Changes == 0 &&
		facts.Captures == 0 && facts.Suggestions == 0 && facts.Contributions == 0 && !facts.Day &&
		!facts.Activity && !facts.Confirmations && !facts.LeaderUpdate && !facts.DirectionUpdate && !recentDisable
	if len(result.Summary) == 0 {
		if facts.WaitingUnknown {
			result.Summary = []string{"waiting_unknown"}
		} else {
			result.Summary = []string{"none"}
		}
	}
	return result
}
