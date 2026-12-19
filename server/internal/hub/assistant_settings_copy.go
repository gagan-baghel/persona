package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type settingsCopyAdmissionKey struct {
	proof  string
	target assistantwire.ManagerID
}

// One live owner request admits one callback for each selected target and its reviewed revision.
type settingsCopyAdmission struct {
	ctx      context.Context
	source   string
	keys     []assistantwire.SettingsCopyKey
	revision assistantwire.SettingsCopyRevision
	apply    bool
}

func (h *Hub) forwardSettingsCopy(w http.ResponseWriter, r *http.Request) {
	if !userDeviceWrite(principalOf(r.Context())) && (!legacyAppOwner(r.Context()) || forwardedLocal(r)) {
		writeErr(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return
	}
	source, ok := h.owner(w, r, h.byRequest)
	if !ok {
		return
	}
	if h.busWithCapability(source, assistantwire.CapabilitySettingsCopy) == nil && h.busConnOf(source) != nil {
		writeErrCode(w, http.StatusNotFound, assistantwire.CodeSettingsCopyDisabled, i18n.Err("http-status.not_found"))
		return
	}
	r.Header.Del(assistantwire.SettingsCopyProofHeader)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, assistantwire.SettingsCopyBodyMax))
	if err != nil {
		writeBodyErr(w, err, err)
		return
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	var req assistantwire.SettingsCopyRequest
	execute := r.Pattern == assistantwire.RouteSettingsCopy
	if jsonv2.Unmarshal(body, &req, jsonv2.RejectUnknownMembers(true)) == nil && len(req.Targets) <= assistantwire.SettingsCopyMaxTargets &&
		(!execute || len(req.Keys) > 0 && req.SourceRevision != "") {
		proof := rand.Text()
		r.Header.Set(assistantwire.SettingsCopyProofHeader, proof)
		for _, target := range req.Targets {
			if !execute && target.Revision != "" || string(target.Manager) == source {
				continue
			}
			key := settingsCopyAdmissionKey{proof, target.Manager}
			h.bus.settingsCopyAdmissions.Store(key, &settingsCopyAdmission{
				ctx: r.Context(), source: source, keys: req.Keys, revision: target.Revision, apply: execute,
			})
			defer h.bus.settingsCopyAdmissions.Delete(key)
		}
	}
	if execute {
		h.forwardSend(w, r, source)
		return
	}
	h.forwardHTTP(w, r, source)
}

func (h *Hub) forwardSettingsCopyTarget(ctx context.Context, from string, p assistantwire.SettingsCopyRelay) assistantwire.SettingsCopyOutcome {
	key := settingsCopyAdmissionKey{p.Proof, p.Target}
	value, ok := h.bus.settingsCopyAdmissions.Load(key)
	if !ok {
		return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyDenied}
	}
	a := value.(*settingsCopyAdmission)
	if a.ctx.Err() != nil || a.source != from || a.apply != p.Edit.Apply || a.revision != p.Edit.Revision ||
		(len(a.keys) != 0 && !slices.EqualFunc(a.keys, p.Edit.Values, func(key assistantwire.SettingsCopyKey, v assistantwire.SettingsCopyValue) bool { return key == v.Key })) ||
		!h.bus.settingsCopyAdmissions.CompareAndDelete(key, a) {
		return assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyDenied}
	}
	id := string(p.Target)
	unknown := assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyUnknown}
	offline := assistantwire.SettingsCopyOutcome{Status: assistantwire.SettingsCopyOffline}
	c := h.busWithCapability(id, assistantwire.CapabilitySettingsCopy)
	if c == nil {
		if h.busConnOf(id) == nil && h.knownManager(ctx, id) {
			return offline
		}
		return unknown
	}
	out, err := buswire.Call(ctx, c, assistantwire.SettingsCopyTargetMethod, p.Edit)
	if err == nil {
		return out
	}
	if errors.Is(err, errBusOffline) && !errors.Is(err, errBusDropped) {
		return offline
	}
	return unknown
}
