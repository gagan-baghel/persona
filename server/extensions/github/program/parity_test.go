package program

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gh "github.com/nwverse/persona/server/extensions/github"
)

func TestHistoricalGitHubHost(t *testing.T) {
	for _, tc := range []struct{ host, override, wantHost, api string }{
		{"", "", "github.com", "https://api.github.com"},
		{"GitHub.COM", "", "github.com", "https://api.github.com"},
		{"Git.Example.COM:8443", "", "git.example.com:8443", "https://git.example.com:8443/api/v3"},
		{" Git.Example.COM ", "https://api.example.com/test", " git.example.com ", "https://api.example.com/test"},
	} {
		api, web := gh.Endpoints(tc.host, tc.override)
		if api != tc.api || web != "https://"+tc.wantHost {
			t.Errorf("host %q: api=%q web=%q", tc.host, api, web)
		}
	}
}

func TestHistoricalThreadNumbers(t *testing.T) {
	for _, tc := range []struct {
		ref         string
		read, write bool
	}{
		{"Owner.Name/Repo_-#7", true, true}, {"a/b#007", true, false}, {"a/b#0", true, false},
		{"a/b#18446744073709551616", true, false}, {"a/..#1", false, false}, {"./b#1", false, false},
		{"a/b/c#1", false, false}, {"a/b#+1", false, false}, {"a/b#1x", false, false}, {"a/b?x#1", false, false},
	} {
		if _, _, got := gh.ParseThread(tc.ref, validRepo); got != tc.read {
			t.Errorf("read %q: %v", tc.ref, got)
		}
		args, _ := json.Marshal(map[string]string{"chat": tc.ref, "text": "example", "ref": tc.ref})
		_, writeErr := gh.ParseWrite("github_comment", args, validRepo)
		_, _, recallErr := gh.RecallTarget(args, validRepo)
		if (writeErr == nil) != tc.write || (recallErr == nil) != tc.write {
			t.Errorf("%q: write=%v recall=%v", tc.ref, writeErr, recallErr)
		}
	}
}

func TestHistoricalSearchPaths(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		limit int
		want  string
	}{
		{"code", 50, "/search/code?per_page=50&q=+a%2Fb+%2B+%23+%26+"},
		{"code", 51, "/search/code?per_page=20&q=+a%2Fb+%2B+%23+%26+"},
		{"other", -1, "/search/issues?per_page=20&q=+a%2Fb+%2B+%23+%26+&sort=updated"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.RequestURI != tc.want {
				t.Errorf("got %q want %q", r.RequestURI, tc.want)
			}
			_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
		}))
		c := testConnector(t, srv.URL)
		args, _ := json.Marshal(map[string]any{"query": " a/b + # & ", "kind": tc.kind, "limit": tc.limit})
		_, _, err := gh.Request(c.read).CallJSON(t.Context(), "github_search", args, validRepo)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoricalAccountSpelling(t *testing.T) {
	a := gh.NewAccount(gh.DefaultSource(""))
	a.Adopt(0, "Owner", "github.com")
	a.Adopt(0, "OWNER", "github.com")
	if a.Epoch() != 0 || a.Login() != "OWNER" {
		t.Error("case-only login change retired the account or lost its spelling")
	}
	a.Adopt(0, "other", "github.com")
	if a.Epoch() != 1 {
		t.Fatal("account change did not advance the epoch")
	}
}
