package taskapp_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

func TestInboxCodeSourcesUseTheNotificationObject(t *testing.T) {
	prose := connector.InboxThing{Thread: "example/web#17", Context: "See https://github.com/example/other/pull/17",
		Tags: []connector.Tag{{Key: connector.TagRepo, Value: "example/web"}}}
	if ref := inboxview.GitHubRef(prose); ref.Item != (w.ExternalRefNode{}) || ref.Container.ID != "example/web" {
		t.Fatalf("prose selected an object: %+v", ref)
	}
	enterprise := inboxview.GitHubRef(connector.InboxThing{URL: "https://code.example.com/example/web/issues/17"})
	if enterprise.Channel != "https://code.example.com" || enterprise.Item.Kind != w.ExternalKindIssue || enterprise.Item.ID != "17" {
		t.Fatalf("GitHub Enterprise issue was not recognized: %+v", enterprise)
	}
	gitlab := inboxview.GitLabRef(connector.InboxThing{OpenURL: "https://code.example.com/org/team/web/-/merge_requests/23#note_1"})
	if gitlab.Provider != "gitlab" || gitlab.Container.ID != "org/team/web" || gitlab.Item.ID != "23" ||
		!taskapp.DirectExternalAgent(gitlab, w.ExternalDeliveryAuto, false) {
		t.Fatalf("GitLab review entity was not recognized: %+v", gitlab)
	}
}
