package taskapp

import (
	"slices"
	"testing"

	w "github.com/nwverse/persona/server/internal/assistantwire"
)

func TestProjectTaskLinksKeepsCodeIdentityAndDelivery(t *testing.T) {
	const repo = "https://github.com/example/project"
	const pr = repo + "/pull/12"
	const doc = "https://example.com/notes"
	got := projectTaskLinks([]w.TaskLinkRecord{
		{ID: "review", Kind: "github_pr", ExternalRef: "inbox:review", Role: w.TaskLinkRoleContext, URL: pr + "#review", Label: "Publish the release"},
		{ID: "issue", Kind: "github_issue", ExternalRef: "example/project#12", Role: w.TaskLinkRoleReference, URL: repo + "/issues/12"},
		{ID: "delivery", Kind: "github_pr", ExternalRef: "example/project#12", Role: w.TaskLinkRoleDelivery, URL: pr, Label: "example/project#12", DeliveryState: "merged"},
		{ID: "conflict", Kind: "github_pr", ExternalRef: "legacy:conflict", Role: w.TaskLinkRoleContext, URL: pr, Meta: w.TaskLinkMetadata(`{"inbox_item_id":"conflict"}`)},
		{ID: "note-1", Kind: "web", ExternalRef: "inbox:note-1", Role: w.TaskLinkRoleContext, URL: doc},
		{ID: "note-2", Kind: "web", ExternalRef: "inbox:note-2", Role: w.TaskLinkRoleContext, URL: doc},
	})
	var ids []w.TaskLinkID
	for _, link := range got {
		ids = append(ids, link.ID)
	}
	if !slices.Equal(ids, []w.TaskLinkID{"delivery", "issue", "note-1", "note-2"}) {
		t.Fatalf("projected link IDs = %v", ids)
	}
	if link := got[0]; link.Role != w.TaskLinkRoleDelivery || link.DeliveryState != "merged" || link.Label != "Publish the release" ||
		!slices.Equal(link.InboxItemIDs, []w.ExternalInboxItemID{"conflict", "review"}) {
		t.Fatalf("projected delivery link = %+v", link)
	}
}
