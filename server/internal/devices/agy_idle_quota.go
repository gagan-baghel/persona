package devices

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// The node owns admission. Keep its small account map independent of any
// session record, including the last session on a removed runtime.
type agyIdleQuotaStore interface {
	SettingWithRevision(context.Context, string, any) (int64, bool, error)
	CompareSettingRevision(context.Context, string, int64, any) (int64, bool, error)
}

func (m *Machine) loadAgyIdleQuotas(ctx context.Context, store agyIdleQuotaStore) (devicewire.AgyIdleQuotas, error) {
	var state devicewire.AgyIdleQuotas
	rev, _, err := store.SettingWithRevision(ctx, "node.agy_idle_quotas."+m.cfg.ID, &state.Scopes)
	state.Revision = rev
	return state, err
}

func (m *Machine) saveAgyIdleQuotas(ctx context.Context, params json.RawMessage) (any, error) {
	store, ok := m.d.opts.Store.(agyIdleQuotaStore)
	if !ok {
		return nil, errors.New("idle quota storage unavailable")
	}
	var state devicewire.AgyIdleQuotas
	if err := json.Unmarshal(params, &state); err != nil {
		return nil, err
	}
	rev, saved, err := store.CompareSettingRevision(ctx, "node.agy_idle_quotas."+m.cfg.ID, state.Revision, state.Scopes)
	if err != nil {
		return nil, err
	}
	if saved {
		return devicewire.SaveAgyIdleQuotasReply{Saved: true, State: devicewire.AgyIdleQuotas{Revision: rev}}, nil
	}
	// A competing node or a lost acknowledgement can leave this connection
	// behind. Return the winner's lease so the loser cannot run its probe.
	current, err := m.loadAgyIdleQuotas(ctx, store)
	return devicewire.SaveAgyIdleQuotasReply{State: current}, err
}
