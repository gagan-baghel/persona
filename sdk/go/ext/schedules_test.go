package ext

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestRunSchedule(t *testing.T) {
	var gotHub *Hub
	var got wire.ScheduleRunParams
	c := start(t, Program{
		ID:      "example",
		Version: "1.0.0",
		Schedules: map[string]ScheduleRunner{
			"water": func(_ context.Context, hub *Hub, p wire.ScheduleRunParams) (wire.ScheduleRunResult, error) {
				gotHub = hub
				got = p
				return wire.ScheduleRunResult{}, nil
			},
		},
	})
	c.call("initialize", wire.InitializeParams{Protocol: Protocol})

	params := wire.ScheduleRunParams{
		Contribution: "water",
		Run:          "20261205T070000Z-3fa9c1",
		Due:          time.Date(2026, 12, 5, 7, 0, 0, 0, time.UTC),
		Attempt:      1,
		Language:     "en",
		TimeZone:     "Asia/Shanghai",
	}
	f := c.call("schedule.run", params)
	if f.Error != nil {
		t.Fatalf("schedule.run answered an error: %+v", f.Error)
	}
	var res wire.ScheduleRunResult
	if err := json.Unmarshal(f.Result, &res); err != nil {
		t.Fatalf("schedule.run result %s is not ScheduleRunResult: %v", f.Result, err)
	}
	if gotHub == nil {
		t.Fatal("the schedule runner did not receive the hub")
	}
	if got.Contribution != "water" || got.Run != params.Run || !got.Due.Equal(params.Due) ||
		got.Attempt != params.Attempt || got.Language != params.Language || got.TimeZone != params.TimeZone {
		t.Fatalf("the runner received decoded params %+v, want %+v", got, params)
	}

	missing := params
	missing.Contribution = "missing"
	if f := c.call("schedule.run", missing); f.Error == nil || f.Error.Code != wire.ErrorCodeNoContribution {
		t.Fatalf("an undeclared contribution must answer no_contribution, got %+v", f.Error)
	}
	if f := c.call("schedule.status", params); f.Error == nil || f.Error.Code != wire.ErrorCodeUnknownMethod {
		t.Fatalf("schedule.status must answer unknown_method, got %+v", f.Error)
	}
}

func TestInitOn(t *testing.T) {
	// An older host sends no active map: the program was started for every contribution, so all are on.
	older := &Init{}
	if !older.On("notification_categories", "reminders") {
		t.Fatal("Init.On with nil Active must report the contribution on")
	}

	in := &Init{InitializeParams: wire.InitializeParams{Active: map[string][]string{
		"notification_categories": {"reminders", "failures"},
		"schedules":               {"water"},
	}}}
	if !in.On("notification_categories", "reminders") {
		t.Fatal("a present notification category must be on")
	}
	if in.On("notification_categories", "muted") {
		t.Fatal("an absent notification category must be off")
	}
	if !in.On("schedules", "water") {
		t.Fatal("a present schedule contribution must be on")
	}
	if in.On("schedules", "digest") {
		t.Fatal("an absent schedule contribution must be off")
	}
	if in.On("notification_categories", "") {
		t.Fatal("an empty id must not match an active contribution")
	}
	if in.On("unknown_point", "anything") {
		t.Fatal("a point the host did not list must be off")
	}
}
