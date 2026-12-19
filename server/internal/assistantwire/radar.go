package assistantwire

import (
	"context"
	"time"
)

// MatterWakeOptions resolves supervisor display and privacy facts when a
// matter wake entry is rendered. It is a wire-shaped argument record kept in
// the contract package so application packages do not add exported records.
type MatterWakeOptions struct {
	Web   string
	Name  func(string) string
	Route func(context.Context, string) (main, parent string, private, allowed bool)
}

type RadarTaskID string
type RadarTodoID string
type RadarMachineID string

// ScheduleRadarFailure is one unresolved scheduled execution failure.
type ScheduleRadarFailure struct {
	TaskID       RadarTaskID
	TodoID       RadarTodoID
	Title, Owner string
	MachineID    RadarMachineID
	Reason       string
	At           time.Time
	Count        int
}

// ScheduleRadarTodo is the linked-to-do evidence needed to recognize takeover.
type ScheduleRadarTodo struct {
	ID                        RadarTodoID
	Title, Origin, Supervisor string
	Done                      bool
	FollowedUpAt, ResumedAt   *time.Time
	ProgressAt                *time.Time
}

// ScheduleRadarLinks builds the same deep links as the assistant.
type ScheduleRadarLinks struct {
	Todo         func(id string) string
	Conversation func(machine, id string) string
	Name         func(id string) string
}
