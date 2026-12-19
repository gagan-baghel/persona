// Package modeladapt maps stored job observations to model decisions.
//
//persona:layer adapter
package modeladapt

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/bgjob/model"
	w "github.com/nwverse/persona/server/internal/bgjobwire"
)

// Record is the delivery plan for the current persisted episode.
type Record struct {
	Notify, Escalate, Hidden, Handled bool
	Target                            string
}

func Registration(j w.Job) w.Job {
	p := j.ProbeSpec
	if j.ManagementMode == "" {
		j.ManagementMode = "manual"
	}
	j.DedupKey = model.DedupKey(model.ParseProbe(j.ProbeKind, j.ProbeTarget), model.ParseSelector(p.JobKey, p.Source, p.Tool)).Wire()
	j.Title = model.ParseText(j.Title).Wire()
	j.AckNote = model.ParseText(j.AckNote).Wire()
	return j
}

func after(a, b *time.Time) bool  { return a != nil && (b == nil || a.After(*b)) }
func seconds(n int) time.Duration { return time.Duration(n) * time.Second }

// Observe uses the manager observation time, never a future probe timestamp.
// A heartbeat can only reset the stall timer for sources without a cursor requirement.
func Observe(j w.Job, s w.JobSnapshot) w.Job { return observe(j, s, false) }

// ObserveStartup keeps the manager's first-scan grace for probe outages while
// still recording when an unavailable interval began.
func ObserveStartup(j w.Job, s w.JobSnapshot) w.Job { return observe(j, s, true) }

func observe(j w.Job, s w.JobSnapshot, inGrace bool) w.Job {
	now := j.UpdatedAt
	previousObserved := j.ObservedState
	j.LastPolledAt = &now
	j.NextPollAt = now.Add(seconds(j.PollIntervalSec))
	if s.State == w.StateUnknown && s.ReasonCode == "idle" {
		j.IdleTicks++
		if j.IdleTicks > 1 {
			s.State = w.StatePaused
		}
	} else {
		j.IdleTicks = 0
	}
	s.Cursor = model.ParseText(s.Cursor).Wire()
	progress := model.ParseProgress(s.Cursor != "" && s.Cursor != j.LastCursor, after(s.ProgressAt, j.LastProgressAt) && !s.ProgressAt.After(now), j.RequireCursorMove)
	if j.CursorChangedAt == nil || progress.Advanced() {
		j.CursorChangedAt = &now
	}
	if s.Cursor != "" {
		j.LastCursor = s.Cursor
	}
	if after(s.ProgressAt, j.LastProgressAt) && !s.ProgressAt.After(now) {
		j.LastProgressAt = s.ProgressAt
	}
	if after(s.ApprovedAt, j.ApprovedAt) && !s.ApprovedAt.After(now) {
		j.ApprovedAt = s.ApprovedAt
	}
	// A legal rest or disabled provider does not consume the next step budget.
	if s.State == w.StateRunning && (j.ObservedState == w.StateResting || j.ObservedState == w.StateUnavailable || j.ObservedState == w.StateUnknown) && j.AlertState == "healthy" {
		j.CursorChangedAt = &now
	}
	j.ObservedState = s.State
	j.ResumeAt = s.ResumeAt
	j.Summary = model.ParseText(s.Summary).Wire()
	j.ActionHint = model.ParseText(s.ActionHint).Wire()
	until := int64(0)
	if s.ResumeAt != nil {
		until = int64(s.ResumeAt.Sub(now).Seconds())
		if s.ResumeAt.After(now.Add(seconds(j.MaxRestSec))) {
			until = int64(j.MaxRestSec) + 1
		}
		if s.ResumeAt.Before(now.Add(-seconds(j.StepTimeoutSec))) {
			until = -int64(j.StepTimeoutSec) - 1
		}
	}
	observation := model.ParseObservation(string(s.State), j.AlertState, s.ResumeAt != nil, progress.Advanced())
	window := model.ParseWindow(int64(now.Sub(*j.CursorChangedAt).Seconds()), until, j.StepTimeoutSec, j.MaxRestSec)
	alert := model.Decide(observation, window).Wire()
	expected := s.Expected || s.ReasonCode == "intentional_stop"
	switch {
	case expected:
		j.StoppedAt = nil
	case s.State == w.StateRunning || s.State == w.StateResting || s.State == w.StateCompleted:
		j.StoppedAt = nil
	case s.State == w.StateUnavailable:
		// Arm the timer only for a line that was actually running. A resting
		// line's old timestamps are not evidence of a broken running chain.
		if previousObserved == w.StateRunning {
			// A fresh transition from running starts a new outage interval;
			// never carry a stale stopped_at left by an older manager.
			since := now
			j.StoppedAt = &since
		}
	case s.Since != nil && !s.Since.After(now):
		j.StoppedAt = s.Since
	case j.StoppedAt == nil:
		since := now
		j.StoppedAt = &since
	}
	if expected {
		// An explicit owner/administrator stop is a legal terminal state, not
		// an incident.
		alert = "healthy"
		s.ReasonCode = "intentional_stop"
	} else if s.State == w.StateUnavailable && (!inGrace || j.AlertState == "stalled") && unavailableStalled(j, now) {
		// A runtime that disappeared after the line was running is not the
		// same as a disabled provider. Latch the incident until a real sample
		// returns; the persisted stop interval survives a manager restart.
		alert = "stalled"
	}
	if s.State == w.StateResting && alert == "healthy" && s.ResumeAt.After(now) {
		j.NextPollAt = now.Add(min(max(5*time.Minute, seconds(j.PollIntervalSec)), s.ResumeAt.Sub(now)))
	}
	reason := model.ParseText(s.ReasonCode).Wire()
	if j.AlertState == "stalled" && alert == "stalled" {
		// Keep the same notification episode across a running→unavailable
		// transition instead of resetting its escalation clock.
		reason = j.ReasonCode
	} else if alert == "stalled" || alert == "resting_overdue" {
		if s.State != w.StateUnavailable {
			reason = alert
		} else if reason == "" {
			reason = "unavailable"
		}
	}
	episode := model.ParseEpisode(j.AlertState, alert, j.ReasonCode, reason)
	if episode.Changed() {
		if j.IncidentOpenedAt != nil && episode.Recovers() {
			j.CursorChangedAt = &now
		}
		j.IncidentKey, j.IncidentOpenedAt = "", nil
		j.NotifyCount, j.LastNotifiedAt, j.EscalatedAt = 0, nil, nil
		j.AckedAt, j.AckUntil, j.AckNote = nil, nil, ""
		if episode.Opens() {
			j.IncidentSeq++
			// Escalation and notification cadence use the real episode start.
			// StoppedAt is separate display/timer evidence and is never
			// backdated into IncidentOpenedAt.
			j.IncidentOpenedAt = &now
			j.IncidentKey = model.ParseIncident(string(j.ID), alert, reason, j.IncidentSeq).Wire()
		}
	}
	j.AlertState, j.ReasonCode = alert, reason
	return j
}

func unavailableStalled(j w.Job, now time.Time) bool {
	if j.AlertState == "stalled" {
		return true
	}
	if j.StoppedAt == nil {
		return false
	}
	return now.Sub(*j.StoppedAt) >= time.Duration(j.StepTimeoutSec)*time.Second
}

func Plan(j w.Job, main, parent string, private bool) Record {
	now := j.UpdatedAt
	route := model.ParseRoute(string(j.SupervisorID), parent, main, private)
	snooze := j.AckUntil != nil && now.Before(*j.AckUntil)
	ack := after(j.AckedAt, j.IncidentOpenedAt) && j.AckUntil == nil
	handled := model.ParseResponse(ack, after(j.ApprovedAt, j.IncidentOpenedAt), j.IncidentOpenedAt == nil, snooze).Handled()
	r := Record{Hidden: route.Hidden(), Target: model.EscalationTarget(route).Wire(), Handled: handled}
	if handled || j.Shadow || !j.Enabled {
		return r
	}
	elapsed := int64(0)
	if j.LastNotifiedAt != nil {
		elapsed = int64(now.Sub(*j.LastNotifiedAt).Seconds())
	}
	r.Notify = model.ParseReminder(j.NotifyCount, elapsed).Due()
	r.Escalate = route.Escalates() && j.NotifyCount > 0 && j.EscalatedAt == nil && !now.Before(j.IncidentOpenedAt.Add(seconds(j.EscalateAfterSec)))
	return r
}
