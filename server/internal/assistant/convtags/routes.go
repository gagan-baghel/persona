package convtags

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Host validates conversation IDs without reading state. The writes resolve the conversation's machine from the profile
// they use for the mutation, not from an earlier route lookup.
type Host interface {
	ValidConversationID(id string) bool
	SetConversationTags(ctx context.Context, id string, tags []string) (bool, error)
	// Group edits commit the list and membership together. Only a legacy move or rename
	// can supply nil for expected. An explicit empty slice is always a real precondition.
	// ReplaceGroups replaces the list and, given moves, puts those chats into their groups in the same write.
	ReplaceGroups(ctx context.Context, expected, next []assistantwire.ConversationGroup, moves []assistantwire.ConversationGroupPlacement) (bool, error)
	MoveConversationToGroup(ctx context.Context, id, group, color string, expected []assistantwire.ConversationGroup) (bool, error)
	RenameGroup(ctx context.Context, from, to string, expected []assistantwire.ConversationGroup) (bool, error)
}

// bodyMax bounds the routes' JSON bodies.
const bodyMax = 1 << 16

// movesMax bounds one applied group plan's moves: more than Organize chats ever proposes (a day's Recent).
const movesMax = 200

var errConversationID = errors.New("invalid conversation id")

// Routes registers the routes that change a conversation's tags and its group.
func Routes(handle func(string, http.HandlerFunc), h Host) {
	handle(assistantwire.RouteConversationGroups, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		var in assistantwire.ConversationGroupsUpdate
		if err := reqbody.Decode(w, r, &in, bodyMax); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if in.ExpectedConversationGroups == nil || in.ConversationGroups == nil {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		next, err := NormalizeGroups(in.ConversationGroups)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		changed, err := h.ReplaceGroups(r.Context(), in.ExpectedConversationGroups, next, nil)
		writeResult(w, changed, err)
	})
	handle("PUT /api/v1/assistant/conversations/{id}/tags", func(w http.ResponseWriter, r *http.Request) {
		id, ok := conversationID(w, r, h, i18n.Err("assistant-model_pick.err_role"))
		if !ok {
			return
		}
		var in struct {
			Tags []string `json:"tags"`
		}
		if err := reqbody.Decode(w, r, &in, bodyMax); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		changed, err := h.SetConversationTags(r.Context(), id, in.Tags)
		writeResult(w, changed, err)
	})
	handle(assistantwire.RouteConversationGroup, func(w http.ResponseWriter, r *http.Request) {
		id, ok := conversationID(w, r, h, i18n.Err("http-status.forbidden"))
		if !ok {
			return
		}
		var in assistantwire.ConversationGroupMove
		if !decodeGroupCommand(w, r, &in) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		changed, err := h.MoveConversationToGroup(r.Context(), id, strings.TrimSpace(in.Group), in.Color, in.ExpectedConversationGroups)
		writeResult(w, changed, err)
	})
	handle(assistantwire.RouteConversationGroupsApply, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		var in assistantwire.ConversationGroupsApply
		if err := reqbody.Decode(w, r, &in, bodyMax); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if in.ExpectedConversationGroups == nil || in.ConversationGroups == nil || !distinctMoves(h, in.Moves) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		next, err := NormalizeGroups(in.ConversationGroups)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		changed, err := h.ReplaceGroups(r.Context(), in.ExpectedConversationGroups, next, in.Moves)
		writeResult(w, changed, err)
	})
	handle(assistantwire.RouteConversationGroupRename, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		var in assistantwire.ConversationGroupRename
		if !decodeGroupCommand(w, r, &in) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		changed, err := h.RenameGroup(r.Context(), strings.TrimSpace(in.From), strings.TrimSpace(in.To), in.ExpectedConversationGroups)
		writeResult(w, changed, err)
	})
}

func conversationID(w http.ResponseWriter, r *http.Request, h Host, refusal error) (string, bool) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, refusal)
		return "", false
	}
	id := r.PathValue("id")
	if !h.ValidConversationID(id) {
		apierr.Write(w, http.StatusBadRequest, errConversationID)
		return "", false
	}
	return id, true
}

// distinctMoves admits a plan whose chats are valid ids, each moved once, and not more of them than movesMax.
func distinctMoves(h Host, moves []assistantwire.ConversationGroupPlacement) bool {
	if len(moves) > movesMax {
		return false
	}
	seen := make(map[string]bool, len(moves))
	for _, m := range moves {
		id := m.ConversationID.String()
		if seen[id] || !h.ValidConversationID(id) {
			return false
		}
		seen[id] = true
	}
	return true
}

func writeResult(w http.ResponseWriter, changed bool, err error) {
	if err == nil {
		apierr.WriteJSON(w, assistantwire.ConversationGroupAnswer{OK: true, Changed: changed})
		return
	}
	if errors.Is(err, errWriteUnconfirmed) {
		body := apierr.CodeBody(w, http.StatusBadGateway, assistantwire.CodeAssistantInDoubt, errWriteUnconfirmed)
		body["delivered"], body["retryable"] = "unknown", false
		apierr.WriteBody(w, http.StatusBadGateway, body)
		return
	}
	if errors.Is(err, errGroupsUnsupported) {
		apierr.WriteCode(w, http.StatusBadRequest, "unsupported", errGroupsUnsupported)
		return
	}
	var re *rpc.Error
	if errors.As(err, &re) && re.Code == "conversation_deleted" {
		apierr.Call(w, err)
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrTagTooLong), errors.Is(err, ErrTagTooMany), errors.Is(err, errGroupsTooMany),
		errors.Is(err, errGroupColor), errors.Is(err, errGroupName):
		code = http.StatusBadRequest
	case errors.Is(err, ErrNoGroup):
		code = http.StatusNotFound
	case errors.Is(err, ErrGroupExists), errors.Is(err, ErrGroupsChanged):
		code = http.StatusConflict
	}
	apierr.Write(w, code, err)
}
