//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
)

// GitHub's muted repositories are the inbox's (the manager's) mutes: the ones its options kept move there when the
// manager connects; its settings list them from there and set them there; a repository without its owner is refused.
func TestGitHubMutedReposAreTheInboxMutes(t *testing.T) {
	h := newTestManager(t)
	h.store = newKeepStore()
	h.connectors = connector.NewRegistry(nil)
	ctx := context.Background()
	gh := newGitHubForTest(t, []string{"Example-Org/Old-Site"})
	if err := h.addConnector(gh); err != nil {
		t.Fatal(err)
	}
	fm, link := connectFakeManager(t, h)
	eventually(t, 5*time.Second, "the old ones moved", func() bool {
		fm.mu.Lock()
		defer fm.mu.Unlock()
		return slices.Equal(fm.repos["github"], []string{"Example-Org/Old-Site"})
	})
	eventually(t, 5*time.Second, "GitHub's options emptied", func() bool {
		var kept struct {
			MutedRepos []string `json:"muted_repos"`
		}
		_ = json.Unmarshal(gh.Options(), &kept)
		return len(kept.MutedRepos) == 0
	})
	listed := func() []string {
		for _, info := range h.listedConnectors(ctx, true) {
			if info.ID == "github" {
				var o struct {
					MutedRepos []string `json:"muted_repos"`
				}
				_ = json.Unmarshal(info.Options, &o)
				return o.MutedRepos
			}
		}
		return nil
	}
	if got := listed(); !slices.Equal(got, []string{"Example-Org/Old-Site"}) {
		t.Fatalf("GitHub's page lists %v", got)
	}
	if err := h.setConnectorOptions(ctx, "github", json.RawMessage(`{"ci":"all","muted_repos":["example-org/new"],"ignore_branches":["train/*"]}`)); err != nil {
		t.Fatal(err)
	}
	if got := listed(); !slices.Equal(got, []string{"example-org/new"}) {
		t.Fatalf("after setting: %v", got)
	}
	var o struct {
		CI string `json:"ci"`
	}
	_ = json.Unmarshal(gh.Options(), &o)
	if o.CI != "all" {
		t.Fatalf("the CI choice did not reach GitHub: %s", gh.Options())
	}
	before := string(gh.Options())
	if err := h.setConnectorOptions(ctx, "github", json.RawMessage(`{"ci":"off","muted_repos":["nope"]}`)); err == nil || string(gh.Options()) != before {
		t.Fatal("an invalid repository must reject the entire settings change")
	}
	// Options that do not list them (no muted_repos, or null) leave the mutes as they are.
	for _, opts := range []string{`{"ci":"off"}`, `{"ci":"off","muted_repos":null}`} {
		if err := h.setConnectorOptions(ctx, "github", json.RawMessage(opts)); err != nil {
			t.Fatal(err)
		}
		if got := listed(); !slices.Equal(got, []string{"example-org/new"}) {
			t.Fatalf("after saving %s: %v", opts, got)
		}
	}
	// The manager away: GitHub lists no options (the apps draw no inbox section for it): showing none muted would be
	// untrue, and saving that would unmute every repository.
	link.drop()
	for _, info := range h.listedConnectors(ctx, true) {
		if info.ID == "github" && info.Options != nil {
			t.Fatalf("GitHub's options without the manager: %s", info.Options)
		}
	}
}

func TestGitHubCISavePreservesConcurrentInboxMute(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store := newKeepStore()
	saving, resume := make(chan struct{}), make(chan struct{})
	h := settingsTestManager(t, pausedConnectorSettingsStore{connectorSettingsStore: store, pause: func() {
		close(saving)
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}})
	fm, _ := connectFakeManager(t, h)
	fm.mu.Lock()
	fm.repos["github"] = []string{"org/initial"}
	fm.mu.Unlock()

	saved := make(chan error, 1)
	go func() { saved <- h.setConnectorOptions(ctx, "github", json.RawMessage(`{"ci":"off"}`)) }()
	waitTestSignal(t, saving, "CI save")
	// Use the second device's single-repository write while the CI commit is pending.
	muted := true
	err := h.changeConnectorSettings(ctx, "github", connectorPatch{RepoMute: &repoMuteChange{Repo: "org/other", Muted: &muted}})
	close(resume)
	if saveErr := <-saved; saveErr != nil || err != nil || ctx.Err() != nil {
		t.Fatalf("CI save: %v, mute: %v, context: %v", saveErr, err, ctx.Err())
	}
	if got := h.withGitHubMutes(ctx, h.optionsOf("github")); string(got) != `{"ci":"off","muted_repos":["org/initial","org/other"]}` {
		t.Fatalf("CI save lost the new mute: %s", got)
	}
	if got := settingsTestManager(t, store).optionsOf("github"); string(got) != `{"ci":"off"}` {
		t.Fatalf("expected only the CI preference in connector storage, got %s", got)
	}
}

func TestGitHubSettingsFailureLeavesInboxUntouched(t *testing.T) {
	for _, tc := range []struct {
		name, ci string
		store    Store
		want     int
	}{
		{"validation", "invalid", newKeepStore(), http.StatusBadRequest},
		{"storage", "off", rejectingConnectorSettingsStore{newKeepStore()}, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestManager(t)
			h.store = tc.store
			h.connectors = connector.NewRegistry(nil)
			if err := h.addConnector(newGitHubForTest(t, nil)); err != nil {
				t.Fatal(err)
			}
			a := withAssistant(h)
			body := `{"options":{"ci":"` + tc.ci + `","muted_repos":["org/open"]}}`
			if code, out := call(t, h.routes(), "PUT", "/api/v1/connectors/github/settings", h.cfg.Token, body); code != tc.want {
				t.Fatalf("settings: %d %v", code, out)
			}
			// Inbox applies mutes and files matching open items in the same call.
			if calls := a.got(assistantwire.MethodInboxRepoMutes); len(calls) != 0 {
				t.Fatalf("failed save reached Inbox and could file open items: %s", calls)
			}
		})
	}
}

func TestGitHubSingleRepoMuteUsesInboxOnly(t *testing.T) {
	h := settingsTestManager(t, rejectingConnectorSettingsStore{newKeepStore()})
	a := withAssistant(h)
	a.on(assistantwire.MethodInboxMutes, func(json.RawMessage) (any, error) {
		return assistantwire.InboxMutesResult{Mutes: []assistantwire.InboxMute{
			{ID: "other", Tag: connector.TagRepo, Name: "org/other"},
			{ID: "selected", Tag: connector.TagRepo, Name: "org/site"},
		}}, nil
	})
	mux := h.routes()
	for _, muted := range []string{"true", "false"} {
		body := `{"repo_mute":{"repo":"org/site","muted":` + muted + `}}`
		if code, out := call(t, mux, "PUT", "/api/v1/connectors/github/settings", h.cfg.Token, body); code != http.StatusOK {
			t.Fatalf("repo_mute: %d %v", code, out)
		}
	}
	var writes []string
	for _, raw := range a.got(assistantwire.MethodInboxRepoMutes) {
		var p assistantwire.InboxRepoMutes
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.Set {
			writes = append(writes, string(raw))
		}
	}
	if !slices.Equal(writes, []string{`{"source":"github","set":true,"add":true,"repos":["org/site"]}`}) {
		t.Fatalf("expected one additive write, got %v", writes)
	}
	if got := string(lastParams(a, assistantwire.MethodInboxUnmute)); got != `{"id":"selected"}` {
		t.Fatalf("unmute: %s", got)
	}
}

func TestGitHubMuteMigrationKeepsSourceOnFailure(t *testing.T) {
	ctx := t.Context()
	store := newKeepStore()
	h := settingsTestManager(t, rejectingConnectorSettingsStore{store})
	before := json.RawMessage(`{"muted_repos":["org/keep"]}`)
	if err := h.connectors.Get("github").(connector.Options).SetOptions(before); err != nil {
		t.Fatal(err)
	}
	a := withAssistant(h)
	h.githubMutes(ctx)
	if len(a.got(assistantwire.MethodInboxRepoMutes)) != 0 {
		t.Fatal("migration reached Inbox despite the failed connector save")
	}
	h.store = store
	a.on(assistantwire.MethodInboxRepoMutes, func(json.RawMessage) (any, error) { return nil, errAssistantOffline })
	h.githubMutes(ctx)
	saved, err := h.readConnectorSettings(ctx)
	if err != nil || string(saved.Options["github"]) != string(before) || string(h.optionsOf("github")) != string(before) {
		t.Fatalf("lost the migration source after Inbox refused it: %s, %v", saved.Options["github"], err)
	}
}

func TestGitHubMuteSettingsAfterImportTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newKeepStore()
		before := json.RawMessage(`{"ci":"mine","muted_repos":["org/keep"]}`)
		if err := store.PutSetting(t.Context(), connectorSettingsKey, connectorSettings{Options: map[string]json.RawMessage{"github": before}}); err != nil {
			t.Fatal(err)
		}
		h := settingsTestManager(t, store)
		var timeout error
		h.opts.Assistant = func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodInboxRepoMutes {
				t.Fatalf("unexpected call: %s", method)
			}
			<-ctx.Done() // let the startup deadline expire on the virtual clock
			timeout = ctx.Err()
			return nil, timeout
		}
		h.inboxManagerConnected()
		checkOptions := func(want json.RawMessage) {
			t.Helper()
			saved, err := h.readConnectorSettings(t.Context())
			if err != nil || !sameValue(saved.Options["github"], want) || !sameValue(h.optionsOf("github"), want) {
				t.Fatalf("want %s, got stored %s, live %s: %v", want, saved.Options["github"], h.optionsOf("github"), err)
			}
		}
		if timeout != context.DeadlineExceeded {
			t.Fatalf("startup did not exhaust the import deadline: %v", timeout)
		}
		checkOptions(before)

		// Keep the pending import across CI edits until the owner explicitly clears it.
		a := withAssistant(h)
		save := func(opts string) {
			t.Helper()
			if err := h.setConnectorOptions(t.Context(), "github", json.RawMessage(opts)); err != nil {
				t.Fatal(err)
			}
		}
		save(`{"ci":"off"}`)
		checkOptions(json.RawMessage(`{"ci":"off","muted_repos":["org/keep"]}`))
		save(`{"ci":"all","muted_repos":null}`)
		checkOptions(json.RawMessage(`{"ci":"all","muted_repos":["org/keep"]}`))
		if calls := a.got(assistantwire.MethodInboxRepoMutes); len(calls) != 0 {
			t.Fatalf("CI saves touched Inbox: %s", calls)
		}
		save(`{"ci":"all","muted_repos":[]}`)
		checkOptions(json.RawMessage(`{"ci":"all","muted_repos":[]}`))
		restarted := settingsTestManager(t, store)
		restarted.opts.Assistant = h.opts.Assistant
		restarted.inboxManagerConnected()
		if calls := a.got(assistantwire.MethodInboxRepoMutes); len(calls) != 1 || string(calls[0]) != `{"source":"github","set":true}` {
			t.Fatalf("expected one clear and no import after restart, got %s", calls)
		}
	})
}

func TestGitHubMuteMigrationRetriesAfterCancellationPostgres(t *testing.T) {
	store := isolatedExtensionStore(t)
	before := json.RawMessage(`{"options":{"github":{"muted_repos":["org/keep"]}}}`)
	if err := store.PutSetting(t.Context(), connectorSettingsKey, before); err != nil {
		t.Fatal(err)
	}
	h := settingsTestManager(t, store)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	withAssistant(h).on(assistantwire.MethodInboxRepoMutes, func(json.RawMessage) (any, error) {
		cancel()
		return nil, ctx.Err()
	})
	h.githubMutes(ctx)
	if ctx.Err() == nil {
		t.Fatal("migration never reached Inbox")
	}

	// A fresh manager can retry only from the persisted options.
	restarted := settingsTestManager(t, store)
	a := withAssistant(restarted)
	restarted.githubMutes(t.Context())
	var retry assistantwire.InboxRepoMutes
	raw := lastParams(a, assistantwire.MethodInboxRepoMutes)
	if json.Unmarshal(raw, &retry) != nil || !retry.Set || !retry.Add || !slices.Equal(retry.Repos, []string{"org/keep"}) {
		t.Fatalf("missing additive migration after restart: %s", raw)
	}
}

// newGitHubForTest is the GitHub connector with repositories its options still mute (as before they moved).
func newGitHubForTest(t *testing.T, muted []string) *proc.Conn {
	t.Helper()
	c := signedInGitHub(t)
	raw, _ := json.Marshal(githubwire.InboxOptions{MutedRepos: muted})
	if err := c.SetOptions(raw); err != nil {
		t.Fatal(err)
	}
	return c
}
