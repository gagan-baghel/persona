package spaceanchor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/spaceanchor/anchorwire"
)

const maxAnchorRequestBody = 64 << 10

// Space is the validated space facts the HTTP handler needs.
type Space = anchorwire.Space

// SpaceLookup reports whether slug is a live, non-archived space usable for anchor reads and writes.
type SpaceLookup func(ctx context.Context, slug string) (Space, bool)

// HTTP serves the anchor collection and item routes. Its fields stay unexported so the application package adds no
// exported-field record; NewHTTP is the only construction path outside tests in this package.
type HTTP struct {
	repository Repository
	store      func() any
	space      SpaceLookup
	authorize  func(http.ResponseWriter, *http.Request) bool
	logf       func(format string, args ...any)
}

// NewHTTP builds a route handler whose broad store is evaluated per request and asserted to Repository.
func NewHTTP(store func() any, space SpaceLookup, authorize func(http.ResponseWriter, *http.Request) bool,
	logf func(format string, args ...any)) *HTTP {
	return &HTTP{store: store, space: space, authorize: authorize, logf: logf}
}

func (h HTTP) repo() Repository {
	if h.repository != nil {
		return h.repository
	}
	if h.store != nil {
		repo, _ := h.store().(Repository)
		return repo
	}
	return nil
}

func (h HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.authorize != nil && !h.authorize(w, r) {
		return
	}
	slug := r.PathValue("slug")
	space, ok := h.space(r.Context(), slug)
	if !ok {
		apierr.Write(w, http.StatusNotFound, errors.New("space not found"))
		return
	}
	switch {
	case r.Method == http.MethodGet:
		h.list(w, r, space)
	case r.Method == http.MethodPut:
		h.put(w, r, space)
	case r.Method == http.MethodDelete:
		h.delete(w, r, space)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		apierr.Write(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (h HTTP) list(w http.ResponseWriter, r *http.Request, space Space) {
	repo := h.repo()
	if repo == nil {
		unavailable(w)
		return
	}
	cards, invalid, err := List(r.Context(), repo, space.Slug)
	if err != nil {
		h.storeError(w, err)
		return
	}
	active := ""
	for _, c := range cards {
		if c.Active {
			active = c.ID
			break
		}
	}
	apierr.WriteJSON(w, struct {
		Space      string   `json:"space"`
		ActiveID   string   `json:"active_id,omitempty"`
		Anchors    []Card   `json:"anchors"`
		InvalidIDs []string `json:"invalid_ids,omitempty"`
	}{Space: space.Slug, ActiveID: active, Anchors: cards, InvalidIDs: invalid})
}

func (h HTTP) put(w http.ResponseWriter, r *http.Request, space Space) {
	repo := h.repo()
	if repo == nil {
		unavailable(w)
		return
	}
	id := r.PathValue("id")
	if !ValidID(id) {
		apierr.Write(w, http.StatusBadRequest, errors.New("invalid anchor id"))
		return
	}
	var raw json.RawMessage
	if err := reqbody.Decode(w, r, &raw, maxAnchorRequestBody); err != nil {
		reqbody.WriteErr(w, err, errors.New("invalid JSON body"))
		return
	}
	var card Card
	if err := json.Unmarshal(raw, &card); err != nil {
		apierr.Write(w, http.StatusBadRequest, errors.New("invalid anchor JSON"))
		return
	}
	var meta struct {
		BaseRevision     int64 `json:"base_revision"`
		ExpectedRevision int64 `json:"expected_revision"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		apierr.Write(w, http.StatusBadRequest, errors.New("invalid anchor revision"))
		return
	}
	if meta.BaseRevision < 0 || meta.ExpectedRevision < 0 ||
		meta.BaseRevision > 0 && meta.ExpectedRevision > 0 && meta.BaseRevision != meta.ExpectedRevision {
		apierr.Write(w, http.StatusBadRequest, errors.New("base_revision and expected_revision must be non-negative and agree"))
		return
	}
	base := meta.BaseRevision
	if base == 0 {
		base = meta.ExpectedRevision
	}
	card.ID = id
	card.SpaceSlug = space.Slug
	card.UpdatedBy = "user"
	saved, err := Save(r.Context(), repo, space.Slug, card, base, space.Projects)
	if err != nil {
		h.storeError(w, err)
		return
	}
	apierr.WriteJSON(w, saved)
}

func (h HTTP) delete(w http.ResponseWriter, r *http.Request, space Space) {
	repo := h.repo()
	if repo == nil {
		unavailable(w)
		return
	}
	id := r.PathValue("id")
	if !ValidID(id) {
		apierr.Write(w, http.StatusBadRequest, errors.New("invalid anchor id"))
		return
	}
	var base int64
	for _, key := range []string{"base_revision", "revision"} {
		if raw := r.URL.Query().Get(key); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				apierr.Write(w, http.StatusBadRequest, errors.New("invalid base_revision"))
				return
			}
			base = v
			break
		}
	}
	if err := Delete(r.Context(), repo, space.Slug, id, base); err != nil {
		h.storeError(w, err)
		return
	}
	apierr.WriteJSON(w, struct {
		Deleted string `json:"deleted"`
	}{Deleted: id})
}

func unavailable(w http.ResponseWriter) {
	apierr.Write(w, http.StatusServiceUnavailable, errors.New("discussion anchor store is unavailable"))
}

func (h HTTP) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTooLarge):
		apierr.Write(w, http.StatusRequestEntityTooLarge, err)
	case errors.Is(err, ErrConflict):
		apierr.Write(w, http.StatusConflict, err)
	case errors.Is(err, ErrNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, ErrLimit), errors.Is(err, ErrInvalid):
		apierr.Write(w, http.StatusBadRequest, err)
	default:
		if h.logf != nil {
			h.logf("spaceanchor: store: %v", err)
		}
		apierr.Write(w, http.StatusInternalServerError, errors.New("discussion anchor store failed"))
	}
}
