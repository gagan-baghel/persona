package github

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const snapshotHead = "0123456789abcdef0123456789abcdef01234567"

func snapshotReader(t *testing.T, pages ...string) Request {
	t.Helper()
	return func(_ context.Context, method, path string, _ http.Header, out any) (int, http.Header, error) {
		if method != http.MethodGet || len(pages) == 0 || strings.Contains(path, "/logs") {
			t.Fatalf("unexpected snapshot request %s %s", method, path)
		}
		raw := pages[0]
		pages = pages[1:]
		return http.StatusOK, nil, json.Unmarshal([]byte(raw), out)
	}
}

func TestSnapshotPages(t *testing.T) {
	const pr = `{"head":{"sha":"` + snapshotHead + `"}}`
	const noRuns = `{"total_count":0,"check_runs":[]}`
	const noStatuses = `{"total_count":0,"statuses":[]}`
	const first = `{"total_count":2,"statuses":[{"context":"build","state":"success"}]}`
	const second = `{"total_count":2,"statuses":[{"context":"lint","state":"pending","description":"untrusted"}]}`
	valid := func(repo string) bool { return repo == "example/repo" }
	args := json.RawMessage(`{"repo":"example/repo","number":12}`)
	quota := func() bool { return false }
	read := snapshotReader(t, pr, noRuns, first, second, pr)
	got, err := read.Snapshot(t.Context(), "GITHUB.COM", args, valid, quota)
	want := `{"version":1,"host":"github.com","repo":"example/repo","number":12,"head":"` + snapshotHead + `","head_after":"` + snapshotHead + `","complete":true,"check_runs":[],"statuses":[{"context":"build","state":"success"},{"context":"lint","state":"pending"}]}`
	if err != nil || string(got) != want {
		t.Fatalf("got %s error %v", got, err)
	}
	for name, pages := range map[string][]string{
		"missing total":      {pr, `{"check_runs":[]}`, noStatuses, pr},
		"missing array":      {pr, noRuns, `{"total_count":0}`, pr},
		"duplicate run":      {pr, `{"total_count":2,"check_runs":[{"id":1},{"id":1}]}`, noStatuses, pr},
		"negative run":       {pr, `{"total_count":1,"check_runs":[{"id":-1}]}`, noStatuses, pr},
		"changed total":      {pr, noRuns, first, strings.Replace(second, "2", "3", 1)},
		"duplicate status":   {pr, noRuns, first, first, pr},
		"truncated statuses": {pr, noRuns, first, `{"total_count":2,"statuses":[]}`},
		"changed head":       {pr, noRuns, noStatuses, strings.Replace(pr, snapshotHead, strings.Repeat("a", 40), 1)},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := snapshotReader(t, pages...).Snapshot(t.Context(), "", args, valid, quota)
			if err == nil || raw != nil {
				t.Fatalf("snapshot=%s error=%v", raw, err)
			}
		})
	}
}
