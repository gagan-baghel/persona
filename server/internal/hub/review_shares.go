package hub

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
	"github.com/nwverse/persona/server/internal/hub/reviewshares"
	"github.com/nwverse/persona/server/internal/shareproof"
)

const (
	publicReviewPrefix = publicshare.Prefix
	reviewPagePrefix   = publicshare.PagePrefix
)

type reviewShareStore interface {
	publicshare.Store
	reviewshares.Store
	ListReviewSnapshotsScoped(ctx context.Context, sourceMachine, sourceSession string, scope db.ReviewSnapshotListScope) ([]db.ReviewSnapshot, error)
}

var _ reviewShareStore = (*db.DB)(nil)

func (h *Hub) reviewStore() reviewShareStore {
	s, _ := h.store.(reviewShareStore)
	return s
}

type reviewRuntimeState struct {
	ingress       shareIngress
	access        publicshare.Access
	inviteKeyOnce sync.Once
	inviteKey     []byte
	digests       reviewshares.Digests
}

// reviewInviteKey derives a persistent 32-byte HMAC key for per-reviewer signed invite links.
func (h *Hub) reviewInviteKey() []byte {
	h.review.inviteKeyOnce.Do(func() {
		if h.cfg != nil && h.cfg.dir != "" {
			if k, err := h.secretBox().Derive("persona review invite v1", 32); err == nil && len(k) == 32 {
				h.review.inviteKey = k
				return
			}
		}
		var seed []byte
		if h.cfg != nil && h.cfg.Token != "" {
			seed = []byte(h.cfg.Token)
		} else {
			seed = make([]byte, 32)
			_, _ = rand.Read(seed)
		}
		if k, err := hkdf.Key(sha256.New, seed, nil, "persona review invite v1", 32); err == nil && len(k) == 32 {
			h.review.inviteKey = k
			return
		}
		k := make([]byte, 32)
		_, _ = rand.Read(k)
		h.review.inviteKey = k
	})
	return h.review.inviteKey
}

func reviewHeaders(w http.ResponseWriter)  { publicshare.Headers(w) }
func reviewNotFound(w http.ResponseWriter) { publicshare.NotFound(w) }
func reviewJSONError(w http.ResponseWriter, status int, code, message string) {
	publicshare.Error(w, status, code, message)
}

func reviewSnapshotStatus(snapshot db.ReviewSnapshot, now time.Time) string {
	return string(publicshare.Status(snapshot, now))
}

func (host reviewHost) PublicURL(rawToken string) string {
	h := host.hub
	if origin := h.sharingOrigin(); origin != "" {
		return origin + reviewPagePrefix + rawToken
	}
	if h.cfg != nil && strings.TrimSpace(h.cfg.PublicURL) != "" {
		return strings.TrimRight(strings.TrimSpace(h.cfg.PublicURL), "/") + reviewPagePrefix + rawToken
	}
	return reviewPagePrefix + rawToken
}

func (h *Hub) reviewPageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/r", func(w http.ResponseWriter, r *http.Request) {
		reviewHeaders(w)
		http.NotFound(w, r)
	})
	mux.HandleFunc("/r/", h.serveReviewSite)
	mux.HandleFunc("/review-assets/", h.serveReviewSite)
	mux.HandleFunc("/public-review/", func(w http.ResponseWriter, r *http.Request) {
		reviewHeaders(w)
		http.NotFound(w, r)
	})
}

func (h *Hub) serveReviewSite(w http.ResponseWriter, r *http.Request) {
	var dir string
	if h.cfg != nil {
		dir = h.cfg.dir
	}
	publicshare.ServeSite(w, r, dir, webDist, func() bool {
		origin, dedicated := h.sharingDispatchTarget()
		return dedicated && origin != "" && publicshare.MatchesOriginHost(r, origin)
	})
}

func (h *Hub) reviewOwnerRoutes(api *http.ServeMux) {
	wrap := func(fn func(reviewshares.Owner, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := principalOf(r.Context())
			if p.Role != roleFull || p.PairHash != "" || p.Extension != "" {
				writeErrCode(w, http.StatusForbidden, "permission_denied", errors.New("full owner credentials required"))
				return
			}
			store := h.reviewStore()
			if store == nil {
				writeErrCode(w, http.StatusServiceUnavailable, "unavailable", errors.New("review store unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			owner := reviewshares.NewOwner(store, reviewHost{h}, &h.review.digests, p.ID)
			fn(owner, w, r.WithContext(ctx))
		}
	}

	api.HandleFunc("POST /api/v1/review-shares", wrap(reviewshares.Owner.Create))
	api.HandleFunc("GET /api/v1/review-shares", wrap(reviewshares.Owner.List))
	api.HandleFunc("GET /api/v1/review-shares/{id}", wrap(reviewshares.Owner.Get))
	api.HandleFunc("GET /api/v1/review-shares/{id}/assets/{asset_id}", wrap(reviewshares.Owner.Asset))
	api.HandleFunc("PATCH /api/v1/review-shares/{id}", wrap(reviewshares.Owner.Update))
	api.HandleFunc("DELETE /api/v1/review-shares/{id}", wrap(reviewshares.Owner.Revoke))
	api.HandleFunc("POST /api/v1/review-shares/{id}/invites", wrap(reviewshares.Owner.CreateInvite))
	api.HandleFunc("GET /api/v1/review-shares/{id}/invites", wrap(reviewshares.Owner.ListInvites))
	api.HandleFunc("DELETE /api/v1/review-shares/{id}/invites/{invite_id}", wrap(reviewshares.Owner.RevokeInvite))
	api.HandleFunc("POST /api/v1/review-shares/{id}/digest", wrap(reviewshares.Owner.FlushDigest))
	api.HandleFunc("POST /api/v1/review-shares/{id}/seen", wrap(reviewshares.Owner.MarkSeen))
	api.HandleFunc("POST /api/v1/review-shares/{id}/comments", wrap(reviewshares.Owner.Comment))
	api.HandleFunc("PATCH /api/v1/review-shares/{id}/comments/{comment_id}/resolution", wrap(reviewshares.Owner.Resolve))
}

type reviewHost struct{ hub *Hub }

func (h *Hub) handlePublicReviewAPI(w http.ResponseWriter, r *http.Request) {
	h.review.access.Serve(w, r, h.reviewStore(), reviewHost{h})
}

func (host reviewHost) Admit(w http.ResponseWriter, r *http.Request, tokenHash string, now time.Time) (string, func(), bool) {
	peer, authenticated := host.hub.sharingPeer(r, now)
	sourceKey := shareSourceKey(peer)
	ipHash := host.hub.review.access.IPHash(sourceKey, host.hub.hubID)
	if authenticated {
		w.Header().Set(shareproof.Acknowledgement, shareproof.Accepted)
	}
	release, admitted := host.hub.review.ingress.enter(sourceKey, tokenHash, now)
	return ipHash, release, admitted
}

func (host reviewHost) InviteKey() []byte { return host.hub.reviewInviteKey() }
func (reviewHost) CheckPasscode(encoded, password string) bool {
	return checkAdminPassword(encoded, password)
}
func (host reviewHost) WakeDigest() { host.hub.review.digests.Wake() }
func (reviewHost) SectionLabel(markdown, sectionKey, storedLabel, quoteText string) string {
	blocks := parseReviewMarkdownBlocks(markdown)
	return resolveCommentSectionLabelFromBlocks(sectionKey, storedLabel, quoteText, blocks, reviewSectionLabels(markdown))
}

func (reviewHost) HashPasscode(password string) (string, error) { return hashAdminPassword(password) }
func (reviewHost) SectionLabels(markdown string) map[string]string {
	return reviewSectionLabels(markdown)
}
func (reviewHost) EnrichComments(comments []db.ReviewComment, markdown string) []db.ReviewComment {
	return enrichCommentsSectionLabels(comments, markdown)
}

func (host reviewHost) BeginDigest(ctx context.Context) (func(), bool) {
	if quiesceHeld(ctx) {
		return func() {}, true
	}
	if !host.hub.quiesce.begin() {
		return nil, false
	}
	return host.hub.quiesce.end, true
}

func (host reviewHost) Notify(request extwire.NotifyRequest) (string, bool, error) {
	request.Body = fitBody(request, "")
	result, err := host.hub.deliverNotify(request, "", "", "")
	return request.Body, result.Sent, err
}

func (host reviewHost) Manager(ctx context.Context, machine, session string) string {
	target := host.hub.defaultOwner(ctx)
	if machine != "" && session != "" {
		if owned := host.hub.sessionOwner(machine, session); owned != "" {
			target = owned
		}
	}
	if target == "" || host.hub.busConnOf(target) == nil {
		return ""
	}
	return target
}

func (host reviewHost) Inbox(ctx context.Context, target string, round assistantwire.InboxRound) error {
	_, err := callAssistant(ctx, host.hub.asstOf(target), assistantwire.InboxCollectedMethod, round)
	return err
}

func (host reviewHost) QuietMessage(ctx context.Context, target, session string, message assistantwire.QuietMessageRequest) {
	payload, err := json.Marshal(message)
	if err != nil {
		return
	}
	_, _ = callAssistant(ctx, host.hub.asstOf(target), assistantwire.HTTPMethod, assistantwire.HTTPRequest{
		Method: http.MethodPost,
		Path:   "/api/v1/assistant/conversations/" + url.PathEscape(session) + "/quiet-messages",
		Header: map[string][]string{
			"Content-Type":           {"application/json"},
			assistantwire.RoleHeader: {roleFull},
		},
		Body: payload,
	})
}

func (host reviewHost) Logf(format string, args ...any) { host.hub.logf(format, args...) }
