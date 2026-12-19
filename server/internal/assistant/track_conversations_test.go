//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func decodeTrackConversations(t *testing.T, w *httptest.ResponseRecorder) (assistantwire.TrackConversations, string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var out assistantwire.TrackConversations
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range out.Conversations {
		ids = append(ids, string(c.SessionID))
	}
	return out, strings.Join(ids, ",")
}

// A space's open conversations (#15991): newest first, limited, counted before the limit, the last text clipped;
// only a space track with a directory of its own has them.
func TestTrackConversationsForTheUser(t *testing.T) {
	s, _ := trackConversationsService(t)
	out, ids := decodeTrackConversations(t, serve(s, http.MethodGet, "/api/v1/assistant/tracks/qa-plain/conversations", ""))
	if ids != "plain-01-0000,plain-02-0000,plain-00-0000" || out.Total != 3 || out.MachineID != "server" {
		t.Fatalf("qa-plain: %s total %d machine %q", ids, out.Total, out.MachineID)
	}
	first := out.Conversations[0]
	if n := len([]rune(first.LastText)); n != assistantwire.TrackConversationTextMax {
		t.Errorf("last_text has %d runes", n)
	}
	if first.Space != "qa-plain" || first.MachineID != "server" || first.Title != "Plain plain-01-0000" || !first.UpdatedAt.Equal(convDay.Add(5*time.Hour)) {
		t.Errorf("first row: %+v", first)
	}

	out, ids = decodeTrackConversations(t, serve(s, http.MethodGet, "/api/v1/assistant/tracks/qa-plain/conversations?limit=2", ""))
	if ids != "plain-01-0000,plain-02-0000" || out.Total != 3 {
		t.Fatalf("limit 2: %s total %d", ids, out.Total)
	}
	if _, ids = decodeTrackConversations(t, serve(s, http.MethodGet, "/api/v1/assistant/tracks/qa-finance/conversations", "")); ids != "fin-00-0000" {
		t.Fatalf("qa-finance for the user: %s", ids)
	}
	for _, limit := range []string{"0", "51", "-1", "x", "%2B5", "05", "%205"} {
		if w := serve(s, http.MethodGet, "/api/v1/assistant/tracks/qa-plain/conversations?limit="+limit, ""); w.Code != http.StatusBadRequest {
			t.Errorf("limit %q: %d", limit, w.Code)
		}
	}
	for _, slug := range []string{"qa-unknown", SpaceHealth, "qa-health-like"} {
		if w := serve(s, http.MethodGet, "/api/v1/assistant/tracks/"+slug+"/conversations", ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", slug, w.Code)
		}
	}
}

// An extension (#15991) lists a space's conversations only through this route: a space hidden from it answers 404 and
// a row its policy hides is left out, of the total too; GET /api/v1/assistant?space= still shows it none.
func TestTrackConversationsForAnExtension(t *testing.T) {
	ctx := context.Background()
	s, st := trackConversationsService(t)
	out, ids := decodeTrackConversations(t, serveExtension(s, "qa-ext", "/api/v1/assistant/tracks/qa-plain/conversations"))
	if ids != "plain-01-0000,plain-02-0000,plain-00-0000" || out.Total != 3 {
		t.Fatalf("a visible space: %s total %d", ids, out.Total)
	}
	if w := serveExtension(s, "qa-ext", "/api/v1/assistant/tracks/qa-finance/conversations"); w.Code != http.StatusNotFound {
		t.Fatalf("a space hidden from extensions: %d", w.Code)
	}

	if err := s.tagConversation(ctx, "plain-02-0000", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	out, ids = decodeTrackConversations(t, serveExtension(s, "qa-ext", "/api/v1/assistant/tracks/qa-plain/conversations"))
	if ids != "plain-01-0000,plain-00-0000" || out.Total != 2 {
		t.Fatalf("a row tagged finance: %s total %d", ids, out.Total)
	}
	if _, ids = decodeTrackConversations(t, serve(s, http.MethodGet, "/api/v1/assistant/tracks/qa-plain/conversations", "")); ids != "plain-01-0000,plain-02-0000,plain-00-0000" {
		t.Fatalf("the user, a row tagged finance: %s", ids)
	}

	// The user's own extension is shown the finance space and the tagged row.
	setTestExtensionTrust(t, ctx, st, "qa-owner", assistantwire.ExtensionTrustOwner, nil)
	if _, ids = decodeTrackConversations(t, serveExtension(s, "qa-owner", "/api/v1/assistant/tracks/qa-finance/conversations")); ids != "fin-00-0000" {
		t.Fatalf("the user's own extension, qa-finance: %s", ids)
	}
	if _, ids = decodeTrackConversations(t, serveExtension(s, "qa-owner", "/api/v1/assistant/tracks/qa-plain/conversations")); ids != "plain-01-0000,plain-02-0000,plain-00-0000" {
		t.Fatalf("the user's own extension, qa-plain: %s", ids)
	}

	// GET /api/v1/assistant?space= follows the same category-based policy: untrusted extensions see only
	// untagged rows of visible spaces and none of sensitive spaces; owner-trusted extensions see all.
	readView := func(ext, path string) int {
		t.Helper()
		w := serveExtension(s, ext, path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", ext, path, w.Code, w.Body.String())
		}
		var view struct {
			Conversations []proto.Session `json:"conversations"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return len(view.Conversations)
	}
	if n := readView("qa-ext", "/api/v1/assistant?space=qa-plain"); n != 2 {
		t.Fatalf("qa-ext ?space=qa-plain = %d, want 2 untagged rows", n)
	}
	if n := readView("qa-ext", "/api/v1/assistant?space=qa-finance"); n != 0 {
		t.Fatalf("qa-ext ?space=qa-finance = %d, want 0", n)
	}
	if n := readView("qa-owner", "/api/v1/assistant?space=qa-plain"); n != 3 {
		t.Fatalf("qa-owner ?space=qa-plain = %d, want 3", n)
	}
}
