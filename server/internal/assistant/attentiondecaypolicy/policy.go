package attentiondecaypolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/managerconf"
)

const (
	// DefaultMinResolved prevents a new or rarely used category from triggering advice.
	DefaultMinResolved = 4
	// DefaultIgnoreThreshold requires at least four fifths of terminal outcomes to be ignores.
	DefaultIgnoreThreshold = 0.8
)

const (
	applyKey    = ApplySetting
	modeKey     = ModeSetting
	deliveryKey = DeliverySetting
)

// StatsSource reads the same fixed-category counts as attentiondecay.Recorder.
type StatsSource interface {
	Stats(ctx context.Context) ([]assistantwire.AttentionDecayStats, error)
}

// StatsFunc adapts a function to StatsSource.
type StatsFunc func(context.Context) ([]assistantwire.AttentionDecayStats, error)

// Stats calls f.
func (f StatsFunc) Stats(ctx context.Context) ([]assistantwire.AttentionDecayStats, error) {
	return f(ctx)
}

type policy struct {
	enabled  bool
	mode     assistantwire.AttentionDecayPolicyMode
	delivery assistantwire.AttentionDecayPolicyAction
}

func readPolicy(configFile string) (policy, error) {
	raw, err := managerconf.Sections(configFile, applyKey, modeKey, deliveryKey)
	if err != nil {
		return policy{}, err
	}
	var cfg struct {
		Assistant struct {
			Apply    json.RawMessage                          `json:"attention_decay_apply"`
			Mode     assistantwire.AttentionDecayPolicyMode   `json:"attention_decay_mode"`
			Delivery assistantwire.AttentionDecayPolicyAction `json:"attention_decay_delivery"`
		} `json:"assistant"`
		Apply    json.RawMessage                          `json:"assistant.attention_decay_apply"`
		Mode     assistantwire.AttentionDecayPolicyMode   `json:"assistant.attention_decay_mode"`
		Delivery assistantwire.AttentionDecayPolicyAction `json:"assistant.attention_decay_delivery"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return policy{}, fmt.Errorf("%s: %w", applyKey, err)
	}
	if len(cfg.Assistant.Apply) == 0 {
		cfg.Assistant.Apply = cfg.Apply
	}
	if cfg.Assistant.Mode == "" {
		cfg.Assistant.Mode = cfg.Mode
	}
	if cfg.Assistant.Delivery == "" {
		cfg.Assistant.Delivery = cfg.Delivery
	}
	p := policy{
		mode:     cfg.Assistant.Mode,
		delivery: cfg.Assistant.Delivery,
	}
	if p.mode == "" {
		p.mode = assistantwire.AttentionDecayPolicyModeSuggest
	}
	if p.delivery == "" {
		p.delivery = assistantwire.AttentionDecayPolicyHeld
	}
	if len(cfg.Assistant.Apply) > 0 && !bytes.Equal(cfg.Assistant.Apply, []byte("null")) {
		if err := json.Unmarshal(cfg.Assistant.Apply, &p.enabled); err != nil {
			var mode assistantwire.AttentionDecayPolicyMode
			if modeErr := json.Unmarshal(cfg.Assistant.Apply, &mode); modeErr != nil || !mode.Valid() {
				return policy{}, fmt.Errorf("%s must be a boolean or a policy mode", applyKey)
			}
			p.enabled, p.mode = true, mode
		}
	}
	if !p.enabled {
		return p, nil
	}
	if !p.mode.Valid() {
		return policy{}, fmt.Errorf("%s: unknown mode %q", modeKey, p.mode)
	}
	if p.delivery != assistantwire.AttentionDecayPolicyHeld && p.delivery != assistantwire.AttentionDecayPolicySilent {
		return policy{}, fmt.Errorf("%s must be held or silent", deliveryKey)
	}
	return p, nil
}

func (p policy) eligible(notice assistantwire.AttentionDecayNotice) bool {
	// This check deliberately precedes every statistics and audit-store call.
	if notice.System || notice.Urgent || notice.Level == assistantwire.LevelP0 || notice.Level == "urgent" {
		return false
	}
	if notice.Level != "" && notice.Level != assistantwire.LevelP1 {
		return false
	}
	return notice.SourceKey.Valid() && notice.Kind.Valid()
}

func (p policy) decide(notice assistantwire.AttentionDecayNotice, stats []assistantwire.AttentionDecayStats) assistantwire.AttentionDecayPolicyResult {
	none := assistantwire.AttentionDecayPolicyResult{Action: assistantwire.AttentionDecayPolicyNone}
	if !p.enabled || !p.eligible(notice) {
		return none
	}
	settings := Settings{enabled: p.enabled, mode: p.mode, delivery: p.delivery}
	for _, stat := range stats {
		if stat.SourceKey != notice.SourceKey || stat.Kind != notice.Kind || stat.IgnoreRate == nil {
			continue
		}
		action := settings.Action(stat)
		if action == assistantwire.AttentionDecayPolicyNone {
			return none
		}
		if action == assistantwire.AttentionDecayPolicyActionSuggest {
			return assistantwire.AttentionDecayPolicyResult{
				Action: action,
				Suggestion: &assistantwire.AttentionDecaySuggestion{
					SourceKey: notice.SourceKey, Kind: notice.Kind,
					Resolved:   stat.Acted + stat.Dismissed + stat.Timeout,
					IgnoreRate: *stat.IgnoreRate, RecommendedAction: p.delivery,
				},
			}
		}
		return assistantwire.AttentionDecayPolicyResult{Action: action}
	}
	return none
}

var errNoStats = errors.New("attention decay policy requires statistics when enabled")
