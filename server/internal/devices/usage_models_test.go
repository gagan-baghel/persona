package devices

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
)

// One model's ids fold into one key by the web's bareModel rules (web/src/lib/model-change.test.ts has the same
// table): what says where it runs or which snapshot it is goes, a context size stays.
func TestUsageModelKey(t *testing.T) {
	for id, want := range map[string]string{
		"claude-sonnet-4-5":                                      "claude-sonnet-4-5",
		"claude-sonnet-4-5-20250929":                             "claude-sonnet-4-5",
		"us.anthropic.claude-sonnet-4-5-20250929-v1:0":           "claude-sonnet-4-5",
		"eu.anthropic.claude-sonnet-4-5-20250929-v1:0":           "claude-sonnet-4-5",
		"global.anthropic.claude-sonnet-4-5-20250929-v1:0":       "claude-sonnet-4-5",
		"anthropic.claude-sonnet-4-5-20250929-v2:0":              "claude-sonnet-4-5",
		"claude-sonnet-4-5@20250929":                             "claude-sonnet-4-5",
		"publishers/anthropic/models/claude-sonnet-4-5@20250929": "claude-sonnet-4-5",
		"vendor/GLM-5.1":                                         "GLM-5.1",
		"claude-opus-5-5-20260101[1m]":                           "claude-opus-5-5[1m]",
		"deepseek-v3":                                            "deepseek-v3", // a version in the name is the model's
		"gpt-6.1-sol":                                            "gpt-6.1-sol",
		"":                                                       "",
		" gpt-5.5-codex ":                                        "gpt-5.5-codex",
	} {
		if got := usageModelKey(id); got != want {
			t.Errorf("usageModelKey(%q) = %q, want %q", id, got, want)
		}
	}
}

// Without Postgres the models come from memory, as the projects do: each range's models add up to its total (the
// calendar's for the same days), the week's largest have slots 1, 2, 3, and today's hours add up to today.
func TestUsageProjectsByModelFromMemory(t *testing.T) {
	d, now := projectHub(t)
	out, err := d.usageProjects(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Ranges {
		var sum int64
		var shares float64
		for _, m := range r.Models {
			sum += tokensTotal(m.Tokens)
			shares += m.Share
		}
		if sum != tokensTotal(r.Total) || (sum > 0 && (shares < 0.999999 || shares > 1.000001)) {
			t.Fatalf("%d days: models %d (shares %v), total %d", r.Days, sum, shares, tokensTotal(r.Total))
		}
	}
	today := out.Ranges[0].Models
	got := make([][2]any, len(today))
	for i, m := range today {
		got[i] = [2]any{m.Key, m.Slot}
	}
	if want := [][2]any{{"gpt", 1}, {"opus", 2}, {"sonnet", 3}}; !slices.Equal(got, want) {
		t.Fatalf("today's models = %v, want %v", got, want)
	}
	if gpt := today[0]; gpt.Tokens.Requests != 3 || tokensTotal(gpt.Tokens) != 2000 {
		t.Fatalf("gpt = %+v", gpt)
	}
	if len(out.ModelDays) != 7 || out.ModelDays[6].Date != "2026-11-17" ||
		!slices.Equal(out.ModelDays[6].Slots, []int64{0, 2000, 965, 100, 0, 0}) ||
		!slices.Equal(out.ModelDays[5].Slots, []int64{0, 0, 70, 0, 0, 0}) {
		t.Fatalf("model days = %+v", out.ModelDays)
	}
	if len(out.ModelHours) != 10 || out.ModelHours[0].Hour != 0 || out.ModelHours[9].Hour != 9 {
		t.Fatalf("model hours = %+v", out.ModelHours)
	}
	var hours int64
	for _, h := range out.ModelHours {
		for _, n := range h.Slots {
			hours += n
		}
	}
	if hours != tokensTotal(out.Ranges[0].Total) || !slices.Equal(out.ModelHours[9].Slots, []int64{0, 2000, 875, 0, 0, 0}) {
		t.Fatalf("today's hours add up to %d, today %d; 9:00 = %v", hours, tokensTotal(out.Ranges[0].Total), out.ModelHours[9].Slots)
	}
}

// modelRow is one stored usage row for modelSpansStore.
type modelRow struct {
	at    time.Time
	model string
	read  int64 // cache reads
}

// modelSpansStore stands in for Postgres's sums (usageHistoryStore): its rows summed into the bounds, by model or not.
type modelSpansStore struct {
	*memStore
	rows []modelRow
}

func (s *modelSpansStore) RollupUsageHours(context.Context, time.Time) (int64, error) { return 0, nil }
func (s *modelSpansStore) UsageSpans(_ context.Context, bounds []time.Time, by db.UsageBy) ([]db.UsageSpan, error) {
	sums := map[[2]any]*db.UsageSpan{}
	var out []db.UsageSpan
	for _, r := range s.rows {
		i := -1
		for j := 0; j+1 < len(bounds); j++ {
			if !r.at.Before(bounds[j]) && r.at.Before(bounds[j+1]) {
				i = j
			}
		}
		if i < 0 {
			continue
		}
		model := ""
		if by == db.UsageByModel {
			model = r.model
		}
		k := [2]any{i, model}
		if sums[k] == nil {
			sums[k] = &db.UsageSpan{Span: i, Model: model}
		}
		sums[k].CacheRead += r.read
		sums[k].Requests++
	}
	for _, s := range sums {
		out = append(out, *s)
	}
	return out, nil
}

// Over the stored week: one model's ids are one row; the week's five largest named models take slots 1 to 5 in
// every range (today's largest keeps its week's slot), the rest and "" are Other; the columns stack by slot.
func TestUsageProjectsByModelSlots(t *testing.T) {
	loc := time.FixedZone("test", 8*3600)
	day := func(i, hour, minute int) time.Time { return time.Date(2026, 11, 29+i, hour, minute, 0, 0, loc) }
	st := &modelSpansStore{memStore: newMemStore(), rows: []modelRow{
		{day(0, 10, 0), "claude-opus-5-5-20261101", 1000},
		{day(1, 10, 0), "claude-sonnet-5-5", 500},
		{day(2, 10, 0), "anthropic/claude-opus-5-5", 600},
		{day(3, 10, 0), "claude-haiku-5-5", 300},
		{day(4, 10, 0), "gemini-3-pro", 200},
		{day(5, 10, 0), "kimi-k3", 100},
		{day(5, 11, 0), "", 400},
		{day(6, 9, 20), "claude-opus-5-5[1m]", 50},
		{day(6, 14, 10), "gpt-5.5-codex", 900},
	}}
	d := New(Options{Hub: &fakeHost{}, Store: st, Location: func() *time.Location { return loc }})
	now := day(6, 15, 40)
	out, err := d.usageProjects(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	slot := map[string]int{}
	for _, m := range out.Ranges[2].Models {
		slot[m.Key] = m.Slot
	}
	want := map[string]int{"claude-opus-5-5": 1, "gpt-5.5-codex": 2, "claude-sonnet-5-5": 3, "claude-haiku-5-5": 4,
		"gemini-3-pro": 5, "kimi-k3": 0, "claude-opus-5-5[1m]": 0, "": 0}
	if len(slot) != len(want) {
		t.Fatalf("week's models = %v", slot)
	}
	for k, n := range want {
		if s, ok := slot[k]; !ok || s != n {
			t.Errorf("%q: slot %d (%v), want %d", k, s, ok, n)
		}
	}
	if week := out.Ranges[2].Models; week[0].Key != "claude-opus-5-5" || tokensTotal(week[0].Tokens) != 1600 {
		t.Fatalf("week's largest = %+v", week[0])
	}
	today := out.Ranges[0].Models
	if len(today) != 2 || today[0].Key != "gpt-5.5-codex" || today[0].Slot != 2 || today[0].Share != 900.0/950 {
		t.Fatalf("today's models = %+v", today)
	}
	wantDays := [][]int64{{0, 1000, 0, 0, 0, 0}, {0, 0, 0, 500, 0, 0}, {0, 600, 0, 0, 0, 0}, {0, 0, 0, 0, 300, 0},
		{0, 0, 0, 0, 0, 200}, {500, 0, 0, 0, 0, 0}, {50, 0, 900, 0, 0, 0}}
	for i, w := range wantDays {
		if !slices.Equal(out.ModelDays[i].Slots, w) || out.ModelDays[i].Date != day(i, 0, 0).Format(time.DateOnly) {
			t.Errorf("day %d = %+v, want %v", i, out.ModelDays[i], w)
		}
	}
	if len(out.ModelHours) != 16 || !slices.Equal(out.ModelHours[9].Slots, []int64{50, 0, 0, 0, 0, 0}) ||
		!slices.Equal(out.ModelHours[14].Slots, []int64{0, 0, 900, 0, 0, 0}) || out.ModelHours[14].T != day(6, 14, 0).Unix() {
		t.Fatalf("model hours = %+v", out.ModelHours)
	}
	if n := len(out.ModelDays[0].Slots); n != devicewire.UsageModelSlots+1 {
		t.Fatalf("%d slots a column", n)
	}
}
