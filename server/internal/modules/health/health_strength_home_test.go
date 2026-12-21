package health

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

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

func TestStrengthHomeChartLocalDaysAndWorkingSets(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		zone   string
		labels []string
	}{
		{"America/Los_Angeles", []string{"10-26", "10-27", "10-28", "10-29", "10-30", "10-31", "11-01"}},
		{"Pacific/Kiritimati", []string{"10-27", "10-28", "10-29", "10-30", "10-31", "11-01", "11-02"}},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			today := time.Date(2026, 11, 2, 0, 0, 0, 0, loc)
			if tc.zone == "America/Los_Angeles" {
				today = time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
			}
			from := today.AddDate(0, 0, -6)
			excluded := []assistantwire.StrengthSet{
				{At: from.Add(-time.Nanosecond)},
				{At: today, Warmup: true},
				{At: today, DeletedAt: &now},
				{At: now.Add(time.Minute)},
				{At: today.AddDate(0, 0, 1)},
			}
			working := []assistantwire.StrengthSet{
				{At: from},
				{At: from.AddDate(0, 0, 1).Add(12 * time.Hour)},
				{At: from.AddDate(0, 0, 1).Add(13 * time.Hour)},
				{At: today.Add(-time.Nanosecond)},
				{At: today},
				{At: now},
			}
			for _, lang := range []i18n.Lang{"en", "zh-Hans", "ja"} {
				for _, empty := range []bool{false, true} {
					rows := append([]assistantwire.StrengthSet{}, excluded...)
					want := []float64{0, 0, 0, 0, 0, 0, 0}
					if !empty {
						rows = append(rows, working...)
						want = []float64{1, 2, 0, 0, 0, 1, 2}
					}
					view := drawStrengthPage(strengthPageState{Page: "strength.home"}, nil, rows, nil, nil, now, loc, lang, 11, false)
					if err := wire.CheckView(&view); err != nil {
						t.Fatal(err)
					}
					chart := strengthHomeChartInView(t, view)
					for _, section := range view.Sections {
						if len(section.Items) == 1 && section.Items[0].Type == "chart" && section.Title != i18n.T(lang, "assistant-health_strength.recent_days") {
							t.Fatal("recent days section title ignored the language", section.Title)
						}
					}
					if chart.Title != i18n.T(lang, "assistant-health_strength.working_sets") || chart.Unit != i18n.T(lang, "assistant-health_strength.sets_unit") || chart.Series[0].Name != chart.Title {
						t.Fatal("chart copy ignored the language", chart)
					}
					for i, point := range chart.Series[0].Points {
						if point.Label != tc.labels[i] || point.Value != want[i] {
							t.Fatalf("%s empty=%v point %d: %+v, want %s=%g", lang, empty, i, point, tc.labels[i], want[i])
						}
					}
				}
			}
			// A new owner gets the same chart, with seven zero values and no extra empty-state text in it.
			chart := strengthHomeChartInView(t, drawStrengthPage(strengthPageState{Page: "strength.home"}, nil, nil, nil, nil, now, loc, "en", 11, false))
			for _, point := range chart.Series[0].Points {
				if point.Value != 0 {
					t.Fatal("empty history produced a nonzero bar", point)
				}
			}
		})
	}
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

func TestStrengthHomeRecordsAgreeWithDailyWorkingSets(t *testing.T) {
	bench := assistantwire.StrengthExercise{ID: "bench", Name: "Bench press"}
	squat := assistantwire.StrengthExercise{ID: "squat", Name: "Squat"}
	for _, zone := range []string{"America/Los_Angeles", "Pacific/Kiritimati"} {
		t.Run(zone, func(t *testing.T) {
			loc, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 14, 12, 0, 0, 0, loc).UTC()
			// Store UTC timestamps whose calendar date differs from the owner's in both zones.
			hour := 0
			if zone == "America/Los_Angeles" {
				hour = 23
			}
			day := func(d int) time.Time { return time.Date(2026, 12, d, hour, 30, 0, 0, loc).UTC() }
			earlier := []assistantwire.StrengthSet{
				{ExerciseID: bench.ID, At: day(4), Weight: 40, Reps: 5},
				{ExerciseID: squat.ID, At: day(4), Weight: 50, Reps: 5},
			}
			var working []assistantwire.StrengthSet
			for _, session := range []struct {
				day, count int
				exercise   string
				weight     float64
			}{
				{11, 12, bench.ID, 60},
				{10, 3, squat.ID, 70},
			} {
				for i := range session.count {
					working = append(working, assistantwire.StrengthSet{ExerciseID: session.exercise, At: day(session.day).Add(-time.Duration(i) * time.Minute), Weight: session.weight, Reps: 5})
				}
			}
			warmups := []assistantwire.StrengthSet{
				{ExerciseID: bench.ID, At: day(11).Add(2 * time.Minute), Weight: 120, Reps: 5, Warmup: true},
				{ExerciseID: bench.ID, At: day(11).Add(time.Minute), Weight: 110, Reps: 5, Warmup: true},
			}
			undone := assistantwire.StrengthSet{ExerciseID: bench.ID, At: day(12), Weight: 150, Reps: 5, DeletedAt: &now}
			for _, tc := range []struct {
				name    string
				rows    []assistantwire.StrengthSet
				values  [7]float64
				records []string
				summary string
			}{
				{"two days", slices.Concat([]assistantwire.StrengthSet{undone}, warmups, working, earlier), [7]float64{0, 0, 3, 12, 0, 0, 0}, []string{"2026-12-11", "2026-12-10"}, "2026-12-11 · Exercises: 1 · All sets: 14 · Working sets: 12 · Warm-up sets: 2"},
				{"all warm-ups", slices.Concat(warmups, earlier), [7]float64{}, nil, "2026-12-11 · Exercises: 1 · All sets: 2 · Working sets: 0 · Warm-up sets: 2"},
				{"no training", nil, [7]float64{}, nil, i18n.T(i18n.En, "assistant-health_strength.start_hint")},
				{"only undone", []assistantwire.StrengthSet{undone}, [7]float64{}, nil, i18n.T(i18n.En, "assistant-health_strength.start_hint")},
			} {
				t.Run(tc.name, func(t *testing.T) {
					view := drawStrengthPage(strengthPageState{Page: "strength.home"}, []assistantwire.StrengthExercise{bench, squat}, tc.rows, nil, nil, now, loc, i18n.En, 14, true)
					if err := wire.CheckView(&view); err != nil {
						t.Fatal(err)
					}
					chart := strengthHomeChartInView(t, view)
					for i, point := range chart.Series[0].Points {
						label := fmt.Sprintf("12-%02d", 8+i)
						if point.Label != label || point.Value != tc.values[i] {
							t.Errorf("point %d = %+v, want %s=%g", i, point, label, tc.values[i])
						}
					}
					if dates := strengthHomeRecordDates(view); !slices.Equal(dates, tc.records) {
						t.Errorf("record dates = %v, want %v", dates, tc.records)
					}
					if summary := view.Sections[0].Items[0].Text; summary != tc.summary {
						t.Errorf("session summary = %q, want %q", summary, tc.summary)
					}
				})
			}
		})
	}
}

func TestStrengthRecentRecordsOrdersSameDayNewestFirst(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 2, 20, 0, 0, 0, loc)
	yesterday := time.Date(2026, 11, 1, 10, 0, 0, 0, loc)
	bench := assistantwire.StrengthExercise{ID: "bench", Name: "Bench Press"}
	squat := assistantwire.StrengthExercise{ID: "squat", Name: "Squat"}

	t.Run("same day progressive sets keep highest newest PR", func(t *testing.T) {
		// DB returns sets ordered by at DESC.
		rows := []assistantwire.StrengthSet{
			{ExerciseID: bench.ID, Weight: 75, Reps: 5, At: time.Date(2026, 11, 2, 10, 15, 0, 0, loc)},
			{ExerciseID: bench.ID, Weight: 70, Reps: 5, At: time.Date(2026, 11, 2, 10, 10, 0, 0, loc)},
			{ExerciseID: bench.ID, Weight: 65, Reps: 5, At: time.Date(2026, 11, 2, 10, 5, 0, 0, loc)},
			{ExerciseID: bench.ID, Weight: 60, Reps: 5, At: time.Date(2026, 11, 2, 10, 0, 0, 0, loc)},
			{ExerciseID: bench.ID, Weight: 55, Reps: 5, At: yesterday},
		}
		view := drawStrengthPage(strengthPageState{Page: "strength.home"}, []assistantwire.StrengthExercise{bench}, rows, nil, nil, now, loc, "en", 11, false)
		var records []wire.Component
		wantTitle := i18n.T("en", "assistant-health_strength.records")
		for _, sec := range view.Sections {
			if sec.Title == wantTitle {
				records = sec.Items
			}
		}
		want := []string{"75 kg × 5", "70 kg × 5", "65 kg × 5"}
		if len(records) != len(want) {
			t.Fatalf("records = %+v, want %d items", records, len(want))
		}
		for i, w := range want {
			if records[i].Value != w {
				t.Errorf("record[%d].Value = %q, want %q (all=%+v)", i, records[i].Value, w, records)
			}
		}
	})

	t.Run("equal timestamp plan sets keep highest PR first", func(t *testing.T) {
		planAt := time.Date(2026, 11, 2, 12, 0, 0, 0, loc)
		rows := []assistantwire.StrengthSet{
			{ExerciseID: bench.ID, Weight: 75, Reps: 5, At: planAt},
			{ExerciseID: bench.ID, Weight: 70, Reps: 5, At: planAt},
			{ExerciseID: bench.ID, Weight: 65, Reps: 5, At: planAt},
			{ExerciseID: bench.ID, Weight: 60, Reps: 5, At: planAt},
			{ExerciseID: bench.ID, Weight: 55, Reps: 5, At: yesterday},
		}
		records := strengthRecentRecords(rows, []assistantwire.StrengthExercise{bench}, now, loc, "en")
		want := []string{"75 kg × 5", "70 kg × 5", "65 kg × 5"}
		if len(records) != len(want) {
			t.Fatalf("records = %+v, want %d items", records, len(want))
		}
		for i, w := range want {
			if records[i].Value != w {
				t.Errorf("record[%d].Value = %q, want %q", i, records[i].Value, w)
			}
		}
	})

	t.Run("same day records across exercises sort by exact timestamp", func(t *testing.T) {
		rows := []assistantwire.StrengthSet{
			{ExerciseID: squat.ID, Weight: 120, Reps: 5, At: time.Date(2026, 11, 2, 18, 0, 0, 0, loc)},
			{ExerciseID: bench.ID, Weight: 80, Reps: 5, At: time.Date(2026, 11, 2, 9, 0, 0, 0, loc)},
			{ExerciseID: squat.ID, Weight: 100, Reps: 5, At: yesterday},
			{ExerciseID: bench.ID, Weight: 70, Reps: 5, At: yesterday},
		}
		records := strengthRecentRecords(rows, []assistantwire.StrengthExercise{bench, squat}, now, loc, "en")
		if len(records) != 2 || records[0].Title != squat.Name || records[1].Title != bench.Name {
			t.Fatalf("records order = %+v, want %s (18:00) before %s (09:00)", records, squat.Name, bench.Name)
		}
	})
}

type planLookupStore struct {
	*memStrengthStore
	draft        *assistantwire.StrengthDraft
	gotFrom      time.Time
	gotUntil     time.Time
	latestCalled bool
}

func (p *planLookupStore) HealthStrengthDraftByCard(_ context.Context, _ string) (*assistantwire.StrengthDraft, error) {
	return p.draft, nil
}

func (p *planLookupStore) HealthStrengthWorkoutLatest(_ context.Context, from, until time.Time) (*assistantwire.StrengthWorkout, error) {
	p.latestCalled = true
	p.gotFrom = from
	p.gotUntil = until
	return nil, nil
}

type nilLocationHost struct{ Host }

func (nilLocationHost) Location(context.Context) *time.Location { return nil }

func TestStrengthMidnightDSTAndNilLocation(t *testing.T) {
	// America/Havana springs forward at midnight on 2026-03-08 (00:00 -> 01:00 CDT).
	havana, err := time.LoadLocation("America/Havana")
	if err != nil {
		t.Fatal(err)
	}
	bench := assistantwire.StrengthExercise{ID: healthIntakeUUID("dst-bench"), Name: "Bench Press", WeightRule: "stack", Primary: []string{"Chest"}}

	t.Run("strengthDay stays on calendar date on midnight-DST spring-forward", func(t *testing.T) {
		now := time.Date(2026, 3, 8, 12, 0, 0, 0, havana)
		day := strengthDay(now, havana)
		if day.Format("2006-01-02") != "2026-03-08" {
			t.Fatalf("strengthDay(2026-03-08, Havana) = %v (%s), want 2026-03-08", day, day.Format("2006-01-02"))
		}
	})

	t.Run("home 7-day chart does not drop or duplicate spring-forward day", func(t *testing.T) {
		// On spring-forward day (2026-03-08), labels must be 03-02..03-08 and include sets from 03-08.
		onDST := time.Date(2026, 3, 8, 12, 0, 0, 0, havana)
		rowsOn := []assistantwire.StrengthSet{
			{ExerciseID: bench.ID, Weight: 60, Reps: 10, At: time.Date(2026, 3, 8, 1, 30, 0, 0, havana)},
			{ExerciseID: bench.ID, Weight: 60, Reps: 10, At: time.Date(2026, 3, 1, 23, 30, 0, 0, havana)}, // 7+ days ago: excluded
		}
		chartOn := strengthHomeChartInView(t, drawStrengthPage(strengthPageState{Page: "strength.home"}, []assistantwire.StrengthExercise{bench}, rowsOn, nil, nil, onDST, havana, "en", 11, false))
		wantOnLabels := []string{"03-02", "03-03", "03-04", "03-05", "03-06", "03-07", "03-08"}
		wantOnValues := []float64{0, 0, 0, 0, 0, 0, 1}
		for i, pt := range chartOn.Series[0].Points {
			if pt.Label != wantOnLabels[i] || pt.Value != wantOnValues[i] {
				t.Fatalf("on spring-forward point[%d] = %+v, want %s=%g (all=%+v)", i, pt, wantOnLabels[i], wantOnValues[i], chartOn.Series[0].Points)
			}
		}

		// Two days after spring-forward (2026-03-10), 03-08 falls inside the 7-day loop and must appear once (not duplicate 03-07).
		afterDST := time.Date(2026, 3, 10, 12, 0, 0, 0, havana)
		rowsAfter := []assistantwire.StrengthSet{
			{ExerciseID: bench.ID, Weight: 60, Reps: 10, At: time.Date(2026, 3, 8, 10, 0, 0, 0, havana)},
			{ExerciseID: bench.ID, Weight: 60, Reps: 10, At: time.Date(2026, 3, 7, 10, 0, 0, 0, havana)},
		}
		chartAfter := strengthHomeChartInView(t, drawStrengthPage(strengthPageState{Page: "strength.home"}, []assistantwire.StrengthExercise{bench}, rowsAfter, nil, nil, afterDST, havana, "en", 11, false))
		wantAfterLabels := []string{"03-04", "03-05", "03-06", "03-07", "03-08", "03-09", "03-10"}
		wantAfterValues := []float64{0, 0, 0, 1, 1, 0, 0}
		for i, pt := range chartAfter.Series[0].Points {
			if pt.Label != wantAfterLabels[i] || pt.Value != wantAfterValues[i] {
				t.Fatalf("after spring-forward point[%d] = %+v, want %s=%g (all=%+v)", i, pt, wantAfterLabels[i], wantAfterValues[i], chartAfter.Series[0].Points)
			}
		}
	})

	t.Run("overview weekly muscle count includes Monday sets on Sunday spring-forward", func(t *testing.T) {
		// 2026-03-08 is Sunday; Monday of the same week is 2026-03-02.
		sundayDST := time.Date(2026, 3, 8, 12, 0, 0, 0, havana)
		mondayMorning := time.Date(2026, 3, 2, 10, 0, 0, 0, havana)
		rows := []assistantwire.StrengthSet{
			{ExerciseID: bench.ID, Weight: 60, Reps: 10, At: mondayMorning},
		}
		view := drawStrengthPage(strengthPageState{Page: "strength.overview"}, []assistantwire.StrengthExercise{bench}, rows, nil, nil, sundayDST, havana, "en", 11, false)
		wantMuscles := i18n.T("en", "assistant-health_strength.muscles")
		foundChest := false
		for _, sec := range view.Sections {
			if sec.Title == wantMuscles {
				for _, item := range sec.Items {
					if item.Title == "Chest" {
						foundChest = true
					}
				}
			}
		}
		if !foundChest {
			t.Fatalf("Monday set dropped from weekly muscle count on Sunday spring-forward: %+v", view.Sections)
		}
	})

	t.Run("30-day PR and exercise windows do not bleed into day -31 across midnight-DST", func(t *testing.T) {
		// When now is 2026-04-06 (30-day window starts 2026-03-08), a set on 2026-03-07 23:30 CST is day -31 and must be excluded.
		now := time.Date(2026, 4, 6, 12, 0, 0, 0, havana)
		dayBeforeStart := time.Date(2026, 3, 7, 23, 30, 0, 0, havana)
		baseline := time.Date(2026, 2, 1, 10, 0, 0, 0, havana)
		rows := []assistantwire.StrengthSet{
			{ID: "pr-outside", ExerciseID: bench.ID, Weight: 80, Reps: 5, At: dayBeforeStart},
			{ID: "base", ExerciseID: bench.ID, Weight: 60, Reps: 5, At: baseline},
		}
		gotSets := strengthPageSets(rows, strengthPageState{Exercise: bench.ID, Days: 30}, now, havana)
		if len(gotSets) != 0 {
			t.Fatalf("strengthPageSets included day -31 set across midnight-DST: %+v", gotSets)
		}
		gotRecords := strengthRecentRecords(rows, []assistantwire.StrengthExercise{bench}, now, havana, "en")
		if len(gotRecords) != 0 {
			t.Fatalf("strengthRecentRecords included day -31 PR across midnight-DST: %+v", gotRecords)
		}
	})

	t.Run("CardAction plan lookup uses exact local day bounds across midnight-DST and handles nil location", func(t *testing.T) {
		ctx := context.Background()
		weight := 50.0
		rawBody, _ := json.Marshal(strengthDraftBody{Sets: []draftSet{{Exercise: bench.ID, Weight: &weight, Reps: 8}}})

		runCard := func(t *testing.T, zone string, nilLoc bool, planDay time.Time) (time.Time, time.Time) {
			t.Helper()
			base := newMemStrengthStore(t)
			if _, _, err := base.HealthStrengthExerciseSave(ctx, bench); err != nil {
				t.Fatal(err)
			}
			d := &assistantwire.StrengthDraft{
				ID:           healthIntakeUUID("plan-dst"),
				Kind:         "plan",
				Status:       "open",
				Revision:     1,
				Body:         rawBody,
				PlanDay:      &planDay,
				Conversation: "conv-1",
				MachineID:    "m-1",
				CardID:       strengthCardPrefix + "dst",
				CardVersion:  1,
			}
			st := &planLookupStore{memStrengthStore: base, draft: d}
			s := newServiceOn(t, newFakeHub(), st)
			if zone != "" {
				setSettings(t, s, func(cfg *Settings) { cfg.Timezone = zone })
			}
			if nilLoc {
				s = New(nilLocationHost{Host: s.h}, unknownFreeBytes)
			}
			res, err := s.CardAction(ctx, assistantwire.HealthCardAction{
				Key:          d.CardID,
				Conversation: d.Conversation,
				Version:      1,
				Action:       "save",
				Declared:     true,
				ClientMsgID:  "msg-1",
			})
			if err != nil || res.Outcome != "done" || !st.latestCalled {
				t.Fatalf("CardAction = (%+v, %v), latestCalled=%v", res, err, st.latestCalled)
			}
			return st.gotFrom, st.gotUntil
		}

		// Day before spring-forward (2026-03-07): must cover all 24h up to 2026-03-08 01:00 CDT.
		from7, until7 := runCard(t, "America/Havana", false, time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC))
		wantFrom7 := time.Date(2026, 3, 7, 0, 0, 0, 0, havana)
		wantUntil7 := time.Date(2026, 3, 8, 1, 0, 0, 0, havana)
		if !from7.Equal(wantFrom7) || !until7.Equal(wantUntil7) {
			t.Fatalf("2026-03-07 lookup = [%v, %v), want [%v, %v)", from7, until7, wantFrom7, wantUntil7)
		}

		// Spring-forward day (2026-03-08): must cover [2026-03-08 01:00 CDT, 2026-03-09 00:00 CDT).
		from8, until8 := runCard(t, "America/Havana", false, time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC))
		wantFrom8 := time.Date(2026, 3, 8, 1, 0, 0, 0, havana)
		wantUntil8 := time.Date(2026, 3, 9, 0, 0, 0, 0, havana)
		if !from8.Equal(wantFrom8) || !until8.Equal(wantUntil8) {
			t.Fatalf("2026-03-08 lookup = [%v, %v), want [%v, %v)", from8, until8, wantFrom8, wantUntil8)
		}

		// Nil Location(ctx) must fall back to UTC without panicking.
		fromNil, untilNil := runCard(t, "", true, time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC))
		wantFromNil := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
		wantUntilNil := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)
		if !fromNil.Equal(wantFromNil) || !untilNil.Equal(wantUntilNil) {
			t.Fatalf("nil-loc lookup = [%v, %v), want [%v, %v)", fromNil, untilNil, wantFromNil, wantUntilNil)
		}

		// drawStrengthPage and strengthPage HTTP must also handle nil location without panicking.
		view := drawStrengthPage(strengthPageState{Page: "strength.home"}, []assistantwire.StrengthExercise{bench}, nil, nil, nil, time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC), nil, "en", 11, false)
		if err := wire.CheckView(&view); err != nil {
			t.Fatalf("drawStrengthPage(nil loc): %v", err)
		}
	})
}
