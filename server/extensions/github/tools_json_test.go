package github

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReadArgsAndRepository(t *testing.T) {
	allowed := func(repo string) bool { return repo == "Org/Repo" }
	for raw, want := range map[string]int{
		`{"repo":"Org/Repo"}`:                 15,
		`{"repo":"Org/Repo","comments":null}`: 15,
		`{"repo":"Org/Repo","comments":0}`:    0,
		`{"repo":"Org/Repo","comments":-1}`:   0,
		`{"repo":"Org/Repo","comments":51}`:   50,
	} {
		args, err := ParseReadArgs("github_read", json.RawMessage(raw), allowed)
		if err != nil || args.Comments != want {
			t.Errorf("args %s: %+v %v", raw, args, err)
		}
	}
	for _, raw := range []string{`{}`, `{"repo":"../Repo"}`, `{"repo":"Org/Repo","number":"7"}`, `{}{}`} {
		if _, err := ParseReadArgs("github_read", json.RawMessage(raw), allowed); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := ParseReadArgs("github_search", json.RawMessage(`{"query":"is:open"}`), allowed); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseReadArgs("github_read", json.RawMessage(`{"number":"7"}`), allowed); err == nil || err.Error() != "invalid arguments: json: cannot unmarshal string into Go struct field .number of type int" {
		t.Errorf("invalid number: %v", err)
	}
	for raw, want := range map[string]string{
		"invalid": "", "Org/Repo": "Org/Repo", "https://git.example.com/api/v3/repos/Org/Repo": "Org/Repo",
		"https://example.com/Org/Repo/": "Repo/",
	} {
		if got := (Issue{RepoURL: raw}).Repo(); got != want {
			t.Errorf("repo %q: %q want %q", raw, got, want)
		}
	}
}

func TestSubscriptionJSON(t *testing.T) {
	var it Issue
	if err := DecodeBody("/issues/7", []byte(`{"number":7,"repository_url":"/repos/Org/Repo","state":"open","draft":true,"pull_request":{},"updated_at":"2025-01-01T01:02:03+01:00"}`), &it); err != nil {
		t.Fatal(err)
	}
	var note Remark
	if err := json.Unmarshal([]byte(`{"id":9,"user":{"login":"example[bot]"},"review":true,"state":"APPROVED","submitted_at":"2025-01-02T00:00:00Z"}`), &note); err != nil || note.Review {
		t.Fatalf("review flag must come from the caller: %+v %v", note, err)
	}
	note.Review = true
	const issue = `{"id":"Org/Repo#7","repo":"Org/Repo","number":7,"type":"pr","state":"draft","title":"","author":"","time":"2025-01-01T00:02:03Z","comments":0,"link":""}`
	for _, tc := range []struct {
		name   string
		answer any
		want   string
	}{
		{"issues", SearchData(false, 2, []Issue{it}, nil), `{"kind":"issues","total":2,"more":true,"items":[` + issue + `]}`},
		{"code", SearchData(true, 0, nil, nil), `{"kind":"code","total":0,"more":false,"items":[]}`},
		{"none requested", ReadData("Org/Repo", it, nil, 0, nil, 3), `{"issue":` + issue + `,"total":3,"more":false,"comments":[]}`},
		{"review", ReadData("Org/Repo", it, nil, 1, []Remark{note}, 2), `{"issue":` + issue + `,"total":2,"more":true,"comments":[{"id":"review:9","thread":"Org/Repo#7","kind":"review","state":"approved","title":"","author":"example[bot]","bot":true,"time":"2025-01-02T00:00:00Z"}]}`},
		{"diff", DiffData("Org/Repo", 7, nil, nil), `{"repo":"Org/Repo","number":7,"changed":0,"additions":0,"deletions":0,"files":[]}`},
		{"binary", DiffData("Org/Repo", 7, nil, &DiffFile{Filename: "a"}), `{"repo":"Org/Repo","number":7,"id":"a","title":"a","path":"a","status":"","additions":0,"deletions":0,"no_patch":true}`},
		{"checks", ChecksData("Org/Repo", "main", 1, []CheckRun{{ID: 3, Name: "build", Status: "completed", Conclusion: "failure"}}, map[int]JobLog{0: {Tail: " last "}}), `{"repo":"Org/Repo","ref":"main","total":1,"checks":[{"id":"3","title":"build","state":"failure","status":"completed","conclusion":"failure","body":"last"}]}`},
	} {
		if got, err := json.Marshal(tc.answer); err != nil || string(got) != tc.want {
			t.Errorf("%s: got %s (%v), want %s", tc.name, got, err, tc.want)
		}
	}
	prefix := strings.Repeat("a", excerptCap-1)
	if got := excerpt("  "+prefix+"€", excerptCap); got != prefix+"…" {
		t.Errorf("split multibyte character: %q", got)
	}
}
