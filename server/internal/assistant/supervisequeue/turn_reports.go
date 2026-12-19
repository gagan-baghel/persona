package supervisequeue

import (
	"slices"
	"sort"

	"github.com/nwverse/persona/server/internal/prompts"
)

// JoinTurnReports makes a task's report and the end of the same Agent turn one entry: the stop entry,
// which carries how the hub judged the turn and the Agent's last answer, also says what the Agent reported,
// its words, evidence and step. Only the rendered message changes: each signal keeps its own delivery and
// deduplication.
func JoinTurnReports(list []prompts.SuperviseEntry) []prompts.SuperviseEntry {
	stops := map[string]int{}
	for i, e := range list {
		if e.Kind == "review" || e.Kind == "idle" || e.Kind == "unjudged" || e.Kind == "interrupted" {
			if _, seen := stops[e.ID]; !seen {
				stops[e.ID] = i
			}
		}
	}
	if len(stops) == 0 {
		return list
	}
	out := make([]prompts.SuperviseEntry, 0, len(list))
	joined := map[int]prompts.SuperviseEntry{}
	taken := map[int]bool{}
	for i, e := range list {
		j, ok := stops[e.ID]
		if e.Kind != "report" || !ok || e.Session != "" && list[j].Session != "" && e.Session != list[j].Session {
			continue
		}
		stop, had := joined[j]
		if !had {
			stop = list[j]
			stop.Evidence = slices.Clone(stop.Evidence)
		}
		if stop.Reported == "" || ReportRank(e.Report) < ReportRank(stop.Reported) {
			stop.Reported = e.Report
		}
		if stop.Said != "" && e.Said != "" && stop.Said != e.Said {
			stop.Said += "\n—\n" + e.Said
		} else if e.Said != "" {
			stop.Said = e.Said
		}
		for _, x := range e.Evidence {
			if !slices.Contains(stop.Evidence, x) {
				stop.Evidence = append(stop.Evidence, x)
			}
		}
		if e.Step > 0 {
			stop.Step, stop.Steps = e.Step, e.Steps
		}
		if stop.DriftCheck == "" && e.DriftCheck != "" {
			stop.DriftCheck = e.DriftCheck
		}
		joined[j] = stop
		taken[i] = true
	}
	for i, e := range list {
		if taken[i] {
			continue
		}
		if stop, ok := joined[i]; ok {
			e = stop
		}
		out = append(out, e)
	}
	return out
}

// ReportRank orders a report's kinds by what waits on the supervisor most: a question, then blocked, then done.
func ReportRank(kind string) int {
	switch kind {
	case "question":
		return 0
	case "blocked":
		return 1
	case "done":
		return 2
	}
	return 3
}

// AgentSendReplyCovered reports whether a turn-end entry kind already covers an agent_send_replies entry for the same to-do.
func AgentSendReplyCovered(kind string) bool {
	switch kind {
	case "review", "idle", "unjudged", "interrupted", "handoff_result":
		return true
	}
	return false
}

// CoalesceAgentSendReplyEntries removes agent_send_replies entries already covered by a turn-end entry for the same to-do.
func CoalesceAgentSendReplyEntries(list []prompts.SuperviseEntry) []prompts.SuperviseEntry {
	if !slices.ContainsFunc(list, func(e prompts.SuperviseEntry) bool { return e.Kind == "agent_send_replies" && e.ID != "" }) {
		return list
	}
	covered := map[string]bool{}
	for _, e := range list {
		if e.ID != "" && AgentSendReplyCovered(e.Kind) {
			covered[e.ID] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(list), func(e prompts.SuperviseEntry) bool {
		return e.Kind == "agent_send_replies" && covered[e.ID]
	})
}

// SortEntries puts entries waiting on a decision first, preserving relative order within each priority tier.
func SortEntries(list []prompts.SuperviseEntry) []prompts.SuperviseEntry {
	rank := map[string]int{
		"needs_you": 0, "ask": 0, "escalated": 0, "stuck_escalated": 0, "decide": 0, "owner_cannot_answer": 0,
		"stuck": 1, "admission_wait": 1, "undecidable": 1, "delivery_hold": 1, "recheck": 1, "cardless_wait": 1, "needs_user_external_info": 1,
		"estimate_due": 2, "parked_due": 2, "park_decided": 2, "idle": 2, "unjudged": 2, "all_stopped": 2, "agent_send_replies": 2,
		"failed": 3, "started": 3, "todo_ready": 3, "pr_merged": 3, "parent_closeout": 3, "blockers_unblocked": 3, "write_conflict": 3,
		"interrupted": 4, "outage_recovery": 4, "orphaned": 4, "recovered": 4, "timed_out": 4,
		"review": 5, "review_nudge": 5,
		"stalled": 6, "foreground_stalled": 6, "no_progress": 6, "loop_noop": 6, "leader_stuck": 6, "leader_down": 6, "overdue": 6, "inbox": 6,
		"report": 7,
	}
	at := func(e prompts.SuperviseEntry) int {
		switch {
		case e.Kind == "check" && e.Report == "decided":
			return rank["owner_cannot_answer"]
		case e.Kind == "check":
			return rank["stalled"]
		case e.Kind != "report":
		case e.Report == "question" || e.Report == "blocked":
			return 1
		case e.Report == "done":
			return rank["review"]
		}
		return rank[e.Kind]
	}
	sort.SliceStable(list, func(i, j int) bool { return at(list[i]) < at(list[j]) })
	return list
}
