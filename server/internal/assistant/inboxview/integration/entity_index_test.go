package integration_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

func TestEntityIndexMatchesFullReconciliation(t *testing.T) {
	gh := inboxview.GitHubRef(connector.InboxThing{URL: "https://github.com/org/repo/pull/19"})
	private := gh
	private.Channel = "https://enterprise.example.org"
	issue := gh
	issue.Item.Kind = w.ExternalKindIssue
	gl := inboxview.GitLabRef(connector.InboxThing{URL: "https://gitlab.com/group/sub/repo/-/merge_requests/19"})
	alias := gl
	alias.Item.Kind = "merge_request"
	privateGL := gl
	privateGL.Channel = "https://gitlab.example.org"
	custom := w.ExternalRef{Provider: "webhook", Container: inboxview.ExternalNode("source", "alpha"), Item: inboxview.ExternalNode("item", "ſigma")}
	ascii := custom
	ascii.Item.ID = "SIGMA"
	legacy := w.ExternalRef{Provider: "larkx", Container: inboxview.ExternalNode("source", "larkx"), Item: inboxview.ExternalNode("item", "oc_chat:root")}
	lark := w.ExternalRef{Provider: "lark", Container: inboxview.ExternalNode("chat", "oc_chat"), Item: inboxview.ExternalNode("thread", "root")}
	refs := []w.ExternalRef{gh, private, issue, gl, alias, privateGL, custom, ascii, legacy, lark}
	rows := make(map[string]*assistant.InboxItem)
	for i, ref := range refs {
		id := fmt.Sprintf("row-%d", i)
		rows[id] = &assistant.InboxItem{ID: id, ExternalPath: []w.ExternalRef{ref}}
	}
	for i, follow := range []w.InboxFollowExternalRef{
		"GitHub:PR/ORG/repo#19", "github:org/repo#19", "github:issue/org/repo#19",
		"https://github.com/org/repo/pull/19", "https://enterprise.example.org/org/repo/pull/19",
		"gitlab:mr/group/sub/repo!19", "gitlab:group/sub/repo#19", "gitlab:group/sub/repo!19",
		"https://gitlab.com/group/sub/repo/-/merge_requests/19/diffs",
		"https://gitlab.example.org/group/sub/repo/-/merge_requests/19",
		"webhook:item/alpha/sigma", "lark:chat/oc_chat/root", "unknown", "https://%",
	} {
		id := fmt.Sprintf("wait-%d", i)
		rows[id] = &assistant.InboxItem{ID: id, Follow: &w.InboxFollow{TargetKind: w.FollowTargetExternalEntity, ExternalRef: follow}}
	}
	rows["both"] = &assistant.InboxItem{ID: "both", ExternalPath: []w.ExternalRef{gh}, Follow: rows["wait-0"].Follow}
	indexed := 0
	index := inboxview.NewEntityIndex(rows, func(it *assistant.InboxItem) ([]w.ExternalRef, *w.InboxFollow) {
		indexed++
		return it.ExternalPath, it.Follow
	})
	index.Note("both")
	if indexed != 0 {
		t.Fatal("a batch without terminal events should not be indexed")
	}
	now := time.Now()
	plan := func(target w.ExternalRef, items map[string]*assistant.InboxItem) inboxview.EntityReconciliationPlan {
		var candidates []inboxview.EntityCandidate
		for id, item := range items {
			kind, follow, pending := inboxview.EntityFollowState(item.Follow, now)
			candidates = append(candidates, inboxview.NewEntityCandidate(id, "review", "fyi", item.DoneAt == nil,
				false, false, false, false, item.ExternalPath, kind, follow, pending, false))
		}
		return inboxview.PlanEntityStateReconciliation(nil, target, w.ExternalEntityClosed, candidates)
	}
	verify := func() {
		t.Helper()
		for _, target := range refs {
			subset := index.Candidates(target)
			if len(subset) >= len(rows) {
				t.Fatalf("did not narrow the scan for %+v", target)
			}
			got, want := plan(target, subset), plan(target, rows)
			if !slices.Equal(got.SupersedeIDs(), want.SupersedeIDs()) || !slices.Equal(got.WakeIDs(), want.WakeIDs()) {
				t.Fatalf("target %+v: indexed %+v, full scan %+v", target, got, want)
			}
		}
	}
	verify()
	if indexed != len(rows) {
		t.Fatalf("indexed %d rows, want one pass over %d", indexed, len(rows))
	}
	rows["both"].ExternalPath = []w.ExternalRef{private}
	rows["both"].Follow = rows["wait-5"].Follow
	index.Note("both")
	rows["new"] = &assistant.InboxItem{ID: "new", ExternalPath: []w.ExternalRef{issue}}
	index.Note("new")
	rows["row-0"].DoneAt = &now
	delete(rows, "row-2")
	verify()
}

// A terminal event builds the index before a review arrives, changes target
// and is superseded. A stale entry for its previous target must do nothing.
func TestEntityIndexUpdatedWhileApplyingConnector(t *testing.T) {
	s := newReleaseService(nil)
	now := time.Now().UTC()
	move := func(thread, number string) connector.InboxThing {
		return connector.InboxThing{Thread: thread, Last: number, At: now, Kind: "review_requested",
			Title: "Review", URL: "https://github.com/org/repo/pull/" + number, Tier: connector.TierFYI}
	}
	closePR := func(number string) connector.InboxThing {
		thing := move("terminal-"+number, number)
		thing.Done, thing.ThreadState = connector.DoneRead, "merged"
		return thing
	}
	collectRelease(t, s, "github", closePR("10"), move("review", "20"), move("review", "30"),
		closePR("20"), move("review", "40"), move("sibling", "40"), closePR("40"), closePR("40"))
	rows := releaseList(t, s)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want the two sibling reviews", len(rows))
	}
	for _, row := range rows {
		if len(row.ExternalPath) == 0 || row.ExternalPath[0].Item.ID != "40" || row.DoneBy != "superseded" || row.DoneAt == nil {
			t.Fatalf("row %s path %v, done by %q", row.ID, row.ExternalPath, row.DoneBy)
		}
	}
}
