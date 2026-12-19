package reviewtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func CheckResolution(t *testing.T, fixture Fixture) {
	store, handler := fixture.Store, fixture.Handler

	md := "# Platform Blueprint\n\n## Rule Locks\n\nWait for confirm before adding position.\n\n## Unrelated Table\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"
	createBody, _ := json.Marshal(map[string]any{
		"title":          "Blueprint v1",
		"markdown":       md,
		"source_machine": "m1",
		"source_session": "conv-1",
		"source_item_id": "/docs/blueprint.md",
		"confirmed":      true,
	})
	cw := httptest.NewRecorder()
	cReq := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(createBody))
	cReq.RemoteAddr = "127.0.0.1:1234"
	cReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	cReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(cw, cReq)
	if cw.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", cw.Code, cw.Body.String())
	}
	var cResp struct {
		Review struct {
			ID string `json:"id"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	_ = json.Unmarshal(cw.Body.Bytes(), &cResp)
	snapID := cResp.Review.ID
	pubTok := cResp.PublicURL[strings.LastIndex(cResp.PublicURL, "/")+1:]

	// Insert a historical reviewer comment whose sec-key points to Unrelated Table (sec-5),
	// but whose quote_text lives under Rule Locks paragraph (sec-4).
	_, err := store.CreateReviewComment(context.Background(), db.ReviewComment{
		ID:         "cmt_hist",
		SnapshotID: snapID,
		ReviewerID: "rev_anon",
		SectionKey: "sec-5",
		AuthorName: "Reviewer",
		QuoteText:  "Wait for confirm",
		Body:       "Needs clearer wording",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Owner posts a public reply and an internal note.
	for _, item := range []map[string]any{
		{"parent_id": "cmt_hist", "body": "Public owner answer", "visibility": "public"},
		{"parent_id": "cmt_hist", "body": "Internal TODO check with team", "visibility": "internal"},
	} {
		raw, _ := json.Marshal(item)
		rw := httptest.NewRecorder()
		rReq := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares/"+snapID+"/comments", bytes.NewReader(raw))
		rReq.RemoteAddr = "127.0.0.1:1234"
		rReq.Header.Set("Authorization", "Bearer "+fixture.Token)
		rReq.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rw, rReq)
		if rw.Code != http.StatusCreated {
			t.Fatalf("owner comment failed: %d %s", rw.Code, rw.Body.String())
		}
	}

	// Owner updates resolution status and fix note.
	resBody, _ := json.Marshal(map[string]any{
		"resolution_status": "resolved",
		"resolution_note":   "Rewrote rule locks section cleanly",
	})
	resW := httptest.NewRecorder()
	resReq := httptest.NewRequest(http.MethodPatch, "https://hub.example.test/api/v1/review-shares/"+snapID+"/comments/cmt_hist/resolution", bytes.NewReader(resBody))
	resReq.RemoteAddr = "127.0.0.1:1234"
	resReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	resReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(resW, resReq)
	if resW.Code != http.StatusOK {
		t.Fatalf("resolution update failed: %d %s", resW.Code, resW.Body.String())
	}

	// Public GET excludes internal notes, keeps public owner reply with author_role=owner & resolution_status=resolved.
	pubW := httptest.NewRecorder()
	pubReq := httptest.NewRequest(http.MethodGet, "https://persona.g-developer.top/api/public/reviews/"+pubTok, nil)
	handler.ServeHTTP(pubW, pubReq)
	if pubW.Code != http.StatusOK {
		t.Fatalf("public GET failed: %d %s", pubW.Code, pubW.Body.String())
	}
	var pubOut struct {
		Comments []db.ReviewComment `json:"comments"`
	}
	_ = json.Unmarshal(pubW.Body.Bytes(), &pubOut)
	if len(pubOut.Comments) != 2 {
		t.Fatalf("expected 2 public comments (excluding internal), got %d: %+v", len(pubOut.Comments), pubOut.Comments)
	}
	if pubOut.Comments[0].ResolutionStatus != "resolved" || pubOut.Comments[1].AuthorRole != "owner" {
		t.Fatalf("unexpected public comments: %+v", pubOut.Comments)
	}

	// Owner detail returns recovered section_label for cmt_hist and activity events.
	detW := httptest.NewRecorder()
	detReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID, nil)
	detReq.RemoteAddr = "127.0.0.1:1234"
	detReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	handler.ServeHTTP(detW, detReq)
	var detOut struct {
		Review   map[string]any          `json:"review"`
		Comments []db.ReviewComment      `json:"comments"`
		Events   []db.ReviewCommentEvent `json:"events"`
	}
	_ = json.Unmarshal(detW.Body.Bytes(), &detOut)
	if len(detOut.Comments) != 3 {
		t.Fatalf("expected all 3 comments on owner detail, got %d", len(detOut.Comments))
	}
	if !strings.Contains(detOut.Comments[0].SectionLabel, "Wait for confirm") {
		t.Fatalf("expected quote-recovered section_label, got %q", detOut.Comments[0].SectionLabel)
	}
	if len(detOut.Events) != 3 {
		t.Fatalf("expected 3 ledger events (2 replies + 1 resolution), got %d", len(detOut.Events))
	}
}

func CheckOwnerAsset(t *testing.T, fixture Fixture) {
	handler := fixture.Handler
	svgRaw := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script><rect width="10" height="10"/></svg>`
	createBody, _ := json.Marshal(map[string]any{
		"title":     "Asset Preview",
		"markdown":  "# Asset Preview\n\n![diagram](diagrams/arch.svg)\n",
		"confirmed": true,
		"assets": []map[string]any{{
			"original_ref": "diagrams/arch.svg",
			"filename":     "arch.svg",
			"mime_type":    "image/svg+xml",
			"data_base64":  base64.StdEncoding.EncodeToString([]byte(svgRaw)),
		}},
	})
	cw := httptest.NewRecorder()
	cReq := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(createBody))
	cReq.RemoteAddr = "127.0.0.1:1234"
	cReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	cReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(cw, cReq)
	if cw.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", cw.Code, cw.Body.String())
	}
	var cResp struct {
		Review struct {
			ID string `json:"id"`
		} `json:"review"`
	}
	_ = json.Unmarshal(cw.Body.Bytes(), &cResp)

	detReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+cResp.Review.ID, nil)
	detReq.RemoteAddr = "127.0.0.1:1234"
	detReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	detW := httptest.NewRecorder()
	handler.ServeHTTP(detW, detReq)
	var detResp struct {
		Assets []db.ReviewSnapshotAsset `json:"assets"`
	}
	_ = json.Unmarshal(detW.Body.Bytes(), &detResp)
	if len(detResp.Assets) != 1 {
		t.Fatalf("expected 1 asset, got %d", len(detResp.Assets))
	}

	req := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+cResp.Review.ID+"/assets/"+detResp.Assets[0].ID+"?token="+url.QueryEscape(fixture.Token), nil)
	req.RemoteAddr = "127.0.0.1:1234"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("owner asset GET = %d: %s", w.Code, w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); csp != "sandbox" {
		t.Fatalf("expected sandbox CSP, got %q", csp)
	}
	if body := w.Body.String(); strings.Contains(body, "<script") || !strings.Contains(body, "<rect") {
		t.Fatalf("expected sanitized SVG without script, got %q", body)
	}

	missReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+cResp.Review.ID+"/assets/missing_asset", nil)
	missReq.RemoteAddr = "127.0.0.1:1234"
	missReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	missW := httptest.NewRecorder()
	handler.ServeHTTP(missW, missReq)
	if missW.Code != http.StatusNotFound {
		t.Fatalf("missing asset = %d, want 404", missW.Code)
	}
}
