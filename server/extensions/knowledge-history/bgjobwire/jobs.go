// Package bgjobwire describes read-only background job observations.
//
//persona:layer contract
package bgjobwire

import "time"

type JobState string

const (
	StateUnknown             JobState = "unknown"
	StateUnavailable         JobState = "unavailable"
	StateProbeError          JobState = "probe_error"
	StateRunning             JobState = "running"
	StateResting             JobState = "resting"
	StateWaitingConfirmation JobState = "waiting_confirmation"
	StatePaused              JobState = "paused"
	StateFailed              JobState = "failed"
	StateCompleted           JobState = "completed"
)

type JobSnapshot struct {
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	JobKey     string     `json:"job_key"`
	State      JobState   `json:"state"`
	ProgressAt *time.Time `json:"progress_at,omitempty"`
	Cursor     string     `json:"cursor,omitempty"`
	Processed  *int64     `json:"processed,omitempty"`
	Total      *int64     `json:"total,omitempty"`
	ResumeAt   *time.Time `json:"resume_at,omitempty"`
	Since      *time.Time `json:"since,omitempty"`
	ReasonCode string     `json:"reason_code,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	ActionHint string     `json:"action_hint,omitempty"`
	Expected   bool       `json:"expected,omitempty"`
}
