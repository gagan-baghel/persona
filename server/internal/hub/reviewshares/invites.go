package reviewshares

import (
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
)

type reviewInviteSummaryPayload struct {
	ID             string     `json:"id"`
	SnapshotID     string     `json:"snapshot_id"`
	ReviewerLabel  string     `json:"reviewer_label"`
	BypassPasscode bool       `json:"bypass_passcode"`
	Status         string     `json:"status"`
	SignedToken    string     `json:"signed_token"`
	ExpiresAt      *time.Time `json:"expires_at"`
	RevokedAt      *time.Time `json:"revoked_at"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type reviewInviteResponse struct {
	Invite reviewInviteSummaryPayload `json:"invite"`
}

type reviewInvitesResponse struct {
	Invites []reviewInviteSummaryPayload `json:"invites"`
}

func reviewInviteStatus(inv db.ReviewSnapshotInvite, now time.Time) string {
	if inv.RevokedAt != nil {
		return "revoked"
	}
	if inv.ExpiresAt != nil && !now.Before(*inv.ExpiresAt) {
		return "expired"
	}
	return "active"
}

func (owner Owner) reviewInviteSummary(inv db.ReviewSnapshotInvite, now time.Time) reviewInviteSummaryPayload {
	return reviewInviteSummaryPayload{
		ID:             inv.ID,
		SnapshotID:     inv.SnapshotID,
		ReviewerLabel:  inv.ReviewerLabel,
		BypassPasscode: inv.BypassPasscode,
		Status:         reviewInviteStatus(inv, now),
		SignedToken:    publicshare.SignInvite(owner.host.InviteKey(), inv.SnapshotID, inv.ID, inv.ReviewerLabel),
		ExpiresAt:      inv.ExpiresAt,
		RevokedAt:      inv.RevokedAt,
		LastUsedAt:     inv.LastUsedAt,
		CreatedAt:      inv.CreatedAt,
	}
}

func (owner Owner) reviewInviteSummaries(invites []db.ReviewSnapshotInvite, now time.Time) []reviewInviteSummaryPayload {
	out := make([]reviewInviteSummaryPayload, 0, len(invites))
	for _, inv := range invites {
		out = append(out, owner.reviewInviteSummary(inv, now))
	}
	return out
}

type createReviewInviteRequest struct {
	ReviewerLabel  string `json:"reviewer_label"`
	BypassPasscode *bool  `json:"bypass_passcode"`
	ExpiresInHours *int   `json:"expires_in_hours"`
}

func (owner Owner) CreateInvite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req createReviewInviteRequest
	if err := decodeJSONBody(w, r, &req, 16<<10); err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	label, err := publicshare.ValidateDisplayName(req.ReviewerLabel)
	if err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_reviewer_label", err)
		return
	}
	bypassPasscode := true
	if req.BypassPasscode != nil {
		bypassPasscode = *req.BypassPasscode
	}
	now := time.Now().UTC()
	var expiresAt *time.Time
	if req.ExpiresInHours != nil && *req.ExpiresInHours != 0 {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > 365*24 {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expires_in_hours must be between 1 and 8760"))
			return
		}
		t := now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}
	invID, err := publicshare.NewID()
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", err)
		return
	}
	created, err := owner.store.CreateReviewInvite(r.Context(), db.ReviewSnapshotInvite{
		ID:             invID,
		SnapshotID:     id,
		ReviewerLabel:  label,
		BypassPasscode: bypassPasscode,
		ExpiresAt:      expiresAt,
	})
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to create review invite"))
		return
	}
	w.WriteHeader(http.StatusCreated)
	apierr.WriteJSON(w, reviewInviteResponse{Invite: owner.reviewInviteSummary(created, now)})
}

func (owner Owner) ListInvites(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, _, _, err := owner.store.ReviewSnapshotByID(r.Context(), id); errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	} else if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review snapshot"))
		return
	}
	invites, err := owner.store.ListReviewInvites(r.Context(), id)
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to list review invites"))
		return
	}
	apierr.WriteJSON(w, reviewInvitesResponse{Invites: owner.reviewInviteSummaries(invites, time.Now().UTC())})
}

func (owner Owner) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inviteID := r.PathValue("invite_id")
	revoked, err := owner.store.RevokeReviewInvite(r.Context(), id, inviteID)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review invite not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to revoke review invite"))
		return
	}
	apierr.WriteJSON(w, reviewInviteResponse{Invite: owner.reviewInviteSummary(*revoked, time.Now().UTC())})
}
