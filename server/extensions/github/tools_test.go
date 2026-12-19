package github

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestReadToolsKeepTextAndSubscriptionData(t *testing.T) {
	const args = `{"query":"is:pr","repo":"example/repo","number":12,"comments":0}`
	const issue = `{"number":12,"title":"Example change","repository_url":"https://api.github.com/repos/example/repo","pull_request":{}}`
	routes := map[string]string{
		"/search/issues":                                              `{"total_count":1,"items":[` + issue + `]}`,
		"/repos/example/repo/issues/12":                               issue,
		"/repos/example/repo/pulls/12":                                `{"head":{"sha":"` + snapshotHead + `","ref":"feature/example"}}`,
		"/repos/example/repo/pulls/12/files":                          `[{"filename":"example.go","status":"modified"}]`,
		"/repos/example/repo/commits/" + snapshotHead + "/check-runs": `{"total_count":1,"check_runs":[{"id":8,"name":"example job","status":"completed","conclusion":"success"}]}`,
	}
	read := Request(func(_ context.Context, method, path string, _ http.Header, out any) (int, http.Header, error) {
		route, _, _ := strings.Cut(path, "?")
		if method != http.MethodGet || routes[route] == "" {
			t.Fatalf("unexpected request %s %s", method, path)
		}
		return http.StatusOK, nil, json.Unmarshal([]byte(routes[route]), out)
	})
	valid := func(repo string) bool { return repo == "example/repo" }
	for name, want := range map[string]string{"github_search": "Example change", "github_read": "feature/example", "github_diff": "example.go", "github_checks": "example job"} {
		text, err := read.Call(t.Context(), name, json.RawMessage(args), valid)
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("%s text=%q err=%v", name, text, err)
		}
		raw, ok, err := read.CallJSON(t.Context(), name, json.RawMessage(args), valid)
		if err != nil || !ok || !strings.Contains(string(raw), want) {
			t.Errorf("%s json=%s ok=%v err=%v", name, raw, ok, err)
		}
	}
	for _, name := range ActionNames() {
		if _, err := read.Call(t.Context(), name, json.RawMessage(args), valid); err == nil {
			t.Errorf("read dispatched %s", name)
		}
		if _, ok, _ := read.CallJSON(t.Context(), name, json.RawMessage(args), valid); ok {
			t.Errorf("subscription dispatched %s", name)
		}
	}
}
