// Package githubtest supplies synthetic GitHub REST replies for connector and subscription tests.
//
//persona:layer testkit
package githubtest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// Yesterday keeps the fixture inside the connector's rolling Inbox and archive windows.
func Yesterday() time.Time { return time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour) }

// ArchiveServer serves one pull request and records the search and conversation requests.
func ArchiveServer(t *testing.T, day time.Time) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	fixtureAt := func(d time.Duration) string { return day.Add(d).Format(time.RFC3339) }
	const dayBefore = -24 * time.Hour
	routes := map[string]string{
		"/user": `{"login":"me"}`,
		// i18n-ignore: synthetic GitHub conversation
		"/search/issues": `{"total_count":1,"items":[{"number":12,"title":"Add the example","state":"open","user":{"login":"alice"},
			"body":"示例描述","repository_url":"https://api.github.com/repos/example-org/example-repo","created_at":"` + fixtureAt(dayBefore+8*time.Hour) + `",
			"updated_at":"` + fixtureAt(10*time.Hour) + `","pull_request":{}}]}`,
		// i18n-ignore: synthetic GitHub conversation
		"/repos/example-org/example-repo/issues/12/comments": `[
			{"id":1,"user":{"login":"bob"},"body":"请看一下","created_at":"` + fixtureAt(dayBefore+9*time.Hour) + `"},
			{"id":2,"user":{"login":"ci-bot[bot]","type":"Bot"},"body":"Preview ready.","created_at":"` + fixtureAt(dayBefore+9*time.Hour+30*time.Minute) + `"}]`,
		"/repos/example-org/example-repo/pulls/12/reviews": `[
			{"id":3,"user":{"login":"me"},"state":"APPROVED","body":"","submitted_at":"` + fixtureAt(10*time.Hour) + `"},
			{"id":4,"user":{"login":"bob"},"state":"COMMENTED","body":"","submitted_at":"` + fixtureAt(dayBefore+9*time.Hour+10*time.Minute) + `"}]`,
		// i18n-ignore: synthetic GitHub conversation
		"/repos/example-org/example-repo/pulls/12/comments": `[
			{"id":5,"user":{"login":"bob"},"body":"这里要判空","path":"src/example.go","line":42,"created_at":"` + fixtureAt(dayBefore+9*time.Hour+5*time.Minute) + `"}]`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		if r.URL.Path != "/user" {
			seen = append(seen, r.URL.RequestURI())
		}
		mu.Unlock()
		if b, ok := routes[r.URL.Path]; ok {
			_, _ = w.Write([]byte(b))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}
