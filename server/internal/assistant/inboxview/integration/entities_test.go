package integration_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
)

func projectEntities(t *testing.T, item inboxview.Item) []w.InboxExternalEntity {
	t.Helper()
	projected, err := inboxview.Project(t.Context(), i18n.En, []string{"one"}, inboxview.Hints{"one": item}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return projected["one"].ExternalEntities
}

func TestLarkRefReleaseChat(t *testing.T) {
	ref := inboxview.LarkRef("", 1, connector.InboxThing{Thread: "larkcli:chat:oc_example:release:abc"})
	if ref.Container != inboxview.ExternalNode("chat", "oc_example") || ref.Item.ID != "" {
		t.Fatalf("release external reference = %+v", ref)
	}
}

func TestLarkReplayMessageReleaseFromDifferentChat(t *testing.T) {
	if message := inboxview.LarkReplayMessage("larkcli:chat:oc_example", "larkcli:chat:oc_example_other:release:abc", "om_target:release:abc"); message != "" {
		t.Fatalf("replay matched a release in another chat: %q", message)
	}
}

func TestBindableExternalEntities(t *testing.T) {
	for _, tc := range []struct {
		name, label, detail string
		ref                 w.ExternalRef
		kind                w.ExternalRefKind
		code                bool
	}{
		{"GitHub pull request", "Pull request #17", "example/project", inboxview.GitHubRef(connector.InboxThing{URL: "https://github.com/example/project/pull/17"}), "pull_request", true},
		{"GitHub issue", "Issue #17", "example/project", inboxview.GitHubRef(connector.InboxThing{URL: "https://github.com/example/project/issues/17"}), "issue", true},
		{"GitLab merge request", "Merge request !17", "example/nested/project", inboxview.GitLabRef(connector.InboxThing{URL: "https://gitlab.example.org/example/nested/project/-/merge_requests/17#note_42"}), "pull_request", true},
		{"GitLab issue", "Issue #17", "example/project", inboxview.GitLabRef(connector.InboxThing{URL: "https://gitlab.com/example/project/-/issues/17"}), "issue", true},
		{"Mail thread", "Email thread", "Work mail · INBOX", w.ExternalRef{Provider: "mail", Channel: "work",
			Container: inboxview.ExternalNode("mailbox", "INBOX"), Item: inboxview.ExternalNode("thread", "example")}, "thread", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, err := externalbindingadapt.Path(tc.ref)
			if err != nil {
				t.Fatal(err)
			}
			item := inboxview.NewItem(path, "", "")
			options := projectEntities(t, item)
			route := w.InboxEntitySupervisorFirst
			if tc.code {
				route = w.InboxEntityAgentIfLive
			}
			want := w.InboxExternalEntity{Ref: path[0], Kind: tc.kind, Label: tc.label, DefaultBind: tc.code, DeliveryRoute: route}
			if len(options) != 1 || options[0] != want {
				t.Fatalf("binding options: %+v", options)
			}
			var decoded struct {
				DefaultBind *bool   `json:"default_bind"`
				Name        *string `json:"name"`
				Detail      *string `json:"detail"`
			}
			encoded, err := json.Marshal(options[0])
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.DefaultBind == nil || *decoded.DefaultBind != tc.code {
				t.Fatalf("default_bind must travel as an explicit boolean: %s, %v", encoded, err)
			}
			if decoded.Name != nil || decoded.Detail != nil {
				t.Fatalf("missing context must omit display metadata: %s", encoded)
			}
			ctx := inboxview.NewEntityContext(" Weekly\r\n release ", "", "", " Work mail ", "")
			options = projectEntities(t, item.WithEntityContext(ctx))
			want.Name, want.Detail = "Weekly release", tc.detail
			if len(options) != 1 || options[0] != want {
				t.Fatalf("binding options with context: %+v, want %+v", options, want)
			}
		})
	}
}

func TestBindableMailThreadSubject(t *testing.T) {
	ref := w.ExternalRef{Provider: "mail", Channel: "work", Container: inboxview.ExternalNode("mailbox", "INBOX"),
		Item: inboxview.ExternalNode("thread", "example")}
	for _, tc := range []struct{ title, want string }{
		{" Re: [team] Fwd:\nWeekly plan ", "Weekly plan"},
		{"回复：Re: Weekly plan", "Weekly plan"}, // i18n-ignore
		{"Re: [team] ", "Example Sender"},
		{"", "Example Sender"},
		{"（无主题）", "Example Sender"}, // i18n-ignore: title stored for mail with no subject
	} {
		ctx := inboxview.NewEntityContext(tc.title, "", " Example\tSender ", "", "")
		options := projectEntities(t, inboxview.NewItem([]w.ExternalRef{ref}, "", "").WithEntityContext(ctx))
		if len(options) != 1 || options[0].Name != tc.want || options[0].Detail != "INBOX" {
			t.Errorf("title %q: binding options %+v, want %q in INBOX", tc.title, options, tc.want)
		}
	}
}

func TestBindableLarkTopicAndChat(t *testing.T) {
	ref := inboxview.LarkRef("", 2, connector.InboxThing{Thread: "larkcli:chat:oc_example:thread:omt_example"})
	path, err := externalbindingadapt.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ title, preview, topic string }{
		{" Release\nplanning ", "Latest message", "Release planning"},
		{"Release\tTeam", "Review\nchecklist", "Review checklist"},
		{"Release Team", "", ""},
	} {
		ctx := inboxview.NewEntityContext(tc.title, " Release Team ", "Example Sender", "Work chat", tc.preview)
		options := projectEntities(t, inboxview.NewItem(path, "", "").WithEntityContext(ctx))
		if len(options) != 2 || options[0].Kind != "thread" || options[0].Label != "Chat thread" || options[0].Name != tc.topic ||
			options[0].Detail != "Release Team" || options[1].Kind != "chat" || options[1].Label != "Chat" ||
			options[1].Name != "Release Team" || options[1].Detail != "Work chat" {
			t.Errorf("title %q, preview %q: binding options %+v", tc.title, tc.preview, options)
		}
	}
}
