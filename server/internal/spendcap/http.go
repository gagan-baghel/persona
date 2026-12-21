package spendcap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Store is the minimal settings persistence interface needed to load and save
// SpendingCapPolicy in Postgres (matching db.DB and platform.Store).
type Store interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// LoadPolicy loads a persisted SpendingCapPolicy from st into l. If no policy
// is stored yet (or st is nil), l keeps its current policy and LoadPolicy returns nil.
func LoadPolicy(ctx context.Context, st Store, l *Limiter) error {
	if st == nil || l == nil {
		return nil
	}
	var saved assistantwire.SpendingCapPolicy
	ok, err := st.Setting(ctx, assistantwire.SpendingCapSettingKey, &saved)
	if err != nil || !ok {
		return err
	}
	return l.SetPolicy(saved)
}

// Routes binds GET/PUT /api/v1/settings/spending-cap and
// POST /api/v1/settings/spending-cap/reset.
// isFull reports whether the request holds full owner access; lang resolves
// the caller's locale for localized errors.
func Routes(
	bind func(string, http.HandlerFunc),
	store func() Store,
	limiter *Limiter,
	isFull func(*http.Request) bool,
	lang func(*http.Request) i18n.Lang,
) {
	if limiter == nil {
		limiter = Default()
	}
	langOf := func(r *http.Request) i18n.Lang {
		if lang != nil {
			return lang(r)
		}
		return i18n.Default
	}
	checkFull := func(w http.ResponseWriter, r *http.Request) bool {
		if isFull != nil && !isFull(r) {
			apierr.Write(w, http.StatusForbidden, errors.New(i18n.T(langOf(r), "spending-cap.err_forbidden")))
			return false
		}
		return true
	}

	bind("GET /api/v1/settings/spending-cap", func(w http.ResponseWriter, r *http.Request) {
		if !checkFull(w, r) {
			return
		}
		apierr.WriteJSON(w, limiter.Snapshot())
	})

	bind("PUT /api/v1/settings/spending-cap", func(w http.ResponseWriter, r *http.Request) {
		if !checkFull(w, r) {
			return
		}
		var req assistantwire.SpendingCapPolicy
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		normalized, err := ValidatePolicy(req)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if store != nil {
			st := store()
			if st == nil {
				apierr.Write(w, http.StatusServiceUnavailable, errors.New(i18n.T(langOf(r), "spending-cap.err_no_database")))
				return
			}
			if err := st.PutSetting(r.Context(), assistantwire.SpendingCapSettingKey, normalized); err != nil {
				apierr.Write(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		if err := limiter.SetPolicy(normalized); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		apierr.WriteJSON(w, limiter.Snapshot())
	})

	bind("POST /api/v1/settings/spending-cap/reset", func(w http.ResponseWriter, r *http.Request) {
		if !checkFull(w, r) {
			return
		}
		var req assistantwire.SpendingCapResetRequest
		if r.Body != nil {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
		}
		window := strings.TrimSpace(req.Window)
		switch window {
		case "", assistantwire.SpendingCapWindowAll, assistantwire.SpendingCapWindowDaily, assistantwire.SpendingCapWindowMonthly:
		default:
			apierr.Write(w, http.StatusBadRequest, errors.New("spendcap: window must be daily, monthly, or all"))
			return
		}
		limiter.Reset(window)
		apierr.WriteJSON(w, limiter.Snapshot())
	})
}
