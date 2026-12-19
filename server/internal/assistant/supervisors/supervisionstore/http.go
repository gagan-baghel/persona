package supervisionstore

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// SplitOverride distinguishes an omitted key from explicit dismissal.
func SplitOverride(raw json.RawMessage) (json.RawMessage, *string, error) {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return raw, nil, nil
	}
	val, ok := obj["supervisor"]
	if !ok {
		return raw, nil, nil
	}
	var id *string
	if json.Unmarshal(val, &id) != nil || id == nil {
		return raw, nil, ErrAssignment
	}
	delete(obj, "supervisor")
	clean, err := json.Marshal(obj)
	return clean, id, err
}

// Migrate consumes each legacy key once. A conflict removes only that key.
// Storage errors leave the original row intact for the next startup.
func (d Directory) Migrate(ctx context.Context, warn func(string, error)) {
	if d.repo == nil {
		return
	}
	rows, err := d.repo.Tracks(ctx)
	if err != nil {
		warn("", err)
		return
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			warn(row.Slug, err)
			return
		}
		_, id, err := SplitOverride(row.ConfigOverride)
		if err != nil {
			id = new(string)
		}
		if id == nil {
			continue
		}
		if err := d.change(ctx, row.Slug, *id, &row, true, err); err != nil {
			warn(row.Slug, err)
		}
	}
}

func (d Directory) Put(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID *string `json:"conversation_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || in.ID == nil || dec.Decode(new(any)) != io.EOF {
		apierr.Write(w, http.StatusBadRequest, ErrAssignment)
		return
	}
	if err := d.SetSpaceSupervisor(r.Context(), r.PathValue("slug"), *in.ID, nil); err != nil {
		WriteError(w, err)
		return
	}
	apierr.WriteJSON(w, in)
}

func WriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrAssignment), errors.Is(err, db.ErrTrackExists), errors.Is(err, db.ErrTrackRevision):
		apierr.Write(w, http.StatusConflict, err)
	case errors.Is(err, db.ErrTrackNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	default:
		apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
	}
}

func Leaders[T any](d Directory, w http.ResponseWriter, r *http.Request, directions func(context.Context) ([]T, error), privacy ...func(context.Context, string) bool) {
	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != "direction" && scope != "space" && scope != "all" {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-supervisors.scope"))
		return
	}
	if scope == "space" || scope == "all" {
		owner := requestrole.Full(r) && r.Header.Get(extwire.HeaderExtension) == ""
		granted := r.Header.Get(extwire.HeaderRole) == "extension" && r.Header.Get(extwire.HeaderExtension) != "" &&
			slices.Contains(strings.Split(r.Header.Get(extwire.HeaderScopes), ","), extwire.ScopeSpaces)
		if !owner && !granted {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
	}
	out := []any{}
	if scope != "space" {
		list, err := directions(r.Context())
		if err != nil {
			WriteError(w, err)
			return
		}
		if scope == "" || scope == "direction" {
			if _, err := json.Marshal(list); err != nil {
				WriteError(w, err)
				return
			}
			apierr.WriteJSON(w, map[string]any{"leaders": list})
			return
		}
		for _, item := range list {
			raw, err := json.Marshal(item)
			var record map[string]json.RawMessage
			if err != nil || json.Unmarshal(raw, &record) != nil || record == nil {
				WriteError(w, i18n.Err("http-status.unavailable"))
				return
			}
			if string(record["ended"]) == "true" {
				continue
			}
			record["scope"] = json.RawMessage(`"direction"`)
			record["space_slug"] = json.RawMessage(`""`)
			out = append(out, record)
		}
	}
	spaces, err := d.Spaces(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	for _, item := range spaces {
		hidden := len(privacy) > 0 && privacy[0](r.Context(), item.Space)
		out = append(out, SpaceLeader(item, hidden))
	}
	apierr.WriteJSON(w, map[string]any{"leaders": out})
}

func SortLeaders[T any](list []T, rank map[string]int, key func(T) (string, bool, time.Time)) {
	slices.SortFunc(list, func(a, b T) int {
		ai, ae, at := key(a)
		bi, be, bt := key(b)
		if ae != be {
			if ae {
				return 1
			}
			return -1
		}
		if !ae {
			ra, oka := rank[ai]
			rb, okb := rank[bi]
			if !oka {
				ra = len(rank)
			}
			if !okb {
				rb = len(rank)
			}
			if ra != rb {
				return cmp.Compare(ra, rb)
			}
		}
		return cmp.Or(at.Compare(bt), cmp.Compare(ai, bi))
	})
}

// Routes shares the explicit assignment and removal boundary, including its write and space guards.
func Routes(handle func(string, http.HandlerFunc), directory func(context.Context) Directory,
	writer func(http.ResponseWriter, *http.Request) bool, exists func(context.Context, string) bool) {
	for _, method := range []string{"PUT", "DELETE"} {
		handle(method+" /api/v1/assistant/spaces/{slug}/supervisor", func(w http.ResponseWriter, r *http.Request) {
			if !writer(w, r) {
				return
			}
			if !exists(r.Context(), r.PathValue("slug")) {
				apierr.Write(w, http.StatusNotFound, db.ErrTrackNotFound)
				return
			}
			d := directory(r.Context())
			if r.Method == http.MethodPut {
				d.Put(w, r)
				return
			}
			if err := d.SetSpaceSupervisor(r.Context(), r.PathValue("slug"), "", nil); err != nil {
				WriteError(w, err)
				return
			}
			apierr.WriteJSON(w, wire.SupervisorProjectionAssignment{})
		})
	}
}
