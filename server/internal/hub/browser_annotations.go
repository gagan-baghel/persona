package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
)

type annotationSendKey struct{}

func annotationSend(r *http.Request) bool {
	strict, _ := r.Context().Value(annotationSendKey{}).(bool)
	return strict
}

func (h *Hub) browserAnnotationMessages() http.HandlerFunc {
	// Authenticate even on replay, but replay a completed receipt before checking current session state.
	write := h.withoutTerminalControls(h.withClientOp("message", func(w http.ResponseWriter, r *http.Request) {
		mid, sid := r.PathValue("mid"), r.PathValue("sid")
		m := h.localMachine(mid)
		if m == nil || m.cfg.ID != mid || !h.annotationTarget(m, sid) {
			refuseAnnotationTarget(w)
			return
		}
		h.sendMessage(apierr.WithMachine(w, m.name()), r.WithContext(context.WithValue(r.Context(), annotationSendKey{}, true)), m)
	}))
	return func(w http.ResponseWriter, r *http.Request) {
		if !personSent(r.Context()) {
			writeErrCode(w, http.StatusForbidden, "full_device_required", errors.New("A paired device is required"))
			return
		}
		if !clientOpUUID.MatchString(r.Header.Get("X-Persona-Op-Id")) {
			writeErrCode(w, http.StatusBadRequest, "operation_id_required", errors.New("An operation ID is required"))
			return
		}
		write(w, r)
	}
}

// annotationTarget checks the exact, currently visible row. It is not a lease on
// the manager or runtime: the normal send can still fail after local admission.
func (h *Hub) annotationTarget(m *Machine, sid string) bool {
	if !m.isOnline() || h.machineUntrusted(m.cfg.ID) || m.conversationDeleted(sid) {
		return false
	}
	row, ok := m.session(sid)
	if !ok || row.SessionID != sid || row.Archived || row.Starting || row.AwaitingFirstMessage || row.LogicalPlaceholder ||
		row.HiddenByDirectory() || spaceSession(&row) || row.ReadOnlyReason != "" ||
		row.Capabilities != nil && !row.Capabilities.Send {
		return false
	}
	switch row.Status {
	case proto.StatusIdle, proto.StatusWorking, proto.StatusBlocked, proto.StatusDone:
		return len(h.shown(m.cfg.ID, []proto.Session{row})) != 0
	default:
		return false
	}
}

func refuseAnnotationTarget(w http.ResponseWriter) {
	writeErrCode(w, http.StatusNotFound, "annotation_target_unavailable", errDeleteUnknown)
}

// Only a successful dispatch with no deferred-delivery flags earns a positive annotation receipt.
func annotationSendConfirmed(body []byte, mid, sid string) bool {
	var reply struct {
		OK         bool   `json:"ok"`
		Delivered  string `json:"delivered"`
		State      string `json:"state"`
		Queued     bool   `json:"queued"`
		Waiting    bool   `json:"waits_on_computer"`
		Compacting bool   `json:"compact_after_turn"`
		Machine    string `json:"machine_id"`
		SessionID  string `json:"session_id"`
		Session    *struct {
			MachineID string `json:"machine_id"`
			SessionID string `json:"session_id"`
		} `json:"session"`
	}
	return json.Unmarshal(body, &reply) == nil && (reply.OK || reply.Delivered == "yes") &&
		(reply.Delivered == "" || reply.Delivered == "yes") && reply.State == "" &&
		!reply.Queued && !reply.Waiting && !reply.Compacting &&
		(reply.Machine == "" || reply.Machine == mid) && (reply.SessionID == "" || reply.SessionID == sid) &&
		(reply.Session == nil || reply.Session.SessionID == sid && (reply.Session.MachineID == "" || reply.Session.MachineID == mid))
}
