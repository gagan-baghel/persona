package repositorystore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
)

// The supervised edit guard lets a closed unmerged redundant delivery PR be
// demoted only when the context carries live-built release keys. This mirrors
// the #34570/#34764 deadlock without trusting any caller claim.
func TestSupervisedDeliveryReleaseKeyAuthorizesDemotion(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	const task = "release-key"
	mainPR := "https://github.com/o/r/pull/34570"
	deadPR := "https://github.com/o/r/pull/34764"
	openPR := "https://github.com/o/r/pull/34800"
	if err := d.CreateTodo(ctx, db.TodoRow{ID: task, Title: "Deliver", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	set, _, err := d.ImportTodoRepositoryLinkDetails(ctx, task, []repository.LinkInput{
		{URL: mainPR, Role: repository.LinkRoleDelivery},
		{URL: deadPR, Role: repository.LinkRoleDelivery},
		{URL: openPR, Role: repository.LinkRoleDelivery},
	}, "explicit")
	if err != nil {
		t.Fatal(err)
	}
	repoID := set.Repositories[0].RepoID
	deadKey := repository.CanonicalPR(deadPR)

	// SetTodoRepositoryLinks replaces the whole link list, so every retained
	// link must be carried unchanged. The only intended edit is deadPR->reference.
	fullLinks := func(deadRole string) []repository.LinkInput {
		return []repository.LinkInput{
			{URL: mainPR, Role: repository.LinkRoleDelivery},
			{URL: deadPR, Role: deadRole},
			{URL: openPR, Role: repository.LinkRoleDelivery},
		}
	}

	// Without keys the supervised demotion stays blocked even when the other
	// links are retained, so the rejection is specifically the role demotion.
	supervised := WithSupervisedLinkEdit(ctx)
	if _, err := d.SetTodoRepositoryLinks(supervised, task, repoID, repository.LinksInput{
		ExpectedRevision: &set.Revision,
		Links:            fullLinks(repository.LinkRoleReference),
	}); err == nil || !strings.Contains(err.Error(), "only the owner can remove or reclassify") {
		t.Fatalf("unguarded demotion: %v", err)
	}

	authorized := WithDeliveryReleaseKeys(supervised, map[string]bool{deadKey: true})
	next, err := d.SetTodoRepositoryLinks(authorized, task, repoID, repository.LinksInput{
		ExpectedRevision: &set.Revision,
		Links:            fullLinks(repository.LinkRoleReference),
	})
	if err != nil {
		t.Fatalf("key-backed demotion rejected: %v", err)
	}
	if got := linkRoleInSet(t, next, deadPR); got != repository.LinkRoleReference {
		t.Fatalf("dead PR role = %q, want reference", got)
	}
	if got := linkRoleInSet(t, next, mainPR); got != "" {
		t.Fatalf("merged sibling role changed: %q", got)
	}
	if got := linkRoleInSet(t, next, openPR); got != "" {
		t.Fatalf("open PR role changed: %q", got)
	}
}

// A key for another URL, or an empty key set, must not authorize the demotion.
func TestSupervisedDeliveryReleaseKeyRejectsWrongKey(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	const task = "release-wrong-key"
	deadPR := "https://github.com/o/r/pull/34764"
	if err := d.CreateTodo(ctx, db.TodoRow{ID: task, Title: "Deliver", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	set, _, err := d.ImportTodoRepositoryLinkDetails(ctx, task, []repository.LinkInput{
		{URL: "https://github.com/o/r/pull/34570", Role: repository.LinkRoleDelivery},
		{URL: deadPR, Role: repository.LinkRoleDelivery},
	}, "explicit")
	if err != nil {
		t.Fatal(err)
	}
	repoID := set.Repositories[0].RepoID
	mainPR := "https://github.com/o/r/pull/34570"
	// Carry the retained main link unchanged so the rejection is specifically
	// the dead-PR demotion, not an incidental removal of the sibling.
	fullLinks := []repository.LinkInput{
		{URL: mainPR, Role: repository.LinkRoleDelivery},
		{URL: deadPR, Role: repository.LinkRoleReference},
	}
	for _, keys := range []map[string]bool{
		nil,
		{},
		{"https://github.com/o/r/pull/99999": true},
	} {
		auth := WithDeliveryReleaseKeys(WithSupervisedLinkEdit(ctx), keys)
		_, err := d.SetTodoRepositoryLinks(auth, task, repoID, repository.LinksInput{
			ExpectedRevision: &set.Revision,
			Links:            fullLinks,
		})
		if err == nil {
			t.Fatalf("keys %+v must not authorize demotion", keys)
		}
	}
}

// DeliveryReleaseKeys aggregates live reads over every delivery link and
// fails closed when the merged sibling cannot be read.
func TestDeliveryReleaseKeysFromLiveReader(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const task = "release-read"
	mainPR := "https://github.com/o/r/pull/1"
	deadPR := "https://github.com/o/r/pull/2"
	if err := d.CreateTodo(ctx, db.TodoRow{ID: task, Title: "Deliver", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ImportTodoRepositoryLinkDetails(ctx, task, []repository.LinkInput{
		{URL: mainPR, Role: repository.LinkRoleDelivery},
		{URL: deadPR, Role: repository.LinkRoleDelivery},
	}, "explicit"); err != nil {
		t.Fatal(err)
	}
	keys, err := d.DeliveryReleaseKeys(ctx, task, func(_ context.Context, u string) (repository.ReviewStatus, error) {
		switch repository.CanonicalPR(u) {
		case repository.CanonicalPR(mainPR):
			return repository.ReviewStatus{State: repository.ReviewMerged}, nil
		case repository.CanonicalPR(deadPR):
			return repository.ReviewStatus{State: repository.ReviewClosed}, nil
		default:
			return repository.ReviewStatus{}, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !keys[repository.CanonicalPR(deadPR)] {
		t.Fatalf("keys = %+v, want dead target released", keys)
	}

	failKeys, err := d.DeliveryReleaseKeys(ctx, task, func(_ context.Context, u string) (repository.ReviewStatus, error) {
		if repository.CanonicalPR(u) == repository.CanonicalPR(mainPR) {
			return repository.ReviewStatus{}, context.DeadlineExceeded
		}
		return repository.ReviewStatus{State: repository.ReviewClosed}, nil
	})
	if err != nil || len(failKeys) != 0 {
		t.Fatalf("unreadable sibling must fail closed: keys=%+v err=%v", failKeys, err)
	}
}

func linkRoleInSet(t *testing.T, set repository.TaskSet, url string) string {
	t.Helper()
	for _, row := range set.Repositories {
		for _, l := range row.Links {
			if l.CanonicalURL == repository.CanonicalPR(url) {
				return l.Role
			}
		}
	}
	t.Fatalf("link %s missing from set", url)
	return ""
}
