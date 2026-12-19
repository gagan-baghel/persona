package publicshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func ensureReviewerIdentity(w http.ResponseWriter, r *http.Request, store Store) (*db.ReviewReviewerIdentity, error) {
	if existing, err := existingReviewerIdentity(r, store); err != nil || existing != nil {
		return existing, err
	}
	rawCookie, cookieHash, _, err := NewToken()
	if err != nil {
		return nil, err
	}
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	reviewer, err := store.CreateReviewReviewer(r.Context(), id, cookieHash)
	if err != nil {
		return nil, err
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    rawCookie,
		Path:     Prefix,
		MaxAge:   90 * 24 * 3600,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	return reviewer, nil
}

func existingReviewerIdentity(r *http.Request, store Store) (*db.ReviewReviewerIdentity, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || !ValidToken(c.Value) {
		return nil, nil
	}
	return store.ReviewReviewerByCookieHash(r.Context(), reviewTokenHash(c.Value))
}

func Viewer(displayName string, inv *db.ReviewSnapshotInvite) map[string]any {
	viewer := map[string]any{
		"display_name": displayName,
		"has_name":     displayName != "",
	}
	if inv != nil {
		viewer["invited_as"] = inv.ReviewerLabel
	}
	return viewer
}

func unlockedFor(ctx context.Context, store Store, snap *db.ReviewSnapshot, reviewer *db.ReviewReviewerIdentity, inv *db.ReviewSnapshotInvite, recordBypass bool) (bool, error) {
	if !snap.HasPasscode {
		return true, nil
	}
	bypass := inv != nil && inv.BypassPasscode
	if reviewer == nil {
		return bypass, nil
	}
	unlocked, err := store.IsReviewUnlocked(ctx, snap.ID, reviewer.ID, snap.PasscodeVersion)
	if err != nil {
		return false, err
	}
	if !unlocked && bypass && recordBypass {
		if err := store.RecordReviewUnlock(ctx, snap.ID, reviewer.ID, snap.PasscodeVersion, inv.ID); err != nil {
			return false, err
		}
	}
	return unlocked || bypass, nil
}

func serveSnapshot(w http.ResponseWriter, r *http.Request, store Store, snap *db.ReviewSnapshot, inv *db.ReviewSnapshotInvite, now time.Time) {
	reviewer, err := ensureReviewerIdentity(w, r, store)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	unlocked, err := unlockedFor(r.Context(), store, snap, reviewer, inv, true)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to check review unlock status")
		return
	}
	viewer := Viewer(reviewer.DisplayName, inv)
	w.Header().Set("Content-Type", "application/json")
	if !unlocked {
		if r.Method == http.MethodHead {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":            "passcode_required",
			"requires_passcode": true,
			"unlocked":          false,
			"viewer":            viewer,
		})
		return
	}
	assets, err := store.ReviewSnapshotAssetsMeta(r.Context(), snap.ID)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review assets")
		return
	}
	comments, err := store.ReviewComments(r.Context(), snap.ID, reviewer.ID)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review comments")
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":            Status(*snap, now),
		"requires_passcode": snap.HasPasscode,
		"unlocked":          true,
		"locked":            snap.Locked,
		"review": map[string]any{
			"id":         snap.ID,
			"title":      snap.Title,
			"markdown":   snap.Markdown,
			"locked":     snap.Locked,
			"expires_at": snap.ExpiresAt,
			"created_at": snap.CreatedAt,
			"assets":     assets,
		},
		"comments": comments,
		"viewer":   viewer,
	})
}

func serveAsset(w http.ResponseWriter, r *http.Request, store Store, snap *db.ReviewSnapshot, inv *db.ReviewSnapshotInvite, assetID string) {
	if snap.HasPasscode {
		reviewer, err := existingReviewerIdentity(r, store)
		if err != nil {
			Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify reviewer session")
			return
		}
		unlocked, err := unlockedFor(r.Context(), store, snap, reviewer, inv, false)
		if err != nil {
			Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify review unlock")
			return
		}
		if !unlocked {
			Error(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
			return
		}
	}
	asset, err := store.ReviewSnapshotAsset(r.Context(), snap.ID, assetID)
	if errors.Is(err, db.ErrReviewNotFound) {
		NotFound(w)
		return
	}
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review asset")
		return
	}
	if !WriteAsset(w, r, asset) {
		NotFound(w)
	}
}
