package reconcile

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// RegisterRoutes keeps full-credential binding and proposal actions on the same owner-only surface.
func RegisterRoutes(handle func(string, http.HandlerFunc), r *Reconciler, full FullCredentials, record RecordDecisionFunc, closeOwner CloseOwnerFunc) {
	handle(assistantwire.RouteTodoReconcileConfirm, ConfirmHandler(r.store, full, record, closeOwner))
	handle(assistantwire.RouteTodoReconcileDismiss, DismissHandler(r.store, full))
	handle(assistantwire.RouteTodoConditionRead, r.conditionHandler(full, "read"))
	handle(assistantwire.RouteTodoConditionWrite, r.conditionHandler(full, "write"))
	handle(assistantwire.RouteTodoConditionEvaluate, r.conditionHandler(full, "evaluate"))
}

func (r *Reconciler) conditionHandler(full FullCredentials, action string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		todoID, ok := actionAllowed(w, req, r.store, full)
		if !ok {
			return
		}
		st, ok := r.store.(conditionStore)
		if !ok {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("todo conditions unavailable"))
			return
		}
		row, err := r.store.GetTodo(req.Context(), todoID)
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if row == nil {
			writeProposalError(w, db.ErrTodoNotFound)
			return
		}
		if action != "read" && (row.DoneAt != nil || row.Kind == db.KindConcern) {
			apierr.Write(w, http.StatusConflict, errors.New("condition requires an open task"))
			return
		}
		var binding *assistantwire.TodoConditionBinding
		if action == "write" {
			var condition assistantwire.TodoCondition
			decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&condition); err != nil {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
			var extra any
			if err := decoder.Decode(&extra); err != io.EOF {
				apierr.Write(w, http.StatusBadRequest, errors.New("expected one condition object"))
				return
			}
			if err := validateCondition(condition); err != nil {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
			if _, err = st.PutTodoCondition(req.Context(), todoID, condition, r.now()); err != nil {
				writeProposalError(w, err)
				return
			}
		}
		if action == "read" {
			binding, err = st.GetTodoCondition(req.Context(), todoID)
		} else {
			binding, err = r.EvaluateCondition(req.Context(), todoID)
		}
		if errors.Is(err, db.ErrTodoConditionConflict) {
			apierr.Write(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			writeProposalError(w, err)
			return
		}
		if binding == nil {
			apierr.Write(w, http.StatusNotFound, errors.New("todo condition not found"))
			return
		}
		apierr.WriteJSON(w, binding)
	}
}
