package reviewtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
)

func CheckLifecycle(t *testing.T, fixture Fixture) {
	mem, handler := fixture.Store, fixture.Handler

	// 1. Create requires confirmed: true
	unconfirmedBody := `{"title":"Arch","markdown":"# Hi","confirmed":false}`
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", strings.NewReader(unconfirmedBody))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "confirmation_required") {
		t.Fatalf("expected confirmation_required, got %d %s", w.Code, w.Body.String())
	}

	// 2. SVG asset sanitization strips scripts/events/foreignObject/javascript URLs
	dirtySVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" onload="alert(1)"><script>alert(2)</script><foreignObject><div>x</div></foreignObject><a href="javascript:alert(3)"><rect width="10" height="10"/></a><circle cx="5" cy="5" r="4" onclick="alert(4)"/></svg>`
	createPayload := map[string]any{
		"title":          "Design Spec",
		"markdown":       "# Overview\n\n![diagram](./arch.svg)",
		"source_machine": "mac",
		"source_session": "sess1",
		"passcode":       "secret-pass",
		"confirmed":      true,
		"assets": []map[string]any{
			{
				"original_ref": "./arch.svg",
				"filename":     "arch.svg",
				"mime_type":    "image/svg+xml",
				"data_base64":  base64.StdEncoding.EncodeToString([]byte(dirtySVG)),
			},
		},
	}
	cb, _ := json.Marshal(createPayload)
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(cb))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Review struct {
			ID          string `json:"id"`
			HasPasscode bool   `json:"has_passcode"`
			AssetCount  int    `json:"asset_count"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if !createResp.Review.HasPasscode || createResp.Review.AssetCount != 1 {
		t.Fatalf("unexpected createResp: %+v", createResp)
	}
	rawToken := strings.TrimPrefix(createResp.PublicURL, "https://hub.example.test/r/")
	if len(rawToken) < 40 {
		t.Fatalf("token too short: %q", rawToken)
	}
	if _, stored := mem.snapshots[createResp.Review.ID]; !stored {
		t.Fatal("snapshot missing from store")
	}
	if mem.snapshots[createResp.Review.ID].TokenHash == rawToken {
		t.Fatal("raw token stored instead of hash")
	}

	// 3. /r/<token> works directly on Hub AND never falls back to main app on invalid /r paths
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/r/"+rawToken, nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "review-app") {
		t.Fatalf("review page failed: %d %s", w.Code, w.Body.String())
	}
	AssertHeaders(t, w)

	for _, bad := range []string{"/r", "/r/", "/r/short", "/public-review/index.html"} {
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test"+bad, nil))
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "main-app") {
			t.Fatalf("%s fell through or returned %d: %s", bad, w.Code, w.Body.String())
		}
		AssertHeaders(t, w)
	}

	// 4. First GET /api/public/reviews/<token> issues HttpOnly SameSite=Lax scoped cookie and enforces passcode gate
	w = httptest.NewRecorder()
	r1 := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	r1.RemoteAddr = "198.51.100.10:1234"
	handler.ServeHTTP(w, r1)
	if w.Code != http.StatusOK {
		t.Fatalf("public GET failed: %d %s", w.Code, w.Body.String())
	}
	AssertHeaders(t, w)
	if strings.Contains(w.Body.String(), "Design Spec") || strings.Contains(w.Body.String(), "# Overview") {
		t.Fatal("passcode-protected snapshot leaked title or markdown before unlock")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != publicshare.CookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != publicshare.Prefix {
		t.Fatalf("unexpected cookie attributes: %+v", cookies)
	}
	reviewer1Cookie := cookies[0]

	// 5. Wrong passcode fails and eventually rate-limits; correct passcode unlocks
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"wrong"}`))
		req.RemoteAddr = "198.51.100.10:1234"
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(reviewer1Cookie)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("attempt %d: expected 403, got %d", i, w.Code)
		}
	}
	// 6th attempt from same IP hits rate limit
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "198.51.100.10:1234"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 rate_limited, got %d", w.Code)
	}

	// Reviewer 1 moves to a different Wi-Fi IP with same cookie -> unlocks cleanly & keeps identity
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "203.0.113.55:4444"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unlock on new IP failed: %d %s", w.Code, w.Body.String())
	}

	// Fetch unlocked review + asset
	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	req.RemoteAddr = "203.0.113.55:4444"
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Design Spec") {
		t.Fatalf("unlocked GET failed: %d %s", w.Code, w.Body.String())
	}
	var pubGet struct {
		Review struct {
			Assets []struct {
				ID string `json:"id"`
			} `json:"assets"`
		} `json:"review"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &pubGet)
	assetID := pubGet.Review.Assets[0].ID

	// Asset endpoint rejects without unlocked cookie, serves sanitized SVG with unlocked cookie
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"/assets/"+assetID, nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for locked asset without cookie, got %d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"/assets/"+assetID, nil)
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("asset fetch failed: %d ct=%q csp=%q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Content-Security-Policy"))
	}
	svgOut := w.Body.String()
	for _, bad := range []string{"<script", "<foreignObject", "onload", "onclick", "javascript:"} {
		if strings.Contains(strings.ToLower(svgOut), strings.ToLower(bad)) {
			t.Fatalf("sanitized SVG still contained %q: %s", bad, svgOut)
		}
	}

	// 6. Reviewer 1 comments, then Reviewer 2 behind same NAT IP unlocks and comments with distinct identity
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", strings.NewReader(`{"section_key":"sec-1","body":"First thought","display_name":"Alice"}`))
	req.RemoteAddr = "203.0.113.55:4444"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("comment 1 failed: %d %s", w.Code, w.Body.String())
	}
	var c1Resp struct {
		Comment struct {
			ID     string `json:"id"`
			IsMine bool   `json:"is_mine"`
		} `json:"comment"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &c1Resp)

	// Reviewer 2 from exact same IP 203.0.113.55 without cookie
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "203.0.113.55:5555"
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reviewer 2 unlock failed: %d", w.Code)
	}
	reviewer2Cookie := w.Result().Cookies()[0]
	if reviewer2Cookie.Value == reviewer1Cookie.Value {
		t.Fatal("same NAT IP merged two distinct reviewers")
	}

	replyBody, _ := json.Marshal(map[string]any{
		"section_key":  "sec-1",
		"parent_id":    c1Resp.Comment.ID,
		"body":         "Reply from Bob",
		"display_name": "Bob",
	})
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(replyBody))
	req.RemoteAddr = "203.0.113.55:5555"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer2Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("reply failed: %d %s", w.Code, w.Body.String())
	}

	// Reviewer 1 checks GET: sees Alice's comment as is_mine=true and Bob's reply as is_mine=false
	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	var r1View struct {
		Comments []struct {
			AuthorName string `json:"author_name"`
			IsMine     bool   `json:"is_mine"`
		} `json:"comments"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &r1View)
	if len(r1View.Comments) != 2 || !r1View.Comments[0].IsMine || r1View.Comments[1].IsMine || r1View.Comments[1].AuthorName != "Bob" {
		t.Fatalf("unexpected identity isolation in comments: %+v", r1View.Comments)
	}

	// 7. Lock stops new comments while remaining readable
	req = httptest.NewRequest(http.MethodPatch, "https://hub.example.test/api/v1/review-shares/"+createResp.Review.ID, strings.NewReader(`{"locked":true}`))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("lock patch failed: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", strings.NewReader(`{"section_key":"sec-1","body":"Blocked"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusLocked {
		t.Fatalf("expected 423 locked, got %d", w.Code)
	}

	// 8. Revoke immediately blocks reading, assets, unlocking, and commenting
	req = httptest.NewRequest(http.MethodDelete, "https://hub.example.test/api/v1/review-shares/"+createResp.Review.ID, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d", w.Code)
	}
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/api/public/reviews/" + rawToken},
		{http.MethodGet, "/api/public/reviews/" + rawToken + "/assets/" + assetID},
		{http.MethodPost, "/api/public/reviews/" + rawToken + "/unlock"},
		{http.MethodPost, "/api/public/reviews/" + rawToken + "/comments"},
	} {
		req := httptest.NewRequest(tc.method, "https://hub.example.test"+tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(reviewer1Cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusGone {
			t.Fatalf("%s %s after revoke = %d, want 410", tc.method, tc.path, w.Code)
		}
	}
}

func CheckExpiration(t *testing.T, fixture Fixture, readOnly http.Handler) {
	mem, handler := fixture.Store, fixture.Handler

	// Create snapshot
	cb, _ := json.Marshal(map[string]any{
		"title":     "Expiry & Origin Test",
		"markdown":  "# Hello",
		"confirmed": true,
	})
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(cb))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Review struct {
			ID string `json:"id"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	rawToken := strings.TrimPrefix(createResp.PublicURL, "https://share.example.test/r/")
	if rawToken == createResp.PublicURL {
		t.Fatalf("expected sharingOrigin in public_url, got %q", createResp.PublicURL)
	}

	// Works on BOTH Hub origin and sharingOrigin
	for _, host := range []string{"https://hub.example.test", "https://share.example.test"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, host+"/r/"+rawToken, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "review-app") {
			t.Fatalf("%s /r/ failed: %d", host, w.Code)
		}
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, host+"/api/public/reviews/"+rawToken, nil))
		var resp struct {
			Review struct {
				Title string `json:"title"`
			} `json:"review"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Review.Title != "Expiry & Origin Test" {
			t.Fatalf("%s /api/public/reviews/ failed: %d %s", host, w.Code, w.Body.String())
		}
	}

	// Non-full role cannot call owner endpoints
	roReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares", nil)

	roW := httptest.NewRecorder()
	readOnly.ServeHTTP(roW, roReq)
	if roW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for roleReadOnly, got %d", roW.Code)
	}

	// Force expiration and verify 410 expired
	past := time.Now().UTC().Add(-time.Minute)
	mem.mu.Lock()
	mem.snapshots[createResp.Review.ID].ExpiresAt = &past
	mem.mu.Unlock()

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil))
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "expired") {
		t.Fatalf("expected 410 expired, got %d %s", w.Code, w.Body.String())
	}
}

func CheckQuoteAnchors(t *testing.T, fixture Fixture) {
	handler := fixture.Handler
	snapID, rawToken := fixture.Create(t, map[string]any{
		"title":     "Quote Anchor Doc",
		"markdown":  "# Intro\n\nSome carefully worded specification text.",
		"confirmed": true,
	})

	start, end := 12, 27
	body, _ := json.Marshal(map[string]any{
		"section_key":  "intro",
		"display_name": "Alice",
		"body":         "Clarify this phrase",
		"quote_text":   "  carefully worded  ",
		"quote_prefix": "Some ",
		"quote_suffix": " specification",
		"quote_start":  start,
		"quote_end":    end,
	})
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.20:1234"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("quote comment failed: %d %s", w.Code, w.Body.String())
	}
	var cResp struct {
		Comment db.ReviewComment `json:"comment"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cResp); err != nil {
		t.Fatal(err)
	}
	if cResp.Comment.QuoteText != "carefully worded" || cResp.Comment.QuotePrefix != "Some " || cResp.Comment.QuoteSuffix != " specification" ||
		cResp.Comment.QuoteStart == nil || *cResp.Comment.QuoteStart != 12 || cResp.Comment.QuoteEnd == nil || *cResp.Comment.QuoteEnd != 27 {
		t.Fatalf("unexpected quote anchor persisted: %+v", cResp.Comment)
	}

	// Verify quote anchor appears in owner GET /api/v1/review-shares/{id}
	ownerReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID, nil)
	ownerReq.RemoteAddr = "127.0.0.1:1234"
	ownerReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	ow := httptest.NewRecorder()
	handler.ServeHTTP(ow, ownerReq)
	if ow.Code != http.StatusOK {
		t.Fatalf("owner get failed: %d", ow.Code)
	}
	var detail struct {
		Comments []db.ReviewComment `json:"comments"`
	}
	_ = json.Unmarshal(ow.Body.Bytes(), &detail)
	if len(detail.Comments) != 1 || detail.Comments[0].QuoteText != "carefully worded" {
		t.Fatalf("owner comments missing quote anchor: %+v", detail.Comments)
	}

	// Validation errors
	tooLongQuote := strings.Repeat("a", 1001)
	tooLongAffix := strings.Repeat("b", 257)
	neg := -1
	badCases := []struct {
		name string
		body map[string]any
	}{
		{"quote_text too long", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": tooLongQuote}},
		{"quote_prefix too long", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_prefix": tooLongAffix}},
		{"quote_suffix too long", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_suffix": tooLongAffix}},
		{"quote_start without quote_end", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_start": 1}},
		{"quote_end without quote_start", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_end": 5}},
		{"negative quote_start", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_start": neg, "quote_end": 5}},
		{"quote_end equal quote_start", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_start": 5, "quote_end": 5}},
		{"quote_end less than quote_start", map[string]any{"section_key": "intro", "display_name": "Alice", "body": "x", "quote_text": "ok", "quote_start": 8, "quote_end": 5}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(tc.body)
			r := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(b))
			r.RemoteAddr = "198.51.100.21:1234"
			r.Header.Set("Content-Type", "application/json")
			rw := httptest.NewRecorder()
			handler.ServeHTTP(rw, r)
			if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "invalid_quote") {
				t.Fatalf("%s: got %d %s, want 400 invalid_quote", tc.name, rw.Code, rw.Body.String())
			}
		})
	}
}

func CheckInvites(t *testing.T, fixture Fixture, readOnly http.Handler, restartKey func() []byte) {
	mem, handler := fixture.Store, fixture.Handler
	pngData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	snapID, rawToken := fixture.Create(t, map[string]any{
		"title":     "Invite Gate Spec",
		"markdown":  "# Spec\n\n![img](./pic.png)",
		"passcode":  "hunter2",
		"confirmed": true,
		"assets": []map[string]any{
			{
				"original_ref": "./pic.png",
				"filename":     "pic.png",
				"mime_type":    "image/png",
				"data_base64":  base64.StdEncoding.EncodeToString(pngData),
			},
		},
	})

	// 1. Create invite for Alice (default bypass_passcode = true) and Bob (bypass_passcode = false)
	createInvite := func(payload map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares/"+snapID+"/invites", bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Authorization", "Bearer "+fixture.Token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, aliceResp := createInvite(map[string]any{"reviewer_label": "Alice"})
	if code != http.StatusCreated {
		t.Fatalf("create Alice invite failed: %d %v", code, aliceResp)
	}
	aliceInv := aliceResp["invite"].(map[string]any)
	aliceID := aliceInv["id"].(string)
	aliceTok := aliceInv["signed_token"].(string)
	if aliceInv["bypass_passcode"] != true || aliceInv["status"] != "active" || !strings.HasPrefix(aliceTok, aliceID+".") {
		t.Fatalf("unexpected Alice invite: %+v", aliceInv)
	}

	// Deterministic HMAC across Hub restart using same cfg.dir secret.key
	if got := publicshare.SignInvite(restartKey(), snapID, aliceID, "Alice"); got != aliceTok {
		t.Fatalf("invite key did not persist via secretBox: %q != %q", got, aliceTok)
	}

	bypassFalse := false
	code, bobResp := createInvite(map[string]any{"reviewer_label": "Bob", "bypass_passcode": bypassFalse, "expires_in_hours": 24})
	if code != http.StatusCreated {
		t.Fatalf("create Bob invite failed: %d %v", code, bobResp)
	}
	bobInv := bobResp["invite"].(map[string]any)
	bobTok := bobInv["signed_token"].(string)
	if bobInv["bypass_passcode"] != false || bobInv["status"] != "active" {
		t.Fatalf("unexpected Bob invite: %+v", bobInv)
	}

	// 2. Owner GET /invites and GET /review-shares/{id} include deterministic signed_token
	req := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID+"/invites", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list invites failed: %d %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Invites []map[string]any `json:"invites"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Invites) != 2 {
		t.Fatalf("expected 2 invites, got %d", len(listResp.Invites))
	}

	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	var detailResp struct {
		Invites []map[string]any `json:"invites"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &detailResp)
	if len(detailResp.Invites) != 2 {
		t.Fatalf("getReviewShare expected 2 invites, got %d", len(detailResp.Invites))
	}

	// 3. Alice GET with ?inv= bypasses passcode, records unlock cookie, sets viewer.invited_as, and enables asset fetch via cookie
	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"?inv="+aliceTok, nil)
	req.RemoteAddr = "198.51.100.30:1234"
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Alice GET with invite failed: %d %s", w.Code, w.Body.String())
	}
	var aliceGet struct {
		Unlocked bool `json:"unlocked"`
		Review   struct {
			Title  string                   `json:"title"`
			Assets []db.ReviewSnapshotAsset `json:"assets"`
		} `json:"review"`
		Viewer struct {
			InvitedAs string `json:"invited_as"`
		} `json:"viewer"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &aliceGet)
	if !aliceGet.Unlocked || aliceGet.Review.Title != "Invite Gate Spec" || aliceGet.Viewer.InvitedAs != "Alice" {
		t.Fatalf("unexpected Alice GET response: %+v", aliceGet)
	}
	aliceCookie := w.Result().Cookies()[0]

	// Check last_used_at recorded
	invRow, err := mem.ReviewInviteByID(context.Background(), snapID, aliceID)
	if err != nil || invRow.LastUsedAt == nil {
		t.Fatalf("expected LastUsedAt updated, got inv=%+v err=%v", invRow, err)
	}

	// Asset fetch using Alice's cookie WITHOUT ?inv= works because RecordReviewUnlock was called on first GET
	assetReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"/assets/"+aliceGet.Review.Assets[0].ID, nil)
	assetReq.AddCookie(aliceCookie)
	aw := httptest.NewRecorder()
	handler.ServeHTTP(aw, assetReq)
	if aw.Code != http.StatusOK || !bytes.Equal(aw.Body.Bytes(), pngData) {
		t.Fatalf("asset fetch via bypass cookie failed: %d", aw.Code)
	}

	// 4. Alice posts comment with X-Review-Invite and blank display_name -> auto-uses "Alice" and sets invite_id/invite_label
	cReq := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", strings.NewReader(`{"section_key":"spec","body":"Looks great"}`))
	cReq.RemoteAddr = "198.51.100.30:1234"
	cReq.Header.Set("Content-Type", "application/json")
	cReq.Header.Set("X-Review-Invite", aliceTok)
	cReq.AddCookie(aliceCookie)
	cw := httptest.NewRecorder()
	handler.ServeHTTP(cw, cReq)
	if cw.Code != http.StatusCreated {
		t.Fatalf("Alice invite comment failed: %d %s", cw.Code, cw.Body.String())
	}
	var cResp struct {
		Comment db.ReviewComment `json:"comment"`
		Viewer  struct {
			DisplayName string `json:"display_name"`
			InvitedAs   string `json:"invited_as"`
		} `json:"viewer"`
	}
	_ = json.Unmarshal(cw.Body.Bytes(), &cResp)
	if cResp.Comment.AuthorName != "Alice" || cResp.Comment.InviteID != aliceID || cResp.Comment.InviteLabel != "Alice" || cResp.Viewer.InvitedAs != "Alice" {
		t.Fatalf("unexpected invite comment response: %+v", cResp)
	}

	// 5. Bob invite with bypass_passcode=false still requires passcode
	bReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	bReq.RemoteAddr = "198.51.100.31:1234"
	bReq.Header.Set("X-Review-Invite", bobTok)
	bw := httptest.NewRecorder()
	handler.ServeHTTP(bw, bReq)
	if bw.Code != http.StatusOK {
		t.Fatalf("Bob GET failed: %d %s", bw.Code, bw.Body.String())
	}
	var bobGet struct {
		Unlocked         bool `json:"unlocked"`
		RequiresPasscode bool `json:"requires_passcode"`
		Viewer           struct {
			InvitedAs string `json:"invited_as"`
		} `json:"viewer"`
	}
	_ = json.Unmarshal(bw.Body.Bytes(), &bobGet)
	if bobGet.Unlocked || !bobGet.RequiresPasscode || bobGet.Viewer.InvitedAs != "Bob" {
		t.Fatalf("expected Bob passcode gate, got %+v", bobGet)
	}

	// Expire Bob's invite and verify 403 invite_expired + list status=expired
	bobID := bobInv["id"].(string)
	past := time.Now().UTC().Add(-time.Minute)
	mem.mu.Lock()
	for i := range mem.invites[snapID] {
		if mem.invites[snapID][i].ID == bobID {
			mem.invites[snapID][i].ExpiresAt = &past
		}
	}
	mem.mu.Unlock()
	expReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"?inv="+bobTok, nil)
	expW := httptest.NewRecorder()
	handler.ServeHTTP(expW, expReq)
	if expW.Code != http.StatusForbidden || !strings.Contains(expW.Body.String(), "invite_expired") {
		t.Fatalf("expired invite got %d %s, want 403 invite_expired", expW.Code, expW.Body.String())
	}
	listExpReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID+"/invites", nil)
	listExpReq.RemoteAddr = "127.0.0.1:1234"
	listExpReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	listExpW := httptest.NewRecorder()
	handler.ServeHTTP(listExpW, listExpReq)
	if !strings.Contains(listExpW.Body.String(), `"status":"expired"`) {
		t.Fatalf("expected expired status in invite list: %s", listExpW.Body.String())
	}

	// 6. Forged/tampered invites rejected with 403 invalid_invite
	for _, badInv := range []string{"badformat", aliceID + ".tamperedsig", "unknownid." + strings.SplitN(aliceTok, ".", 2)[1]} {
		r := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"?inv="+badInv, nil)
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusForbidden || !strings.Contains(rw.Body.String(), "invalid_invite") {
			t.Fatalf("bad invite %q got %d %s, want 403 invalid_invite", badInv, rw.Code, rw.Body.String())
		}
	}

	// 7. Revoke Alice invite -> all endpoints reject with 403 invite_revoked
	delReq := httptest.NewRequest(http.MethodDelete, "https://hub.example.test/api/v1/review-shares/"+snapID+"/invites/"+aliceID, nil)
	delReq.RemoteAddr = "127.0.0.1:1234"
	delReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	dw := httptest.NewRecorder()
	handler.ServeHTTP(dw, delReq)
	if dw.Code != http.StatusOK || !strings.Contains(dw.Body.String(), `"status":"revoked"`) {
		t.Fatalf("revoke invite failed: %d %s", dw.Code, dw.Body.String())
	}

	for _, tc := range []struct {
		method, url, body string
	}{
		{http.MethodGet, "https://hub.example.test/api/public/reviews/" + rawToken + "?inv=" + aliceTok, ""},
		{http.MethodGet, "https://hub.example.test/api/public/reviews/" + rawToken + "/assets/" + aliceGet.Review.Assets[0].ID + "?inv=" + aliceTok, ""},
		{http.MethodPost, "https://hub.example.test/api/public/reviews/" + rawToken + "/profile?inv=" + aliceTok, `{"display_name":"Alice2"}`},
		{http.MethodPost, "https://hub.example.test/api/public/reviews/" + rawToken + "/comments?inv=" + aliceTok, `{"section_key":"spec","body":"after revoke"}`},
	} {
		r := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
		if tc.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.AddCookie(aliceCookie)
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusForbidden || !strings.Contains(rw.Body.String(), "invite_revoked") {
			t.Fatalf("%s after invite revoke got %d %s, want 403 invite_revoked", tc.method, rw.Code, rw.Body.String())
		}
	}
	// Bare requests (without ?inv=) using Alice's cookie must ALSO lose access once the bypass invite is revoked.
	for _, bare := range []struct{ method, url, body string }{
		{http.MethodGet, "https://hub.example.test/api/public/reviews/" + rawToken + "/assets/" + aliceGet.Review.Assets[0].ID, ""},
		{http.MethodPost, "https://hub.example.test/api/public/reviews/" + rawToken + "/profile", `{"display_name":"Alice2"}`},
		{http.MethodPost, "https://hub.example.test/api/public/reviews/" + rawToken + "/comments", `{"section_key":"spec","body":"after revoke"}`},
	} {
		r := httptest.NewRequest(bare.method, bare.url, strings.NewReader(bare.body))
		if bare.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.AddCookie(aliceCookie)
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusForbidden || !strings.Contains(rw.Body.String(), "passcode_required") {
			t.Fatalf("bare %s after invite revoke got %d %s, want 403 passcode_required", bare.method, rw.Code, rw.Body.String())
		}
	}
	bareGet := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	bareGet.AddCookie(aliceCookie)
	bareGetW := httptest.NewRecorder()
	handler.ServeHTTP(bareGetW, bareGet)
	if !strings.Contains(bareGetW.Body.String(), `"unlocked":false`) || !strings.Contains(bareGetW.Body.String(), `"requires_passcode":true`) {
		t.Fatalf("bare GET after invite revoke should require passcode, got %s", bareGetW.Body.String())
	}

	// 8. Non-full role cannot manage invites or flush digest
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/review-shares/" + snapID + "/invites"},
		{http.MethodGet, "/api/v1/review-shares/" + snapID + "/invites"},
		{http.MethodDelete, "/api/v1/review-shares/" + snapID + "/invites/" + aliceID},
		{http.MethodPost, "/api/v1/review-shares/" + snapID + "/digest"},
	} {
		r := httptest.NewRequest(tc.method, "https://hub.example.test"+tc.path, nil)

		rw := httptest.NewRecorder()
		readOnly.ServeHTTP(rw, r)
		if rw.Code != http.StatusForbidden {
			t.Fatalf("%s %s with read-only role = %d, want 403", tc.method, tc.path, rw.Code)
		}
	}
}
