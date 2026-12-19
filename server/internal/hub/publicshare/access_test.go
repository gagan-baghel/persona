package publicshare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type readerGateway struct {
	Gateway
	deny bool
}

func (gateway readerGateway) Admit(_ http.ResponseWriter, _ *http.Request, _ string, _ time.Time) (string, func(), bool) {
	return "peer", func() {}, !gateway.deny
}

func (readerGateway) InviteKey() []byte { return []byte("fixture signing key") }

func request(store Store, method, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	new(Access).Serve(recorder, httptest.NewRequest(method, path, nil), store, readerGateway{})
	return recorder
}

func requireDenial(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var payload map[string]string
	if response.Code != status || json.Unmarshal(response.Body.Bytes(), &payload) != nil || len(payload) != 2 || payload["code"] != code || payload["error"] == "" {
		t.Fatalf("want %d %s, got %d %s", status, code, response.Code, response.Body)
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unsafe denial headers: %v", response.Header())
	}
}

func TestAdmissionBeforeLookup(t *testing.T) {
	path := "/api/public/reviews/" + strings.Repeat("a", 43)
	for _, target := range []string{"/api/public/reviews/", "/api/public/reviews/invalid", path + "%2Fassets%2Fimage001"} {
		requireDenial(t, request(nil, http.MethodGet, target), 404, "not_found")
	}
	requireDenial(t, request(nil, http.MethodGet, path), 503, "unavailable")
	for _, target := range []string{path, "/api/public/reviews/invalid"} {
		response := httptest.NewRecorder()
		new(Access).Serve(response, httptest.NewRequest(http.MethodGet, target, nil), nil, readerGateway{deny: true})
		requireDenial(t, response, 429, "rate_limited")
		if response.Header().Get("Retry-After") != "15" {
			t.Fatal("missing ingress retry delay")
		}
	}
}

func TestStoredExternalLinkCompatibility(t *testing.T) {
	store := openStore(t)
	for _, length := range []int{22, 43, 128} {
		token := rand.Text()[:20] + strings.Repeat("a", length-22) + "_-"
		digest := sha256.Sum256([]byte(token))
		stored := hex.EncodeToString(digest[:])
		snapshot := db.ReviewSnapshot{
			ID: stored[:32], Title: "Original", Markdown: "Original snapshot",
			TokenHash: stored, TokenPreview: token[:4] + "…" + token[length-4:],
		}
		if _, err := store.CreateReviewSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
		target := "/api/public/reviews/" + token
		response := request(store, http.MethodGet, target)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"markdown":"Original snapshot"`) {
			t.Fatalf("length %d: %d %s", length, response.Code, response.Body)
		}
		if _, err := store.RevokeReviewSnapshot(t.Context(), snapshot.ID); err != nil {
			t.Fatal(err)
		}
		requireDenial(t, request(store, http.MethodGet, target), http.StatusGone, "revoked")
		requireDenial(t, request(store, http.MethodPost, target+"/comments"), http.StatusGone, "revoked")
	}
}

func TestLegacyInviteSignature(t *testing.T) {
	got := SignInvite(readerGateway{}.InviteKey(), "legacy-snapshot", "legacy_invite", "Reviewer")
	if got != "legacy_invite.t4ap5Y3lSqgb08WUDgOeqLLZ4I1db_kHEW3y2Kbasp4" {
		t.Fatalf("changed existing invite format: %q", got)
	}
}

func openStore(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	store, err := db.Open(t.Context(), dsn, db.HubSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

func publish(t *testing.T, store *db.DB, snapshot db.ReviewSnapshot, assets ...db.ReviewSnapshotAsset) (string, string) {
	t.Helper()
	token, hash, preview, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token))
	if len(token) != 43 || hash != hex.EncodeToString(digest[:]) || preview != token[:4]+"…"+token[39:] {
		t.Fatal("incompatible capability or stored digest")
	}
	snapshot.ID, snapshot.TokenHash, snapshot.TokenPreview = hash[:32], hash, preview
	if _, err := store.CreateReviewSnapshot(t.Context(), snapshot, assets); err != nil {
		t.Fatal(err)
	}
	return snapshot.ID, "/api/public/reviews/" + token
}

type unavailableComments struct{ Store }

func (unavailableComments) ReviewComments(context.Context, string, string) ([]db.ReviewComment, error) {
	return nil, context.DeadlineExceeded
}

func TestFrozenReviewAndPrivateData(t *testing.T) {
	store := openStore(t)
	data := []byte("frozen bytes")
	digest := sha256.Sum256(data)
	asset := db.ReviewSnapshotAsset{ID: "image001", Filename: "image.png", OriginalRef: "./image.png", MimeType: "image/png", Data: data, SizeBytes: len(data), SHA256: hex.EncodeToString(digest[:])}
	snapshot := db.ReviewSnapshot{Title: "First", Markdown: "frozen markdown", SourceSession: "private-session", OwnerCredentialID: "private-owner"}
	id, path := publish(t, store, snapshot, asset)
	for _, visibility := range []string{"public", "internal"} {
		_, err := store.CreateReviewComment(t.Context(), db.ReviewComment{
			ID: id + visibility, SnapshotID: id, SectionKey: "title", AuthorRole: "owner",
			AuthorName: "Owner", Visibility: visibility, Body: visibility + " feedback",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	data[0] = 'X'
	snapshot.Markdown, snapshot.SupersedesSnapshotID = "replacement content", id
	_, replacement := publish(t, store, snapshot)
	requireDenial(t, request(store, http.MethodGet, replacement+"/assets/image001"), 404, "not_found")
	requireDenial(t, request(unavailableComments{store}, http.MethodGet, path), 503, "unavailable")
	response := request(store, http.MethodGet, path)
	body := response.Body.String()
	if response.Code != 200 || !strings.Contains(body, `"markdown":"frozen markdown"`) || !strings.Contains(body, "public feedback") {
		t.Fatalf("snapshot: %d %s", response.Code, body)
	}
	for _, private := range []string{"private-session", "private-owner", "internal feedback", "replacement content", "token_preview", "frozen bytes"} {
		if strings.Contains(body, private) {
			t.Fatalf("snapshot exposed %q", private)
		}
	}
	image := request(store, http.MethodGet, path+"/assets/image001")
	if image.Code != 200 || image.Body.String() != "frozen bytes" || image.Header().Get("Content-Security-Policy") != "sandbox" || image.Header().Get("Content-Disposition") != "inline; filename=image.png" {
		t.Fatalf("asset: %d %v %s", image.Code, image.Header(), image.Body)
	}
	for _, target := range []string{path, path + "/assets/image001"} {
		head := request(store, http.MethodHead, target)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("HEAD: %d %v %s", head.Code, head.Header(), head.Body)
		}
	}
	requireDenial(t, request(store, http.MethodGet, path+"x"), 404, "not_found")
	requireDenial(t, request(store, http.MethodGet, path+"?inv=forged"), 403, "invalid_invite")
	passcode := "private-hash"
	if _, err := store.UpdateReviewSnapshot(t.Context(), id, db.ReviewSnapshotUpdate{PasscodeHash: &passcode, BumpPasscode: true}); err != nil {
		t.Fatal(err)
	}
	protected := httptest.NewRequest(http.MethodGet, path, nil)
	protected.AddCookie(reviewerCookie(t, response))
	protected.Header.Set("Authorization", "Bearer owner")
	locked := httptest.NewRecorder()
	new(Access).Serve(locked, protected, store, readerGateway{})
	if locked.Code != 200 || !strings.Contains(locked.Body.String(), `"status":"passcode_required"`) || strings.Contains(locked.Body.String(), `"review"`) || strings.Contains(locked.Body.String(), `"comments"`) {
		t.Fatalf("passcode gate: %d %s", locked.Code, locked.Body)
	}
	requireDenial(t, request(store, http.MethodGet, path+"/assets/image001"), 403, "passcode_required")
	expiry := time.Now().Add(-time.Hour)
	if _, err := store.UpdateReviewSnapshot(t.Context(), id, db.ReviewSnapshotUpdate{ExpiresAt: &expiry}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{path, path + "/assets/image001"} {
		requireDenial(t, request(store, http.MethodGet, target), 410, "expired")
	}
	if _, err := store.RevokeReviewSnapshot(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	requireDenial(t, request(store, http.MethodGet, path+"?inv=forged"), 410, "revoked")
	if result := request(store, http.MethodGet, replacement); result.Code != 200 || !strings.Contains(result.Body.String(), "replacement content") {
		t.Fatalf("revoking predecessor affected successor: %d %s", result.Code, result.Body)
	}
}

func reviewerCookie(t *testing.T, response *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "persona_review_anon" || cookies[0].Path != "/api/public/reviews/" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected reviewer cookie: %v", cookies)
	}
	return cookies[0]
}

func TestInviteRevocationInvalidatesExistingSession(t *testing.T) {
	store := openStore(t)
	id, path := publish(t, store, db.ReviewSnapshot{Title: "Protected", Markdown: "by invitation", PasscodeHash: "private-hash", PasscodeVersion: 1})
	invite, err := store.CreateReviewInvite(t.Context(), db.ReviewSnapshotInvite{ID: id, SnapshotID: id, ReviewerLabel: "Reviewer", BypassPasscode: true})
	if err != nil {
		t.Fatal(err)
	}
	signed := SignInvite(readerGateway{}.InviteKey(), id, invite.ID, invite.ReviewerLabel)
	wrong := SignInvite(readerGateway{}.InviteKey(), "different-snapshot", invite.ID, invite.ReviewerLabel)
	requireDenial(t, request(store, http.MethodGet, path+"?inv="+wrong), 403, "invalid_invite")
	first := request(store, http.MethodGet, path+"?inv="+signed)
	cookie := reviewerCookie(t, first)
	readAgain := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		response := httptest.NewRecorder()
		new(Access).Serve(response, req, store, readerGateway{})
		return response
	}
	for _, response := range []*httptest.ResponseRecorder{first, readAgain()} {
		if response.Code != 200 || !strings.Contains(response.Body.String(), "by invitation") {
			t.Fatalf("valid invitation did not unlock: %d %s", response.Code, response.Body)
		}
	}
	if _, err := store.RevokeReviewInvite(t.Context(), id, invite.ID); err != nil {
		t.Fatal(err)
	}
	requireDenial(t, request(store, http.MethodGet, path+"?inv="+signed), 403, "invite_revoked")
	after := readAgain()
	if after.Code != 200 || !strings.Contains(after.Body.String(), `"status":"passcode_required"`) || strings.Contains(after.Body.String(), "by invitation") {
		t.Fatalf("revoked invitation still grants access: %d %s", after.Code, after.Body)
	}
}

type pausedLookup struct {
	Store
	started chan struct{}
	resume  chan struct{}
}

func (lookup pausedLookup) ReviewSnapshotByTokenHash(ctx context.Context, hash string) (*db.ReviewSnapshot, error) {
	close(lookup.started)
	select {
	case <-lookup.resume:
		return lookup.Store.ReviewSnapshotByTokenHash(ctx, hash)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestConcurrentRevokeReadAndUpdate(t *testing.T) {
	store := openStore(t)
	id, path := publish(t, store, db.ReviewSnapshot{Title: "Before", Markdown: "immutable"})
	lookup := pausedLookup{store, make(chan struct{}), make(chan struct{})}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- request(lookup, http.MethodGet, path) }()
	select {
	case <-lookup.started:
	case early := <-result:
		t.Fatalf("read skipped lookup: %d %s", early.Code, early.Body)
	}
	var concurrent sync.WaitGroup
	updated := "After"
	for range 4 {
		concurrent.Go(func() {
			response := request(store, http.MethodGet, path)
			if response.Code == 410 && strings.Contains(response.Body.String(), `"code":"revoked"`) && !strings.Contains(response.Body.String(), "immutable") {
				return
			}
			if response.Code != 200 || !strings.Contains(response.Body.String(), `"markdown":"immutable"`) || !strings.Contains(response.Body.String(), `"status":"active"`) {
				t.Errorf("inconsistent concurrent read: %d %s", response.Code, response.Body)
			}
		})
	}
	concurrent.Go(func() {
		if _, err := store.UpdateReviewSnapshot(t.Context(), id, db.ReviewSnapshotUpdate{Title: &updated}); err != nil {
			t.Error(err)
		}
	})
	concurrent.Go(func() {
		if _, err := store.RevokeReviewSnapshot(t.Context(), id); err != nil {
			t.Error(err)
		}
	})
	concurrent.Wait()
	close(lookup.resume)
	requireDenial(t, <-result, 410, "revoked")
	for _, tail := range []string{"", "/assets/image001", "/profile", "/unlock", "/comments"} {
		method := http.MethodGet
		if tail != "" && !strings.HasPrefix(tail, "/assets/") {
			method = http.MethodPost
		}
		requireDenial(t, request(store, method, path+tail), 410, "revoked")
	}
	owner, _, _, err := store.ReviewSnapshotByID(t.Context(), id)
	if err != nil || owner.Title != updated || owner.Markdown != "immutable" || owner.RevokedAt == nil {
		t.Fatalf("owner snapshot after update and revoke: %+v, %v", owner, err)
	}
	again, err := store.RevokeReviewSnapshot(t.Context(), id)
	if err != nil || again.RevokedAt == nil || !again.RevokedAt.Equal(*owner.RevokedAt) {
		t.Fatalf("repeat revoke changed timestamp: %+v, %v", again, err)
	}
}
