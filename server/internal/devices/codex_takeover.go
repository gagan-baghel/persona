package devices

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type takeoverRoute struct {
	prepareMethod, commitMethod, messages string
}

var codexTakeover = takeoverRoute{"session.codex.takeover.prepare", "session.codex.takeover.commit", "codex-takeover"}
var claudeTakeover = takeoverRoute{proto.ClaudeTakeoverPrepare, proto.ClaudeTakeoverCommit, "claude-takeover"}

func (t takeoverRoute) allowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(assistantwire.RoleHeader) != "full" {
		writeErrCode(w, http.StatusForbidden, "user_confirmation_required", i18n.Err(t.messages+".user_only"))
		return false
	}
	return true
}

func (d *Devices) prepareCodexTakeover(w http.ResponseWriter, r *http.Request, m *Machine) {
	codexTakeover.prepare(w, r, m)
}

func (d *Devices) commitCodexTakeover(w http.ResponseWriter, r *http.Request, m *Machine) {
	codexTakeover.commit(w, r, m)
}

func (t takeoverRoute) prepare(w http.ResponseWriter, r *http.Request, m *Machine) {
	if !t.allowed(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var out json.RawMessage
	if err := m.call(ctx, t.prepareMethod, map[string]any{"session_id": r.PathValue("sid")}, &out); err != nil {
		apierr.Call(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, out)
}

func (t takeoverRoute) commit(w http.ResponseWriter, r *http.Request, m *Machine) {
	if !t.allowed(w, r) {
		return
	}
	var p struct {
		Token       string `json:"token"`
		ConfirmStop bool   `json:"confirm_stop"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&p); err != nil || p.Token == "" {
		writeErrCode(w, http.StatusBadRequest, "bad_request", i18n.Err(t.messages+".token_required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
	defer cancel()
	var out struct {
		Session proto.Session `json:"session"`
	}
	if err := m.call(ctx, t.commitMethod, map[string]any{
		"session_id": r.PathValue("sid"), "token": p.Token, "confirm_stop": p.ConfirmStop,
	}, &out); err != nil {
		apierr.Call(w, err)
		return
	}
	out.Session.MachineID = m.cfg.ID
	writeJSON(w, out)
}
