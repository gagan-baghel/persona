//go:build !persona_without_health && !persona_core_only

package all

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func dashboardSection(t *testing.T, v *wire.View, key string) wire.Section {
	t.Helper()
	if i := slices.IndexFunc(v.Sections, func(s wire.Section) bool { return s.Key == key }); i >= 0 {
		return v.Sections[i]
	}
	t.Fatalf("missing section %q", key)
	return wire.Section{}
}

func TestStrengthDashboardHTTPNavigationAndSettlement(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	args := fmt.Sprintf(`"sets":[{"exercise":%q,"weight":40,"reps":10}]`, e.ID)
	create := func(plan bool) (ids struct{ Draft, Card string }) {
		t.Helper()
		out, err := strengthCall(s, ctx, fmt.Sprintf(`{"action":"draft","plan":%t,%s}`, plan, args))
		if err != nil || json.Unmarshal([]byte(out), &ids) != nil || ids.Draft == "" {
			t.Fatal("could not create draft", out, err)
		}
		return ids
	}
	plan, pending := create(true), create(false)
	state := `{"page":"strength.home","home_layout":"dashboard"}`
	request := func(raw, action string, values map[string]string, version int) wire.ActionResult {
		t.Helper()
		return intakePageResult(t, intakePageHTTP(s, action, values, raw, version, "full"))
	}
	legacy := request(`{"page":"strength.home"}`, "", nil, 11)
	for _, fallback := range []wire.ActionResult{
		request(state, "", nil, 5),
		request(state, "", nil, 6),
		request(state, "", nil, 0),
		request(`{"page":"strength.home","home_layout":"unknown"}`, "", nil, 11),
	} {
		if !reflect.DeepEqual(legacy.View, fallback.View) {
			t.Fatal("a client without the opt-in or section keys received a different home")
		}
	}
	home := request(state, "", nil, 11)
	planRows := dashboardSection(t, home.View, "today_plan").Items
	pendingRows := dashboardSection(t, home.View, "pending_workouts").Items
	if planRows[1].Action.ID != "draft:"+plan.Draft || pendingRows[0].Action.ID != "draft:"+pending.Draft {
		t.Fatal("HTTP selected a different draft")
	}
	for _, item := range []wire.Component{planRows[0], planRows[1], pendingRows[0]} {
		if item.Action == nil || item.Action.Push == nil {
			t.Fatal("missing navigation target", item)
		}
		local := request(item.Action.Push.State, "", nil, 11)
		remote := request(home.View.State, item.Action.ID, nil, 11)
		if !reflect.DeepEqual(local.View, remote.View) {
			t.Fatal("push and server action disagree", item.Action)
		}
	}
	overview := request(home.View.State, "overview", nil, 11)
	if strengthState(t, overview).HomeLayout != "dashboard" {
		t.Fatal("server overview action lost the opt-in")
	}
	exercises := dashboardSection(t, overview.View, "exercises").Items
	if len(exercises) != 1 || exercises[0].Action == nil || exercises[0].Action.Push == nil {
		t.Fatal("exercise library shortcut lost its exercise link", exercises)
	}
	legacyOverview := request(`{"page":"strength.overview"}`, "", nil, 11)
	if slices.ContainsFunc(legacyOverview.View.Sections, func(sec wire.Section) bool { return sec.Key == "exercises" }) {
		t.Fatal("the original overview gained a dashboard-only section key")
	}
	for _, v := range []int{1, 5} {
		res := request(home.View.State, "draft:"+plan.Draft, nil, v)
		for _, sec := range res.View.Sections {
			for _, item := range sec.Items {
				if item.Control != nil || item.Type == wire.ComponentField || item.Action != nil && item.Action.ID != "cancel" {
					t.Fatal("older client received a draft write control", item)
				}
			}
		}
		cancel := request(res.View.State, "cancel", nil, v)
		if !cancel.Pop {
			t.Fatal("older client could not leave the draft")
		}
	}
	for _, action := range []string{"exercise:" + randomUUID(), "draft:" + randomUUID(), "save", "undo:any", "manage"} {
		if w := intakePageHTTP(s, action, nil, state, 11, "full"); w.Code != http.StatusBadRequest {
			t.Fatal("invalid source or target was accepted", action, w.Code)
		}
	}
	edit := request(planRows[1].Action.Push.State, "", nil, 11)
	work := request(edit.View.State, "set:0", map[string]string{"weight_0": "45"}, 11)
	if !request(work.View.State, "cancel", nil, 11).Pop {
		t.Fatal("cancel did not leave the edit page")
	}
	original, err := d.HealthStrengthDraft(ctx, plan.Draft)
	if err != nil || original.Status != "open" || original.Revision != 1 || strings.Contains(string(original.Body), `"weight":45`) {
		t.Fatal("cancel changed the open plan", original, err)
	}
	if !request(work.View.State, "save", nil, 11).Pop {
		t.Fatal("saving draft changes should return to the previous page")
	}
	stale := request(edit.View.State, "save", map[string]string{"weight_0": "30"}, 11)
	if stale.Pop || stale.Toast == "" || strengthState(t, stale).Rev != 2 {
		t.Fatal("a concurrent editor overwrote the saved draft")
	}
	before, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if err != nil || len(before) != 0 {
		t.Fatal("adjusting the plan recorded sets", before, err)
	}
	action := assistantwire.HealthCardAction{Conversation: "training", Key: plan.Card, Version: 2, Action: "save", ClientMsgID: "confirm-plan", Declared: true}
	for range 2 {
		res, err := s.CardAction(ctx, action)
		if err != nil || res.Outcome != "done" {
			t.Fatal("existing confirmation or its retry failed", res, err)
		}
	}
	after := request(state, "", nil, 11)
	if slices.ContainsFunc(after.View.Sections, func(sec wire.Section) bool { return sec.Key == "today_plan" }) {
		t.Fatal("confirmed plan remained on the dashboard")
	}
	recent := dashboardSection(t, after.View, "recent_session").Items
	if len(recent) != 3 || recent[2].Subtitle != "Best working set · 45 kg × 10" || recent[2].Action.Push == nil {
		t.Fatal("confirmed set missing or recorded twice", recent)
	}
	if w := intakePageHTTP(s, "draft:"+plan.Draft, nil, state, 11, "full"); w.Code != http.StatusBadRequest {
		t.Fatal("home action reopened a settled draft", w.Code)
	}
	confirmed := request(planRows[1].Action.Push.State, "", nil, 11)
	if len(confirmed.View.Sections) != 1 || confirmed.View.Sections[0].Items[0].Type != wire.ComponentText {
		t.Fatal("a stale push no longer shows the draft's settled status")
	}
	sets, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if err != nil || len(sets) != 1 {
		t.Fatal("confirmation recorded the wrong number of sets", sets, err)
	}
	detail := request(recent[2].Action.Push.State, "", nil, 11)
	request(detail.View.State, "undo:"+sets[0].ID, nil, 11)
	undone := request(state, "", nil, 11)
	if items := dashboardSection(t, undone.View, "recent_session").Items; len(items) != 1 || items[0].Type != wire.ComponentText {
		t.Fatal("undone set remained in the latest session", items)
	}
	discard := assistantwire.HealthCardAction{Conversation: "training", Key: pending.Card, Version: 1, Action: "discard", ClientMsgID: "discard-draft", Declared: true}
	if res, err := s.CardAction(ctx, discard); err != nil || res.Outcome != "done" {
		t.Fatal("existing discard failed", res, err)
	}
	if slices.ContainsFunc(request(state, "", nil, 11).View.Sections, func(sec wire.Section) bool { return sec.Key == "pending_workouts" }) {
		t.Fatal("discarded draft remained pending")
	}
}

func strengthHomeChartInView(t *testing.T, view wire.View) wire.Component {
	t.Helper()
	var charts []wire.Component
	for _, section := range view.Sections {
		for _, item := range section.Items {
			if item.Type == "chart" {
				if len(section.Items) != 1 || section.Title == item.Title {
					t.Fatal("recent days section must contain only its chart, titled apart from the section", section)
				}
				charts = append(charts, item)
			}
		}
	}
	if len(charts) != 1 || charts[0].Kind != "bar" || len(charts[0].Series) != 1 || len(charts[0].Series[0].Points) != 7 {
		t.Fatal("expected one seven-day bar chart", charts)
	}
	return charts[0]
}

func strengthHomeRecordDates(view wire.View) []string {
	var dates []string
	for _, section := range view.Sections {
		if section.Title == i18n.T(i18n.En, "assistant-health_strength.records") {
			for _, item := range section.Items {
				dates = append(dates, item.Subtitle)
			}
		}
	}
	return dates
}

func TestStrengthHomeChartHTTPVersionsAndUndo(t *testing.T) {
	loc, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	h, ctx := strengthHost(t)
	h.loc = loc
	s, d := serveHealth(t, h), h.d
	e := createStrengthExercise(t, s, ctx, "stack")
	y, m, day := time.Now().In(loc).AddDate(0, 0, -1).Date()
	recordedAt := time.Date(y, m, day, 0, 30, 0, 0, loc)
	rows := []assistantwire.StrengthSet{
		{ID: randomUUID(), ExerciseID: e.ID, At: recordedAt.AddDate(0, 0, -8).UTC(), Weight: 30, Reps: 10},
		{ID: randomUUID(), ExerciseID: e.ID, At: recordedAt.UTC(), Weight: 30, Reps: 10},
		{ID: randomUUID(), ExerciseID: e.ID, At: recordedAt.UTC(), Weight: 40, Reps: 10},
		{ID: randomUUID(), ExerciseID: e.ID, At: recordedAt.UTC(), Weight: 50, Reps: 10, Warmup: true},
	}
	if _, err := d.HealthStrengthSetAdd(ctx, rows); err != nil {
		t.Fatal(err)
	}
	before := strengthPageHTTP(t, s, strengthPageState{Page: "strength.home"}, "", nil, 11)
	if dates := strengthHomeRecordDates(*before.View); len(dates) != 1 || dates[0] != recordedAt.Format("2006-01-02") {
		t.Fatalf("before undo: expected the new record, got %v", dates)
	}
	chart := strengthHomeChartInView(t, *before.View)
	if !slices.ContainsFunc(chart.Series[0].Points, func(point wire.ChartPoint) bool {
		return point.Label == recordedAt.Format("01-02") && point.Value == 2
	}) {
		t.Fatalf("before undo: expected two working sets on the record date, got %+v", chart.Series[0].Points)
	}
	if _, _, err := d.HealthStrengthSetUndo(ctx, rows[2].ID); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{1, 2, 5, 6, 11} {
		res := strengthPageHTTP(t, s, strengthPageState{Page: "strength.home"}, "", nil, version)
		if version == 1 {
			// The real core's version fitting is covered by TestHealthStrengthHomeChartFitsVersions.
			continue
		}
		chart := strengthHomeChartInView(t, *res.View)
		total := 0.0
		for _, point := range chart.Series[0].Points {
			total += point.Value
		}
		if total != 1 {
			t.Fatalf("v%d counted warm-up or undone set: %g", version, total)
		}
		if dates := strengthHomeRecordDates(*res.View); len(dates) != 0 {
			t.Fatalf("v%d kept an undone record: %v", version, dates)
		}
	}
}
