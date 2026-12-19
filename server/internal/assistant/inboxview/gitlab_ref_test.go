package inboxview_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

func TestGitLabRefNormalization(t *testing.T) {
	cases := []struct {
		name      string
		thing     connector.InboxThing
		wantEmpty bool
		wantChan  string
		wantRepo  string
		wantKind  assistantwire.ExternalRefKind
		wantID    assistantwire.ExternalRefID
	}{
		{
			name:     "nested group canonical MR",
			thing:    connector.InboxThing{URL: "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42"},
			wantChan: "https://gitlab.example.com",
			wantRepo: "group/sub/project",
			wantKind: "pull_request",
			wantID:   "42",
		},
		{
			name:     "nested group MR diffs subpath with query and fragment",
			thing:    connector.InboxThing{URL: "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/diffs?view=parallel#note_9"},
			wantChan: "https://gitlab.example.com",
			wantRepo: "group/sub/project",
			wantKind: "pull_request",
			wantID:   "42",
		},
		{
			name:     "MR commits subpath with trailing slash",
			thing:    connector.InboxThing{OpenURL: "https://gitlab.example.com/Group/Project/-/merge_requests/19/commits/"},
			wantChan: "https://gitlab.example.com",
			wantRepo: "group/project",
			wantKind: "pull_request",
			wantID:   "19",
		},
		{
			name:     "MR pipelines subpath via external_object tag",
			thing:    connector.InboxThing{Tags: []connector.Tag{{Key: connector.TagExternalObject, Value: "https://gitlab.example.com/Org/App/-/merge_requests/7/pipelines"}}},
			wantChan: "https://gitlab.example.com",
			wantRepo: "org/app",
			wantKind: "pull_request",
			wantID:   "7",
		},
		{
			name:     "gitlab.com legacy MR path with notes subpath",
			thing:    connector.InboxThing{URL: "https://gitlab.com/Group/Sub/App/merge_requests/88/notes"},
			wantChan: "https://gitlab.com",
			wantRepo: "group/sub/app",
			wantKind: "pull_request",
			wantID:   "88",
		},
		{
			name:     "www.gitlab.com MR with overview subpath",
			thing:    connector.InboxThing{URL: "https://www.gitlab.com/Group/App/-/merge_requests/11/overview"},
			wantChan: "https://gitlab.com",
			wantRepo: "group/app",
			wantKind: "pull_request",
			wantID:   "11",
		},
		{
			name:     "GitLab issue with trailing slash",
			thing:    connector.InboxThing{URL: "https://gitlab.example.com/Group/App/-/issues/55/"},
			wantChan: "https://gitlab.example.com",
			wantRepo: "group/app",
			wantKind: "issue",
			wantID:   "55",
		},
		{
			name:      "URL with embedded credentials rejected",
			thing:     connector.InboxThing{URL: "https://user:pass@gitlab.example.com/group/app/-/merge_requests/5"},
			wantEmpty: true,
		},
		{
			name:      "non-GitLab URL ignored",
			thing:     connector.InboxThing{URL: "https://github.com/owner/repo/pull/5"},
			wantEmpty: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inboxview.GitLabRef(tc.thing)
			if tc.wantEmpty {
				if got != (assistantwire.ExternalRef{}) {
					t.Fatalf("GitLabRef = %+v, want empty", got)
				}
				return
			}
			if got.Provider != "gitlab" ||
				string(got.Channel) != tc.wantChan ||
				got.Container.Kind != "repository" ||
				string(got.Container.ID) != tc.wantRepo ||
				got.Item.Kind != tc.wantKind ||
				got.Item.ID != tc.wantID {
				t.Fatalf("GitLabRef = %+v, want provider=gitlab chan=%q repo=%q item=%s/%s",
					got, tc.wantChan, tc.wantRepo, tc.wantKind, tc.wantID)
			}
		})
	}
}
