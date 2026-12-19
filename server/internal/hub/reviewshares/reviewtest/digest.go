package reviewtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func CheckBatching(t *testing.T, fixture Fixture, messages <-chan []byte) {
	mem, handler := fixture.Store, fixture.Handler

	snapID, rawToken := fixture.Create(t, map[string]any{
		"title":     "Digest Spec",
		"markdown":  "# Intro\n\nBody",
		"confirmed": true,
	})

	postComment := func(author, section, body string) {
		b, _ := json.Marshal(map[string]any{
			"section_key":  section,
			"display_name": author,
			"body":         body,
		})
		r := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(b))
		r.RemoteAddr = "198.51.100.40:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusCreated {
			t.Fatalf("comment failed: %d %s", w.Code, w.Body.String())
		}
	}

	postComment("Alice", "intro", "First note")
	postComment("Bob", "api", "Second note")

	// Quiet window prevents premature flush of fresh comments
	n, err := fixture.Flush(15 * time.Second)
	if err != nil || n != 0 {
		t.Fatalf("expected 0 flushed inside quiet window, got %d, %v", n, err)
	}

	// Backdate comments past quiet window and flush coalesced batch
	mem.mu.Lock()
	for i := range mem.comments[snapID] {
		mem.comments[snapID][i].CreatedAt = time.Now().UTC().Add(-30 * time.Second)
	}
	mem.mu.Unlock()

	n, err = fixture.Flush(15 * time.Second)
	if err != nil || n != 2 {
		t.Fatalf("expected 2 flushed, got %d, %v", n, err)
	}

	select {
	case raw := <-messages:
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if msg["id"] != "review-digest-"+snapID || !strings.Contains(msg["title"].(string), "Digest Spec") || !strings.Contains(msg["body"].(string), "2 new comments") {
			t.Fatalf("unexpected digest notification payload: %v", msg)
		}
	default:
		t.Fatal("expected ws_notify digest notification")
	}

	// Idempotent: second flush delivers nothing
	if n2, err := fixture.Flush(0); err != nil || n2 != 0 {
		t.Fatalf("expected 0 on second flush, got %d, %v", n2, err)
	}

	// Post 3rd comment and flush via POST /api/v1/review-shares/{id}/digest
	postComment("Carol", "rollout", "Third note")
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares/"+snapID+"/digest", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("manual digest flush failed: %d %s", w.Code, w.Body.String())
	}
	var flushResp struct {
		DigestedCount int    `json:"digested_count"`
		TotalComments int    `json:"total_comments"`
		Summary       string `json:"summary"`
		Notified      bool   `json:"notified"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &flushResp)
	if flushResp.DigestedCount != 1 || flushResp.TotalComments != 3 || !flushResp.Notified || !strings.Contains(flushResp.Summary, "Carol") {
		t.Fatalf("unexpected manual digest response: %+v", flushResp)
	}
	select {
	case <-messages:
	default:
		t.Fatal("expected ws_notify notification on manual digest flush")
	}
}

func CheckEcho(t *testing.T, fixture Fixture, labelsFor func(string) map[string]string, messages <-chan []byte, received func() (assistantwire.InboxRound, assistantwire.HTTPRequest)) {
	markdown := strings.Join([]string{
		"# Title Header",
		"",
		"Only approved **Core ETF** & `Public Fund` assets allowed here.",
		"",
		"- Outer bullet",
		"  - Inner bullet",
		"",
		"| Range | Rule |",
		"| --- | --- |",
		"| a | b |",
	}, "\n")

	labels := labelsFor(markdown)
	if labels["sec-1"] != "Title Header" {
		t.Fatalf("sec-1 = %q, want Title Header", labels["sec-1"])
	}
	if strings.Contains(labels["sec-2"], "**") || strings.Contains(labels["sec-2"], "`") || !strings.Contains(labels["sec-2"], "Core ETF") {
		t.Fatalf("sec-2 label leaked markdown or missed text: %q", labels["sec-2"])
	}
	if labels["sec-3"] != "Outer bullet" {
		t.Fatalf("sec-3 = %q, want Outer bullet", labels["sec-3"])
	}
	if labels["sec-4"] != "Range | Rule" {
		t.Fatalf("sec-4 = %q, want Range | Rule", labels["sec-4"])
	}

	mem, handler := fixture.Store, fixture.Handler
	snapID, rawToken := fixture.Create(t, map[string]any{
		"title":          "Blueprint v3.1",
		"markdown":       markdown,
		"source_machine": "m-1",
		"source_session": "conv-blueprint",
		"confirmed":      true,
	})

	commentReqBody, _ := json.Marshal(map[string]any{
		"section_key":  "sec-2",
		"display_name": "zyc",
		"quote_text":   "Core ETF",
		"body":         "Layout needs work",
	})
	cr := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(commentReqBody))
	cr.RemoteAddr = "198.51.100.41:1234"
	cr.Header.Set("Content-Type", "application/json")
	cw := httptest.NewRecorder()
	handler.ServeHTTP(cw, cr)
	if cw.Code != http.StatusCreated {
		t.Fatalf("comment failed: %d %s", cw.Code, cw.Body.String())
	}

	// Unread count should reflect 1 unseen comment
	listReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares", nil)
	listReq.RemoteAddr = "127.0.0.1:1234"
	listReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	lw := httptest.NewRecorder()
	handler.ServeHTTP(lw, listReq)
	var listResp struct {
		Reviews []struct {
			ID                 string `json:"id"`
			UnreadCommentCount int    `json:"unread_comment_count"`
		} `json:"reviews"`
	}
	_ = json.Unmarshal(lw.Body.Bytes(), &listResp)
	if len(listResp.Reviews) != 1 || listResp.Reviews[0].UnreadCommentCount != 1 {
		t.Fatalf("expected unread_comment_count=1, got %+v", listResp.Reviews)
	}

	// Owner detail returns section_titles map
	detailReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares/"+snapID, nil)
	detailReq.RemoteAddr = "127.0.0.1:1234"
	detailReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	dw := httptest.NewRecorder()
	handler.ServeHTTP(dw, detailReq)
	var detailResp struct {
		SectionTitles map[string]string `json:"section_titles"`
	}
	_ = json.Unmarshal(dw.Body.Bytes(), &detailResp)
	if !strings.Contains(detailResp.SectionTitles["sec-2"], "Core ETF") {
		t.Fatalf("missing section_titles[sec-2]: %+v", detailResp.SectionTitles)
	}

	// Digest flush carries link, mapped section label (not raw sec-2), Inbox echo & quiet message
	mem.mu.Lock()
	mem.comments[snapID][0].CreatedAt = time.Now().UTC().Add(-time.Minute)
	mem.mu.Unlock()
	if n, err := fixture.Flush(15 * time.Second); err != nil || n != 1 {
		t.Fatalf("expected 1 digested, got %d, %v", n, err)
	}

	select {
	case raw := <-messages:
		var msg map[string]any
		_ = json.Unmarshal(raw, &msg)
		if msg["link"] != "/review-center/"+snapID {
			t.Fatalf("expected ws_notify link=/review-center/%s, got %v", snapID, msg["link"])
		}
		if bodyStr, _ := msg["body"].(string); !strings.Contains(bodyStr, "Core ETF") || strings.Contains(bodyStr, "sec-2") {
			t.Fatalf("expected readable section label in digest body, got %q", bodyStr)
		}
	default:
		t.Fatal("expected ws_notify message")
	}

	gotInbox, gotQuiet := received()
	if !gotInbox.Replay || len(gotInbox.Sources) != 1 || gotInbox.Sources[0].ID != "review" || len(gotInbox.Sources[0].Things) != 1 {
		t.Fatalf("expected replay InboxCollected for review, got %+v", gotInbox)
	}
	thing := gotInbox.Sources[0].Things[0]
	if thing.URL != "/review-center/"+snapID || !strings.Contains(thing.Context, "Layout needs work") || !strings.Contains(thing.Context, "Core ETF") {
		t.Fatalf("unexpected inbox thing: %+v", thing)
	}
	if gotQuiet.Method != http.MethodPost || !strings.Contains(gotQuiet.Path, "/api/v1/assistant/conversations/conv-blueprint/quiet-messages") {
		t.Fatalf("expected quiet-messages post to originating session, got %+v", gotQuiet)
	}

	// Mark seen resets unread_comment_count to 0
	seenReq := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares/"+snapID+"/seen", nil)
	seenReq.RemoteAddr = "127.0.0.1:1234"
	seenReq.Header.Set("Authorization", "Bearer "+fixture.Token)
	sw := httptest.NewRecorder()
	handler.ServeHTTP(sw, seenReq)
	if sw.Code != http.StatusOK {
		t.Fatalf("mark seen failed: %d %s", sw.Code, sw.Body.String())
	}
	var seenResp struct {
		Review struct {
			UnreadCommentCount int `json:"unread_comment_count"`
		} `json:"review"`
	}
	_ = json.Unmarshal(sw.Body.Bytes(), &seenResp)
	if seenResp.Review.UnreadCommentCount != 0 {
		t.Fatalf("expected unread_comment_count=0 after seen, got %+v", seenResp.Review)
	}
}

func CheckByteBudget(t *testing.T, fixture Fixture, snapshot db.ReviewSnapshot, comment db.ReviewComment) {
	mem := fixture.Store

	// Long multibyte CJK comments + title that would exceed notifyPayloadMost if only clipped by runes.
	s1, _ := fixture.Create(t, map[string]any{
		"title":     snapshot.Title,
		"markdown":  snapshot.Markdown,
		"confirmed": true,
	})
	s2, _ := fixture.Create(t, map[string]any{
		"title":     "Second Snapshot",
		"markdown":  "# Intro",
		"confirmed": true,
	})
	past := time.Now().UTC().Add(-2 * time.Minute)
	comment.SnapshotID = s1
	for index := range 4 {
		comment.ID = fmt.Sprintf("big-c-%d", index)
		comment.CreatedAt = past.Add(time.Duration(index) * time.Second)
		if _, err := mem.CreateReviewComment(t.Context(), comment); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mem.CreateReviewComment(context.Background(), db.ReviewComment{
		ID:         "ok-c-1",
		SnapshotID: s2,
		SectionKey: "sec-1",
		AuthorName: "Bob",
		AuthorRole: "reviewer",
		Visibility: "public",
		Body:       "Looks good",
		IPHash:     strings.Repeat("b", 64),
		CreatedAt:  past.Add(10 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	mem.mu.Lock()
	for _, snapID := range []string{s1, s2} {
		for i := range mem.comments[snapID] {
			mem.comments[snapID][i].CreatedAt = past.Add(time.Duration(i) * time.Second)
		}
	}
	mem.mu.Unlock()

	digested, err := fixture.Flush(time.Minute)
	if err != nil {
		t.Fatalf("flushReviewDigests failed: %v", err)
	}
	if digested != 5 {
		t.Fatalf("expected all 5 comments digested without payload overflow, got %d", digested)
	}

	// Verify a failing batch (e.g. >notifyPayloadMost snapshot link) does not starve subsequent batches.
	sBad, _ := fixture.Create(t, map[string]any{
		"title":     "bad",
		"markdown":  "# Intro",
		"confirmed": true,
	})
	longBadID := strings.Repeat("x", 3600)
	mem.mu.Lock()
	snapBad := mem.snapshots[sBad]
	delete(mem.snapshots, sBad)
	snapBad.ID = longBadID
	mem.snapshots[longBadID] = snapBad
	mem.mu.Unlock()
	sGood, _ := fixture.Create(t, map[string]any{
		"title":     "Good Followup",
		"markdown":  "# Intro",
		"confirmed": true,
	})
	if _, err := mem.CreateReviewComment(context.Background(), db.ReviewComment{
		ID:         "bad-c",
		SnapshotID: longBadID,
		SectionKey: "sec-1",
		AuthorName: "Bad",
		AuthorRole: "reviewer",
		Visibility: "public",
		Body:       "Blocked batch",
		IPHash:     strings.Repeat("c", 64),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.CreateReviewComment(context.Background(), db.ReviewComment{
		ID:         "good-c",
		SnapshotID: sGood,
		SectionKey: "sec-1",
		AuthorName: "Good",
		AuthorRole: "reviewer",
		Visibility: "public",
		Body:       "Should still deliver",
		IPHash:     strings.Repeat("d", 64),
	}); err != nil {
		t.Fatal(err)
	}
	mem.mu.Lock()
	mem.comments[longBadID][0].CreatedAt = past
	mem.comments[sGood][0].CreatedAt = past.Add(time.Second)
	mem.mu.Unlock()

	digested2, err2 := fixture.Flush(time.Minute)
	if err2 == nil {
		t.Fatal("expected error for oversized bad batch")
	}
	if digested2 != 1 {
		t.Fatalf("expected sGood batch (1 comment) to digest despite bad batch failure, got %d", digested2)
	}
	mem.mu.Lock()
	_, goodDigested := mem.digested["good-c"]
	_, badDigested := mem.digested["bad-c"]
	mem.mu.Unlock()
	if !goodDigested || badDigested {
		t.Fatalf("expected good-c digested=%v bad-c digested=%v", goodDigested, badDigested)
	}
}
