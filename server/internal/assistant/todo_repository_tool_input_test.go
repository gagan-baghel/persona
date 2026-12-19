//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repository"
)

// repositoryToolInputCall is one way a repository row or links list reaches the tools: the arguments around it, the
// prefix its fields carry in errors, and the tool entry that receives them.
type repositoryToolInputCall struct {
	tool, prefix string
	args         func(row, links json.RawMessage) json.RawMessage
	call         func(*Service, json.RawMessage) error
	links        bool // the call carries a links list, not a row
}

func repositoryToolInputCalls(t *testing.T) []repositoryToolInputCall {
	return []repositoryToolInputCall{{
		tool: "todo_create", prefix: "repository_bindings.repositories[0].",
		args: func(row, _ json.RawMessage) json.RawMessage {
			return json.RawMessage(fmt.Sprintf(`{"title":"Example work","repository_bindings":{"catalog_revision":1,"repositories":[%s]}}`, row))
		},
		call: func(s *Service, args json.RawMessage) error {
			_, err := s.toolTodoCreate(t.Context(), "machine", "conversation", args)
			return err
		},
	}, {
		tool: "todo_repositories_set", prefix: "repositories[0].",
		args: func(row, _ json.RawMessage) json.RawMessage {
			return json.RawMessage(fmt.Sprintf(`{"id":"todo_example","expected_revision":0,"expected_catalog_revision":1,"repositories":[%s]}`, row))
		},
		call: func(s *Service, args json.RawMessage) error {
			_, err := s.toolTodoRepositories(t.Context(), "machine", "conversation", "todo_repositories_set", args)
			return err
		},
	}, {
		tool: "todo_repository_links_set", links: true,
		args: func(_, links json.RawMessage) json.RawMessage {
			return json.RawMessage(fmt.Sprintf(`{"id":"todo_example","repo_id":"repo_example","expected_revision":0,"links":%s}`, links))
		},
		call: func(s *Service, args json.RawMessage) error {
			_, err := s.toolTodoRepositories(t.Context(), "machine", "conversation", "todo_repository_links_set", args)
			return err
		},
	}}
}

// TestRepositoryToolInputCases holds the identity rules of the repository tools (#18978) on the server: every case in
// testdata/todo_repository_tool_inputs.json goes to todo_create, todo_repositories_set and todo_repository_links_set as
// a model would send it. A valid case passes the tool input check; an invalid one is refused before anything is read
// or written, as task_repositories_invalid followed by the exact field to fix. The schemas stay flat for Gemini (and
// the hub's MCP server stripped their old oneOf branches for every client), so these refusals are the rules; the
// schemas' half of the same table is scripts/test/test_todo_repository_schema.py.
func TestRepositoryToolInputCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "todo_repository_tool_inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Refs  []map[string]json.RawMessage `json:"requested_refs"`
		Links []map[string]json.RawMessage `json:"links"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	s := newTestService(t, newFakeHub())
	calls := repositoryToolInputCalls(t)
	invalid := 0
	check := func(t *testing.T, c repositoryToolInputCall, field string, row, links json.RawMessage) {
		t.Helper()
		args := c.args(row, links)
		var wantErr string
		if field != "" {
			wantErr = "task_repositories_invalid: " + c.prefix + field + " "
		}
		at := ""
		if c.tool == "todo_create" {
			var a struct {
				RepositoryBindings json.RawMessage `json:"repository_bindings"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				t.Fatal(err)
			}
			args, at = a.RepositoryBindings, "repository_bindings."
		}
		got := repository.CheckToolRows(args, at)
		if field == "" {
			if got != nil {
				t.Fatalf("%s refused a valid input %s: %v", c.tool, args, got)
			}
			return
		}
		var problem repository.Problem
		if got == nil || !strings.HasPrefix(got.Error(), wantErr) || !errors.As(got, &problem) || problem != "invalid" {
			t.Fatalf("%s: input %s\ngot  %v\nwant %q…", c.tool, args, got, wantErr)
		}
		// The tool itself answers with the same error, before reading the to-do or asking anyone.
		if err := c.call(s, c.args(row, links)); err == nil || err.Error() != got.Error() {
			t.Fatalf("%s answered %v, want %v", c.tool, err, got)
		}
	}
	for i, tc := range table.Refs {
		field := jsonFieldString(t, tc["error"])
		if field != "" {
			invalid++
		}
		row := `{"repo_id":"repo_example"}`
		if ref, ok := tc["requested_ref"]; ok {
			row = fmt.Sprintf(`{"repo_id":"repo_example","requested_ref":%s}`, ref)
		}
		for _, c := range calls {
			if c.links {
				continue
			}
			t.Run(fmt.Sprintf("ref%d/%s", i, c.tool), func(t *testing.T) { check(t, c, field, json.RawMessage(row), nil) })
		}
	}
	for i, tc := range table.Links {
		field := jsonFieldString(t, tc["error"])
		if field != "" {
			invalid++
		}
		links := tc["links"]
		if n, ok := tc["link_count"]; ok {
			var count int
			if err := json.Unmarshal(n, &count); err != nil {
				t.Fatal(err)
			}
			list := make([]map[string]string, count)
			for j := range list {
				list[j] = map[string]string{"kind": "issue", "number": fmt.Sprint(j + 1)}
			}
			if links, err = json.Marshal(list); err != nil {
				t.Fatal(err)
			}
		}
		row := json.RawMessage(fmt.Sprintf(`{"repo_id":"repo_example","links":%s}`, links))
		for _, c := range calls {
			t.Run(fmt.Sprintf("links%d/%s", i, c.tool), func(t *testing.T) { check(t, c, field, row, links) })
		}
	}
	if invalid < 51 {
		t.Fatalf("the table holds %d invalid inputs; it never loses one (51 when #18978 moved the rules here)", invalid)
	}
}

func jsonFieldString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if raw == nil {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || s == "" {
		t.Fatalf("error field %s is not a path", raw)
	}
	return s
}
