package devices

// The Persona-only session filter (#18347, #26244): per-computer setting stored in this manager's settings under
// agents.persona_started_sessions_only/<machine id>, limiting that computer's Agents listings and History to sessions
// started or branched by Persona.
//
// Resolution priority for a computer:
//  1. This computer's own key (agents.persona_started_sessions_only/<machine id>) -> source "machine".
//  2. The legacy manager-wide default key (agents.persona_started_sessions_only) -> source "default".
//  3. This computer's config file default (machines[].persona_started_sessions_only) -> source "default".
//
// GET / PUT /api/v1/machines/{mid}/persona-session-filter read and write a single computer's setting (relayed by the
// hub to that computer's manager). The legacy GET / PUT /api/v1/machines/persona-session-filter routes are kept for
// older clients (#18480) and read/write the inherited default for computers that have no per-computer setting.

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// personaSessionFilterKey is the legacy manager-wide settings key (a bool); absent until set via the legacy global
// route. Computers without their own per-computer setting inherit this value before falling back to their config file.
const personaSessionFilterKey = "agents.persona_started_sessions_only"

// personaSessionFilterMachineKey is the settings key holding one computer's own switch (a bool); absent until set.
func personaSessionFilterMachineKey(machine string) string {
	return personaSessionFilterKey + "/" + machine
}

// personaSessionFilterMode is the stored legacy manager-wide default, or PersonaSessionFilterDefault when it was never
// set or cannot be read now.
func (d *Devices) personaSessionFilterMode(ctx context.Context) (devicewire.PersonaSessionFilter, error) {
	if d.opts.Store == nil {
		return devicewire.PersonaSessionFilterDefault, nil
	}
	var on bool
	found, err := d.opts.Store.Setting(ctx, personaSessionFilterKey, &on)
	if !found || err != nil {
		return devicewire.PersonaSessionFilterDefault, err
	}
	return devicewire.PersonaSessionFilterOf(on), nil
}

// personaSessionFilterOverride is this computer's own stored choice, or PersonaSessionFilterDefault when unset.
func (m *Machine) personaSessionFilterOverride(ctx context.Context) (devicewire.PersonaSessionFilter, error) {
	if m.d.opts.Store == nil {
		return devicewire.PersonaSessionFilterDefault, nil
	}
	var on bool
	found, err := m.d.opts.Store.Setting(ctx, personaSessionFilterMachineKey(m.cfg.ID), &on)
	if !found || err != nil {
		return devicewire.PersonaSessionFilterDefault, err
	}
	return devicewire.PersonaSessionFilterOf(on), nil
}

// resolvePersonaSessionFilter returns this computer's effective Persona-only session filter and its source.
func (m *Machine) resolvePersonaSessionFilter(ctx context.Context) (bool, devicewire.PersonaSessionFilterSource, error) {
	override, err := m.personaSessionFilterOverride(ctx)
	if err != nil {
		return m.cfg.PersonaStartedSessionsOnly, devicewire.PersonaSessionFilterSourceDefault, err
	}
	if override != devicewire.PersonaSessionFilterDefault {
		return override == devicewire.PersonaSessionFilterOn, devicewire.PersonaSessionFilterSourceMachine, nil
	}
	mode, err := m.d.personaSessionFilterMode(ctx)
	if err != nil {
		return m.cfg.PersonaStartedSessionsOnly, devicewire.PersonaSessionFilterSourceDefault, err
	}
	switch mode {
	case devicewire.PersonaSessionFilterOn:
		return true, devicewire.PersonaSessionFilterSourceDefault, nil
	case devicewire.PersonaSessionFilterOff:
		return false, devicewire.PersonaSessionFilterSourceDefault, nil
	default:
		return m.cfg.PersonaStartedSessionsOnly, devicewire.PersonaSessionFilterSourceDefault, nil
	}
}

func (m *Machine) personaSessionFilter(ctx context.Context) bool {
	on, _, err := m.resolvePersonaSessionFilter(ctx)
	if err != nil {
		m.d.logf("[%s] read Persona session filter: %v", m.cfg.ID, err)
	}
	return on
}

func (m *Machine) olderPersonaStarts(ctx context.Context) ([]string, error) {
	if store, ok := m.d.opts.Store.(interface {
		OlderPersonaStarts(context.Context, string) ([]string, error)
	}); ok {
		return store.OlderPersonaStarts(ctx, m.cfg.ID)
	}
	return nil, nil
}

func (m *Machine) configureWithPersonaSessionFilter(ctx context.Context, peer *rpc.Peer, params map[string]any) error {
	m.personaFilterMu.Lock()
	defer m.personaFilterMu.Unlock()
	m.mu.Lock()
	supported := nodeHas(m.info, nodeproto.PersonaStartedSessionsOnly)
	m.mu.Unlock()
	on := m.personaSessionFilter(ctx)
	if supported {
		params["persona_started_sessions_only"] = on
	} else if on {
		m.d.logf("[%s] update the node to show only sessions started by Persona", m.cfg.ID)
	}
	cctx, cancel := context.WithTimeout(ctx, initialConfigureWait)
	defer cancel()
	if err := peer.Call(cctx, nodeproto.MethodConfigure, params, nil); err != nil {
		if ctx.Err() == nil {
			m.d.logf("[%s] node.configure: %v", m.cfg.ID, err)
		}
		return err
	}
	return nil
}

// applyPersonaSessionFilter pushes this computer's effective filter; reports whether a node.configure was sent.
func (m *Machine) applyPersonaSessionFilter(ctx context.Context) bool {
	return m.applyPersonaSessionFilterMode(ctx, false)
}

// applyInheritedPersonaSessionFilter pushes the updated legacy manager-wide default to m only when m has no
// per-computer setting of its own; computers with an explicit per-computer choice are unaffected. Reports whether
// a node.configure was sent.
func (m *Machine) applyInheritedPersonaSessionFilter(ctx context.Context) bool {
	return m.applyPersonaSessionFilterMode(ctx, true)
}

// applyPersonaSessionFilterMode sends the switch as a node.configure the way m.call sends one (callOnce): under
// configureMu and with the Claude directories added (withClaudeDirs), since the node takes a configure without them
// as having none and forgets the ones it was given. It cannot use m.call itself: a connection's handoff takes
// configureMu and then personaFilterMu (configureConnectedNode), and m.call under personaFilterMu would take them in
// the other order, so configureMu is taken first here too.
func (m *Machine) applyPersonaSessionFilterMode(ctx context.Context, onlyIfInherited bool) bool {
	m.configureMu.Lock()
	defer m.configureMu.Unlock()
	m.personaFilterMu.Lock()
	defer m.personaFilterMu.Unlock()
	m.mu.Lock()
	peer, online := m.peer, m.online
	supported := nodeHas(m.info, nodeproto.PersonaStartedSessionsOnly)
	m.mu.Unlock()
	if !online || peer == nil || !supported {
		return false // configured on connect, once the computer supports the policy
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	on, source, err := m.resolvePersonaSessionFilter(ctx)
	if err != nil {
		m.d.logf("[%s] read Persona session filter: %v", m.cfg.ID, err)
		return false
	}
	if onlyIfInherited && source == devicewire.PersonaSessionFilterSourceMachine {
		return false // this computer has its own override; the hub-wide change does not affect it
	}
	params := map[string]any{"persona_started_sessions_only": on}
	if on {
		ids, err := m.olderPersonaStarts(ctx)
		if err != nil {
			m.d.logf("[%s] load Persona session origins: %v", m.cfg.ID, err)
			return false
		}
		params["older_persona_starts"] = ids
	}
	if err := peer.Call(ctx, nodeproto.MethodConfigure, m.withClaudeDirs(ctx, params), nil); err != nil {
		m.d.logf("[%s] apply Persona session filter: %v", m.cfg.ID, err)
		return false
	}
	return true
}

// personaSessionFilterState is what the legacy GET / PUT /api/v1/machines/persona-session-filter answer: the
// manager-wide default switch in force for computers without their own setting, and whether it was ever set.
type personaSessionFilterState struct {
	On         bool `json:"on"`
	Configured bool `json:"configured"`
}

// machinePersonaSessionFilterState is what GET / PUT /api/v1/machines/{mid}/persona-session-filter answer: the
// effective switch for that computer and whether it came from this computer's own setting ("machine") or an
// inherited default ("default"). HiddenCount/TotalCount are the node's latest inventory accounting for the Work
// tab's filter chip; nil when the node is older or has not reported a list with the accounting yet.
type machinePersonaSessionFilterState struct {
	On          bool                                  `json:"on"`
	Source      devicewire.PersonaSessionFilterSource `json:"source"`
	HiddenCount *int                                  `json:"hidden_count,omitempty"`
	TotalCount  *int                                  `json:"total_count,omitempty"`
}

// personaFilterCountsTTL is the maximum age of a cached hidden-count accounting before a client-triggered GET
// schedules a coalesced background refresh. Tests override it to force immediate refreshes.
var personaFilterCountsTTL = 15 * time.Second

// notePersonaFilterCounts stores the node's latest Persona-filter accounting from a sessions.list reply. A nil
// reply (an older node that omits the field) leaves the current cache untouched; callers clear it on disconnect.
func (m *Machine) notePersonaFilterCounts(c *devicewire.PersonaFilterCounts) {
	if c == nil {
		return
	}
	cp := *c
	m.personaFilterCounts.Store(&cp)
	m.countsMu.Lock()
	m.countsAt = time.Now()
	m.countsMu.Unlock()
}

// personaFilterCountsSnapshot returns the latest accounting (a stable copy), or nil when none is known.
func (m *Machine) personaFilterCountsSnapshot() *devicewire.PersonaFilterCounts {
	return m.personaFilterCounts.Load()
}

// clearPersonaFilterCounts drops the cached accounting when a connection ends or a new one starts, so an older
// node that omits the field after reconnect cannot leave the previous connection's counts visible.
func (m *Machine) clearPersonaFilterCounts() {
	m.personaFilterCounts.Store(nil)
	m.countsMu.Lock()
	m.countsAt = time.Time{}
	m.countsMu.Unlock()
}

// refreshPersonaFilterCounts asks the node for a fresh sessions.list and stores its filter accounting. It returns
// the accounting the node reported (nil when the node is offline, the call failed or the field is absent). It is
// best effort: the Work chip degrades to a label without a count when the node cannot answer. A reply whose peer
// was replaced while the RPC was in flight (detach/reconnect) is discarded so a stale RPC cannot repopulate a
// cleared cache.
func (m *Machine) refreshPersonaFilterCounts(ctx context.Context) (*devicewire.PersonaFilterCounts, error) {
	m.mu.Lock()
	peer, online := m.peer, m.online
	m.mu.Unlock()
	if !online || peer == nil {
		return nil, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var reply devicewire.SessionsListReply
	if err := m.call(cctx, devicewire.MethodSessionsList, map[string]any{}, &reply); err != nil {
		m.d.logf("[%s] refresh Persona filter counts: %v", m.cfg.ID, err)
		return nil, err
	}
	m.mu.Lock()
	currentPeer := m.peer
	m.mu.Unlock()
	if currentPeer != peer {
		return nil, nil // the connection was replaced; do not write this generation's result
	}
	m.notePersonaFilterCounts(reply.PersonaFilter)
	return reply.PersonaFilter, nil
}

// maybeRefreshPersonaFilterCounts is the stale-while-revalidate path behind GET: when the filter is on and the
// cached accounting is missing or older than personaFilterCountsTTL, it schedules ONE coalesced background
// sessions.list per machine (concurrent open pages share the in-flight refresh). The GET returns the current cache
// immediately; a successful refresh stores the new counts and emits the machine-scoped event so open chips refetch.
// It never blocks the HTTP response and never runs more than one refresh at a time per machine.
func (m *Machine) maybeRefreshPersonaFilterCounts() {
	m.countsMu.Lock()
	if m.countRefreshInFlight {
		m.countsMu.Unlock()
		return
	}
	stale := m.countsAt.IsZero() || time.Since(m.countsAt) >= personaFilterCountsTTL
	if !stale {
		m.countsMu.Unlock()
		return
	}
	m.countRefreshInFlight = true
	m.countsMu.Unlock()
	go func() {
		defer func() {
			m.countsMu.Lock()
			m.countRefreshInFlight = false
			m.countsMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c, err := m.refreshPersonaFilterCounts(ctx)
		if err == nil && c != nil {
			m.d.broadcast(proto.AgentPreferenceEvent{
				Type:      "persona_session_filter", // proto.PersonaSessionFilterEventType
				MachineID: wireids.MachineID(m.cfg.ID),
			})
		}
	}()
}

// applyFilterAndRefreshCounts pushes the effective switch to this computer's node, then — only when a configure was
// actually sent — refreshes the hidden-count accounting and broadcasts a second persona_session_filter event
// carrying machine_id once the counts are fresh. The first broadcast (the switch itself) is emitted by the PUT
// handler; this second one lets an already-open Work chip refetch the count that the racing GET may have missed.
// inherited selects the legacy manager-wide apply path; machines with a per-computer override are not pushed and
// therefore not relisted.
func (d *Devices) applyFilterAndRefreshCounts(ctx context.Context, m *Machine, inherited bool) {
	var pushed bool
	if inherited {
		pushed = m.applyInheritedPersonaSessionFilter(ctx)
	} else {
		pushed = m.applyPersonaSessionFilter(ctx)
	}
	if !pushed {
		return
	}
	c, err := m.refreshPersonaFilterCounts(ctx)
	if err == nil && c != nil {
		d.broadcast(proto.AgentPreferenceEvent{
			Type:      "persona_session_filter", // proto.PersonaSessionFilterEventType
			MachineID: wireids.MachineID(m.cfg.ID),
		})
	}
}

func (d *Devices) personaSessionFilterRoutes(mux *http.ServeMux, route func(string, func(http.ResponseWriter, *http.Request, *Machine))) {
	mux.HandleFunc(devicewire.PersonaSessionFilterGetRoute, d.getPersonaSessionFilter)
	mux.HandleFunc(devicewire.PersonaSessionFilterPutRoute, d.putPersonaSessionFilter)
	route(devicewire.MachinePersonaSessionFilterGetRoute, d.getMachinePersonaSessionFilter)
	route(devicewire.MachinePersonaSessionFilterPutRoute, d.putMachinePersonaSessionFilter)
}

// getMachinePersonaSessionFilter: GET /api/v1/machines/{mid}/persona-session-filter -> {on, source, hidden_count?, total_count?}.
func (d *Devices) getMachinePersonaSessionFilter(w http.ResponseWriter, r *http.Request, m *Machine) {
	on, source, err := m.resolvePersonaSessionFilter(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	st := machinePersonaSessionFilterState{On: on, Source: source}
	if on {
		if c := m.personaFilterCountsSnapshot(); c != nil && c.On {
			hidden, total := c.Hidden, c.Total
			st.HiddenCount, st.TotalCount = &hidden, &total
		}
		// Serve the cached count now and coalesce a background refresh when it is missing or stale; the refresh
		// broadcasts the machine event so open chips refetch the new number.
		m.maybeRefreshPersonaFilterCounts()
	}
	writeJSON(w, st)
}

// putMachinePersonaSessionFilter: PUT /api/v1/machines/{mid}/persona-session-filter {"on": bool} from a device with
// full credentials: stores this computer's own setting, applies it immediately to this computer's connected node (other
// computers are untouched), and broadcasts persona_session_filter carrying machine_id so open views only refresh this computer.
func (d *Devices) putMachinePersonaSessionFilter(w http.ResponseWriter, r *http.Request, m *Machine) {
	if !fullRole(r) {
		writeErr(w, http.StatusForbidden, i18n.Err("devices-api.machine_persona_session_filter_read_only"))
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.On == nil {
		writeErr(w, http.StatusBadRequest, i18n.Err("devices-api.need_on"))
		return
	}
	if d.opts.Store == nil {
		writeErr(w, http.StatusServiceUnavailable, i18n.Err("devices-api.no_store"))
		return
	}
	if err := d.opts.Store.PutSetting(r.Context(), personaSessionFilterMachineKey(m.cfg.ID), *in.On); err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	d.mu.Lock()
	ctx := d.ctx
	d.mu.Unlock()
	if ctx != nil {
		go d.applyFilterAndRefreshCounts(ctx, m, false)
	}
	d.broadcast(proto.AgentPreferenceEvent{
		Type:      "persona_session_filter", // proto.PersonaSessionFilterEventType
		MachineID: wireids.MachineID(m.cfg.ID),
	})
	writeJSON(w, machinePersonaSessionFilterState{On: *in.On, Source: devicewire.PersonaSessionFilterSourceMachine})
}

// getPersonaSessionFilter: legacy GET /api/v1/machines/persona-session-filter, kept for older clients.
// Returns the inherited manager-wide default used by computers that have no per-computer setting.
func (d *Devices) getPersonaSessionFilter(w http.ResponseWriter, r *http.Request) {
	mode, err := d.personaSessionFilterMode(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	writeJSON(w, personaSessionFilterState{
		On: mode == devicewire.PersonaSessionFilterOn, Configured: mode != devicewire.PersonaSessionFilterDefault,
	})
}

// putPersonaSessionFilter: legacy PUT /api/v1/machines/persona-session-filter {"on": bool} from a device with full
// credentials, kept for older clients. Updates the inherited default for computers that have no per-computer setting
// of their own, pushes the change to those connected computers, and broadcasts persona_session_filter without machine_id.
func (d *Devices) putPersonaSessionFilter(w http.ResponseWriter, r *http.Request) {
	if !fullRole(r) {
		writeErr(w, http.StatusForbidden, i18n.Err("devices-api.persona_session_filter_read_only"))
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.On == nil {
		writeErr(w, http.StatusBadRequest, i18n.Err("devices-api.need_on"))
		return
	}
	if d.opts.Store == nil {
		writeErr(w, http.StatusServiceUnavailable, i18n.Err("devices-api.no_store"))
		return
	}
	if err := d.opts.Store.PutSetting(r.Context(), personaSessionFilterKey, *in.On); err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
		return
	}
	d.mu.Lock()
	ctx := d.ctx
	d.mu.Unlock()
	if ctx != nil {
		for _, m := range d.machinesNow() {
			go d.applyFilterAndRefreshCounts(ctx, m, true)
		}
	}
	d.broadcast(proto.AgentPreferenceEvent{Type: "persona_session_filter"}) // proto.PersonaSessionFilterEventType
	writeJSON(w, personaSessionFilterState{On: *in.On, Configured: true})
}
