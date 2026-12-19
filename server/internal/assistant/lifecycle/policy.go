package lifecycle

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/db"
)

const (
	// SettingsKey is the manager-local policy book. Missing settings use defaultPolicy.
	SettingsKey = "assistant.item_lifecycle"

	ModeObserve = "observe"
	ModeRepair  = "repair"
	ModeAuto    = "auto"
	// ModeOff is accepted as an explicit kill switch in addition to enabled=false.
	ModeOff = "off"
)

// SettingsReader is the part of the assistant settings store the policy needs.
type SettingsReader interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
}

// policy controls review bookkeeping. AskExpiryDays defaults to the PR1 seven-day observation horizon; the migration
// backfill uses the reviewed design's fourteen-day estimate for existing rows. No mode closes on time alone.
type policy struct {
	Enabled         bool   `json:"enabled"`
	Mode            string `json:"mode"`
	AskReviewHours  int    `json:"ask_review_hours"`
	AskExpiryDays   int    `json:"ask_expiry_days"`
	WorkReviewHours int    `json:"work_review_hours"`
	Batch           int    `json:"batch"`
	// AutoCloseGradeA is the second, independently explicit switch required for reconcile's DoneByAuto path.
	AutoCloseGradeA bool `json:"auto_close_grade_a"`
}

// defaultPolicy is enabled and repairs only lifecycle bookkeeping.
func defaultPolicy() policy {
	return policy{
		Enabled:         true,
		Mode:            ModeRepair,
		AskReviewHours:  24,
		AskExpiryDays:   7,
		WorkReviewHours: 24,
		Batch:           db.ItemLifecycleBatchMax,
		AutoCloseGradeA: false,
	}
}

// loadPolicy reads the settings over the defaults. JSON unmarshalling into the default-filled value preserves omitted
// fields. A read or validation error makes the sweep stop before claiming anything.
func loadPolicy(ctx context.Context, settings SettingsReader) (policy, error) {
	p := defaultPolicy()
	if settings == nil {
		return p, nil
	}
	if _, err := settings.Setting(ctx, SettingsKey, &p); err != nil {
		return policy{}, err
	}
	if !p.Enabled || p.Mode == ModeOff {
		return p, nil
	}
	switch p.Mode {
	case ModeObserve, ModeRepair, ModeAuto:
	default:
		return policy{}, fmt.Errorf("item lifecycle mode %q is not one of observe, repair, auto or off", p.Mode)
	}
	if p.AskReviewHours <= 0 || p.WorkReviewHours <= 0 || p.AskExpiryDays <= 0 {
		return policy{}, fmt.Errorf("item lifecycle hours and days must be positive")
	}
	if p.Batch <= 0 {
		p.Batch = db.ItemLifecycleBatchMax
	}
	p.Batch = min(p.Batch, db.ItemLifecycleBatchMax)
	return p, nil
}

func (p policy) inactive() bool {
	return !p.Enabled || p.Mode == ModeOff
}

// ReadReconcilePolicy exposes only the already validated mode and opt-in sub-switch to event-driven evidence sources.
// It reads the same policy book as the sweep; observe/off suppress recipient writes and all reconcile actions.
func ReadReconcilePolicy(ctx context.Context, settings SettingsReader) (mode string, autoCloseGradeA bool, err error) {
	p, err := loadPolicy(ctx, settings)
	if err != nil {
		return ModeOff, false, err
	}
	if p.inactive() {
		return ModeOff, false, nil
	}
	return p.Mode, p.AutoCloseGradeA, nil
}
