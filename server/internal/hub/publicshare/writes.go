package publicshare

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	MaxCommentLen          = 4000
	reviewMaxNameLen       = 40
	reviewMaxQuoteLen      = 1000
	reviewMaxQuoteAffixLen = 256
)

var sectionKeyPattern = lazyre.New(`^[A-Za-z0-9._:-]{1,128}$`)

func ValidSectionKey(key string) bool { return sectionKeyPattern.MatchString(key) }

func ValidateDisplayName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("display name cannot contain control characters")
		}
	}
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > reviewMaxNameLen {
		return "", errors.New("display name must be 1..40 characters")
	}
	return trimmed, nil
}

func decodePublicJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		Error(w, http.StatusBadRequest, "invalid_request", "JSON content-type required")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		Error(w, http.StatusBadRequest, "invalid_request", "Invalid request JSON")
		return false
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		Error(w, http.StatusBadRequest, "invalid_request", "Invalid request JSON")
		return false
	}
	return true
}

func (access *Access) unlock(w http.ResponseWriter, r *http.Request, store Store, gateway Gateway, snap *db.ReviewSnapshot, reviewer *db.ReviewReviewerIdentity, ipHash string, now time.Time) {
	var req struct {
		Passcode string `json:"passcode"`
	}
	if !decodePublicJSON(w, r, &req, 4<<10) {
		return
	}
	if !snap.HasPasscode {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"unlocked": true})
		return
	}
	// Strict brute-force limit per (ip_hash, snapshot_id) and per ip_hash.
	if !access.unlockLimit.allow("unlock:"+ipHash+":"+snap.ID, 1.0/30.0, 5, now) ||
		!access.unlockLimit.allow("unlock-ip:"+ipHash, 1.0/10.0, 15, now) {
		w.Header().Set("Retry-After", "30")
		Error(w, http.StatusTooManyRequests, "rate_limited", "Too many unlock attempts; please wait before retrying")
		return
	}
	if !gateway.CheckPasscode(snap.PasscodeHash, req.Passcode) {
		Error(w, http.StatusForbidden, "invalid_passcode", "Incorrect passcode")
		return
	}
	if err := store.RecordReviewUnlock(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion, ""); err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to save unlock state")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"unlocked": true})
}

func profile(w http.ResponseWriter, r *http.Request, store Store, snap *db.ReviewSnapshot, reviewer *db.ReviewReviewerIdentity, inv *db.ReviewSnapshotInvite) {
	var req struct {
		DisplayName string `json:"display_name"`
	}
	if !decodePublicJSON(w, r, &req, 4<<10) {
		return
	}
	name, err := ValidateDisplayName(req.DisplayName)
	if err != nil {
		Error(w, http.StatusBadRequest, "invalid_display_name", err.Error())
		return
	}
	updated, err := store.UpdateReviewReviewerName(r.Context(), snap.ID, reviewer.ID, name)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to update display name")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"viewer": Viewer(updated.DisplayName, inv),
	})
}

func (access *Access) comment(w http.ResponseWriter, r *http.Request, store Store, gateway Gateway, snap *db.ReviewSnapshot, reviewer *db.ReviewReviewerIdentity, inv *db.ReviewSnapshotInvite, ipHash string, now time.Time) {
	var req struct {
		SectionKey  string  `json:"section_key"`
		ParentID    *string `json:"parent_id"`
		Body        string  `json:"body"`
		DisplayName string  `json:"display_name"`
		QuoteText   string  `json:"quote_text"`
		QuotePrefix string  `json:"quote_prefix"`
		QuoteSuffix string  `json:"quote_suffix"`
		QuoteStart  *int    `json:"quote_start"`
		QuoteEnd    *int    `json:"quote_end"`
	}
	if !decodePublicJSON(w, r, &req, 16<<10) {
		return
	}
	sectionKey := strings.TrimSpace(req.SectionKey)
	if !ValidSectionKey(sectionKey) {
		Error(w, http.StatusBadRequest, "invalid_section", "Invalid section anchor")
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || utf8.RuneCountInString(body) > MaxCommentLen || !utf8.ValidString(body) {
		Error(w, http.StatusBadRequest, "invalid_comment", "Comment must be 1..4000 characters")
		return
	}
	quoteText := strings.TrimSpace(req.QuoteText)
	if !utf8.ValidString(quoteText) || utf8.RuneCountInString(quoteText) > reviewMaxQuoteLen {
		Error(w, http.StatusBadRequest, "invalid_quote", "Quoted text must be valid UTF-8 up to 1000 characters")
		return
	}
	if !utf8.ValidString(req.QuotePrefix) || utf8.RuneCountInString(req.QuotePrefix) > reviewMaxQuoteAffixLen ||
		!utf8.ValidString(req.QuoteSuffix) || utf8.RuneCountInString(req.QuoteSuffix) > reviewMaxQuoteAffixLen {
		Error(w, http.StatusBadRequest, "invalid_quote", "Quote context must be valid UTF-8 up to 256 characters")
		return
	}
	var quoteStart, quoteEnd *int
	if req.QuoteStart != nil || req.QuoteEnd != nil {
		if req.QuoteStart == nil || req.QuoteEnd == nil || *req.QuoteStart < 0 || *req.QuoteEnd <= *req.QuoteStart || *req.QuoteEnd > math.MaxInt32 {
			Error(w, http.StatusBadRequest, "invalid_quote", "quote_start and quote_end must be non-negative 32-bit integers with quote_end > quote_start")
			return
		}
		qs, qe := *req.QuoteStart, *req.QuoteEnd
		quoteStart, quoteEnd = &qs, &qe
	}
	authorName := reviewer.DisplayName
	desiredName := req.DisplayName
	if strings.TrimSpace(desiredName) == "" && authorName == "" && inv != nil {
		desiredName = inv.ReviewerLabel
	}
	if strings.TrimSpace(desiredName) != "" {
		name, err := ValidateDisplayName(desiredName)
		if err != nil {
			Error(w, http.StatusBadRequest, "invalid_display_name", err.Error())
			return
		}
		if name != reviewer.DisplayName {
			updated, err := store.UpdateReviewReviewerName(r.Context(), snap.ID, reviewer.ID, name)
			if err != nil {
				Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to save display name")
				return
			}
			reviewer = updated
		}
		authorName = reviewer.DisplayName
	}
	if authorName == "" {
		Error(w, http.StatusBadRequest, "display_name_required", "Please enter a display name before commenting")
		return
	}
	if !access.writeLimit.allow("comment-ip:"+ipHash, 1.0/3.0, 10, now) ||
		!access.writeLimit.allow("comment-rev:"+reviewer.ID+":"+snap.ID, 1.0/2.0, 8, now) {
		w.Header().Set("Retry-After", "5")
		Error(w, http.StatusTooManyRequests, "rate_limited", "Commenting too fast; please wait a moment")
		return
	}
	var parentID *string
	if req.ParentID != nil && strings.TrimSpace(*req.ParentID) != "" {
		p := strings.TrimSpace(*req.ParentID)
		parentID = &p
	}
	cid, err := NewID()
	if err != nil {
		Error(w, http.StatusInternalServerError, "internal", "Failed to allocate comment ID")
		return
	}
	var inviteID, inviteLabel string
	if inv != nil {
		inviteID = inv.ID
		inviteLabel = inv.ReviewerLabel
	}
	sectionLabel := gateway.SectionLabel(snap.Markdown, sectionKey, "", quoteText)
	created, err := store.CreateReviewComment(r.Context(), db.ReviewComment{
		ID:           cid,
		SnapshotID:   snap.ID,
		ReviewerID:   reviewer.ID,
		ParentID:     parentID,
		SectionKey:   sectionKey,
		SectionLabel: sectionLabel,
		AuthorName:   authorName,
		AuthorRole:   "reviewer",
		Visibility:   "public",
		QuoteText:    quoteText,
		QuotePrefix:  req.QuotePrefix,
		QuoteSuffix:  req.QuoteSuffix,
		QuoteStart:   quoteStart,
		QuoteEnd:     quoteEnd,
		InviteID:     inviteID,
		InviteLabel:  inviteLabel,
		Body:         body,
		IPHash:       ipHash,
	})
	if errors.Is(err, db.ErrReviewCommentParent) {
		Error(w, http.StatusBadRequest, "invalid_parent", "Parent comment not found")
		return
	}
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to save comment")
		return
	}
	gateway.WakeDigest()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"comment": created,
		"viewer":  Viewer(authorName, inv),
	})
}
