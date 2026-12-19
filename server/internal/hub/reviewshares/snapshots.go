// Package reviewshares manages authenticated review snapshots and delivers comment digests.
//
//persona:layer application
package reviewshares

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
)

const (
	reviewMaxBodyBytes   = 24 << 20
	reviewMaxMarkdown    = 4 << 20
	reviewMaxAssets      = 32
	reviewMaxAssetBytes  = 8 << 20
	reviewMaxTotalAssets = 16 << 20
	reviewMaxTitleLen    = 200
	reviewMaxPasscodeLen = 128
	reviewMinPasscodeLen = 4
)

type Store interface {
	DigestStore
	ReviewSnapshotAsset(ctx context.Context, snapshotID, assetID string) (*db.ReviewSnapshotAsset, error)
	CreateReviewSnapshot(ctx context.Context, snap db.ReviewSnapshot, assets []db.ReviewSnapshotAsset) (db.ReviewSnapshot, error)
	ListReviewSnapshots(ctx context.Context, sourceMachine, sourceSession string) ([]db.ReviewSnapshot, error)
	ReviewSnapshotByID(ctx context.Context, id string) (*db.ReviewSnapshot, []db.ReviewSnapshotAsset, []db.ReviewComment, error)
	UpdateReviewSnapshot(ctx context.Context, id string, upd db.ReviewSnapshotUpdate) (*db.ReviewSnapshot, error)
	RevokeReviewSnapshot(ctx context.Context, id string) (*db.ReviewSnapshot, error)
	CreateReviewComment(ctx context.Context, c db.ReviewComment) (db.ReviewComment, error)
	CreateReviewInvite(ctx context.Context, inv db.ReviewSnapshotInvite) (db.ReviewSnapshotInvite, error)
	ListReviewInvites(ctx context.Context, snapshotID string) ([]db.ReviewSnapshotInvite, error)
	RevokeReviewInvite(ctx context.Context, snapshotID, inviteID string) (*db.ReviewSnapshotInvite, error)
	MarkReviewSnapshotSeen(ctx context.Context, id string, at time.Time) (*db.ReviewSnapshot, error)
	UpdateReviewCommentResolution(ctx context.Context, snapshotID, commentID string, upd db.ReviewCommentResolutionUpdate) (*db.ReviewComment, *db.ReviewCommentEvent, error)
	ReviewCommentEvents(ctx context.Context, snapshotID string) ([]db.ReviewCommentEvent, error)
}

type Host interface {
	Delivery
	HashPasscode(string) (string, error)
	PublicURL(token string) string
	InviteKey() []byte
	SectionLabels(markdown string) map[string]string
	SectionLabel(markdown, sectionKey, storedLabel, quoteText string) string
}

type Owner struct {
	store        Store
	host         Host
	digests      *Digests
	credentialID string
}

func NewOwner(store Store, host Host, digests *Digests, credentialID string) Owner {
	return Owner{store: store, host: host, digests: digests, credentialID: credentialID}
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, value any, limit int64) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(value)
}

type createReviewAssetInput struct {
	OriginalRef string `json:"original_ref"`
	Filename    string `json:"filename"`
	MimeType    string `json:"mime_type"`
	DataBase64  string `json:"data_base64"`
}

type createReviewShareRequest struct {
	Title                string                   `json:"title"`
	Markdown             string                   `json:"markdown"`
	SourceMachine        string                   `json:"source_machine"`
	SourceSession        string                   `json:"source_session"`
	SourceItemID         string                   `json:"source_item_id"`
	SupersedesSnapshotID string                   `json:"supersedes_snapshot_id"`
	Passcode             string                   `json:"passcode"`
	ExpiresInHours       *int                     `json:"expires_in_hours"`
	ExpiresAt            *time.Time               `json:"expires_at"`
	Confirmed            bool                     `json:"confirmed"`
	Assets               []createReviewAssetInput `json:"assets"`
}

func (owner Owner) Create(w http.ResponseWriter, r *http.Request) {
	var req createReviewShareRequest
	if err := decodeJSONBody(w, r, &req, reviewMaxBodyBytes); err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	if !req.Confirmed {
		apierr.WriteCode(w, http.StatusBadRequest, "confirmation_required", errors.New("explicit confirmation is required before publishing"))
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > reviewMaxTitleLen {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_title", errors.New("title must be 1..200 characters"))
		return
	}
	if strings.TrimSpace(req.Markdown) == "" || len(req.Markdown) > reviewMaxMarkdown || !utf8.ValidString(req.Markdown) {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_markdown", errors.New("markdown must be valid UTF-8 up to 4 MiB"))
		return
	}
	if len(req.Assets) > reviewMaxAssets {
		apierr.WriteCode(w, http.StatusBadRequest, "asset_limit", errors.New("too many assets"))
		return
	}
	var passcodeHash string
	passcodeVersion := 0
	if req.Passcode != "" {
		if err := validateReviewPasscode(req.Passcode); err != nil {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_passcode", err)
			return
		}
		var err error
		passcodeHash, err = owner.host.HashPasscode(req.Passcode)
		if err != nil {
			apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to hash passcode"))
			return
		}
		passcodeVersion = 1
	}
	var expiresAt *time.Time
	now := time.Now().UTC()
	if req.ExpiresAt != nil {
		t := req.ExpiresAt.UTC()
		if !t.After(now) || t.After(now.Add(365*24*time.Hour)) {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expiry must be between now and 365 days"))
			return
		}
		expiresAt = &t
	} else if req.ExpiresInHours != nil && *req.ExpiresInHours != 0 {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > 365*24 {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expires_in_hours must be between 1 and 8760"))
			return
		}
		t := now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}

	assets := make([]db.ReviewSnapshotAsset, 0, len(req.Assets))
	totalAssetBytes := 0
	for _, in := range req.Assets {
		ref := strings.TrimSpace(in.OriginalRef)
		if ref == "" || len(ref) > 1024 {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_asset", errors.New("asset original_ref is required"))
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.DataBase64))
		if err != nil {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_asset", errors.New("invalid base64 asset data"))
			return
		}
		if len(decoded) == 0 || len(decoded) > reviewMaxAssetBytes {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_asset", errors.New("asset size out of bounds"))
			return
		}
		mimeType, cleanData, err := publicshare.ValidateAsset(in.MimeType, decoded)
		if err != nil {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_asset", err)
			return
		}
		totalAssetBytes += len(cleanData)
		if totalAssetBytes > reviewMaxTotalAssets {
			apierr.WriteCode(w, http.StatusBadRequest, "asset_limit", errors.New("total asset size exceeds 16 MiB"))
			return
		}
		aid, err := publicshare.NewID()
		if err != nil {
			apierr.WriteCode(w, http.StatusInternalServerError, "internal", err)
			return
		}
		sum := sha256.Sum256(cleanData)
		assets = append(assets, db.ReviewSnapshotAsset{
			ID:          aid,
			OriginalRef: ref,
			Filename:    publicshare.SanitizeAssetFilename(in.Filename, ref),
			MimeType:    mimeType,
			SizeBytes:   len(cleanData),
			SHA256:      hex.EncodeToString(sum[:]),
			Data:        cleanData,
		})
	}

	snapID, err := publicshare.NewID()
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", err)
		return
	}
	rawTok, tokHash, tokPreview, err := publicshare.NewToken()
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", err)
		return
	}
	ownerCred := owner.credentialID
	if ownerCred == "" {
		ownerCred = "master"
	}
	supersedesID := strings.TrimSpace(req.SupersedesSnapshotID)
	if supersedesID != "" {
		if _, _, _, err := owner.store.ReviewSnapshotByID(r.Context(), supersedesID); errors.Is(err, db.ErrReviewNotFound) {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_supersedes", errors.New("superseded snapshot not found"))
			return
		} else if err != nil {
			apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to verify superseded snapshot"))
			return
		}
	}
	created, err := owner.store.CreateReviewSnapshot(r.Context(), db.ReviewSnapshot{
		ID:                   snapID,
		TokenHash:            tokHash,
		TokenPreview:         tokPreview,
		Title:                title,
		Markdown:             req.Markdown,
		SourceMachine:        strings.TrimSpace(req.SourceMachine),
		SourceSession:        strings.TrimSpace(req.SourceSession),
		SourceItemID:         strings.TrimSpace(req.SourceItemID),
		SupersedesSnapshotID: supersedesID,
		OwnerCredentialID:    ownerCred,
		PasscodeHash:         passcodeHash,
		PasscodeVersion:      passcodeVersion,
		Locked:               false,
		ExpiresAt:            expiresAt,
	}, assets)
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to save review snapshot"))
		return
	}
	w.WriteHeader(http.StatusCreated)
	apierr.WriteJSON(w, reviewCreateResponse{
		Review:    reviewOwnerSummary(created, now),
		PublicURL: owner.host.PublicURL(rawTok),
	})
}

type reviewOwnerSummaryPayload struct {
	ID                   string     `json:"id"`
	TokenPreview         string     `json:"token_preview"`
	Title                string     `json:"title"`
	Markdown             *string    `json:"markdown,omitempty"`
	SourceMachine        string     `json:"source_machine"`
	SourceSession        string     `json:"source_session"`
	SourceItemID         string     `json:"source_item_id"`
	SupersedesSnapshotID string     `json:"supersedes_snapshot_id"`
	HasPasscode          bool       `json:"has_passcode"`
	Locked               bool       `json:"locked"`
	Status               string     `json:"status"`
	ExpiresAt            *time.Time `json:"expires_at"`
	RevokedAt            *time.Time `json:"revoked_at"`
	OwnerSeenAt          *time.Time `json:"owner_seen_at"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	CommentCount         int        `json:"comment_count"`
	UnreadCommentCount   int        `json:"unread_comment_count"`
	OpenCommentCount     int        `json:"open_comment_count"`
	ResolvedCommentCount int        `json:"resolved_comment_count"`
	AssetCount           int        `json:"asset_count"`
}

type reviewCreateResponse struct {
	Review    reviewOwnerSummaryPayload `json:"review"`
	PublicURL string                    `json:"public_url"`
}

type reviewListResponse struct {
	Reviews []reviewOwnerSummaryPayload `json:"reviews"`
}

type reviewGetResponse struct {
	Review        reviewOwnerSummaryPayload    `json:"review"`
	Assets        []db.ReviewSnapshotAsset     `json:"assets"`
	Comments      []db.ReviewComment           `json:"comments"`
	Events        []db.ReviewCommentEvent      `json:"events"`
	Invites       []reviewInviteSummaryPayload `json:"invites"`
	SectionTitles map[string]string            `json:"section_titles"`
}

type reviewMutationResponse struct {
	Review reviewOwnerSummaryPayload `json:"review"`
}

func reviewOwnerSummary(s db.ReviewSnapshot, now time.Time) reviewOwnerSummaryPayload {
	return reviewOwnerSummaryPayload{
		ID:                   s.ID,
		TokenPreview:         s.TokenPreview,
		Title:                s.Title,
		SourceMachine:        s.SourceMachine,
		SourceSession:        s.SourceSession,
		SourceItemID:         s.SourceItemID,
		SupersedesSnapshotID: s.SupersedesSnapshotID,
		HasPasscode:          s.HasPasscode,
		Locked:               s.Locked,
		Status:               string(publicshare.Status(s, now)),
		ExpiresAt:            s.ExpiresAt,
		RevokedAt:            s.RevokedAt,
		OwnerSeenAt:          s.OwnerSeenAt,
		CreatedAt:            s.CreatedAt,
		UpdatedAt:            s.UpdatedAt,
		CommentCount:         s.CommentCount,
		UnreadCommentCount:   s.UnreadCommentCount,
		OpenCommentCount:     s.OpenCommentCount,
		ResolvedCommentCount: s.ResolvedCommentCount,
		AssetCount:           s.AssetCount,
	}
}

func (owner Owner) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := owner.store.ListReviewSnapshots(r.Context(), strings.TrimSpace(q.Get("source_machine")), strings.TrimSpace(q.Get("source_session")))
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to list review snapshots"))
		return
	}
	now := time.Now().UTC()
	out := make([]reviewOwnerSummaryPayload, 0, len(list))
	for _, s := range list {
		out = append(out, reviewOwnerSummary(s, now))
	}
	apierr.WriteJSON(w, reviewListResponse{Reviews: out})
}

func (owner Owner) Get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, assets, comments, err := owner.store.ReviewSnapshotByID(r.Context(), id)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review snapshot"))
		return
	}
	invites, err := owner.store.ListReviewInvites(r.Context(), id)
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review invites"))
		return
	}
	events, err := owner.store.ReviewCommentEvents(r.Context(), id)
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review comment events"))
		return
	}
	now := time.Now().UTC()
	detail := reviewOwnerSummary(*snap, now)
	md := snap.Markdown
	detail.Markdown = &md
	apierr.WriteJSON(w, reviewGetResponse{
		Review:        detail,
		Assets:        assets,
		Comments:      owner.host.EnrichComments(comments, snap.Markdown),
		Events:        events,
		Invites:       owner.reviewInviteSummaries(invites, now),
		SectionTitles: owner.host.SectionLabels(snap.Markdown),
	})
}

func (owner Owner) Asset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	assetID := r.PathValue("asset_id")
	if !publicshare.ValidAssetID(assetID) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review asset not found"))
		return
	}
	asset, err := owner.store.ReviewSnapshotAsset(r.Context(), id, assetID)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review asset not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review asset"))
		return
	}
	if !publicshare.WriteAsset(w, r, asset) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review asset not found"))
	}
}

func (owner Owner) MarkSeen(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	now := time.Now().UTC()
	updated, err := owner.store.MarkReviewSnapshotSeen(r.Context(), id, now)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to mark review seen"))
		return
	}
	apierr.WriteJSON(w, reviewMutationResponse{Review: reviewOwnerSummary(*updated, now)})
}

type patchReviewShareRequest struct {
	Title          *string    `json:"title"`
	Locked         *bool      `json:"locked"`
	Passcode       *string    `json:"passcode"`
	ClearPasscode  bool       `json:"clear_passcode"`
	ExpiresInHours *int       `json:"expires_in_hours"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ClearExpiry    bool       `json:"clear_expiry"`
}

func (owner Owner) Update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req patchReviewShareRequest
	if err := decodeJSONBody(w, r, &req, 32<<10); err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	var upd db.ReviewSnapshotUpdate
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" || utf8.RuneCountInString(t) > reviewMaxTitleLen {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_title", errors.New("title must be 1..200 characters"))
			return
		}
		upd.Title = &t
	}
	upd.Locked = req.Locked
	if req.ClearPasscode {
		empty := ""
		upd.PasscodeHash = &empty
		upd.BumpPasscode = true
	} else if req.Passcode != nil && *req.Passcode != "" {
		if err := validateReviewPasscode(*req.Passcode); err != nil {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_passcode", err)
			return
		}
		hVal, err := owner.host.HashPasscode(*req.Passcode)
		if err != nil {
			apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to hash passcode"))
			return
		}
		upd.PasscodeHash = &hVal
		upd.BumpPasscode = true
	}
	now := time.Now().UTC()
	if req.ClearExpiry {
		upd.ClearExpiry = true
	} else if req.ExpiresAt != nil {
		t := req.ExpiresAt.UTC()
		if !t.After(now) || t.After(now.Add(365*24*time.Hour)) {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expiry must be between now and 365 days"))
			return
		}
		upd.ExpiresAt = &t
	} else if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > 365*24 {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expires_in_hours must be between 1 and 8760"))
			return
		}
		t := now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		upd.ExpiresAt = &t
	}

	updated, err := owner.store.UpdateReviewSnapshot(r.Context(), id, upd)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to update review snapshot"))
		return
	}
	apierr.WriteJSON(w, reviewMutationResponse{Review: reviewOwnerSummary(*updated, now)})
}

func (owner Owner) Revoke(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	revoked, err := owner.store.RevokeReviewSnapshot(r.Context(), id)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to revoke review snapshot"))
		return
	}
	apierr.WriteJSON(w, reviewMutationResponse{Review: reviewOwnerSummary(*revoked, time.Now().UTC())})
}

func validateReviewPasscode(raw string) error {
	if len(raw) < reviewMinPasscodeLen || len(raw) > reviewMaxPasscodeLen {
		return fmt.Errorf("passcode must be %d..%d bytes", reviewMinPasscodeLen, reviewMaxPasscodeLen)
	}
	if strings.TrimSpace(raw) == "" {
		return errors.New("passcode cannot be blank")
	}
	return nil
}
