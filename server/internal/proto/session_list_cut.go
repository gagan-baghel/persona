package proto

import (
	"strings"
	"unicode/utf8"
)

// ListStartErrorLimit is how much of s's start_error a row keeps: a coded refusal's whole sentence (the manager's, in the user's
// language, its remedy last: #1642), else a summary's.
func ListStartErrorLimit(s Session) int {
	if s.StartErrorCode != "" {
		return CodedStartErrorMax
	}
	return 180
}

// BoundedListText cuts a list field at a rune boundary without copying its bytes.
func BoundedListText(s string, max int) string {
	// A whole-list answer cuts every long row (http.go writeSessionLists): a rune copy of each whole text was most of
	// what that answer allocated, so cut without one whenever the bytes cannot hold more than max runes.
	if len(s) <= max || utf8.RuneCountInString(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

func planNeedsListCut(p *PlanInfo) bool {
	if p == nil {
		return false
	}
	if len(p.Current) > 180 && utf8.RuneCountInString(p.Current) > 180 {
		return true
	}
	if len(p.Items) > PlanItemsMax {
		return true
	}
	for _, it := range p.Items {
		if !it.Status.Valid() {
			return true
		}
		t := it.Text
		if t == "" || strings.ContainsAny(t, "\r\n") || t != strings.TrimSpace(t) ||
			(len(t) > PlanCurrentMaxRunes && utf8.RuneCountInString(t) > PlanCurrentMaxRunes) {
			return true
		}
	}
	return false
}

// CutLegacyList bounds a whole-list answer's row in place (http.go writeSessionLists): the legacy keys only, none of
// the summary's additions (pane_source, the counts scalars), but bounded like one — the long texts cut and the task
// arrays (subagents, background, workflows, queued, ports) left out, what the chat routes serve. Pointed-to structs
// stay untouched: pointer fields are shallow-copied on write before mutating, and writeSessionLists encodes through a
// scratch copy.
func (s *Session) CutLegacyList() {
	s.Title = BoundedListText(s.Title, TitleMax)
	s.LastText = BoundedListText(s.LastText, 180)
	s.Activity = BoundedListText(s.Activity, 120)
	s.StartError = BoundedListText(s.StartError, ListStartErrorLimit(*s))
	s.ReadOnlyReason = BoundedListText(s.ReadOnlyReason, 180)
	s.TurnError = BoundedListText(s.TurnError, 180)
	s.Suggestion = BoundedListText(s.Suggestion, 180)
	if s.Work != nil {
		line := BoundedListText(s.Work.Line, 180)
		wait := BoundedListText(s.Work.Wait, 180)
		then := BoundedListText(s.Work.Then, 180)
		var closeout *Closeout
		if c := s.Work.Closeout; c != nil {
			waiting := BoundedListText(c.Waiting, 180)
			missing := BoundedListText(c.Missing, 180)
			if waiting != c.Waiting || missing != c.Missing {
				cc := *c
				cc.Waiting = waiting
				cc.Missing = missing
				closeout = &cc
			}
		}
		if line != s.Work.Line || wait != s.Work.Wait || then != s.Work.Then || closeout != nil {
			cp := *s.Work
			cp.Line = line
			cp.Wait = wait
			cp.Then = then
			if closeout != nil {
				cp.Closeout = closeout
			}
			s.Work = &cp
		}
	}
	if s.Todo != nil {
		if title := BoundedListText(s.Todo.Title, 256); title != s.Todo.Title {
			cp := *s.Todo
			cp.Title = title
			s.Todo = &cp
		}
	}
	if planNeedsListCut(s.Plan) {
		cp := *s.Plan
		cp.Current = BoundedListText(cp.Current, 180)
		cp.Items = SanitizePlanSteps(s.Plan.Items)
		s.Plan = &cp
	}
	if s.Goal != nil {
		obj := BoundedListText(s.Goal.Objective, 180)
		reason := BoundedListText(s.Goal.Reason, 180)
		if obj != s.Goal.Objective || reason != s.Goal.Reason {
			cp := *s.Goal
			cp.Objective = obj
			cp.Reason = reason
			s.Goal = &cp
		}
	}
	if s.Loop != nil {
		reason := BoundedListText(s.Loop.Reason, 120)
		if s.Loop.Prompt != "" || reason != s.Loop.Reason {
			cp := *s.Loop
			cp.Prompt = ""
			cp.Reason = reason
			s.Loop = &cp
		}
	}
	s.Queued = nil
	s.Background = nil
	s.SetBackgroundEnded(nil)
	s.Subagents = nil
	s.Workflows = nil
	s.Ports = nil
}
