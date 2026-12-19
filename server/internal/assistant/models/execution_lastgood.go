package models

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A conversation's last known good execution (docs/assistant/execution-spec.md "Last known good"): the four
// dimensions, the launcher alias and the computer of its last turn that ended without an error. A change of the
// configuration that leaves the conversation unable to run is undone for it in one step (POST …/model/restore),
// which makes that execution its pick, without touching the configuration anyone else runs on.

// LastGoodKey is assistant.last_good_specs: proto.LastGoodSpec by session id.
const LastGoodKey = "assistant.last_good_specs"

// maxLastGood bounds the book: the oldest go first.
const maxLastGood = 512

// lastGoodRefresh is how old a kept execution may get before a turn on the same one writes it again.
const lastGoodRefresh = time.Hour

// lastGoodBook is the book in memory, m replaced, never changed in place; write orders the changes and is held over
// the database write.
type lastGoodBook struct {
	mu     sync.Mutex
	write  sync.Mutex
	loaded bool
	m      map[string]proto.LastGoodSpec
}

// lastGoodLocked reads the book once; b.mu held. A failed read leaves it unloaded (nothing is saved over it).
func (c *Component) lastGoodLocked(ctx context.Context) bool {
	b := &c.lastGood
	if b.loaded {
		return true
	}
	m := map[string]proto.LastGoodSpec{}
	if st := c.host.Store(); st != nil {
		if _, err := st.Setting(ctx, LastGoodKey, &m); err != nil {
			c.host.Logf("execution: read %s: %v", LastGoodKey, err)
			return false
		}
	}
	if m == nil {
		m = map[string]proto.LastGoodSpec{}
	}
	b.m, b.loaded = m, true
	return true
}

// LastGoodOf is conversation sid's last known good execution; false when none is kept or the book can't be read.
func (c *Component) LastGoodOf(ctx context.Context, sid string) (proto.LastGoodSpec, bool) {
	b := &c.lastGood
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.lastGoodLocked(ctx) {
		return proto.LastGoodSpec{}, false
	}
	g, ok := b.m[sid]
	return g, ok
}

// sameLastGood: a and b are the same execution (when aside).
func sameLastGood(a, b proto.LastGoodSpec) bool {
	return a.Spec == b.Spec && a.Machine == b.Machine
}

// KeepLastGood keeps g as conversation sid's last known good execution. The same one again is written only once it
// is lastGoodRefresh old, so a conversation's turns don't each write the book.
func (c *Component) KeepLastGood(ctx context.Context, sid string, g proto.LastGoodSpec) {
	st := c.host.Store()
	if st == nil {
		return
	}
	b := &c.lastGood
	b.write.Lock()
	defer b.write.Unlock()
	b.mu.Lock()
	if !c.lastGoodLocked(ctx) {
		b.mu.Unlock()
		return
	}
	cur := b.m
	b.mu.Unlock()
	if old, ok := cur[sid]; ok && sameLastGood(old, g) && g.At.Sub(old.At) < lastGoodRefresh {
		return
	}
	next := maps.Clone(cur)
	next[sid] = g
	for len(next) > maxLastGood {
		oldest := ""
		for id, v := range next {
			if id != sid && (oldest == "" || v.At.Before(next[oldest].At)) {
				oldest = id
			}
		}
		delete(next, oldest)
	}
	if err := st.PutSetting(ctx, LastGoodKey, next); err != nil {
		c.host.Logf("execution: write %s: %v", LastGoodKey, err)
		return
	}
	b.mu.Lock()
	b.m = next
	b.mu.Unlock()
}

// LastGoodTurnSettled keeps the execution of machine's session sid as its last known good one when its turn ended
// without an error on a launcher.
func (c *Component) LastGoodTurnSettled(ctx context.Context, machine, sid string) {
	sess, ok := c.host.NodeSession(machine, sid)
	if !c.host.FleetOn() {
		sess, ok = c.host.Session(ctx, machine, sid)
	}
	if !ok || sess.Launcher == "" || sess.TurnError != "" || proto.IsExternalLauncher(sess.Launcher) {
		return
	}
	// The session says the launcher alias and the wire model it ran; the book keeps the four dimensions, the model
	// canonical. A launcher no declaration stands for is not kept: it could not be picked again as a spec.
	d := c.ExecDecl(ctx)
	spec, ok := d.specOfLauncher(sess.Launcher, sess.Model, sess.Effort)
	if !ok {
		return
	}
	spec = d.Judge(spec, "").Spec
	c.KeepLastGood(ctx, sid, proto.LastGoodSpec{Spec: spec, Machine: machine, At: time.Now().UTC()})
}

// LastGoodRoutes: GET /api/v1/assistant/conversations/{id}/model/last-good ({last_good}: null when none is kept), and
// POST …/model/restore, which makes it the conversation's pick ({ok, model_pick, last_good}) with every check of a
// pick the user makes (pickModel). Like any pick, it stops nothing that runs: the next message runs on it.
func (c *Component) LastGoodRoutes() {
	c.host.Handle("GET /api/v1/assistant/conversations/{id}/model/last-good", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validSessionID(id) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-model_pick.err_invalid_id"))
			return
		}
		out := map[string]any{"last_good": nil}
		if g, ok := c.LastGoodOf(r.Context(), id); ok {
			out["last_good"] = g
		}
		apierr.WriteJSON(w, out)
	})
	c.host.Handle("POST /api/v1/assistant/conversations/{id}/model/restore", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-model_pick.err_role"))
			return
		}
		id := r.PathValue("id")
		if !validSessionID(id) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-model_pick.err_invalid_id"))
			return
		}
		g, ok := c.LastGoodOf(r.Context(), id)
		if !ok || g.Spec.Runtime == "" || g.Spec.Channel == "" { // one kept before specs: it names no combination
			apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-execution.err_no_last_good"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		in := proto.ModelPick{Model: g.Spec.Model, Effort: g.Spec.Effort, Runtime: g.Spec.Runtime, Channel: g.Spec.Channel}
		if !slices.Contains(pickEfforts, in.Effort) {
			in.Effort = "" // one a pick can't carry: the launcher's own
		}
		p, err := c.PickModelWithSource(ctx, id, g.Machine, in, c.host.RequestLang(r), assistantwire.ModelPickSourceLastGood)
		var pe *PickError
		switch {
		case errors.As(err, &pe):
			apierr.Write(w, pe.Status, pe.Err)
		case StoredPickRefused(err):
			apierr.Call(w, err)
		case err != nil:
			apierr.Write(w, http.StatusInternalServerError, err)
		default:
			apierr.WriteJSON(w, map[string]any{"ok": true, "model_pick": p.ProtoPick(), "last_good": g})
		}
	})
}
