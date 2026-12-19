package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestNormalizeExternalRefKeyAndStructuredMatch(t *testing.T) {
	cases := []struct {
		raw      string
		wantKey  string
		wantProv w.ExternalProvider
		wantKind w.ExternalRefKind
		wantOK   bool
	}{
		{
			raw:      "https://github.com/Owner/Repo/pull/42/files?w=1#diff-123",
			wantKey:  "https://github.com/owner/repo/pull/42",
			wantProv: "github",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://gitlab.example.com/Group/Sub/App/-/merge_requests/19/diffs#note_5",
			wantKey:  "https://gitlab.example.com/group/sub/app/-/merge_requests/19",
			wantProv: "gitlab",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://gitlab.com/Team/App/merge_requests/7/commits",
			wantKey:  "https://gitlab.com/team/app/-/merge_requests/7",
			wantProv: "gitlab",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://git.example.com/Org/App/merge_requests/88/pipelines",
			wantKey:  "https://git.example.com/org/app/merge_requests/88",
			wantProv: "git",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://codeberg.org/Owner/Repo/pulls/12/files",
			wantKey:  "https://codeberg.org/owner/repo/pulls/12",
			wantProv: "git",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:    "https://user:secret@gitlab.example.com/group/app/-/merge_requests/19",
			wantOK: false,
		},
		{
			raw:    "not a url",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		gotKey, gotProv, gotKind, gotOK := inboxview.NormalizeExternalRefKey(tc.raw)
		if gotOK != tc.wantOK || gotKey != tc.wantKey || gotProv != tc.wantProv || gotKind != tc.wantKind {
			t.Errorf("NormalizeExternalRefKey(%q) = (%q,%q,%q,%v), want (%q,%q,%q,%v)",
				tc.raw, gotKey, gotProv, gotKind, gotOK, tc.wantKey, tc.wantProv, tc.wantKind, tc.wantOK)
		}
	}

	// Structured ExternalPath for GitHub and GitLab normalizes to the exact same key as URLs.
	ghKey, _, _, ghOK := inboxview.CanonicalStructuredRef(w.ExternalRef{
		Provider:  "github",
		Channel:   "https://github.com",
		Container: inboxview.ExternalNode("repository", "Owner/Repo"),
		Item:      inboxview.ExternalNode("pull_request", "42"),
	})
	if !ghOK || ghKey != "https://github.com/owner/repo/pull/42" {
		t.Fatalf("GitHub structured ref = (%q, %v), want canonical PR URL", ghKey, ghOK)
	}
	glKey, _, _, glOK := inboxview.CanonicalStructuredRef(w.ExternalRef{
		Provider:  "gitlab",
		Channel:   "https://gitlab.example.com",
		Container: inboxview.ExternalNode("repository", "Group/Sub/App"),
		Item:      inboxview.ExternalNode("pull_request", "19"),
	})
	if !glOK || glKey != "https://gitlab.example.com/group/sub/app/-/merge_requests/19" {
		t.Fatalf("GitLab structured ref = (%q, %v), want canonical MR URL", glKey, glOK)
	}

	// Container-only refs (no Item.ID) must NOT form a grouping key.
	if key, _, _, ok := inboxview.CanonicalStructuredRef(w.ExternalRef{
		Provider:  "lark",
		Container: inboxview.ExternalNode("chat", "oc_general"),
	}); ok || key != "" {
		t.Fatalf("container-only ref should not group, got (%q, %v)", key, ok)
	}
}

func TestGroupByExternalRefCrossSourceAndNoContainerCollision(t *testing.T) {
	t1 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	rows := []inboxview.GroupRow{
		inboxview.NewGroupRow(
			"gitlab:mr:19", "gitlab", "bot", "Fix cache invalidation", "gitlab-bot", "fyi",
			strings.Repeat("a", 250), t1, true, "v1",
			[]w.ExternalRef{{
				Provider:  "gitlab",
				Channel:   "https://gitlab.example.com",
				Container: inboxview.ExternalNode("repository", "Group/Sub/App"),
				Item:      inboxview.ExternalNode("pull_request", "19"),
			}},
			nil, nil,
		),
		inboxview.NewGroupRow(
			"chat:dm:1", "chat", "dm", "Please review MR !19", "alice", "action",
			"Can you check https://gitlab.example.com/group/sub/app/-/merge_requests/19/diffs#note_8 ?", t3, true, "v2",
			nil, nil,
			[]string{"Please review MR !19", "Can you check https://gitlab.example.com/group/sub/app/-/merge_requests/19/diffs#note_8 ?"},
		),
		inboxview.NewGroupRow(
			"mail:thread:1", "mail", "mail", "Pipeline passed on !19", "ci", "noise",
			"Done", t2, false, "v3",
			nil, []string{"https://gitlab.example.com/group/sub/app/-/merge_requests/19/pipelines"}, nil,
		),
		// Two unrelated DMs from the same sender with NO shared external_ref must NEVER group together.
		inboxview.NewGroupRow(
			"chat:dm:2", "chat", "dm", "Lunch plans", "alice", "action", "Noon?", t2, true, "v4", nil, nil, []string{"Lunch plans", "Noon?"},
		),
		inboxview.NewGroupRow(
			"chat:dm:3", "chat", "dm", "Roadmap sync", "alice", "action", "Tomorrow?", t3, true, "v5", nil, nil, []string{"Roadmap sync", "Tomorrow?"},
		),
	}

	groups := inboxview.GroupByExternalRef(rows, "", 2)
	if len(groups) != 1 {
		t.Fatalf("got %d groups, want 1: %+v", len(groups), groups)
	}
	g := groups[0]
	if g.ExternalRef != "https://gitlab.example.com/group/sub/app/-/merge_requests/19" || g.Count != 3 || g.OpenCount != 2 || g.HighestTier != "action" {
		t.Fatalf("unexpected group summary: %+v", g)
	}
	if len(g.Members) != 3 || g.Members[0].ID != "chat:dm:1" || g.Members[1].ID != "mail:thread:1" || g.Members[2].ID != "gitlab:mr:19" {
		t.Fatalf("members not ordered newest-first: %+v", g.Members)
	}
	if len([]rune(g.Members[2].Summary)) > 200 {
		t.Fatalf("member summary was not bounded to 200 runes: len=%d", len([]rune(g.Members[2].Summary)))
	}

	// Filtering by raw variant URL normalizes to the same group.
	filtered := inboxview.GroupByExternalRef(rows, "https://gitlab.example.com/GROUP/sub/app/-/merge_requests/19/commits", 1)
	if len(filtered) != 1 || filtered[0].Count != 3 {
		t.Fatalf("filtered groups = %+v, want 1 group of 3", filtered)
	}
}

type groupTestHub struct {
	configJSON json.RawMessage
}

func (groupTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Locale: "en"}, nil
}
func (h groupTestHub) AppCall(_ context.Context, call assistant.AppCall) (json.RawMessage, error) {
	if call.Method == w.InboxConfigMethod {
		if len(h.configJSON) > 0 {
			return h.configJSON, nil
		}
		return json.RawMessage(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected app call %s", call.Method)
}
func (groupTestHub) Tell(string, any) error                                  { return nil }
func (groupTestHub) Broadcast(context.Context, assistant.Broadcast)          {}
func (groupTestHub) InboxChanged(context.Context, w.InboxChanged)            {}
func (groupTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (groupTestHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return nil, errors.New("no devices")
}
func (groupTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (groupTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func TestInboxGroupsHTTPReadOnlyNoContextTruncationAndConcurrentRace(t *testing.T) {
	ctx := t.Context()
	svc := assistant.New(assistant.Options{Hub: groupTestHub{}, Modules: []modapi.Module{}})

	now := time.Now().UTC().Truncate(time.Second)
	longBodyA := strings.Repeat("A", 4500)
	longBodyB := strings.Repeat("B", 4500)
	if err := svc.InboxCollected(ctx, w.InboxRound{
		Epoch: "ep-groups",
		Seq:   1,
		Round: w.RoundFull,
		Sources: []w.InboxSource{
			{
				ID: "github", Name: "GitHub",
				Things: []connector.InboxThing{{
					Thread:  "org/repo#77",
					Kind:    assistant.KindBot,
					Title:   "PR #77 review requested",
					Sender:  "github",
					Preview: "Review requested on PR #77",
					Context: longBodyA,
					URL:     "https://github.com/org/repo/pull/77",
					Last:    "e1",
					At:      now.Add(-5 * time.Minute),
				}},
			},
			{
				ID: "chat", Name: "Chat",
				Things: []connector.InboxThing{{
					Thread:  "dm:bob",
					Kind:    assistant.KindDM,
					Title:   "Please take a look at https://github.com/Org/Repo/pull/77/files",
					Sender:  "bob",
					Preview: "Quick check on https://github.com/Org/Repo/pull/77/checks",
					Context: longBodyB,
					Last:    "e2",
					At:      now.Add(-2 * time.Minute),
				}},
			},
		},
	}); err != nil {
		t.Fatalf("InboxCollected: %v", err)
	}

	// Concurrent reads under -race must succeed without mutating items or truncating Context.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			path := "/api/v1/inbox/groups?sources=all"
			if idx%2 == 1 {
				path += "&ref=" + url.QueryEscape("https://github.com/org/repo/pull/77/commits")
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set(assistant.RoleHeader, "full")
			svc.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("GET %s returned %d: %s", path, rec.Code, rec.Body.String())
				return
			}
			var reply w.InboxExternalGroupsReply
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
				t.Errorf("decode reply: %v", err)
				return
			}
			if len(reply.Groups) != 1 || reply.Groups[0].Count != 2 || reply.Groups[0].ExternalRef != "https://github.com/org/repo/pull/77" {
				t.Errorf("unexpected groups: %+v", reply.Groups)
			}
		}(i)
	}
	wg.Wait()

	// Verify both underlying rows remain completely unmutated (not merged, full Context preserved, ReplyContextTruncated false).
	listRec := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/inbox?sources=all", nil)
	listReq.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(listRec, listReq)
	var list struct {
		Items []assistant.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode inbox list: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("expected 2 unmerged items, got %d", len(list.Items))
	}
	for _, it := range list.Items {
		if it.MergedInto != "" || len(it.MergedFrom) != 0 || it.ReplyContextTruncated {
			t.Fatalf("read-only grouping mutated item %s: merged_into=%q merged_from=%d truncated=%v",
				it.ID, it.MergedInto, len(it.MergedFrom), it.ReplyContextTruncated)
		}
	}

	// Bad min_items returns 400 and localizes across en, zh-Hans and ja.
	badRec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/groups?min_items=0", nil)
	badReq.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid min_items returned %d, want 400", badRec.Code)
	}
	_, qErr := inboxview.ParseGroupQuery(url.Values{"min_items": {"0"}})
	if qErr == nil {
		t.Fatal("expected ParseGroupQuery error for min_items=0")
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		want := i18n.T(lang, "inbox-errors.group_min_items", i18n.Args{"max": 100})
		if got := i18n.Localize(qErr, lang); got != want {
			t.Fatalf("Localize(min_items err, %s) = %q, want %q", lang, got, want)
		}
	}
}

func TestInboxGroupsSuppressesLarkDuplicatesRace(t *testing.T) {
	ctx := t.Context()
	svc := assistant.New(assistant.Options{Hub: groupTestHub{}, Modules: []modapi.Module{}})

	at := time.Now().UTC().Truncate(time.Minute)
	const firstLine = "@Alex Could you review https://github.com/org/repo/pull/88 today?"
	const secondLine = "The release branch depends on this fix."
	cliThing := connector.InboxThing{
		Thread:  "cli-topic",
		Kind:    assistant.KindMention,
		Title:   "Project group",
		Sender:  "Jamie",
		Last:    "om_test_dup",
		Preview: firstLine,
		Context: "Preamble\n\nCurrent messages (new activity):\n[" + at.Format(time.RFC3339) + "] Jamie（@了我）: " + // i18n-ignore: stored source marker
			firstLine + "\n" + secondLine + "\n\nBackground history (context only, not new requests):\nEarlier activity.",
		At:       at,
		Tier:     connector.TierAction,
		CanReply: true,
		Tags: []connector.Tag{
			{Key: connector.TagChat, Value: "oc_test", Name: "Project group"},
			{Key: connector.TagSender, Value: "ou_test", Name: "Jamie"},
		},
	}
	larkxThing := connector.InboxThing{
		Thread:   "5678",
		Kind:     assistant.KindMention,
		Title:    "Project group",
		Sender:   "Jamie",
		Last:     "1234",
		Preview:  firstLine + "\n" + secondLine,
		Context:  "Jamie: " + firstLine + "\n" + secondLine,
		At:       at.Add(20 * time.Second),
		Tier:     connector.TierAction,
		CanReply: true,
		Tags: []connector.Tag{
			{Key: connector.TagChat, Value: "5678", Name: "Project group"},
			{Key: connector.TagSender, Value: "9012", Name: "Jamie"},
		},
	}

	// Step 1: only the paired duplicate mention exists; default min_items=2 must return 0 groups,
	// and min_items=1 must count it once (keeping larkx, suppressing larkcli).
	if err := svc.InboxCollected(ctx, w.InboxRound{
		Epoch: "ep-lark-dup",
		Seq:   1,
		Round: w.RoundFull,
		Sources: []w.InboxSource{
			{ID: "larkcli", Name: "Lark CLI", Things: []connector.InboxThing{cliThing}},
			{ID: "larkx", Name: "Lark", Things: []connector.InboxThing{larkxThing}},
		},
	}); err != nil {
		t.Fatalf("InboxCollected step 1: %v", err)
	}

	getGroups := func(path string) (w.InboxExternalGroupsReply, error) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			return w.InboxExternalGroupsReply{}, fmt.Errorf("GET %s returned %d: %s", path, rec.Code, rec.Body.String())
		}
		var reply w.InboxExternalGroupsReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			return w.InboxExternalGroupsReply{}, fmt.Errorf("decode %s: %w", path, err)
		}
		return reply, nil
	}

	reply, err := getGroups("/api/v1/inbox/groups?sources=all")
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Groups) != 0 {
		t.Fatalf("duplicate lark mention should not form a 2-member group: %+v", reply.Groups)
	}
	single, err := getGroups("/api/v1/inbox/groups?sources=all&ref=" + url.QueryEscape("https://github.com/org/repo/pull/88"))
	if err != nil {
		t.Fatal(err)
	}
	if len(single.Groups) != 1 || single.Groups[0].Count != 1 || single.Groups[0].OpenCount != 1 || len(single.Groups[0].Members) != 1 {
		t.Fatalf("expected 1 deduplicated member, got %+v", single.Groups)
	}
	if single.Groups[0].Members[0].Source != "larkx" {
		t.Fatalf("expected surviving member from larkx, got %+v", single.Groups[0].Members[0])
	}

	// Step 2: add a distinct GitHub row referencing the same PR; concurrent reads under -race
	// must report exactly 2 members (github + larkx), never 3.
	if err := svc.InboxCollected(ctx, w.InboxRound{
		Epoch: "ep-lark-dup",
		Seq:   2,
		Round: w.RoundFull,
		Sources: []w.InboxSource{
			{ID: "larkcli", Name: "Lark CLI", Things: []connector.InboxThing{cliThing}},
			{ID: "larkx", Name: "Lark", Things: []connector.InboxThing{larkxThing}},
			{
				ID: "github", Name: "GitHub",
				Things: []connector.InboxThing{{
					Thread:  "org/repo#88",
					Kind:    assistant.KindBot,
					Title:   "PR #88 review requested",
					Sender:  "github",
					Preview: "Review requested on PR #88",
					URL:     "https://github.com/org/repo/pull/88",
					Last:    "gh-88",
					At:      at.Add(30 * time.Second),
				}},
			},
		},
	}); err != nil {
		t.Fatalf("InboxCollected step 2: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reply, err := getGroups("/api/v1/inbox/groups?sources=all")
			if err != nil {
				t.Error(err)
				return
			}
			if len(reply.Groups) != 1 {
				t.Errorf("expected 1 group, got %+v", reply.Groups)
				return
			}
			g := reply.Groups[0]
			if g.ExternalRef != "https://github.com/org/repo/pull/88" || g.Count != 2 || g.OpenCount != 2 || len(g.Members) != 2 {
				t.Errorf("expected count=2 open_count=2 (github+larkx), got %+v", g)
				return
			}
			for _, m := range g.Members {
				if m.Source == "larkcli" {
					t.Errorf("suppressed larkcli duplicate leaked into group members: %+v", g.Members)
				}
			}
		}()
	}
	wg.Wait()
}
