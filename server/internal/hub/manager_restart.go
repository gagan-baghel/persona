package hub

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (h *Hub) restartManager(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := h.findManager(w, r, id); !ok {
		return
	}
	h.bus.mu.Lock()
	conn := h.bus.current[id]
	var presence busPresence
	if conn != nil {
		presence = conn.presence
	}
	h.bus.mu.Unlock()
	if conn == nil {
		writeErrCode(w, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline, errAssistantOffline)
		return
	}
	receipt := assistantwire.ManagerRestartResponse{OK: true, Manager: id, Mode: presence.Deploy}
	if id == assistantwire.AssistantID && h.cfg.Assistant.StartsBuiltin() && presence.Deploy == AssistantModeChild {
		stop, paused := h.assistantProc.restartTarget()
		switch {
		case paused:
			writeManagerRestartPaused(w)
		case stop == nil:
			writeErrCode(w, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline, errAssistantOffline)
		default:
			writeJSON(w, receipt)
			_ = http.NewResponseController(w).Flush()
			go stop()
		}
		return
	}
	if !slices.Contains(presence.Capabilities, assistantwire.CapabilityManagerRestart) {
		writeManagerRestartUnsupported(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	_, err := buswire.Call(ctx, conn, assistantwire.ManagerRestartMethod, buswire.None{})
	var refused *rpc.Error
	errors.As(err, &refused)
	switch {
	case err == nil:
		writeJSON(w, receipt)
	case errors.Is(err, errBusOffline):
		writeErrCode(w, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline, errAssistantOffline)
	case refused != nil && refused.Code == assistantwire.CodeNotSupervised:
		writeErrCode(w, http.StatusConflict, refused.Code, i18n.Err("hub-manager_restart.not_supervised"))
	case refused != nil && refused.Code == bus.CodeUnknownMethod:
		writeManagerRestartUnsupported(w)
	default:
		writeErr(w, http.StatusBadGateway, err)
	}
}

func writeManagerRestartPaused(w http.ResponseWriter) {
	writeErrCode(w, http.StatusConflict, "manager_quiesced", i18n.Err("hub-selfupdate.err_quiesced"))
}

func writeManagerRestartUnsupported(w http.ResponseWriter) {
	writeErrCode(w, http.StatusConflict, "restart_unsupported", i18n.Err("hub-manager_restart.restart_unsupported"))
}
