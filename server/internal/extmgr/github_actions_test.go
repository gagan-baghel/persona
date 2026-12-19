//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/proto"
)

// Exercise the actual approval operation and the sent ledger across the connector boundary.
func TestGitHubNamedActionsPostgres(t *testing.T) {
	ctx := t.Context()
	store := isolatedExtensionStore(t)
	h := newTestManager(t)
	h.store, h.opts.Store = store, store
	h.connectors = h.newConnectors(nil)
	var posts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			if r.Header.Get("Authorization") == "Bearer read-only" {
				w.Header().Set("X-OAuth-Scopes", "notifications")
			} else {
				w.Header().Set("X-OAuth-Scopes", "repo")
			}
			_, _ = w.Write([]byte(`{"login":"tester"}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"title":"Example change"}`))
		case r.Method == http.MethodPost:
			posts.Add(1)
			w.WriteHeader(http.StatusCreated)
			if strings.HasSuffix(r.URL.Path, "/reviews") {
				// GitHub may have accepted this write before the response was lost.
				_, _ = w.Write([]byte(`{"id":`))
				return
			}
			_, _ = w.Write([]byte(`{"id":3000000001,"html_url":"https://github.com/example/repo/issues/12"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	c := githubtest.Open(t, upstream.URL)
	if err := h.addConnector(c); err != nil {
		t.Fatal(err)
	}

	const comment = `{"repo":"example/repo","number":12,"body":"Looks good"}`
	const review = `{"repo":"example/repo","number":12,"body":"Looks good","event":"COMMENT"}`
	for _, tool := range []string{"comment", "review"} {
		_, err := connector.CallCatalog(ctx, c, connector.CatalogQuery{Source: "github", Tool: tool, Args: json.RawMessage(review)})
		if err == nil {
			t.Fatalf("read-only catalog accepted %s", tool)
		}
	}
	prepare := func(tool, args string) (proto.Interaction, approval.Operation) {
		t.Helper()
		var card proto.Interaction
		var op approval.Operation
		h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, pending approval.Operation) (approval.Outcome, error) {
			card, op = ix, pending
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		before := posts.Load()
		res := h.callConnector(ctx, asker{machine: "box", session: "conv1"}, tool, json.RawMessage(args))
		if res.IsError || op.Durable == nil || card.ID == "" || card.ToolName != tool || card.Format != "markdown" ||
			string(card.ToolInput) != args || !strings.Contains(card.Summary, "example/repo#12") || !strings.Contains(card.Summary, "Looks good") || posts.Load() != before {
			t.Fatalf("prepare %s: %+v, card=%+v posts=%d", tool, res, card, posts.Load())
		}
		return card, op
	}
	allow := true
	answer := proto.Resolution{Allow: &allow}
	_, stale := prepare("github_comment", comment)
	expired := stale.Durable.WithExpiresAt(time.Now().Add(-time.Second))
	if _, err := h.ExecuteDurableApproval(ctx, expired, answer); !errors.Is(err, approval.ErrNotApplied) {
		t.Fatalf("expired approval: %v", err)
	}
	if err := h.connectors.SetEnabled("github", false); err != nil {
		t.Fatal(err)
	}
	if _, err := stale.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) {
		t.Fatalf("disabled connector: %v", err)
	}
	if err := h.connectors.SetEnabled("github", true); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 0 {
		t.Fatalf("unapproved posts: %d", posts.Load())
	}

	card, approved := prepare("github_comment", comment)
	if _, err := approved.Apply(ctx, answer); err != nil {
		t.Fatal(err)
	}
	if _, err := approved.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || posts.Load() != 1 {
		t.Fatalf("duplicate: %v posts=%d", err, posts.Load())
	}

	_, unknown := prepare("github_review", review)
	if _, err := unknown.Apply(ctx, answer); err == nil || errors.Is(err, approval.ErrNotApplied) {
		t.Fatalf("uncertain review: %v", err)
	}
	if _, err := unknown.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || posts.Load() != 2 {
		t.Fatalf("uncertain retry: %v posts=%d", err, posts.Load())
	}

	_, revoked := prepare("github_comment", comment)
	if _, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "read-only"}); err != nil {
		t.Fatal(err)
	}
	waitLong(t, "read-only sign-in", func() bool { a, err := c.Auth(ctx); return err == nil && a.ScopesKnown && len(c.Actions()) == 0 })
	if _, err := revoked.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || posts.Load() != 2 {
		t.Fatalf("write grant removed: %v posts=%d", err, posts.Load())
	}
	rows, _, err := store.SentAsUsers(ctx, 0, 10, "github")
	if err != nil || len(rows) != 1 {
		t.Fatalf("ledger: %+v %v", rows, err)
	}
	row := rows[0]
	if row.Action != "github_comment" || row.MessageRef != "3000000001" || objectOf(t, row.Target)["ref"] != "example/repo#12" ||
		objectOf(t, row.LetThrough)["interaction_id"] != card.ID || objectOf(t, row.Origin)["session_id"] != "conv1" {
		t.Fatalf("lost approved write identity: %+v", row)
	}
}
