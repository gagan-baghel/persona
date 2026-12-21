package autonomy

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// RegisterRoutes mounts GET /api/v1/assistant/autonomy/audit and
// POST /api/v1/assistant/autonomy/audit/{id}/rollback on the manager HTTP mux.
func RegisterRoutes(
	handle func(string, http.HandlerFunc),
	engine *Engine,
	storeFn func() SettingStore,
	hooksFn func() RollbackHooks,
) {
	handle(assistantwire.RouteRevokeScopedGrant, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.OwnFullDevice(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("owner access required"))
			return
		}
		if err := engine.RevokeGrant(r.Context(), storeFn(), r.PathValue("id")); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handle(assistantwire.RouteAutonomousAuditList, handleAuditList(engine, storeFn))
	handle(assistantwire.RouteAutonomousAuditRollback, handleAuditRollback(engine, storeFn, hooksFn))
}

func handleAuditList(engine *Engine, storeFn func() SettingStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot inspect autonomous audit log"))
			return
		}
		q := r.URL.Query()
		limit := DefaultAuditLimit
		if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				apierr.Write(w, http.StatusBadRequest, errors.New("limit must be a positive integer"))
				return
			}
			limit = n
		}
		filter := NewListFilter(limit)
		if raw := strings.TrimSpace(q.Get("action_kind")); raw != "" {
			kind := assistantwire.AutonomousActionKind(raw)
			if !kind.Valid() {
				apierr.Write(w, http.StatusBadRequest, errors.New("unknown action_kind"))
				return
			}
			filter = filter.WithActionKind(kind)
		}
		if raw := strings.TrimSpace(q.Get("caller_role")); raw != "" {
			role := assistantwire.AutonomousCallerRole(raw)
			if !role.Valid() {
				apierr.Write(w, http.StatusBadRequest, errors.New("unknown caller_role"))
				return
			}
			filter = filter.WithCallerRole(role)
		}
		if raw := strings.TrimSpace(q.Get("reversible")); raw != "" {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, errors.New("reversible must be a boolean"))
				return
			}
			filter = filter.WithReversible(v)
		}
		list, err := engine.List(r.Context(), storeFn(), filter)
		if err != nil {
			status := http.StatusServiceUnavailable
			if errors.Is(err, ErrRollbackUnavailable) {
				status = http.StatusServiceUnavailable
			}
			apierr.Write(w, status, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

func handleAuditRollback(engine *Engine, storeFn func() SettingStore, hooksFn func() RollbackHooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot roll back autonomous actions"))
			return
		}
		id := assistantwire.AutonomousAuditID(strings.TrimSpace(r.PathValue("id")))
		if id == "" {
			apierr.Write(w, http.StatusBadRequest, errors.New("audit id is required"))
			return
		}
		resp, err := engine.Rollback(r.Context(), storeFn(), id, hooksFn())
		if err != nil {
			switch {
			case errors.Is(err, ErrAuditNotFound):
				apierr.Write(w, http.StatusNotFound, err)
			case errors.Is(err, ErrNotReversible), errors.Is(err, ErrRollbackEscalationForbidden):
				apierr.Write(w, http.StatusBadRequest, err)
			case errors.Is(err, ErrAlreadyRolledBack), errors.Is(err, ErrRollbackConflict):
				apierr.Write(w, http.StatusConflict, err)
			default:
				apierr.Write(w, http.StatusServiceUnavailable, err)
			}
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
