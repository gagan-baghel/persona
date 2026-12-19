// Package autopull implements the opt-in idle-direction autopull, low-watermark
// repository replenishment, quiet-hours day/night boundary alignment, and
// read-only self-check observability state and policy engine.
//
// The assistant root package wires Service state and RPC calls into this
// component while keeping Book.mu a strict leaf lock (never held across RPC,
// store, canonicalization, or wake I/O).
//
//persona:layer application
package autopull

import "time"

const (
	IdleDirectionsKey          = "assistant.autopull_idle_directions"
	ReplenishIdleDirectionsKey = "assistant.autopull_replenish_idle_directions"
	ReplenishStateKey          = "assistant.autopull_replenish_state"
	QuietHeldReason            = "autopull_quiet_hours"
	ReplenishMarker            = "[autopull:replenish]"

	DefaultInterval         = 30 * time.Minute
	DirectionCooldown       = 30 * time.Minute
	ReplenishBaseCooldown   = 24 * time.Hour
	ReplenishMaxCooldown    = 96 * time.Hour
	ClockSkewTolerance      = 5 * time.Minute
	MaxWakesPerTick         = 2
	ReplenishMaxPerTick     = 1
	DefaultDirectionCap     = 1
	MaxBookEntries          = 256
	MaxAncestorDepth        = 16
	PreviewLimit            = 5
	ReplenishMaxRepos       = 6
	ReplenishMaxLessons     = 3
	ReplenishMaxTrackedIDs  = 20
	ReplenishMaxDeletions   = 10
	QualityBackoffMinStreak = 2
	UsageLimitWindow        = 30 * time.Minute
	TickTimeout             = 45 * time.Second
	SelfCheckTimeout        = 5 * time.Second
	TurnHoldMax             = 2 * time.Hour
	HealthLimitMax          = 8 * 24 * time.Hour
)
