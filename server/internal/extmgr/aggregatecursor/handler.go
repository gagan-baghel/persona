package aggregatecursor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const maxSourceIterations = 4096

// Handler serves the optional read-only endpoint. A nil enabled function is off, matching
// assistantwire.AggregateCursorDefaultEnabled. A nil clock uses time.Now.
type Handler struct {
	registry *Registry
	codec    *CursorCodec
	enabled  func() bool
	now      func() time.Time
}

// NewHandler composes a registry and codec without registering a route or changing global configuration.
func NewHandler(registry *Registry, codec *CursorCodec, enabled func() bool, clock func() time.Time) *Handler {
	if clock == nil {
		clock = time.Now
	}
	return &Handler{registry: registry, codec: codec, enabled: enabled, now: clock}
}

type requestFailure struct {
	status int
	code   assistantwire.AggregateCursorErrorCode
}

func failure(status int, code assistantwire.AggregateCursorErrorCode) *requestFailure {
	return &requestFailure{status: status, code: code}
}

// ServeHTTP reads source snapshots or deltas. It never writes source state and never reflects source errors or cursor
// input into a response.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if h == nil || h.enabled == nil || !h.enabled() {
		writeAggregateError(w, http.StatusNotFound, assistantwire.AggregateCursorErrorDisabled)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeAggregateError(w, http.StatusMethodNotAllowed, assistantwire.AggregateCursorErrorMethod)
		return
	}
	if h.registry == nil || h.codec == nil {
		writeAggregateError(w, http.StatusInternalServerError, assistantwire.AggregateCursorErrorCursorInternal)
		return
	}
	values, present := r.URL.Query()["cursor"]
	if present && len(values) != 1 {
		writeAggregateError(w, http.StatusBadRequest, assistantwire.AggregateCursorErrorInvalid)
		return
	}
	var token assistantwire.AggregateCursorToken
	if present {
		token = assistantwire.AggregateCursorToken(values[0])
	}
	body, failed := h.readBody(r.Context(), token, h.now())
	if failed != nil {
		writeAggregateError(w, failed.status, failed.code)
		return
	}
	tag := aggregateETag(body)
	w.Header().Set("ETag", tag)
	if assistantwire.WeakETagMatches(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (h *Handler) readBody(ctx context.Context, token assistantwire.AggregateCursorToken, now time.Time) ([]byte, *requestFailure) {
	sources := h.registry.snapshot()
	state := h.initialPayload(sources, now)
	var reset *assistantwire.AggregateCursorReset
	reuse := false
	if token != "" {
		opened, err := h.codec.open(token, now)
		switch {
		case errors.Is(err, errCursorInvalid):
			return nil, failure(http.StatusBadRequest, assistantwire.AggregateCursorErrorInvalid)
		case errors.Is(err, errCursorExpired):
			reset = &assistantwire.AggregateCursorReset{Reason: assistantwire.AggregateCursorResetExpired}
		case err != nil:
			return nil, failure(http.StatusInternalServerError, assistantwire.AggregateCursorErrorCursorInternal)
		case !sameSourceSet(opened.Sources, sources):
			reset = &assistantwire.AggregateCursorReset{Reason: assistantwire.AggregateCursorResetSourceSet}
		default:
			state = opened
			state.IssuedAt = now.Unix()
			state.ExpiresAt = now.Add(h.codec.ttl).Unix()
			reuse = true
		}
	}
	body, invalidated, failed := h.collect(ctx, sources, state, token, reuse, reset)
	if failed != nil {
		return nil, failed
	}
	if invalidated == "" {
		return body, nil
	}
	reset = &assistantwire.AggregateCursorReset{Reason: assistantwire.AggregateCursorResetRevision, Source: invalidated}
	body, invalidated, failed = h.collect(ctx, sources, h.initialPayload(sources, now), "", false, reset)
	if failed != nil {
		return nil, failed
	}
	if invalidated != "" {
		return nil, failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
	}
	return body, nil
}

func (h *Handler) initialPayload(sources []registeredSource, now time.Time) cursorPayload {
	payload := cursorPayload{
		Version:   cursorVersion,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(h.codec.ttl).Unix(),
		Sources:   make([]cursorSource, len(sources)),
	}
	for i, source := range sources {
		payload.Sources[i].Source = source.id
	}
	return payload
}

func (h *Handler) collect(ctx context.Context, sources []registeredSource, state cursorPayload,
	original assistantwire.AggregateCursorToken, reuse bool, reset *assistantwire.AggregateCursorReset,
) ([]byte, assistantwire.AggregateCursorSourceID, *requestFailure) {
	start := cloneCursorPayload(state)
	changes := make([]assistantwire.AggregateCursorChange, 0)
	var lastBody []byte
	iterations := 0
	for state.Index < len(sources) {
		iterations++
		if iterations > maxSourceIterations {
			return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
		}
		index := state.Index
		registered := sources[index]
		after := state.Sources[index].Revision
		response, err := registered.source.ReadAggregateCursor(ctx, assistantwire.AggregateCursorSourceRequest{
			AfterRevision: after,
			MaxChanges:    maxSourceBatch,
		})
		if err != nil || len(response.Changes) > maxSourceBatch {
			return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
		}
		if response.Invalidated {
			if after == "" || len(response.Changes) != 0 {
				return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
			}
			return nil, registered.id, nil
		}
		if !validRevision(response.Revision) || (len(response.Changes) != 0 && response.Revision == after) {
			return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
		}
		if len(response.Changes) == 0 && response.More && response.Revision == after {
			return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
		}
		partial := false
		for _, change := range response.Changes {
			if !validChange(change) || (change.Source != "" && change.Source != registered.id) {
				return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
			}
			change.Source = registered.id
			previous := state.Sources[index].Revision
			if change.Revision == previous {
				return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
			}
			state.Sources[index].Revision = change.Revision
			changes = append(changes, change)
			body, fits, failed := h.candidate(state, changes, true, reset)
			if failed != nil {
				return nil, "", failed
			}
			if !fits {
				changes = changes[:len(changes)-1]
				state.Sources[index].Revision = previous
				partial = true
				break
			}
			lastBody = body
		}
		if partial {
			if lastBody == nil {
				return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
			}
			return lastBody, "", nil
		}
		state.Sources[index].Revision = response.Revision
		if !response.More {
			state.Index++
		}
		body, fits, failed := h.candidate(state, changes, true, reset)
		if failed != nil {
			return nil, "", failed
		}
		if !fits {
			if lastBody == nil {
				return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
			}
			return lastBody, "", nil
		}
		lastBody = body
	}
	state.Index = 0
	var body []byte
	if reuse && reset == nil && len(changes) == 0 && samePosition(start, state) {
		body, _ = json.Marshal(assistantwire.AggregateCursorPage{
			Changes: changes, NextCursor: original, More: false,
		})
	} else {
		var fits bool
		var failed *requestFailure
		body, fits, failed = h.candidate(state, changes, false, reset)
		if failed != nil {
			return nil, "", failed
		}
		if !fits {
			body = nil
		}
	}
	if len(body) > assistantwire.AggregateCursorMaxPageBytes || body == nil {
		if lastBody != nil {
			return lastBody, "", nil
		}
		return nil, "", failure(http.StatusBadGateway, assistantwire.AggregateCursorErrorSource)
	}
	return body, "", nil
}

func (h *Handler) candidate(state cursorPayload, changes []assistantwire.AggregateCursorChange, more bool,
	reset *assistantwire.AggregateCursorReset,
) ([]byte, bool, *requestFailure) {
	token, err := h.codec.encode(state)
	if err != nil {
		return nil, false, failure(http.StatusInternalServerError, assistantwire.AggregateCursorErrorCursorInternal)
	}
	body, err := json.Marshal(assistantwire.AggregateCursorPage{
		Changes: changes, NextCursor: token, More: more, Reset: reset,
	})
	if err != nil {
		return nil, false, failure(http.StatusInternalServerError, assistantwire.AggregateCursorErrorCursorInternal)
	}
	if len(body) > assistantwire.AggregateCursorMaxPageBytes {
		return nil, false, nil
	}
	return body, true, nil
}

func cloneCursorPayload(payload cursorPayload) cursorPayload {
	payload.Sources = slices.Clone(payload.Sources)
	return payload
}

func samePosition(a, b cursorPayload) bool {
	return a.Index == b.Index && slices.Equal(a.Sources, b.Sources)
}

func sameSourceSet(saved []cursorSource, current []registeredSource) bool {
	if len(saved) != len(current) {
		return false
	}
	for i := range saved {
		if saved[i].Source != current[i].id {
			return false
		}
	}
	return true
}

func aggregateETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"ac-` + hex.EncodeToString(sum[:]) + `"`
}

func writeAggregateError(w http.ResponseWriter, status int, code assistantwire.AggregateCursorErrorCode) {
	messages := map[assistantwire.AggregateCursorErrorCode]string{
		assistantwire.AggregateCursorErrorDisabled:       "Aggregate cursor is disabled.",
		assistantwire.AggregateCursorErrorMethod:         "Only GET is allowed.",
		assistantwire.AggregateCursorErrorInvalid:        "Cursor is invalid or has been altered.",
		assistantwire.AggregateCursorErrorSource:         "An extension source is unavailable or returned an invalid batch.",
		assistantwire.AggregateCursorErrorCursorInternal: "Aggregate cursor is unavailable.",
	}
	body, _ := json.Marshal(assistantwire.AggregateCursorErrorResponse{Error: assistantwire.AggregateCursorError{
		Code: code, Message: messages[code],
	}})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
