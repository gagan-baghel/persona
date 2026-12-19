package reviewtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
	"github.com/nwverse/persona/server/internal/rpc"
)

type AppCall func(context.Context, string, assistantwire.AppCall) (json.RawMessage, bool, error)

func CheckBridge(t *testing.T, fixture Fixture, call AppCall, key []byte) {
	mem, handler := fixture.Store, fixture.Handler

	s1, tok1 := fixture.Create(t, map[string]any{
		"title":          "Owned Active",
		"markdown":       "# Sec1\n\n# Sec2",
		"source_machine": "m-a",
		"source_session": "sess-1",
		"confirmed":      true,
	})
	s2, _ := fixture.Create(t, map[string]any{
		"title":          "Other Manager Doc",
		"markdown":       "# Secret",
		"source_machine": "m-b",
		"source_session": "sess-2",
		"confirmed":      true,
	})
	s3, _ := fixture.Create(t, map[string]any{
		"title":          "Owned Revoked",
		"markdown":       "# Old",
		"source_machine": "m-a",
		"source_session": "sess-1",
		"confirmed":      true,
	})
	if _, err := mem.RevokeReviewSnapshot(context.Background(), s3); err != nil {
		t.Fatal(err)
	}

	// Create invite and add comments with quote anchor on s1
	inv, err := mem.CreateReviewInvite(context.Background(), db.ReviewSnapshotInvite{
		ID: "inv12345", SnapshotID: s1, ReviewerLabel: "Reviewer A", BypassPasscode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	invTok := publicshare.SignInvite(key, s1, inv.ID, inv.ReviewerLabel)
	qs, qe := 2, 6
	for _, c := range []map[string]any{
		{"section_key": "sec-1", "body": "Comment 1", "quote_text": "Sec1", "quote_start": qs, "quote_end": qe},
		{"section_key": "sec-2", "display_name": "Dana", "body": "Comment 2"},
	} {
		b, _ := json.Marshal(c)
		r := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+tok1+"/comments?inv="+invTok, bytes.NewReader(b))
		r.RemoteAddr = "198.51.100.50:1234"
		r.Header.Set("Content-Type", "application/json")
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusCreated {
			t.Fatalf("create comment failed: %d %s", rw.Code, rw.Body.String())
		}
	}

	callReviews := func(from, method string, params any) (json.RawMessage, error) {
		rawP, _ := json.Marshal(params)
		out, handled, err := call(context.Background(), from, assistantwire.AppCall{
			AppID:  assistantwire.AppReviews,
			Method: method,
			Params: rawP,
		})
		if !handled {
			t.Fatalf("method %s not handled", method)
		}
		return out, err
	}

	// 1. reviews.list omits other manager's snapshots and revoked snapshots by default
	rawList, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsList, assistantwire.ReviewsListParams{})
	if err != nil {
		t.Fatalf("reviews.list failed: %v", err)
	}
	var listRes assistantwire.ReviewsListResult
	if err := json.Unmarshal(rawList, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Reviews) != 1 || listRes.Reviews[0].ID != assistantwire.ReviewShareID(s1) || listRes.Reviews[0].CommentCount != 2 {
		t.Fatalf("unexpected reviews.list result: %+v", listRes.Reviews)
	}
	if strings.Contains(string(rawList), tok1) || strings.Contains(string(rawList), mem.snapshots[s1].TokenHash) {
		t.Fatal("reviews.list leaked token or token hash")
	}

	// IncludeRevoked=true returns s1 and s3, still omitting s2
	rawListRev, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsList, assistantwire.ReviewsListParams{IncludeRevoked: true})
	if err != nil {
		t.Fatal(err)
	}
	var listRev assistantwire.ReviewsListResult
	_ = json.Unmarshal(rawListRev, &listRev)
	if len(listRev.Reviews) != 2 {
		t.Fatalf("expected 2 reviews with IncludeRevoked, got %+v", listRev.Reviews)
	}

	// Filtering by another manager's SourceMachine is denied
	if _, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsList, assistantwire.ReviewsListParams{SourceMachine: "m-b"}); err == nil {
		t.Fatal("expected error listing another manager's machine")
	} else {
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != assistantwire.CodeNoDevice {
			t.Fatalf("expected CodeNoDevice, got %v", err)
		}
	}

	// 2. reviews.get enforces owner scoping
	if _, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsGet, assistantwire.ReviewsGetParams{ID: assistantwire.ReviewShareID(s2)}); !errors.Is(err, db.ErrReviewNotFound) {
		t.Fatalf("expected ErrReviewNotFound for other manager's snapshot, got %v", err)
	}

	// reviews.get without IncludeComments returns empty comments
	rawGetNoComments, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsGet, assistantwire.ReviewsGetParams{ID: assistantwire.ReviewShareID(s1)})
	if err != nil {
		t.Fatal(err)
	}
	var getNoComments assistantwire.ReviewsGetResult
	_ = json.Unmarshal(rawGetNoComments, &getNoComments)
	if getNoComments.Review.ID != assistantwire.ReviewShareID(s1) || len(getNoComments.Comments) != 0 {
		t.Fatalf("unexpected reviews.get without comments: %+v", getNoComments)
	}

	// reviews.get with IncludeComments and SectionKey filters and redacts sensitive fields
	rawGetSec, err := callReviews(assistantwire.AssistantID, assistantwire.ReviewsGet, assistantwire.ReviewsGetParams{
		ID:              assistantwire.ReviewShareID(s1),
		IncludeComments: true,
		SectionKey:      "sec-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var getSec assistantwire.ReviewsGetResult
	_ = json.Unmarshal(rawGetSec, &getSec)
	if len(getSec.Comments) != 1 || getSec.Comments[0].QuoteText != "Sec1" || getSec.Comments[0].InviteLabel != "Reviewer A" {
		t.Fatalf("unexpected filtered reviews.get comments: %+v", getSec.Comments)
	}
	for _, forbidden := range []string{tok1, mem.snapshots[s1].TokenHash, "ip_hash", "invite_id", "reviewer_id"} {
		if strings.Contains(string(rawGetSec), forbidden) {
			t.Fatalf("reviews.get leaked %q in JSON: %s", forbidden, string(rawGetSec))
		}
	}
}

func CheckManagerScope(t *testing.T, fixture Fixture, call AppCall) {
	mem := fixture.Store

	sUnattached, _ := fixture.Create(t, map[string]any{
		"title":     "Unattached Primary Doc",
		"markdown":  "# Secret Primary",
		"confirmed": true,
	})
	sB, _ := fixture.Create(t, map[string]any{
		"title":          "Secondary Manager Older Doc",
		"markdown":       "# B",
		"source_machine": "m-b",
		"confirmed":      true,
	})
	// Backdate sB and create 205 newer m-a snapshots to verify SQL/store scoping happens BEFORE LIMIT 200.
	base := time.Now().UTC().Add(-10 * time.Hour)
	mem.mu.Lock()
	mem.snapshots[sB].CreatedAt = base
	mem.mu.Unlock()
	for i := 0; i < 205; i++ {
		id := fmt.Sprintf("bulk-a-%03d", i)
		tokHash := fmt.Sprintf("%064x", i+1)
		mem.mu.Lock()
		mem.snapshots[id] = &db.ReviewSnapshot{
			ID:            id,
			TokenHash:     tokHash,
			TokenPreview:  "blk…123",
			Title:         id,
			SourceMachine: "m-a",
			CreatedAt:     base.Add(time.Duration(i+1) * time.Minute),
			UpdatedAt:     base.Add(time.Duration(i+1) * time.Minute),
		}
		mem.mu.Unlock()
	}

	callReviews := func(from, method string, params any) (json.RawMessage, error) {
		rawP, _ := json.Marshal(params)
		out, _, err := call(context.Background(), from, assistantwire.AppCall{
			AppID:  assistantwire.AppReviews,
			Method: method,
			Params: rawP,
		})
		return out, err
	}

	// Secondary manager must NOT see unattached snapshots
	if _, err := callReviews("mgr-b", assistantwire.ReviewsGet, assistantwire.ReviewsGetParams{ID: assistantwire.ReviewShareID(sUnattached)}); !errors.Is(err, db.ErrReviewNotFound) {
		t.Fatalf("expected ErrReviewNotFound for unattached snapshot from mgr-b, got %v", err)
	}
	// Secondary manager MUST still receive its older sB despite >200 newer primary snapshots
	rawListB, err := callReviews("mgr-b", assistantwire.ReviewsList, assistantwire.ReviewsListParams{})
	if err != nil {
		t.Fatalf("mgr-b reviews.list failed: %v", err)
	}
	var listB assistantwire.ReviewsListResult
	_ = json.Unmarshal(rawListB, &listB)
	if len(listB.Reviews) != 1 || listB.Reviews[0].ID != assistantwire.ReviewShareID(sB) {
		t.Fatalf("expected mgr-b to see sB (%s), got %+v", sB, listB.Reviews)
	}
}
