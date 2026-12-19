//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestRepositoryToolsSearchPaginationAndIsolation(t *testing.T) {
	s, calls := repositoryService(t, ruleStore{&memStore{}})
	for n := 0; n < 4; n++ {
		body := fmt.Sprintf(`{"url":"https://github.com/example/project-%d","name":"Project %d","aliases":["service"],"purpose":"Example research"}`, n, n)
		if w := placeDo(s, "", "POST", repoBase, body); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	var first, second struct {
		Repositories []RepositoryBinding
		NextCursor   string `json:"next_cursor"`
	}
	out, err := s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(`{"query":"service","limit":2}`))
	if err != nil || json.Unmarshal([]byte(out), &first) != nil || len(first.Repositories) != 2 || first.NextCursor == "" {
		t.Fatalf("%s %v", out, err)
	}
	out, err = s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(`{"query":"service","limit":2,"cursor":"`+first.NextCursor+`"}`))
	if err != nil || json.Unmarshal([]byte(out), &second) != nil || len(second.Repositories) != 2 || second.NextCursor != "" || first.Repositories[0].ID == second.Repositories[0].ID {
		t.Fatalf("%s %v", out, err)
	}
	for _, query := range []string{"Project 0", "project-0", "research", "SERVICE"} {
		out, err = s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(`{"query":"`+query+`"}`))
		if err != nil || !strings.Contains(out, "project-0") {
			t.Fatalf("query %s: %s %v", query, out, err)
		}
	}
	id := first.Repositories[0].ID
	out, err = s.toolRepositories(context.Background(), "repository_get", json.RawMessage(`{"id":"`+id+`"}`))
	if err != nil || !strings.Contains(out, `"verified_at"`) || !strings.Contains(out, `"purpose"`) {
		t.Fatalf("details: %s %v", out, err)
	}
	other, _ := repositoryService(t, ruleStore{&memStore{}})
	other.id = "work"
	if _, err := other.toolRepositories(context.Background(), "repository_get", json.RawMessage(`{"id":"`+id+`"}`)); err == nil {
		t.Fatal("cross-assistant detail lookup")
	}
	for _, bad := range []string{`null`, `[]`, `{"query":null}`, `{"limit":null}`, `{"manager_id":"other"}`, `{"limit":0}`, `{"limit":51}`, `{"limit":1.5}`, `{"query":"` + strings.Repeat("x", 201) + `"}`, `{"cursor":"invalid"}`, `{"query":"changed","cursor":"` + first.NextCursor + `"}`} {
		if _, err := s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if *calls != 4 {
		t.Fatalf("reads re-probed %d times", *calls)
	}
	// Removed bindings never leak through list, search or details.
	if _, err := s.unbindRepository(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolRepositories(context.Background(), "repository_get", json.RawMessage(`{"id":"`+id+`"}`)); err == nil {
		t.Fatal("unbound detail")
	}
	if _, err := s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(`{"cursor":"`+first.NextCursor+`","query":"service"}`)); err == nil {
		t.Fatal("stale cursor must require restarting the list")
	}
}
