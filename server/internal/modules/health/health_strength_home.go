package health

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func strengthDashboardSections(rows []assistantwire.StrengthSet, es []assistantwire.StrengthExercise, drafts []assistantwire.StrengthDraft, records []strengthRecord, now time.Time, loc *time.Location, l i18n.Lang, atlas bool) []wire.Section {
	waiting := wire.Section{Key: "pending_workouts", Title: strengthText(l, "waiting"), Footer: strengthText(l, "confirm_in_chat")}
	day := now.In(loc).Format("2006-01-02")
	var plan []wire.Component
	// The store orders open drafts by most recently updated, then by ID. The first
	// valid plan for this calendar date takes precedence over older versions.
	for _, d := range drafts {
		if d.Status != "open" {
			continue
		}
		switch d.Kind {
		case "sets":
			if len(waiting.Items) < 3 {
				item := strengthRow(strengthText(l, "pending"), d.UpdatedAt.In(loc).Format("2006-01-02 15:04"), "draft:"+d.ID)
				var body strengthDraftBody
				if json.Unmarshal(d.Body, &body) == nil && len(body.Sets) > 0 {
					item.Value = strengthText(l, "set_count", i18n.Args{"count": len(body.Sets)})
				}
				waiting.Items = append(waiting.Items, item)
			}
		case "plan":
			if plan == nil && strengthPlanOnDay(d, day) {
				plan = strengthDashboardPlan(d, es, l)
			}
		}
	}

	var sections []wire.Section
	if len(waiting.Items) > 0 {
		sections = append(sections, waiting)
	}
	if len(plan) > 0 {
		sections = append(sections, wire.Section{Key: "today_plan", Title: strengthText(l, "plan"), Items: plan, Footer: strengthText(l, "confirm_in_chat")})
	}

	latest := slices.IndexFunc(rows, func(v assistantwire.StrengthSet) bool { return !v.At.After(now) })
	var session []assistantwire.StrengthSet
	if latest >= 0 {
		session = strengthLatestSession(rows[latest:], loc)
	}
	return append(sections, strengthDashboardSession(session, es, records, loc, l, atlas)...)
}

func strengthPlanOnDay(d assistantwire.StrengthDraft, day string) bool {
	// PlanDay is a date, not an instant. A database may return it at UTC midnight.
	return d.PlanDay != nil && d.PlanDay.Format("2006-01-02") == day
}

func strengthDashboardPlan(d assistantwire.StrengthDraft, es []assistantwire.StrengthExercise, l i18n.Lang) []wire.Component {
	var body strengthDraftBody
	if json.Unmarshal(d.Body, &body) != nil || body.Settled != nil || checkDraftSets(body.Sets, es) != nil {
		return nil
	}
	names := make(map[string]string, len(es))
	for _, e := range es {
		names[e.ID] = e.Name
	}
	sets := map[string][]draftSet{}
	var order []string
	for _, v := range body.Sets {
		id := strings.ToLower(v.Exercise)
		if _, ok := sets[id]; !ok {
			order = append(order, id)
		}
		sets[id] = append(sets[id], v)
	}
	items := make([]wire.Component, 0, len(order)+1)
	for _, id := range order {
		work := sets[id]
		var labels []string
		for start := 0; start < len(work); {
			v := work[start]
			end := start + 1
			for end < len(work) && *work[end].Weight == *v.Weight && work[end].Reps == v.Reps && work[end].Warmup == v.Warmup {
				end++
			}
			label := strengthSetLabel(*v.Weight, v.Reps)
			if end-start > 1 {
				label = fmt.Sprintf("%d × (%s)", end-start, label)
			}
			if v.Warmup {
				label += " · " + strengthText(l, "warmup")
			}
			labels = append(labels, label)
			start = end
		}
		item := strengthRow(names[id], strings.Join(labels, " / "), "exercise:"+id)
		item.Value = strengthText(l, "set_count", i18n.Args{"count": len(work)})
		items = append(items, item)
	}
	adjust := strengthRow(strengthText(l, "adjust_plan"), "", "draft:"+d.ID)
	adjust.Type = wire.ComponentButton
	return append(items, adjust)
}

func strengthDashboardSession(session []assistantwire.StrengthSet, es []assistantwire.StrengthExercise, records []strengthRecord, loc *time.Location, l i18n.Lang, atlas bool) []wire.Section {
	recent := wire.Section{Key: "recent_session", Title: strengthText(l, "last_session")}
	if len(session) == 0 {
		recent.Items = []wire.Component{{Type: wire.ComponentText, Text: strengthText(l, "start_hint")}}
		return []wire.Section{recent}
	}
	type exerciseSummary struct {
		count int
		best  *assistantwire.StrengthSet
	}
	summaries := map[string]exerciseSummary{}
	setIDs := map[string]bool{}
	warmups := 0
	for i := range session {
		v := &session[i]
		summary := summaries[v.ExerciseID]
		summary.count++
		setIDs[v.ID] = true
		if v.Warmup {
			warmups++
		} else if best := summary.best; best == nil || v.Weight > best.Weight || v.Weight == best.Weight && v.Reps > best.Reps {
			summary.best = v
		}
		summaries[v.ExerciseID] = summary
	}
	recorded := map[string]bool{}
	for _, record := range records {
		if setIDs[record.set.ID] {
			recorded[record.set.ExerciseID] = true
		}
	}
	stat := func(key string, count int) wire.Stat {
		return wire.Stat{Label: strengthText(l, key), Value: strconv.Itoa(count)}
	}
	recent.Items = []wire.Component{
		{Type: wire.ComponentText, Text: session[0].At.In(loc).Format("2006-01-02"), Style: "secondary"},
		{Type: wire.ComponentStatGrid, Stats: []wire.Stat{
			stat("exercises", len(summaries)), stat("all_sets", len(session)), stat("working_sets", len(session)-warmups), stat("warmup_sets", warmups),
		}},
	}
	var muscles []assistantwire.StrengthExercise
	for _, e := range es {
		summary := summaries[e.ID]
		if summary.count == 0 {
			continue
		}
		muscles = append(muscles, e)
		if len(recent.Items) >= 32 {
			continue
		}
		subtitle := strengthText(l, "warmups_only")
		if best := summary.best; best != nil {
			subtitle = strengthText(l, "best_working_set", i18n.Args{"set": strengthSetLabel(best.Weight, best.Reps)})
		}
		item := strengthRow(e.Name, subtitle, "exercise:"+e.ID)
		item.Value = strengthText(l, "set_count", i18n.Args{"count": summary.count})
		if recorded[e.ID] {
			item.Badge = &wire.Badge{Text: strengthText(l, "new_record"), Tone: "positive"}
		}
		recent.Items = append(recent.Items, item)
	}
	sections := []wire.Section{recent}
	if atlas {
		primary, secondary := strengthSessionMuscles(muscles)
		if legend := strengthMuscleLegend(l, primary, secondary); len(legend) > 0 {
			sections = append(sections, wire.Section{Key: "muscle_summary", Items: legend})
		}
	}
	return sections
}
