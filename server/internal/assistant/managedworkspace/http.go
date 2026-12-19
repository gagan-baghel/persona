package managedworkspace

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// RegisterRoutes connects the existing Core workspace endpoints to their lifecycle component.
func (c Component) RegisterRoutes(handle func(string, http.HandlerFunc), readBody func(http.ResponseWriter, *http.Request, any) bool,
	readIntent func(http.ResponseWriter, *http.Request) (NamingRequest, bool), writeError func(http.ResponseWriter, error), mirrors storageMirrors) {
	c.registerStorageRoutes(handle, mirrors)
	handle("GET /api/v1/todos/{id}/backend-workspace", func(w http.ResponseWriter, r *http.Request) {
		record, err := c.TaskWorkspace(r.Context(), r.PathValue("id"), "")
		if err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"workspace": record})
	})
	handle("GET /api/v1/todos/{id}/backend-workspace/operations/{operation_id}", func(w http.ResponseWriter, r *http.Request) {
		view, err := c.Inspect(r.Context(), r.PathValue("id"), r.PathValue("operation_id"))
		if err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, view)
	})
	handle(assistantwire.RouteBackendWorkspacePrepare, func(w http.ResponseWriter, r *http.Request) {
		intent, ok := readIntent(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		record, err := c.PrepareIntent(r.Context(), id, intent)
		if err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, record)
	})
	for _, action := range []string{"cancel", "cleanup"} {
		handle("POST /api/v1/todos/{id}/backend-workspace/"+action, func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				OperationID  string `json:"operation_id"`
				Force        bool   `json:"force,omitempty"`
				DeleteBranch bool   `json:"delete_branch,omitempty"`
			}
			if !readBody(w, r, &in) {
				return
			}
			if !workspacenaming.ValidOperationID(in.OperationID) {
				writeError(w, taskworkspace.Failure("invalid_input", action, in.OperationID, "", ""))
				return
			}
			var record *taskworkspace.Record
			var err error
			if action == "cancel" {
				record, err = c.Cancel(r.Context(), r.PathValue("id"), in.OperationID)
			} else {
				record, err = c.Cleanup(r.Context(), r.PathValue("id"), in.OperationID, in.Force, in.DeleteBranch)
			}
			if err != nil {
				writeError(w, err)
				return
			}
			apierr.WriteJSON(w, record)
		})
	}
}
