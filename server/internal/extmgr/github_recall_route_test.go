//go:build !persona_without_github && !persona_core_only && !persona_without_lark

package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
)

// Both GitHub writes return a message ref. Only the comment can be taken back.
// Check the ledger and the confirmation boundary against the real program over stdio.
func TestRecallRouteTakesBackAGitHubComment(t *testing.T) {
	needsLarkModule(t)
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" {
			_, _ = w.Write([]byte(`{"login":"tester"}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/example-org/example-repo/issues/12/comments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":3000000001,"html_url":"https://github.com/example-org/example-repo/issues/12#issuecomment-3000000001"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/example-org/example-repo/pulls/12/reviews":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":3000000002}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/example-org/example-repo/issues/comments/3000000001":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	h := newTestManager(t)
	st := newSentLedgerStore()
	h.store = st
	h.connectors = h.newConnectors([]connector.Rule{
		{Connector: "github", Action: "github_comment", Decision: connector.Allow},
		{Connector: "github", Action: "github_review", Decision: connector.Allow},
	})
	if err := h.addConnector(githubtest.Open(t, srv.URL)); err != nil {
		t.Fatal(err)
	}
	for _, write := range []struct{ action, args string }{
		{"github_comment", chatIssue12},
		{"github_review", chatReview},
	} {
		if r := h.callConnector(context.Background(), asker{}, write.action, json.RawMessage(write.args)); r.IsError {
			t.Fatalf("%s: %+v", write.action, r)
		}
	}
	rows := st.all()
	if len(rows) != 2 {
		t.Fatalf("expected both writes in the ledger, got %v", rows)
	}
	id, reviewID := rows[0].ID, rows[1].ID
	page := ledgerPage(t, h)
	if row := page[id]; row["can_recall"] != true || row["message_ref"] != "3000000001" || row["recalled_at"] != nil {
		t.Fatalf("comment before recall: %v", row)
	}
	if row := page[reviewID]; row["can_recall"] != false || row["message_ref"] != "3000000002" {
		t.Errorf("submitted review: %v", row)
	}
	refusedRecall(t, h, st, "github_review", reviewID)

	mux := h.routes()
	phone := deviceToken("dev_phone", roleFull)
	code, out := call(t, mux, "POST", recallPath(id), phone, `{"confirm":true}`)
	if item, _ := out["item"].(map[string]any); code != 200 || item["recalled_at"] == nil || item["can_recall"] != false {
		t.Fatalf("recall: %d %v", code, out)
	}
	if after := ledgerPage(t, h)[id]; after["recalled_at"] == nil || after["can_recall"] != false {
		t.Fatalf("after: %v", after)
	}
	if code, out := call(t, mux, "POST", recallPath(id), phone, `{"confirm":true}`); code != 409 || out["code"] != RecallAlreadyRecalled {
		t.Fatalf("again: %d %v", code, out)
	}
	mu.Lock()
	defer mu.Unlock()
	const token = "Bearer example-token"
	want := "POST /repos/example-org/example-repo/issues/12/comments " + token +
		"\nPOST /repos/example-org/example-repo/pulls/12/reviews " + token +
		"\nDELETE /repos/example-org/example-repo/issues/comments/3000000001 " + token
	if strings.Join(seen, "\n") != want {
		t.Fatalf("GitHub saw %v", seen)
	}
}
