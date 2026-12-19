// Package turnchanges keeps the owner's switch for the Changed files card (#23287; docs/protocol/protocol.md "Changed
// files after each reply"): whether a finished Agent reply ends with a card of the files it changed. The default
// manager keeps it for the hub, and a hub has one owner, so every device of theirs follows it. It is off until the
// owner turns it on; the apps draw the card, and count it, only while it is on. This package only keeps the choice:
// it serves GET and PUT /api/v1/agents/turn-changes/settings through the assistant's kernel (Module). There is no push:
// the apps read it again on each connection, as they read the Agents display settings.
//
//persona:layer application
package turnchanges

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/i18n"
)

// settingKey is the switch in the settings table: a JSON bool, absent until someone chose.
const settingKey = "agents.turn_changes"

// bodyLimit bounds a PUT's body: {"shown": true, "only_if_unset": true} and nothing else.
const bodyLimit = 4 << 10

var (
	errReadOnly = i18n.Err("assistant-turn_changes.err_read_only")
	errBody     = i18n.Err("assistant-turn_changes.err_body")
	errStore    = i18n.Err("assistant-turn_changes.err_store")
)

// answer is what GET and PUT answer: whether the card shows, whether anyone ever chose (a browser carries a choice it
// kept before the hub had one over only while nobody did), and whether this device may change it.
type answer struct {
	Shown      bool `json:"shown"`
	Configured bool `json:"configured"`
	CanWrite   bool `json:"can_write"`
}

// onceStore is the store that can write a setting only when it was never written (db.DB): what only_if_unset needs.
type onceStore interface {
	PutSettingIfUnset(ctx context.Context, key string, v any) error
}

// Module is the switch as a module of the assistant's kernel, "turn-changes". The zero Module has no base; only
// NewModule makes one.
type Module struct{ base platform.Base }

// NewModule is the switch over base, whose store keeps the choice. A nil base is a defect.
func NewModule(base platform.Base) Module {
	if base == nil {
		defect.Raise("turnchanges.NewModule", "the base is nil")
	}
	return Module{base: base}
}

// Name is the module's name in the kernel.
func (Module) Name() seam.ModuleName { return seam.NewModuleName("turn-changes") }

// Register serves the switch's two routes through k. A zero Module is a defect.
func (m Module) Register(k seam.Kernel) {
	if m.base == nil {
		defect.Raise("turnchanges.Module.Register", "a Module comes from NewModule")
	}
	s := routes{base: m.base, kernel: k}
	k.Route(seam.NewRoute(assistantwire.RouteTurnChangesGet, s.get))
	k.Route(seam.NewRoute(assistantwire.RouteTurnChangesPut, s.put))
}

// routes serves the switch.
type routes struct {
	base   platform.Base
	kernel seam.Kernel
}

// read is the switch as stored: off, and not configured, until someone chose.
func (s routes) read(ctx context.Context) (answer, error) {
	st := s.base.Store()
	if st == nil {
		return answer{}, errStore
	}
	var shown bool
	found, err := st.Setting(ctx, settingKey, &shown)
	if err != nil {
		s.base.Logf("turn changes: read %s: %v", settingKey, err)
		return answer{}, errStore
	}
	return answer{Shown: found && shown, Configured: found}, nil
}

func (s routes) get(w http.ResponseWriter, r *http.Request) {
	out, err := s.read(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, err)
		return
	}
	out.CanWrite = s.kernel.Full(r)
	apierr.WriteJSON(w, out)
}

// put saves {"shown": bool}; with "only_if_unset": true only when nobody chose yet (a browser carrying over the
// choice it kept before), and either way it answers what is kept now.
func (s routes) put(w http.ResponseWriter, r *http.Request) {
	if !s.kernel.Full(r) {
		apierr.Write(w, http.StatusForbidden, errReadOnly)
		return
	}
	var in struct {
		Shown       *bool `json:"shown"`
		OnlyIfUnset bool  `json:"only_if_unset"`
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyLimit)).Decode(&in)
	if err != nil || in.Shown == nil {
		s.kernel.BodyError(w, err, errBody)
		return
	}
	st := s.base.Store()
	if st == nil {
		apierr.Write(w, http.StatusServiceUnavailable, errStore)
		return
	}
	if in.OnlyIfUnset {
		once, ok := st.(onceStore)
		if !ok {
			apierr.Write(w, http.StatusServiceUnavailable, errStore)
			return
		}
		err = once.PutSettingIfUnset(r.Context(), settingKey, *in.Shown)
	} else {
		err = st.PutSetting(r.Context(), settingKey, *in.Shown)
	}
	if err != nil {
		s.base.Logf("turn changes: write %s: %v", settingKey, err)
		apierr.Write(w, http.StatusServiceUnavailable, errStore)
		return
	}
	out, err := s.read(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, err)
		return
	}
	out.CanWrite = true
	apierr.WriteJSON(w, out)
}
