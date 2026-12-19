package memorydream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func Serve(
	handle func(string, http.HandlerFunc),
	owner func(*http.Request) bool,
	read func(http.ResponseWriter, *http.Request, int),
	undo func(context.Context, string) (assistantwire.MemoryDreamUndo, error),
) {
	handle(assistantwire.RouteGetMemoryDreams, func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
			return
		}
		read(w, r, http.StatusOK)
	})
	handle(assistantwire.RouteUndoMemoryDream, func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		state, err := undo(ctx, r.PathValue("id"))
		switch {
		case errors.Is(err, ErrMissing):
			apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
		case err != nil:
			apierr.Write(w, http.StatusServiceUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
		case state == assistantwire.MemoryDreamUndoConflict || state == assistantwire.MemoryDreamUndoExpired:
			read(w, r, http.StatusConflict)
		case state == assistantwire.MemoryDreamUndoPending:
			read(w, r, http.StatusAccepted)
		default:
			read(w, r, http.StatusOK)
		}
	})
}

func WriteStatus(w http.ResponseWriter, code int, status assistantwire.MemoryDreamStatus, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

func ServeProposals(
	handle func(string, http.HandlerFunc),
	owner func(*http.Request) bool,
	list func(context.Context) (assistantwire.MemoryDreamProposalsResponse, error),
	approve func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error),
	reject func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error),
) {
	handle(assistantwire.RouteGetMemoryDreamProposals, func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		resp, err := list(ctx)
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
			return
		}
		if resp.Proposals == nil {
			resp.Proposals = []assistantwire.MemoryDreamProposal{}
		}
		for i := range resp.Proposals {
			if resp.Proposals[i].Pairs == nil {
				resp.Proposals[i].Pairs = []assistantwire.MemoryDreamFewShotPair{}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
	})

	writeDecision := func(w http.ResponseWriter, resp assistantwire.MemoryDreamProposalDecisionResponse, err error) {
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case errors.Is(err, ErrProposalMissing):
			apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
		case errors.Is(err, ErrRegressionGateDenied):
			apierr.Write(w, http.StatusUnprocessableEntity, errors.New(http.StatusText(http.StatusUnprocessableEntity)))
		case errors.Is(err, ErrRegressionGateConflict), errors.Is(err, ErrProposalDecided), errors.Is(err, ErrProposalConflict), errors.Is(err, ErrActive):
			apierr.Write(w, http.StatusConflict, errors.New(http.StatusText(http.StatusConflict)))
		case err != nil:
			apierr.Write(w, http.StatusServiceUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(resp)
		}
	}

	handle(assistantwire.RouteApproveMemoryDreamProposal, func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if regressionGateEnabled() {
			ctx = withRegressionGateEnvironment(ctx)
		}
		resp, err := approve(ctx, assistantwire.MemoryDreamProposalID(r.PathValue("id")))
		writeDecision(w, resp, err)
	})

	handle(assistantwire.RouteRejectMemoryDreamProposal, func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		resp, err := reject(ctx, assistantwire.MemoryDreamProposalID(r.PathValue("id")))
		writeDecision(w, resp, err)
	})
}
