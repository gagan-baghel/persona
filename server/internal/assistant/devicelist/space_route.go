package devicelist

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// SpaceRoute is a single decision on a new conversation. The owner's ordered list
// is explicit authorization, independent of automatic task placement.
type SpaceRoute struct {
	primary       string
	backups       []string
	threshold     time.Duration
	offlineSince  func(string) (time.Time, bool)
	link          func(context.Context, string) (bool, bool, bool)
	same          func(string, string) bool
	supportsSpace func(string) bool
	ordinary      func(context.Context, string) bool
	lookup        func(context.Context, string) (assistantwire.Device, bool, error)
	launcher      func(context.Context, string, string) string
}

func NewSpaceRoute(primary string, backups []string, threshold time.Duration,
	offlineSince func(string) (time.Time, bool), link func(context.Context, string) (bool, bool, bool),
	same func(string, string) bool, supportsSpace func(string) bool, ordinary func(context.Context, string) bool,
	lookup func(context.Context, string) (assistantwire.Device, bool, error), launcher func(context.Context, string, string) string) SpaceRoute {
	return SpaceRoute{primary: primary, backups: backups, threshold: threshold, offlineSince: offlineSince, link: link, same: same,
		supportsSpace: supportsSpace, ordinary: ordinary, lookup: lookup, launcher: launcher}
}

// SpaceModels projects a space default or a command using the same model rules as Start.
type SpaceModels interface {
	ChatStart(context.Context, string, assistantwire.StartParams, proto.ExecutionSpec, *assistantwire.TrackDispatchDefaults) (assistantwire.StartParams, error)
	ProjectConversationStart(context.Context, string, assistantwire.StartParams) (assistantwire.StartParams, error)
	PickedModelEffortRefusal(context.Context, string, string, string, string) error
}

func (r SpaceRoute) eligible(ctx context.Context, t assistantwire.ChatTarget, d assistantwire.Device, now time.Time) bool {
	if t.Kind != assistantwire.ChatPersona || t.MachineID != "" || t.SessionID != "" || t.Space == "" || t.Space == identity.SpaceHealth ||
		len(r.backups) == 0 || r.primary == "" || !r.same(d.ID, r.primary) || d.Online || d.Reachable || !r.ordinary(ctx, t.Space) {
		return false
	}
	// A physical reconnect can precede the inventory update. Either source vetoes a move.
	online, reachable, known := r.link(ctx, r.primary)
	since, tracked := r.offlineSince(r.primary)
	return known && !online && !reachable && tracked && !since.IsZero() && now.Sub(since) >= r.threshold
}

// Pick runs before media is saved. Only read-only capability checks may visit multiple computers.
func (r SpaceRoute) Pick(ctx context.Context, t assistantwire.ChatTarget, d assistantwire.Device, now time.Time,
	dp *assistantwire.TrackDispatchDefaults, models SpaceModels) assistantwire.Device {
	selected, _, ok := r.choose(ctx, t, d, now, dp, models, assistantwire.StartParams{})
	if !ok {
		return d
	}
	return selected
}

func (r SpaceRoute) choose(ctx context.Context, t assistantwire.ChatTarget, d assistantwire.Device, now time.Time,
	dp *assistantwire.TrackDispatchDefaults, models SpaceModels, p assistantwire.StartParams) (assistantwire.Device, assistantwire.StartParams, bool) {
	if !r.eligible(ctx, t, d, now) {
		return d, p, false
	}
	seen := []string{r.primary}
	for _, id := range r.backups {
		if ctx.Err() != nil {
			break
		}
		if id == "" || slices.ContainsFunc(seen, func(other string) bool { return r.same(other, id) }) {
			continue
		}
		seen = append(seen, id)
		if !r.ready(ctx, id) {
			continue
		}
		candidate, ok, err := r.lookup(ctx, id)
		if err != nil || !ok || !candidate.Online || !candidate.Reachable || !r.same(candidate.ID, id) {
			continue
		}
		if prepared, err := r.execution(ctx, candidate.ID, p, dp, models); err == nil {
			// The launcher probe can block on a node. Recheck before returning
			// a destination for uploads or for the actual start.
			if !r.eligible(ctx, t, d, now) || !r.ready(ctx, candidate.ID) {
				break
			}
			return candidate, prepared, true
		}
	}
	return d, p, false
}

func (r SpaceRoute) ready(ctx context.Context, id string) bool {
	online, reachable, known := r.link(ctx, id)
	return known && online && reachable && r.supportsSpace(id)
}

var errRouteChanged = errors.New("space conversation target unavailable")

// Bind validates the original intent again after uploads. Never replace the
// destination: file paths in the first message belong to that computer.
func (r SpaceRoute) Bind(ctx context.Context, t assistantwire.ChatTarget, machine string, p assistantwire.StartParams,
	start *proto.ExecutionSpec, dp *assistantwire.TrackDispatchDefaults, models SpaceModels) (assistantwire.StartParams, error) {
	if t.Kind == assistantwire.ChatPersona {
		if t.SessionID != "" || machine == "" || p.Main {
			return p, errRouteChanged
		}
		p.MachineID = machine
	}
	machine = cmp.Or(machine, r.primary)
	if !r.same(machine, cmp.Or(t.MachineID, r.primary)) {
		primary, ok, err := r.lookup(ctx, r.primary)
		if err != nil {
			return p, err
		}
		if !ok {
			return p, errRouteChanged
		}
		// Re-derive the authorized destination, including order. A supplied
		// machine ID alone is never proof that a backup was selected.
		chosen, prepared, allowed := r.choose(ctx, t, primary, time.Now(), dp, models, p)
		if !allowed || chosen.ID != machine {
			return p, errRouteChanged
		}
		if start == nil {
			return prepared, nil
		}
		p, err = models.ChatStart(ctx, machine, p, *start, dp)
		if err != nil {
			return p, err
		}
		p, err = r.execution(ctx, machine, p, dp, models)
		if err == nil && (!r.eligible(ctx, t, primary, time.Now()) || !r.ready(ctx, machine)) {
			err = errRouteChanged
		}
		return p, err
	}
	if start != nil {
		return models.ChatStart(ctx, machine, p, *start, dp)
	}
	return p, nil
}

// A model command has already been resolved by ChatStart. Without one,
// preserve the space's full dispatch choice before locking the launcher.
func (r SpaceRoute) execution(ctx context.Context, machine string, p assistantwire.StartParams, dp *assistantwire.TrackDispatchDefaults, models SpaceModels) (assistantwire.StartParams, error) {
	if dp != nil {
		if dp.Machine != "" {
			return p, errRouteChanged
		}
		if !p.RequireLauncher {
			p.Launcher, p.Runtime, p.Channel, p.Model, p.Effort = dp.Launcher, dp.Runtime, dp.Channel, dp.Model, dp.Effort
		}
	}
	p, err := models.ProjectConversationStart(ctx, machine, p)
	if err != nil {
		return p, err
	}
	launcher := r.launcher(ctx, machine, p.Launcher)
	if launcher == "" || (p.Launcher != "" && p.Launcher != launcher) {
		return p, errRouteChanged
	}
	if p.Model != "" || p.Effort != "" {
		if err := models.PickedModelEffortRefusal(ctx, machine, launcher, p.Model, p.Effort); err != nil {
			return p, errRouteChanged
		}
	}
	p.Launcher, p.RequireLauncher = launcher, true
	return p, nil
}
