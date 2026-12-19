package taskapp

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestPersonalTodoMaterialsEditKeepsDistinctQueryIdentities(t *testing.T) {
	for _, test := range []struct{ base, query string }{
		{"https://www.youtube.com/watch", "v"},
		{"https://news.ycombinator.com/item", "id"},
	} {
		t.Run(test.query, func(t *testing.T) {
			first := test.base + "?" + test.query + "=1"
			second := test.base + "?" + test.query + "=2"
			raw, err := PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{
				{URL: first + "&utm_campaign=example", ReadRevision: "r1", DigestID: "digest-1"},
				{URL: second + "&from=chat", ReadRevision: "r1", DigestID: "digest-2"},
			})
			if err != nil {
				t.Fatal(err)
			}
			receipts, err := PersonalTodoMaterials("", "", raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(receipts) != 2 ||
				receipts[0].CanonicalRef != first || receipts[0].DigestID != "digest-1" ||
				receipts[1].CanonicalRef != second || receipts[1].DigestID != "digest-2" {
				t.Fatalf("unexpected receipts: %+v", receipts)
			}
			_, err = PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{
				{URL: first + "&tag=z&tag=a"},
				{URL: test.base + "?tag=a&from=chat&" + test.query + "=1&tag=z"},
			})
			if err == nil || !strings.Contains(err.Error(), "duplicate material_receipts URL") {
				t.Fatalf("reordered query must represent a duplicate URL, got %v", err)
			}
		})
	}
}

func TestPersonalTodoGitHubMaterialsKeepViewIdentity(t *testing.T) {
	const root = "https://github.com/acme/example/pull/7"
	for _, test := range []struct{ input, want string }{
		{"http://www.github.com/Acme/Example/pull/7/?utm_source=chat", root},
		{"https://www.github.com/Acme/Example/issues/7?from=chat", "https://github.com/acme/example/issues/7"},
		{root + "?commit_id=A", root + "?commit_id=A"},
		{root + "/files?tag=z&commit_id=A&tag=a&utm_source=chat", root + "/files?commit_id=A&tag=a&tag=z"},
		{root + "/commits", root + "/commits"},
		{root + "/commits/AbC?commit_id=A", root + "/commits/AbC?commit_id=A"},
	} {
		if key, ok := personalTodoMaterialKey(test.input); !ok || key != test.want ||
			db.NormalizePersonalTodoMaterialRef(test.input) != key || db.NormalizePersonalTodoMaterialRef(key) != key {
			t.Errorf("material key for %q = %q, %t; want %q", test.input, key, ok, test.want)
		}
	}

	for _, canonical := range []string{"", root, root + "/files?commit_id=A"} {
		first, second := root+"/files?commit_id=A", root+"/files?commit_id=B"
		raw, err := PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{
			{URL: first + "&utm_campaign=example", CanonicalRef: canonical, ReadRevision: "r1", DigestID: "digest-a"},
			{URL: second + "&from=chat", CanonicalRef: canonical, ReadRevision: "r1", DigestID: "digest-b"},
		})
		if err != nil {
			t.Fatal(err)
		}
		receipts, err := PersonalTodoMaterials("", first+" "+second, raw)
		if err != nil || len(receipts) != 2 ||
			receipts[0].CanonicalRef != first || receipts[0].DigestID != "digest-a" ||
			receipts[1].CanonicalRef != second || receipts[1].DigestID != "digest-b" {
			t.Fatalf("canonical %q collapsed distinct GitHub views: %+v, %v", canonical, receipts, err)
		}
	}
}

func TestPersonalTodoGitHubMaterialPorts(t *testing.T) {
	const path = "/acme/example/pull/7"
	const legacy = "https://github.com" + path
	for _, test := range []struct {
		input, taskRoot, materialHost string
	}{
		{"https://github.com:443", "https://github.com", "https://github.com"},
		{"http://github.com:80", "https://github.com", "http://github.com"},
		{"https://github.com:80", "https://github.com:80", "https://github.com:80"},
		{"http://github.com:443", "http://github.com:443", "http://github.com:443"},
		{"https://github.com:8443", "https://github.com:8443", "https://github.com:8443"},
		{"HTTPS://WWW.GITHUB.COM:443", "https://github.com", "https://www.github.com"},
	} {
		t.Run(test.input, func(t *testing.T) {
			root := test.taskRoot + path
			input := test.input + path
			if got := db.NormalizePersonalTodoMaterialRef(input + "?from=chat"); got != root {
				t.Errorf("DB root = %q, want %q", got, root)
			}
			if got := GitHubCanonicalRepoNum(root); got != "acme/example#7" {
				t.Errorf("canonical root %q lost its repo and number: %q", root, got)
			}
			view := input + "/files?commit_id=A"
			for _, normalize := range []func(string) (string, string, bool){NormalizeGitHubTaskURL, NormalizeTaskLinkURL} {
				if got, kind, ok := normalize(view); !ok || got != root || kind != "pull_request" {
					t.Errorf("task root for %q = %q, %q, %v; want %q", view, got, kind, ok, root)
				}
			}
			first, second := test.materialHost+path+"/files?commit_id=A", test.materialHost+path+"/files?commit_id=B"
			if key, recognized := personalTodoMaterialKey(view); !recognized || key != first || key != db.NormalizePersonalTodoMaterialRef(view) {
				t.Errorf("material key for %q = %q, %v; want %q", view, key, recognized, first)
			}
			raw, err := PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{
				{URL: view, CanonicalRef: legacy, ReadRevision: "r1", DigestID: "digest-a"},
				{URL: input + "/files?commit_id=B", CanonicalRef: legacy, ReadRevision: "r1", DigestID: "digest-b"},
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := PersonalTodoMaterials("", "", raw)
			if err != nil || len(got) != 2 || got[0].CanonicalRef != first || got[0].DigestID != "digest-a" ||
				got[1].CanonicalRef != second || got[1].DigestID != "digest-b" {
				t.Fatalf("material edit crossed port view identities: %+v, %v", got, err)
			}
		})
	}
}

func TestPersonalTodoTaskLinkMaterialsKeepViewIdentity(t *testing.T) {
	const gitlabRoot = "https://gitlab.com/group/app/-/merge_requests/7"
	for _, test := range []struct {
		name, view, taskRoot, explicit string
	}{
		{"GitLab HTTPS default port", "https://www.gitlab.com:443/group/app/merge_requests/7/diffs", gitlabRoot, gitlabRoot + "/diffs?commit_id=A"},
		{"GitLab HTTP default port", "http://www.gitlab.com:80/group/app/merge_requests/7/diffs", gitlabRoot, gitlabRoot + "/diffs?commit_id=A"},
		{"GitLab sibling view", gitlabRoot + "/diffs", gitlabRoot, gitlabRoot + "/diffs?commit_id=A"},
		{"GitLab nondefault port", "https://www.gitlab.com:8443/group/app/-/merge_requests/7/diffs",
			"https://www.gitlab.com:8443/group/app/-/merge_requests/7", gitlabRoot},
		{"generic forge sibling view", "https://codeberg.org/acme/app/pulls/7/files", "https://codeberg.org/acme/app/pulls/7",
			"https://codeberg.org/acme/app/pulls/7/files?commit_id=A"},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, second := test.view+"?commit_id=A", test.view+"?commit_id=B"
			firstKey, secondKey := db.NormalizePersonalTodoMaterialRef(first), db.NormalizePersonalTodoMaterialRef(second)
			if root, kind, ok := NormalizeTaskLinkURL(second); !ok || kind != "pull_request" || root != test.taskRoot {
				t.Errorf("task root = %q, %q, %v; want %q", root, kind, ok, test.taskRoot)
			}
			if key, ok := personalTodoMaterialKey(second); !ok || key != secondKey {
				t.Errorf("material key = %q, %v; want %q", key, ok, secondKey)
			}
			raw, err := PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{
				{URL: first, CanonicalRef: test.explicit, ReadRevision: "r1", DigestID: "digest-a"},
				{URL: second + "&from=chat", CanonicalRef: test.explicit, ReadRevision: "r1", DigestID: "digest-b"},
			})
			if err != nil {
				t.Fatal(err)
			}
			receipts, err := PersonalTodoMaterials("", first+" "+second, raw)
			if err != nil || len(receipts) != 2 ||
				receipts[0].CanonicalRef != firstKey || receipts[0].DigestID != "digest-a" ||
				receipts[1].CanonicalRef != secondKey || receipts[1].DigestID != "digest-b" {
				t.Fatalf("distinct views collapsed: %+v, %v", receipts, err)
			}
		})
	}
}
