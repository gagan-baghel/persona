package assistantrecovery

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// ProbeTarget is one conversation whose fallback marker should be probed for a return to its configured model. The
// node shell builds these under its locks and runs the probes outside them.
type ProbeTarget struct {
	from      string
	probeFrom string
	to        string
	at        time.Time
	launcher  string
	fromLive  bool
}

// NewProbeTarget builds a probe target.
func NewProbeTarget(from, probeFrom, to string, at time.Time, launcher string, fromLive bool) ProbeTarget {
	return ProbeTarget{from: from, probeFrom: probeFrom, to: to, at: at, launcher: launcher, fromLive: fromLive}
}

// From is the marker's configured model.
func (t ProbeTarget) From() string { return t.from }

// ProbeFrom is the concrete model to probe.
func (t ProbeTarget) ProbeFrom() string { return t.probeFrom }

// To is the fallback model currently answering.
func (t ProbeTarget) To() string { return t.to }

// At is when the marker was written, used to detect a chain move during the probe.
func (t ProbeTarget) At() time.Time { return t.at }

// Launcher is the launcher whose gateway to probe.
func (t ProbeTarget) Launcher() string { return t.launcher }

// FromLive reports the target came from the in-memory marker map rather than persisted session state.
func (t ProbeTarget) FromLive() bool { return t.fromLive }

// CollectProbeTargets gathers the markers that need an availability probe: active, not-yet-returning switches with a
// concrete probe identity and a known launcher. Live in-memory markers win over persisted session markers for the
// same conversation. live is the node's marker map; persisted maps session id to its hydrated marker; launchers maps
// session id to its launcher. The inputs are not mutated.
func CollectProbeTargets(live, persisted map[string]*proto.ModelRecovery, launchers map[string]string) map[string]ProbeTarget {
	targets := map[string]ProbeTarget{}
	for id, r := range live {
		if !Switched(r) || r.Returning {
			continue
		}
		pf := ProbeFrom(r)
		launcher := launchers[id]
		if pf == "" || launcher == "" {
			continue
		}
		targets[id] = NewProbeTarget(r.From, pf, r.To, r.At, launcher, true)
	}
	for id, r := range persisted {
		if _, isLive := live[id]; isLive {
			continue
		}
		if !Switched(r) || r.Returning {
			continue
		}
		pf := ProbeFrom(r)
		launcher := launchers[id]
		if pf == "" || launcher == "" {
			continue
		}
		targets[id] = NewProbeTarget(r.From, pf, r.To, r.At, launcher, false)
	}
	return targets
}
