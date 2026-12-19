package repository

import (
	"encoding/json"
	"strings"
	"testing"
)

// The check reads presence, so arguments without rows or links, or that are not an object, are left to the decoder.
func TestRepositoryToolInputCheckLeavesOtherArguments(t *testing.T) {
	for _, args := range []string{``, `null`, `[]`, `"text"`, `{}`, `{"id":"todo_example"}`, `{"repositories":[]}`, `{"links":[]}`,
		`{"catalog_revision":0,"repositories":[]}`} {
		if err := CheckToolRows(json.RawMessage(args), ""); err != nil {
			t.Errorf("%s: %v", args, err)
		}
	}
	for args, want := range map[string]string{
		`{"repositories":{}}`:                                 "task_repositories_invalid: repositories must be an array",
		`{"repositories":[null]}`:                             "task_repositories_invalid: repositories[0] must be an object",
		`{"links":"https://x"}`:                               "task_repositories_invalid: links must be an array",
		`{"links":[["kind"]]}`:                                "task_repositories_invalid: links[0] must be an object",
		`{"links":[{"url":7}]}`:                               "task_repositories_invalid: links[0].url must be a non-empty",
		`{"links":[{"kind":"issue","number":"7","title":7}]}`: "task_repositories_invalid: links[0].title must be a string",
		`{"links":[{"url":"https://example.com/a/b/issues/1","role":true}]}`: "task_repositories_invalid: links[0].role must be a string",
		`{"links":[{"kind":"epic","number":"7"}]}`:                           "task_repositories_invalid: links[0].kind must be",
	} {
		if err := CheckToolRows(json.RawMessage(args), ""); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: got %v, want %q…", args, err, want)
		}
	}
}
