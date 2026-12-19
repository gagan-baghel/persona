package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// Live replies (#1309, docs/integrations/claude-integration.md "Live replies"): the Claude sessions Persona starts on a
// machine load the plugin with Claude Code's MessageDisplay hook, so their replies reach the apps as Claude shows them.
// It costs the terminal on that computer something (replies show a batch of lines at a time, each once the hook ran),
// so Settings › Claude Code has a switch per machine. On unless the user turned it off; a node of an older hub, which
// never says, keeps it on too.

// liveRepliesKey is where a machine's choice is kept (the hub's settings table).
func liveRepliesKey(machine string) string { return "claude_live_replies/" + machine }

// liveReplies is whether the machine's Claude starts stream their replies: what the user chose, else on.
func (m *Machine) liveReplies(ctx context.Context) bool {
	if m.d.opts.Store != nil {
		var on bool
		if ok, err := m.d.opts.Store.Setting(ctx, liveRepliesKey(m.cfg.ID), &on); ok && err == nil {
			return on
		}
	}
	return true
}

// liveRepliesEngines are the engines the per-machine switch covers: the Claude sessions Persona starts (their
// MessageDisplay plugin, the old claude_live_replies key) and the Antigravity (agy) sessions, whose ACP stream and
// landed-step progress the switch governs too (#26900). Claude keeps its own key and route as they were.
var liveRepliesEngines = []string{"claude", "agy"}

// liveRepliesEngineKey is where an engine's choice other than Claude's is kept.
func liveRepliesEngineKey(machine, engine string) string {
	return "live_replies/" + machine + "/" + engine
}

// liveRepliesFor is whether the machine's starts of engine stream their replies: what the user chose, else on.
func (m *Machine) liveRepliesFor(ctx context.Context, engine string) bool {
	if engine == "claude" {
		return m.liveReplies(ctx)
	}
	if m.d.opts.Store != nil {
		var on bool
		if ok, err := m.d.opts.Store.Setting(ctx, liveRepliesEngineKey(m.cfg.ID, engine), &on); ok && err == nil {
			return on
		}
	}
	return true
}

// liveRepliesByEngine is every engine's choice, for node.configure.
func (m *Machine) liveRepliesByEngine(ctx context.Context) map[string]bool {
	out := make(map[string]bool, len(liveRepliesEngines))
	for _, engine := range liveRepliesEngines {
		out[engine] = m.liveRepliesFor(ctx, engine)
	}
	return out
}

// setLiveReplies stores the machine's choice and hands it to the node, as configureNode does when it connects. It
// reaches the sessions started from then on; one already running keeps what it started with until Claude restarts.
func (m *Machine) setLiveReplies(ctx context.Context, on bool) error {
	if m.d.opts.Store == nil {
		return i18n.Err("devices-api.no_store")
	}
	if err := m.d.opts.Store.PutSetting(ctx, liveRepliesKey(m.cfg.ID), on); err != nil {
		return err
	}
	call, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// What is stored when this goes out, not on: of two flips at once, the node ends on the one kept. m.call adds the
	// directories (withClaudeDirs), so the node keeps the ones it was given.
	if err := m.call(call, "node.configure", map[string]any{"claude_live_replies": m.liveReplies(call)}, nil); err != nil {
		m.d.logf("[%s] configure live replies: %v", m.cfg.ID, err)
	}
	return nil
}

// setLiveRepliesEngines stores each engine's choice (Claude's in its own old key) and hands all of them to the node,
// as configureNode does when it connects. A node that does not know an engine ignores it.
func (m *Machine) setLiveRepliesEngines(ctx context.Context, choices map[string]bool) error {
	if m.d.opts.Store == nil {
		return i18n.Err("devices-api.no_store")
	}
	values := make(map[string]any, len(choices))
	for engine, on := range choices {
		key := liveRepliesKey(m.cfg.ID)
		if engine != "claude" {
			key = liveRepliesEngineKey(m.cfg.ID, engine)
		}
		values[key] = on
	}
	if batch, ok := m.d.opts.Store.(interface {
		PutSettings(context.Context, map[string]any) error
	}); ok {
		if err := batch.PutSettings(ctx, values); err != nil {
			return err
		}
	} else {
		// Store's minimal interface predates batch writes. The production db.DB takes the transactional path above;
		// a lightweight Store without PutSettings keeps the legacy per-key behavior.
		for key, value := range values {
			if err := m.d.opts.Store.PutSetting(ctx, key, value); err != nil {
				return err
			}
		}
	}
	call, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	params := map[string]any{"claude_live_replies": m.liveReplies(call), "live_replies": m.liveRepliesByEngine(call)}
	if err := m.call(call, "node.configure", params, nil); err != nil {
		m.d.logf("[%s] configure live replies: %v", m.cfg.ID, err)
	}
	return nil
}

// liveRepliesState is what GET / PUT /api/v1/machines/{mid}/claude-live-replies answer: the setting in force.
type liveRepliesState struct {
	On bool `json:"on"`
}

// getLiveReplies: GET /api/v1/machines/{mid}/claude-live-replies.
func (d *Devices) getLiveReplies(w http.ResponseWriter, r *http.Request, m *Machine) {
	writeJSON(w, liveRepliesState{On: m.liveReplies(r.Context())})
}

// putLiveReplies: PUT /api/v1/machines/{mid}/claude-live-replies {"on": bool}, the switch in Settings › Claude Code.
// Stored while the machine is offline too (sent when it connects).
func (d *Devices) putLiveReplies(w http.ResponseWriter, r *http.Request, m *Machine) {
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.On == nil {
		writeErr(w, http.StatusBadRequest, i18n.Err("devices-api.need_on"))
		return
	}
	if err := m.setLiveReplies(r.Context(), *in.On); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, liveRepliesState{On: m.liveReplies(r.Context())})
}

// liveRepliesEnginesState is what GET / PUT /api/v1/machines/{mid}/live-replies answer: the choice in force for every
// engine. On is the Claude one, as the old route and clients know it.
type liveRepliesEnginesState struct {
	On      bool            `json:"on"`
	Engines map[string]bool `json:"engines"`
}

func (m *Machine) liveRepliesEnginesState(ctx context.Context) liveRepliesEnginesState {
	engines := m.liveRepliesByEngine(ctx)
	return liveRepliesEnginesState{On: engines["claude"], Engines: engines}
}

// getLiveRepliesGeneral: GET /api/v1/machines/{mid}/live-replies.
func (d *Devices) getLiveRepliesGeneral(w http.ResponseWriter, r *http.Request, m *Machine) {
	writeJSON(w, m.liveRepliesEnginesState(r.Context()))
}

// putLiveRepliesGeneral: PUT /api/v1/machines/{mid}/live-replies {"on": bool, "engines": {"claude": bool, "agy": bool}}.
// on alone sets the Claude one, as the old route does; engines sets only the ones it names. An engine this hub does not
// know is 400. Stored while the machine is offline too (sent when it connects).
func (d *Devices) putLiveRepliesGeneral(w http.ResponseWriter, r *http.Request, m *Machine) {
	var in struct {
		On      *bool           `json:"on"`
		Engines map[string]bool `json:"engines"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || (in.On == nil && len(in.Engines) == 0) {
		writeErr(w, http.StatusBadRequest, i18n.Err("devices-api.need_engines"))
		return
	}
	if claude, ok := in.Engines["claude"]; in.On != nil && ok && *in.On != claude {
		writeErr(w, http.StatusBadRequest, errors.New("live replies on and engines.claude disagree"))
		return
	}
	choices := map[string]bool{}
	if in.On != nil {
		choices["claude"] = *in.On
	}
	for engine, on := range in.Engines {
		if !slices.Contains(liveRepliesEngines, engine) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown live replies engine %q", engine))
			return
		}
		choices[engine] = on
	}
	if err := m.setLiveRepliesEngines(r.Context(), choices); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, m.liveRepliesEnginesState(r.Context()))
}
