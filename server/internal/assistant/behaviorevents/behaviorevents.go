// Package behaviorevents is the owner's behavior event stream (#30416), moved out of the assistant's root package as it
// was: who answered a question card, recorded through the store, and GET /api/v1/assistant/entries?behavior_after=…,
// which reads the store's redacted events back. Service holds what the two methods read from the assistant's Service:
// its store and its log.
//
//persona:layer application
package behaviorevents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// RoleHeader is the assistant's (assistantwire.RoleHeader).
const RoleHeader = assistantwire.RoleHeader

// Service is the assistant's store and log, as the methods below read them from the assistant's Service.
type Service struct {
	store func() any
	logf  func(format string, args ...any)
}

// New is a Service over the assistant's store and log.
func New(store func() any, logf func(format string, args ...any)) *Service {
	return &Service{store: store, logf: logf}
}

func (service *Service) RecordAskBehavior(ctx context.Context, card proto.Interaction, by string) {
	store, ok := service.store().(interface {
		RecordAskBehavior(context.Context, string, string, string, string) error
	})
	if !ok {
		return
	}
	actor := "system"
	switch by {
	case "":
		actor = "owner"
	case proto.AnsweredByDefault:
		actor = "default"
	case proto.AnsweredByAssistant:
		actor = "agent"
	}
	if err := store.RecordAskBehavior(ctx, card.MachineID, card.SessionID, card.ID, actor); err != nil {
		service.logf("entries: could not record answer event")
	}
}

func (service *Service) BehaviorEvents(response http.ResponseWriter, request *http.Request) {
	if !requestrole.OwnFullDevice(request) || request.Header.Get(RoleHeader) == "" {
		apierr.Write(response, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return
	}
	after, limit, err := behaviorQuery(request.URL.RawQuery)
	if err != nil {
		apierr.Write(response, http.StatusBadRequest, err)
		return
	}
	store, ok := service.store().(interface {
		AssistantBehavior(context.Context, int64, int) (json.RawMessage, error)
	})
	if !ok {
		apierr.Write(response, http.StatusServiceUnavailable, errors.New("behavior events unavailable"))
		return
	}
	out, err := store.AssistantBehavior(request.Context(), after, limit)
	if err != nil {
		apierr.Write(response, http.StatusInternalServerError, errors.New("behavior events unavailable"))
		return
	}
	apierr.WriteJSON(response, out)
}

func behaviorQuery(raw string) (int64, int, error) {
	invalid := errors.New("expected behavior_after and optional limit (1-200)")
	query, err := url.ParseQuery(raw)
	if err != nil {
		return 0, 0, invalid
	}
	for name, values := range query {
		if len(values) != 1 || name != "behavior_after" && name != "limit" {
			return 0, 0, invalid
		}
	}
	after, err := strconv.ParseInt(query.Get("behavior_after"), 10, 64)
	if err != nil || after < 0 {
		return 0, 0, invalid
	}
	limit := 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
	}
	if err != nil || limit < 1 || limit > 200 {
		return 0, 0, invalid
	}
	return after, limit, nil
}
