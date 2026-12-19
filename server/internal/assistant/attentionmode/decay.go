package attentionmode

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/attentiondecay"
	"github.com/nwverse/persona/server/internal/assistant/attentiondecaypolicy"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// The attention decay policy's settings and its read-only view, on the same
// routes as the attention mode: GET /api/v1/assistant/attention reports what the
// policy would do now, and PUT changes the opt-in switch or restores one fixed
// category. The policy itself stays in notifygate: this component only reads and
// writes its manager.json keys and its content-free statistics.

var (
	errInvalidDecayRestore = errors.New("attention decay restore needs a known category")
	errDecayStore          = errors.New("attention decay needs the assistant's store")
)

// decayUpdate is PUT's optional decay part. Every field is optional; restore
// undoes one fixed category in the same call.
type decayUpdate struct {
	Enabled   *bool               `json:"enabled,omitempty"`
	Recording *bool               `json:"recording,omitempty"`
	Mode      *string             `json:"mode,omitempty"`
	Delivery  *string             `json:"delivery,omitempty"`
	Restore   *decayRestoreUpdate `json:"restore,omitempty"`
}

type decayRestoreUpdate struct {
	SourceKey assistantwire.AttentionDecaySourceKey `json:"source_key"`
	Kind      assistantwire.NotificationKind        `json:"kind"`
}

// decayState is GET's decay part: the switch, its threshold and every fixed
// category the outcome window knows, with what the policy does to it now.
type decayState struct {
	Available       bool                                     `json:"available"`
	Recording       bool                                     `json:"recording"`
	Enabled         bool                                     `json:"enabled"`
	Mode            assistantwire.AttentionDecayPolicyMode   `json:"mode"`
	Delivery        assistantwire.AttentionDecayPolicyAction `json:"delivery"`
	MinResolved     int                                      `json:"min_resolved"`
	IgnoreThreshold float64                                  `json:"ignore_threshold"`
	Categories      []decayCategory                          `json:"categories"`
}

// decayCategory is one fixed producer category in the outcome window.
type decayCategory struct {
	SourceKey  assistantwire.AttentionDecaySourceKey    `json:"source_key"`
	Kind       assistantwire.NotificationKind           `json:"kind"`
	Presented  int                                      `json:"presented"`
	Acted      int                                      `json:"acted"`
	Dismissed  int                                      `json:"dismissed"`
	Timeout    int                                      `json:"timeout"`
	Resolved   int                                      `json:"resolved"`
	IgnoreRate *float64                                 `json:"ignore_rate"`
	Restored   bool                                     `json:"restored"`
	RestoredAt *time.Time                               `json:"restored_at,omitempty"`
	Action     assistantwire.AttentionDecayPolicyAction `json:"action"`
}

// decayConfigFile is the manager.json the policy reads and writes. The built-in
// assistant's own file is the default; a test may point it elsewhere.
func (c *Component) decayConfigFile() string {
	if c.clock != nil {
		c.clock.mu.Lock()
		file := c.clock.decayConfig
		c.clock.mu.Unlock()
		if file != "" {
			return file
		}
	}
	return managerconf.DefaultFile(identity.HomeDir())
}

// decayNow reads the switch and the current categories. A configuration the
// policy cannot read is reported as unavailable rather than failing the mode.
func (c *Component) decayNow(ctx context.Context, now time.Time) decayState {
	out := decayState{
		Available:       true,
		Mode:            assistantwire.AttentionDecayPolicyModeSuggest,
		Delivery:        assistantwire.AttentionDecayPolicyHeld,
		MinResolved:     attentiondecaypolicy.DefaultMinResolved,
		IgnoreThreshold: attentiondecaypolicy.DefaultIgnoreThreshold,
		Categories:      []decayCategory{},
	}
	file := c.decayConfigFile()
	settings, err := attentiondecaypolicy.ReadSettings(file)
	if err != nil {
		c.host.Logf("assistant: attention decay settings: %v", err)
		out.Available = false
		return out
	}
	out.Recording, out.Enabled = settings.Recording(), settings.Enabled()
	out.Mode, out.Delivery = settings.Mode(), settings.Delivery()
	store := c.host.Store()
	if store == nil {
		return out
	}
	recorder, err := attentiondecay.Open(file, decayStatsStore{store}, func() time.Time { return now })
	if err != nil {
		c.host.Logf("assistant: attention decay statistics: %v", err)
		out.Available = false
		return out
	}
	stats, err := recorder.Stats(ctx)
	if err != nil {
		c.host.Logf("assistant: attention decay statistics: %v", err)
		out.Available = false
		return out
	}
	for _, stat := range stats {
		restored, restoredAt := decayRestored(ctx, store, stat.SourceKey, stat.Kind)
		action := settings.Action(stat)
		if restored {
			action = assistantwire.AttentionDecayPolicyNone
		}
		category := decayCategory{
			SourceKey: stat.SourceKey, Kind: stat.Kind,
			Presented: stat.Presented, Acted: stat.Acted, Dismissed: stat.Dismissed, Timeout: stat.Timeout,
			Resolved:   stat.Acted + stat.Dismissed + stat.Timeout,
			IgnoreRate: stat.IgnoreRate, Restored: restored, RestoredAt: restoredAt, Action: action,
		}
		out.Categories = append(out.Categories, category)
	}
	return out
}

// updateDecay applies PUT's decay part: the switch and its delivery, and one
// category restore. It validates everything before writing anything.
func (c *Component) updateDecay(ctx context.Context, update decayUpdate, now time.Time) error {
	file := c.decayConfigFile()
	settings, err := attentiondecaypolicy.ReadSettings(file)
	if err != nil {
		return err
	}
	changed := false
	if update.Enabled != nil {
		settings = settings.WithEnabled(*update.Enabled)
		changed = true
	}
	if update.Recording != nil {
		settings = settings.WithRecording(*update.Recording)
		changed = true
	}
	if update.Mode != nil {
		settings = settings.WithMode(assistantwire.AttentionDecayPolicyMode(*update.Mode))
		changed = true
	}
	if update.Delivery != nil {
		settings = settings.WithDelivery(assistantwire.AttentionDecayPolicyAction(*update.Delivery))
		changed = true
	}
	if update.Restore != nil && (!update.Restore.SourceKey.Valid() || !update.Restore.Kind.Valid()) {
		return errInvalidDecayRestore
	}
	if changed {
		if err := attentiondecaypolicy.WriteSettings(file, settings); err != nil {
			return err
		}
	}
	if update.Restore != nil {
		store := c.host.Store()
		if store == nil {
			return errDecayStore
		}
		restore := assistantwire.AttentionDecayRestore{
			SourceKey: update.Restore.SourceKey, Kind: update.Restore.Kind, RestoredAt: now.UTC(),
		}
		if err := store.PutSetting(ctx, attentiondecaypolicy.RestoreKey(update.Restore.SourceKey, update.Restore.Kind), restore); err != nil {
			return err
		}
	}
	return nil
}

func decayRestored(ctx context.Context, store platform.Store, source assistantwire.AttentionDecaySourceKey, kind assistantwire.NotificationKind) (bool, *time.Time) {
	var restore assistantwire.AttentionDecayRestore
	found, err := store.Setting(ctx, attentiondecaypolicy.RestoreKey(source, kind), &restore)
	if err != nil || !found {
		return false, nil
	}
	at := restore.RestoredAt
	return true, &at
}

// decayStatsStore reads the outcome facts the assistant already keeps. The
// status route never appends or prunes.
type decayStatsStore struct{ store platform.Store }

func (decayStatsStore) Append(context.Context, assistantwire.AttentionDecayEvent) error {
	return errors.New("attention decay status is read-only")
}

func (s decayStatsStore) Events(ctx context.Context, since, until time.Time) ([]assistantwire.AttentionDecayEvent, error) {
	var events []assistantwire.AttentionDecayEvent
	found, err := s.store.Setting(ctx, attentiondecay.EventsSetting, &events)
	if err != nil || !found {
		return []assistantwire.AttentionDecayEvent{}, err
	}
	out := make([]assistantwire.AttentionDecayEvent, 0, len(events))
	for _, event := range events {
		if !event.At.Before(since) && !event.At.After(until) {
			out = append(out, event)
		}
	}
	return out, nil
}

func (decayStatsStore) DeleteBefore(context.Context, time.Time) (int64, error) {
	return 0, errors.New("attention decay status is read-only")
}

// writeDecayError answers a decay part PUT could not use: a validation failure
// is the request's (400), a configuration or store failure is ours (503).
func writeDecayError(w http.ResponseWriter, err error) {
	if errors.Is(err, errInvalidDecayRestore) || errors.Is(err, attentiondecaypolicy.ErrInvalidSettings) {
		attentionErr(w, http.StatusBadRequest, "invalid")
		return
	}
	attentionErr(w, http.StatusServiceUnavailable, "store")
}

// DecayOn says whether manager.json's assistant.attention_decay turns outcome recording on, read the way the policy
// reads it (attentiondecay.Enabled) and only read: the feature channel shows it as the feature's lock (#35758). A
// file it cannot read is off.
func (c *Component) DecayOn() bool {
	on, err := attentiondecay.Enabled(c.decayConfigFile())
	return err == nil && on
}
