package onboarding

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const maxRequestBytes = 16 << 10

type routeHandler struct {
	service *Service
	owner   func(*http.Request) (assistantwire.OnboardingOwnerID, bool)
}

// Routes binds the opt-in onboarding endpoints. owner must derive identity from the host's authenticated request
// context; the package never accepts an owner from a request body or query parameter.
func Routes(bind func(string, http.HandlerFunc), service *Service,
	owner func(*http.Request) (assistantwire.OnboardingOwnerID, bool)) {
	h := routeHandler{service: service, owner: owner}
	bind("GET "+assistantwire.RouteAssistantOnboarding, h.resume)
	bind("POST "+assistantwire.RouteAssistantOnboardingStart, h.start)
	bind("POST "+assistantwire.RouteAssistantOnboardingComplete, h.complete)
	bind("POST "+assistantwire.RouteAssistantOnboardingSkip, h.skip)
}

func (h routeHandler) identify(w http.ResponseWriter, r *http.Request) (assistantwire.OnboardingOwnerID, bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return "", false
	}
	if h.owner == nil {
		apierr.Write(w, http.StatusForbidden, ErrInvalidOwner)
		return "", false
	}
	owner, ok := h.owner(r)
	if !ok || !validOwner(owner) {
		apierr.Write(w, http.StatusForbidden, ErrInvalidOwner)
		return "", false
	}
	return owner, true
}

func (h routeHandler) resume(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.identify(w, r)
	if !ok {
		return
	}
	reply, err := h.service.Resume(r.Context(), owner)
	writeResult(w, reply, err)
}

func (h routeHandler) start(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.identify(w, r)
	if !ok {
		return
	}
	var req assistantwire.OnboardingStartRequest
	if err := reqbody.Decode(w, r, &req, maxRequestBytes); err != nil {
		reqbody.WriteErr(w, err, errors.New("invalid onboarding start request"))
		return
	}
	reply, err := h.service.Start(r.Context(), owner, req)
	writeResult(w, reply, err)
}

func (h routeHandler) complete(w http.ResponseWriter, r *http.Request) {
	h.step(w, r, true)
}

func (h routeHandler) skip(w http.ResponseWriter, r *http.Request) {
	h.step(w, r, false)
}

func (h routeHandler) step(w http.ResponseWriter, r *http.Request, complete bool) {
	owner, ok := h.identify(w, r)
	if !ok {
		return
	}
	var req assistantwire.OnboardingStepRequest
	if err := reqbody.Decode(w, r, &req, maxRequestBytes); err != nil {
		reqbody.WriteErr(w, err, errors.New("invalid onboarding step request"))
		return
	}
	var reply assistantwire.OnboardingReply
	var err error
	if complete {
		reply, err = h.service.Complete(r.Context(), owner, req)
	} else {
		reply, err = h.service.Skip(r.Context(), owner, req)
	}
	writeResult(w, reply, err)
}

func writeResult(w http.ResponseWriter, reply assistantwire.OnboardingReply, err error) {
	if err == nil {
		apierr.WriteJSON(w, reply)
		return
	}
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, ErrInvalidOwner), errors.Is(err, ErrInvalidDevice), errors.Is(err, ErrInvalidReceipt),
		errors.Is(err, ErrUnknownStep):
		status = http.StatusBadRequest
	case errors.Is(err, ErrNotStarted), errors.Is(err, ErrStepOrder), errors.Is(err, ErrStepSettled),
		errors.Is(err, ErrReceiptConflict):
		status = http.StatusConflict
	}
	apierr.Write(w, status, err)
}
