package extmgr

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/boundthread/boundthreadadapt"
	"github.com/nwverse/persona/server/internal/assistant/startops"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func (manager *Manager) workspaceRoutes(api *http.ServeMux, full func(func(http.ResponseWriter, *http.Request, *extension.Extension)) http.HandlerFunc) {
	register := func(action string, fields ...string) {
		api.HandleFunc("POST /api/v1/extensions/{id}/-/ui/{ui}/conversation/"+action, full(func(writer http.ResponseWriter, request *http.Request, source *extension.Extension) {
			if workspaceOwner(request.Context()) == "" {
				writeErr(writer, http.StatusForbidden, i18n.Err("http-status.forbidden"))
				return
			}
			input, ok := readWorkspaceRequest(http.MaxBytesReader(writer, request.Body, extensionRequestMost), fields)
			if !ok {
				writeErr(writer, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
				return
			}
			manager.serveWorkspaceConversation(writer, request, source, action, input)
		}))
	}
	register("resolve", "intent")
	register("send", "intent", "operation_id", "text")
	register("replace", "intent", "revision", "operation_id", "text")
}

type workspaceRequest struct {
	Intent      json.RawMessage `json:"intent"`
	OperationID string          `json:"operation_id"`
	Text        string          `json:"text"`
	Revision    int64           `json:"revision"`
}

func readWorkspaceRequest(reader io.Reader, fields []string) (workspaceRequest, bool) {
	var input workspaceRequest
	raw, err := io.ReadAll(reader)
	if err != nil {
		return input, false
	}
	args, err := extension.ParseWorkspaceArguments(raw, fields...)
	if err != nil || len(args) != len(fields) || json.Unmarshal(raw, &input) != nil {
		return input, false
	}
	return input, args["revision"] == nil || input.Revision > 0
}

func (manager *Manager) serveWorkspaceConversation(writer http.ResponseWriter, request *http.Request, source *extension.Extension, action string, input workspaceRequest) {
	ctx := request.Context()
	target, err := manager.ValidateWorkspaceIntent(ctx, source, wire.WorkspaceUIID(request.PathValue("ui")), input.Intent)
	if errors.Is(err, errWorkspaceUnavailable) {
		writeWorkspaceError(writer, err)
		return
	}
	if err != nil {
		writeErrCode(writer, http.StatusBadRequest, "invalid_intent", i18n.Err("http-status.bad_request"))
		return
	}
	var binding workspaceBinding
	var turn *db.AssistantTurn
	switch action {
	case "resolve":
		binding.status, binding.conversation, binding.revision, err = manager.ResolveWorkspaceConversation(ctx, target)
	case "send":
		turn, binding, err = manager.SendWorkspaceFirstTurn(ctx, target, input.OperationID, input.Text)
	case "replace":
		turn, binding, err = manager.ReplaceWorkspaceConversation(ctx, target, input.Revision, input.OperationID, input.Text)
	}
	if err != nil && !errors.Is(err, db.ErrExtensionBindingConflict) {
		writeWorkspaceError(writer, err)
		return
	}
	body := boundthreadadapt.Present(binding.status, binding.conversation, binding.revision)
	switch {
	case err != nil:
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.WriteHeader(http.StatusConflict)
	case action == "resolve":
		body.StartAvailable = proto.BoolOf(manager.WorkspaceStartAvailable(ctx, target))
	default:
		body.TurnID = proto.StartOpID(turn.ID)
	}
	writeJSON(writer, body)
}

func writeWorkspaceError(writer http.ResponseWriter, err error) {
	var message *i18n.Message
	switch {
	case errors.Is(err, errWorkspaceUnavailable):
		writeErrCode(writer, http.StatusNotFound, "workspace_unavailable", i18n.Err("http-status.not_found"))
	case errors.Is(err, startops.ErrWorkspaceStartUnavailable):
		writeErrCode(writer, http.StatusServiceUnavailable, "start_unavailable", i18n.Err("http-status.unavailable"))
	case errors.Is(err, startops.ErrWorkspaceOperationReused):
		writeErrCode(writer, http.StatusConflict, "operation_reused", i18n.Err("http-status.conflict"))
	case errors.As(err, &message) && message.Key == "http-status.bad_request":
		writeErr(writer, http.StatusBadRequest, err)
	default:
		writeErr(writer, http.StatusInternalServerError, i18n.Err("http-status.internal"))
	}
}
