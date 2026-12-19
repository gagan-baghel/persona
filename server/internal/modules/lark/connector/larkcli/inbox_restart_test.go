package larkcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

// A restart after Poll has saved its cursor/seen ledger but before the manager
// collects the memory-only things must not permanently lose the new message.
func TestInboxRestartRecoversUncollectedItems(t *testing.T) {
	store := &inboxStateStore{}
	first := inboxTestConnector(t, "inbox")
	first.SetStateStore(store)
	moved, err := first.Poll(context.Background())
	if err != nil || !moved {
		t.Fatalf("first poll: moved=%v err=%v", moved, err)
	}
	const thread = "larkcli:chat:oc_example_dm"
	first.inboxMu.Lock()
	want, ok := first.inboxThings[thread]
	first.inboxMu.Unlock()
	if !ok || want.Last != "om_example_direct" || want.Done != "" {
		t.Fatalf("fixture did not produce the unresolved direct message: %+v", want)
	}

	// Model a process restart here: all connector memory is gone, while the
	// cursor and seen IDs already saved by Poll survive in the shared store.
	second := inboxTestConnector(t, "inbox")
	second.SetStateStore(store)
	if _, err := second.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := inboxThings(t, second)
	got, ok := after[thread]
	if !ok || got.Last != want.Last || got.Done != "" {
		t.Fatalf("new message lost across restart: before=%+v after=%#v", want, after)
	}
}

func TestInboxStalePageToken(t *testing.T) {
	const staleToken = "expired-page"
	const start = "2030-01-01T11:55:00Z"
	for _, tc := range []struct {
		name           string
		scenario       string
		wantKind       adapter.ErrorKind
		wantTokens     []string
		wantSavedToken string
	}{
		{"watch delivers recovered messages", "inbox_stale_page", "", []string{staleToken, ""}, ""},
		{"retry returns its error", "inbox_stale_page_retry_fails", adapter.KindRateLimited, []string{staleToken, ""}, ""},
		{"restart is bounded per round", "inbox_stale_page_again", adapter.KindStalePageToken, []string{staleToken, "", "page-two"}, ""},
		{"other errors keep the token", "rate_limited", adapter.KindRateLimited, []string{staleToken}, staleToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "args.log")
			t.Setenv("LARKCLI_FAKE_LOG", logPath)
			c := inboxTestConnector(t, tc.scenario)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			store := &inboxStateStore{}
			if err := store.PutSetting(ctx, inboxStateKey, persistedInboxState{Cursor: start, PageToken: staleToken, TopicsSeeded: true}); err != nil {
				t.Fatal(err)
			}
			c.SetStateStore(store)

			if tc.wantKind == "" {
				var scope connectorwire.Scope
				err := c.Watch(ctx, func(got connectorwire.Scope) {
					scope = got
					cancel()
				})
				if err != nil || scope != connectorwire.ScopeInbox {
					t.Fatalf("watch = scope=%q err=%v", scope, err)
				}
				if _, ok := inboxThings(t, c)["larkcli:chat:oc_example_group:thread:omt_topic_one"]; !ok {
					t.Fatal("restarted search did not deliver the mention")
				}
			} else if _, err := c.Poll(ctx); adapter.KindOf(err) != tc.wantKind {
				t.Fatalf("poll error = %v, want kind %q", err, tc.wantKind)
			}

			var saved persistedInboxState
			if ok, err := store.Setting(context.Background(), inboxStateKey, &saved); err != nil || !ok {
				t.Fatalf("read saved inbox state: ok=%v err=%v", ok, err)
			}
			cached := c.inboxStateForTests()
			if saved.PageToken != tc.wantSavedToken || cached.PageToken != tc.wantSavedToken {
				t.Fatalf("page token: stored=%q cached=%q want=%q", saved.PageToken, cached.PageToken, tc.wantSavedToken)
			}
			if tc.wantKind != "" && (saved.Cursor != start || cached.Cursor != start) {
				t.Fatalf("failed round changed the search window: stored=%q cached=%q", saved.Cursor, cached.Cursor)
			}

			raw, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			var searches []string
			for _, call := range strings.Split(string(raw), "\n") {
				if strings.Contains(call, "+messages-search") {
					searches = append(searches, " "+call+" ")
				}
			}
			if len(searches) != len(tc.wantTokens) {
				t.Fatalf("search calls = %q, want %d", searches, len(tc.wantTokens))
			}
			for i, token := range tc.wantTokens {
				call := searches[i]
				if !strings.Contains(call, " --start "+start+" ") ||
					(token == "" && strings.Contains(call, " --page-token ")) ||
					(token != "" && !strings.Contains(call, " --page-token "+token+" ")) {
					t.Fatalf("search %d = %q, want start %q and token %q", i+1, call, start, token)
				}
			}
		})
	}
}
