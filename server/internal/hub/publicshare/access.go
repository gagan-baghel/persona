// Package publicshare verifies public review capabilities and serves frozen snapshots.
//
//persona:layer application
package publicshare

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/publicpage"
)

const (
	Prefix     = "/api/public/reviews/"
	CookieName = "persona_review_anon"
)

var reviewCSP = "default-src 'none'; script-src 'self'; style-src 'self' " + publicpage.UnavailableStyleHash() + "; connect-src 'self'; img-src 'self'; font-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; worker-src 'none'"

var (
	reviewTokenPattern    = lazyre.New(`^[A-Za-z0-9_-]{22,128}$`)
	reviewAssetIDPattern  = lazyre.New(`^[A-Za-z0-9_-]{8,64}$`)
	reviewInviteIDPattern = lazyre.New(`^[A-Za-z0-9_-]{1,64}$`)
)

func ValidToken(token string) bool { return reviewTokenPattern.MatchString(token) }
func ValidAssetID(id string) bool  { return reviewAssetIDPattern.MatchString(id) }

type Store interface {
	UpdateReviewReviewerName(ctx context.Context, snapshotID, reviewerID, displayName string) (*db.ReviewReviewerIdentity, error)
	CreateReviewComment(ctx context.Context, comment db.ReviewComment) (db.ReviewComment, error)
	ReviewSnapshotByTokenHash(ctx context.Context, tokenHash string) (*db.ReviewSnapshot, error)
	ReviewSnapshotAssetsMeta(ctx context.Context, snapshotID string) ([]db.ReviewSnapshotAsset, error)
	ReviewSnapshotAsset(ctx context.Context, snapshotID, assetID string) (*db.ReviewSnapshotAsset, error)
	ReviewReviewerByCookieHash(ctx context.Context, cookieHash string) (*db.ReviewReviewerIdentity, error)
	CreateReviewReviewer(ctx context.Context, id, cookieHash string) (*db.ReviewReviewerIdentity, error)
	IsReviewUnlocked(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) (bool, error)
	RecordReviewUnlock(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int, inviteID string) error
	ReviewComments(ctx context.Context, snapshotID, viewerReviewerID string) ([]db.ReviewComment, error)
	ReviewInviteByID(ctx context.Context, snapshotID, inviteID string) (*db.ReviewSnapshotInvite, error)
	MarkReviewInviteUsed(ctx context.Context, inviteID string, at time.Time) error
}

type Gateway interface {
	Admit(w http.ResponseWriter, r *http.Request, tokenHash string, now time.Time) (ipHash string, release func(), admitted bool)
	InviteKey() []byte
	CheckPasscode(encoded, password string) bool
	SectionLabel(markdown, sectionKey, storedLabel, quoteText string) string
	WakeDigest()
}

func reviewInviteMAC(key []byte, snapshotID, inviteID, reviewerLabel string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("persona-review-invite/v1\n"))
	mac.Write([]byte(snapshotID))
	mac.Write([]byte("\n"))
	mac.Write([]byte(inviteID))
	mac.Write([]byte("\n"))
	mac.Write([]byte(reviewerLabel))
	return mac.Sum(nil)
}

func SignInvite(key []byte, snapshotID, inviteID, reviewerLabel string) string {
	sig := base64.RawURLEncoding.EncodeToString(reviewInviteMAC(key, snapshotID, inviteID, reviewerLabel))
	return inviteID + "." + sig
}

func Headers(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, noarchive, nofollow")
	w.Header().Set("Content-Security-Policy", reviewCSP)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
}

func Error(w http.ResponseWriter, status int, code, msg string) {
	Headers(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "error": msg})
}

func NotFound(w http.ResponseWriter) {
	Error(w, http.StatusNotFound, "not_found", "Review snapshot not found")
}

func NewToken() (raw, hash, preview string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b[:])
	hash = reviewTokenHash(raw)
	preview = raw[:4] + "…" + raw[len(raw)-4:]
	return raw, hash, preview, nil
}

func reviewTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func Status(snapshot db.ReviewSnapshot, now time.Time) assistantwire.ReviewShareStatus {
	if snapshot.RevokedAt != nil {
		return assistantwire.ReviewShareStatusRevoked
	}
	if snapshot.ExpiresAt != nil && !now.Before(*snapshot.ExpiresAt) {
		return assistantwire.ReviewShareStatusExpired
	}
	if snapshot.Locked {
		return assistantwire.ReviewShareStatusLocked
	}
	return assistantwire.ReviewShareStatusActive
}

func (access *Access) Serve(w http.ResponseWriter, r *http.Request, store Store, gateway Gateway) {
	Headers(w)
	if r.URL.RawPath != "" {
		NotFound(w)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok || rest == "" {
		NotFound(w)
		return
	}
	token, tail, hasTail := strings.Cut(rest, "/")
	wellFormed := ValidToken(token)
	tokenHash := ""
	if wellFormed {
		tokenHash = reviewTokenHash(token)
	}
	now := time.Now().UTC()
	ipHash, release, admitted := gateway.Admit(w, r, tokenHash, now)
	if !admitted {
		w.Header().Set("Retry-After", "15")
		Error(w, http.StatusTooManyRequests, "rate_limited", "Too many requests; please retry shortly")
		return
	}
	defer release()

	if !wellFormed {
		NotFound(w)
		return
	}
	if store == nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Review service is temporarily unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	r = r.WithContext(ctx)

	snap, err := store.ReviewSnapshotByTokenHash(ctx, tokenHash)
	if errors.Is(err, db.ErrReviewNotFound) {
		NotFound(w)
		return
	}
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Review service is temporarily unavailable")
		return
	}
	switch Status(*snap, now) {
	case assistantwire.ReviewShareStatusRevoked:
		Error(w, http.StatusGone, "revoked", "This review link has been revoked")
		return
	case assistantwire.ReviewShareStatusExpired:
		Error(w, http.StatusGone, "expired", "This review link has expired")
		return
	}

	var inv *db.ReviewSnapshotInvite
	if rawInv := extractReviewInviteParam(r); rawInv != "" {
		verified, errCode, errMsg, status := verifyReviewInvite(ctx, store, gateway, snap.ID, rawInv, now)
		if errCode != "" {
			Error(w, status, errCode, errMsg)
			return
		}
		inv = verified
		_ = store.MarkReviewInviteUsed(ctx, inv.ID, now)
	}

	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if !hasTail {
			serveSnapshot(w, r, store, snap, inv, now)
		} else if assetID, ok := strings.CutPrefix(tail, "assets/"); ok && ValidAssetID(assetID) {
			serveAsset(w, r, store, snap, inv, assetID)
		} else {
			NotFound(w)
		}
		return
	}
	if r.Method != http.MethodPost || (tail != "unlock" && tail != "profile" && tail != "comments") {
		NotFound(w)
		return
	}
	reviewer, err := ensureReviewerIdentity(w, r, store)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	if tail == "unlock" {
		access.unlock(w, r, store, gateway, snap, reviewer, ipHash, now)
		return
	}
	unlocked, err := unlockedFor(ctx, store, snap, reviewer, inv, false)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify review unlock")
		return
	}
	if !unlocked {
		Error(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
		return
	}
	if tail == "profile" {
		profile(w, r, store, snap, reviewer, inv)
	} else if snap.Locked {
		Error(w, http.StatusLocked, "locked", "Comments are locked for this review")
	} else {
		access.comment(w, r, store, gateway, snap, reviewer, inv, ipHash, now)
	}
}

func extractReviewInviteParam(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Review-Invite")); v != "" {
		return v
	}
	return strings.TrimSpace(r.URL.Query().Get("inv"))
}

func verifyReviewInvite(ctx context.Context, store Store, gateway Gateway, snapshotID, rawInv string, now time.Time) (*db.ReviewSnapshotInvite, string, string, int) {
	if len(rawInv) > 256 {
		return nil, "invalid_invite", "Invalid review invite", http.StatusForbidden
	}
	inviteID, sigB64, ok := strings.Cut(rawInv, ".")
	if !ok || !reviewInviteIDPattern.MatchString(inviteID) || sigB64 == "" || strings.Contains(sigB64, ".") {
		return nil, "invalid_invite", "Invalid review invite", http.StatusForbidden
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(gotSig) != sha256.Size {
		return nil, "invalid_invite", "Invalid review invite", http.StatusForbidden
	}
	inv, err := store.ReviewInviteByID(ctx, snapshotID, inviteID)
	if errors.Is(err, db.ErrReviewNotFound) {
		return nil, "invalid_invite", "Invalid review invite", http.StatusForbidden
	}
	if err != nil {
		return nil, "unavailable", "Review service is temporarily unavailable", http.StatusServiceUnavailable
	}
	wantSig := reviewInviteMAC(gateway.InviteKey(), snapshotID, inv.ID, inv.ReviewerLabel)
	if !hmac.Equal(gotSig, wantSig) {
		return nil, "invalid_invite", "Invalid review invite", http.StatusForbidden
	}
	if inv.RevokedAt != nil {
		return nil, "invite_revoked", "This review invite has been revoked", http.StatusForbidden
	}
	if inv.ExpiresAt != nil && !now.Before(*inv.ExpiresAt) {
		return nil, "invite_expired", "This review invite has expired", http.StatusForbidden
	}
	return inv, "", "", 0
}
