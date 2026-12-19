package repository

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/repositorywire"
)

// CheckToolRows names the first requested_ref or link in a repository tool's arguments that breaks an
// identity rule, with the fix, before the arguments are decoded (#18978):
//   - a requested_ref names its kind; "default" takes no value, "branch", "tag", "commit" and "ref" a non-empty one;
//   - a link is a url alone, or a kind ("issue" or "pull_request") with a decimal number string, never both;
//   - a repository has at most MaxRepositoryLinks links.
//
// The tool schemas cannot say "this key, not that one" in a form Gemini accepts (each oneOf branch would have to
// repeat every property it requires), and the hub's MCP server strips such branches for every client before listing
// the tools (toolschema.Portable), so a model never saw them: the server has always been what enforced these rules.
// The manager refuses the same inputs (NormalizeRef, NormalizeLink), but it reads structs, where an empty string and
// a missing key look alike, and answers only task_repositories_invalid; a model needs the field to correct its call.
// The cases both this check and the schemas are held to are in testdata/todo_repository_tool_inputs.json.
//
// raw is the object holding "repositories" (todo_repositories_set, todo_create's repository_bindings) or "links"
// (todo_repository_links_set); at prefixes the paths in errors. Arguments that are not an object are left to the
// decoder, which refuses them as before.
func CheckToolRows(raw json.RawMessage, at string) error {
	var in map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return nil
	}
	if rows, ok := in["repositories"]; ok {
		var list []json.RawMessage
		if !toolArgArray(rows, &list) {
			return toolRepositoryProblem(at+"repositories", "must be an array of repositories")
		}
		for i, row := range list {
			if err := checkToolRepositoryRow(row, fmt.Sprintf("%srepositories[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	if links, ok := in["links"]; ok {
		return checkToolRepositoryLinks(links, at+"links")
	}
	return nil
}

func checkToolRepositoryRow(raw json.RawMessage, at string) error {
	var row map[string]json.RawMessage
	if !toolArgObject(raw, &row) {
		return toolRepositoryProblem(at, `must be an object such as {"repo_id":"…"}`)
	}
	if ref, ok := row["requested_ref"]; ok {
		if err := checkToolRequestedRef(ref, at+".requested_ref"); err != nil {
			return err
		}
	}
	if links, ok := row["links"]; ok {
		return checkToolRepositoryLinks(links, at+".links")
	}
	return nil
}

func checkToolRequestedRef(raw json.RawMessage, at string) error {
	var ref map[string]json.RawMessage
	if !toolArgObject(raw, &ref) {
		return toolRepositoryProblem(at, `must be an object: {"kind":"default"} or {"kind":"branch","value":"main"}`)
	}
	for _, key := range slices.Sorted(maps.Keys(ref)) {
		if key != "kind" && key != "value" {
			return toolRepositoryProblem(at+"."+key, "is not a field; a requested_ref has only kind and value")
		}
	}
	kind, ok := toolArgString(ref["kind"])
	_, hasValue := ref["value"]
	value, valueIsString := toolArgString(ref["value"])
	switch {
	case !ok:
		return toolRepositoryProblem(at+".kind", `is required: "default", "branch", "tag", "commit" or "ref"`)
	case kind == "default":
		if hasValue {
			return toolRepositoryProblem(at+".value", `must be omitted: kind "default" takes no value`)
		}
	case kind == "branch" || kind == "tag" || kind == "commit" || kind == "ref":
		if !valueIsString || value == "" {
			return toolRepositoryProblem(at+".value", fmt.Sprintf("must be a non-empty string: kind %q needs a value", kind))
		}
	default:
		return toolRepositoryProblem(at+".kind", fmt.Sprintf(`%q is not a kind: use "default", "branch", "tag", "commit" or "ref"`, kind))
	}
	return nil
}

func checkToolRepositoryLinks(raw json.RawMessage, at string) error {
	var links []json.RawMessage
	if !toolArgArray(raw, &links) {
		return toolRepositoryProblem(at, "must be an array of links; [] clears them")
	}
	if len(links) > MaxRepositoryLinks {
		return toolRepositoryProblem(at, fmt.Sprintf("has %d links; a repository takes at most %d", len(links), MaxRepositoryLinks))
	}
	for i, link := range links {
		if err := checkToolRepositoryLink(link, fmt.Sprintf("%s[%d]", at, i)); err != nil {
			return err
		}
	}
	return nil
}

func checkToolRepositoryLink(raw json.RawMessage, at string) error {
	const shapes = `{"url":"…"} or {"kind":"issue","number":"7"}`
	var link map[string]json.RawMessage
	if !toolArgObject(raw, &link) {
		return toolRepositoryProblem(at, "must be an object: "+shapes)
	}
	for _, key := range slices.Sorted(maps.Keys(link)) {
		switch key {
		case "url", "kind", "number", "title", "role":
		default:
			return toolRepositoryProblem(at+"."+key, "is not a field; a link has url, or kind and number, with an optional title and role")
		}
	}
	_, hasURL := link["url"]
	_, hasKind := link["kind"]
	_, hasNumber := link["number"]
	switch {
	case hasURL && (hasKind || hasNumber):
		return toolRepositoryProblem(at, "gives url and kind/number; give url alone, or kind and number")
	case hasURL:
		if url, ok := toolArgString(link["url"]); !ok || url == "" {
			return toolRepositoryProblem(at+".url", "must be a non-empty issue or pull request URL")
		}
	case hasKind && hasNumber:
		if kind, ok := toolArgString(link["kind"]); !ok || kind != "issue" && kind != "pull_request" {
			return toolRepositoryProblem(at+".kind", `must be "issue" or "pull_request"`)
		}
		if number, ok := toolArgString(link["number"]); !ok || !repositorywire.LinkNumber(number) {
			return toolRepositoryProblem(at+".number", `must be a decimal string without leading zeros, such as "7" (at most 20 digits)`)
		}
	case hasKind:
		return toolRepositoryProblem(at+".number", `is required with kind: a decimal string such as "7"`)
	case hasNumber:
		return toolRepositoryProblem(at+".kind", `is required with number: "issue" or "pull_request"`)
	default:
		return toolRepositoryProblem(at, "needs url, or kind and number: "+shapes)
	}
	for _, key := range []string{"title", "role"} {
		if v, ok := link[key]; ok {
			if _, isString := toolArgString(v); !isString {
				return toolRepositoryProblem(at+"."+key, "must be a string")
			}
		}
	}
	return nil
}

// toolRepositoryProblem is task_repositories_invalid naming the field and its fix; errors.As still finds the
// Problem.
func toolRepositoryProblem(at, fix string) error {
	return fmt.Errorf("%w: %s %s", Problem("invalid"), at, fix)
}

// toolArgObject, toolArgArray and toolArgString decode raw only when it is that JSON type: null is none of them.
func toolArgObject(raw json.RawMessage, out *map[string]json.RawMessage) bool {
	return toolArgStartsWith(raw, '{') && json.Unmarshal(raw, out) == nil
}

func toolArgArray(raw json.RawMessage, out *[]json.RawMessage) bool {
	return toolArgStartsWith(raw, '[') && json.Unmarshal(raw, out) == nil
}

func toolArgString(raw json.RawMessage) (string, bool) {
	var s string
	if !toolArgStartsWith(raw, '"') || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func toolArgStartsWith(raw json.RawMessage, c byte) bool {
	raw = bytes.TrimLeft(raw, " \t\r\n")
	return len(raw) > 0 && raw[0] == c
}
