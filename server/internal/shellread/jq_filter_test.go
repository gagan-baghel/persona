package shellread

import (
	"strings"
	"testing"
)

func TestSafeJqFilterExprAllowed(t *testing.T) {
	allowed := []string{
		// Identity and basic paths
		`.`,
		`.name`,
		`.data.id`,
		`.items[]`,
		`.items[0].name`,
		`.items[-1]`,
		`.items[0:5]`,
		`.items[:5]`,
		`.items[2:]`,
		`.items[-3:]`,
		`.items[1:-1]`,
		`.a?.b`,
		`.items[]?`,
		`.data.error`,
		`.data.env`,
		`.data.input`,
		`.items[] | .debug`,
		`.data.stderr | length`,

		// Multi-field & structured projections
		`.number, .title`,
		`.items[] | .id, .name`,
		`[.[] | .number]`,
		`.[] | [.id, .title] | @tsv`,
		`.[] | {number, title}`,
		`{id: .id, count: (.items | length)}`,
		`{id: .id, count: .items | length}`,
		`{id, error, state: (.state // "unknown")}`,
		`{"content-type": .headers["content-type"], "dev-deps": ."dev-dependencies"}`,
		`{"dev-dependencies"}`,
		`[]`,
		`{}`,
		`.items // []`,
		`.meta // {}`,

		// Pure data transforms & filters
		`.[] | select(.state == "open" and .draft == false) | .number`,
		`.[] | select(.state == "open" or .state == "pending")`,
		`.[] | select(.count >= 1 and .count <= 10)`,
		`.[] | select(.score > -0.5 and .score < 100.25)`,
		`.[] | select(.assignee != null)`,
		`.[] | select(.draft | not)`,
		`.[] | select(.tags | length > 0)`,
		`.[] | select((.tags | length) > 0)`,
		`.name // .id`,
		`.a // .b // "fallback"`,
		`map(.id)`,
		`map({number, title})`,
		`map(select(.state == "open") | .number)`,
		`sort_by(.created_at) | reverse | first`,
		`sort_by(.priority, .id)`,
		`unique_by(.id) | length`,
		`group_by(.type) | map({type: .[0].type, count: length})`,
		`min_by(.age) | .name`,
		`max_by(.score) | .id`,
		`first(.items[] | select(.active))`,
		`last(.items[])`,
		`first(.items[]).name`,
		`to_entries[] | [.key, .value] | @tsv`,
		`to_entries[0].key`,
		`(.items // [])[] | .name`,
		`(.a // .b).name`,

		// Safe string-literal predicates
		`.[] | select(has("id"))`,
		`.[] | select(.branch | startswith("fix/"))`,
		`.[] | select(.path | endswith(".go"))`,
		`.[] | select(has("url") and (.url | startswith("https://")) and (.url | endswith(".json")))`,
		`select(.name != "")`,
		`has("")`,

		// Quoted object keys
		`."dev-dependencies"`,
		`.pkg."dev-dependencies"."ts-node"`,
		`.headers["content-type"]`,
		`.headers["content-type"]?`,
		`.["dev-dependencies"]["foo"]`,
		`."dev-dependencies"?`,

		// Formatters & type filters
		`.[] | [.id, .name] | @tsv`,
		`.[] | [.id, .name] | @csv`,
		`. | @json`,
		`. | @text`,
		`. | tojson`,
		`. | fromjson`,
		`.[] | arrays`,
		`.[] | objects`,
		`.[] | strings | trim`,
		`.[] | strings | ltrim | rtrim`,
		`.[] | numbers | floor`,
		`.[] | numbers | ceil`,
		`.[] | numbers | round`,
		`.[] | numbers | fabs`,
		`.[] | numbers | abs`,
		`.[] | booleans`,
		`.[] | nulls`,
		`.[] | scalars`,
		`.[] | iterables`,
		`.name | utf8bytelength`,

		// Exact depth and byte limits
		strings.Repeat("(", maxJqFilterDepth) + "." + strings.Repeat(")", maxJqFilterDepth),
		"." + strings.Repeat("a", maxJqFilterBytes-1),
	}
	for _, expr := range allowed {
		if !isSafeJqFilterExpr(expr) {
			t.Errorf("isSafeJqFilterExpr(%q) = false, want true", expr)
		}
	}
}

func TestSafeJqFilterExprRejected(t *testing.T) {
	rejected := []string{
		// Empty / whitespace / control chars
		``,
		`   `,
		".a\n.b",
		".a\r.b",
		".a\x00.b",

		// Imports / includes / definitions / modules
		`import "foo" as $x; .`,
		`import "./x" as x`,
		`include "foo"; .`,
		`def f: .; f`,
		`module {}`,
		`$x::f`,
		`mod::fn`,

		// Environment / variables / unsafe builtins (top-level and nested)
		`env`,
		`$ENV`,
		`env("HOME")`,
		`strenv("HOME")`,
		`envsubst`,
		`. | env`,
		`select(env)`,
		`map(env)`,
		`[env]`,
		`{a: env}`,
		`(.a // env)`,
		`debug`,
		`. | debug`,
		`select(debug)`,
		`error`,
		`error("boom")`,
		`input`,
		`inputs`,
		`halt`,
		`halt_error`,
		`stderr`,
		`builtins`,
		`modulemeta`,
		`. as $x | $x`,
		`$a`,

		// Loops / unbounded recursion / dynamic loading
		`while(. < 10; . + 1)`,
		`until(. > 10; . + 1)`,
		`repeat(.)`,
		`recurse`,
		`recurse(.children[]?)`,
		`range(10)`,
		`range(0; 10)`,
		`..`,
		`.. | .name`,
		`[..]`,
		`.a..b`,
		`load("secret.yaml")`,
		`eval(.x)`,
		`walk(.)`,
		`if .a then .b else .c end`,

		// Assignments and update operators
		`.a = 1`,
		`.a = "x"`,
		`.a |= .`,
		`.a //= "x"`,
		`.a += 1`,
		`.a -= 1`,
		`.a *= 2`,
		`.a /= 2`,
		`.a %= 2`,

		// String interpolation, escapes, quotes, semicolons, comments
		`"\(env)"`,
		`"prefix \(.name)"`,
		`select(.a == "\(env)")`,
		`has("\(env)")`,
		`startswith("\(env)")`,
		`endswith("\(env)")`,
		`."\(env)"`,
		`.["\(env)"]`,
		`{"\(env)": .a}`,
		`"a\"b"`,
		`"a\\b"`,
		`'.name'`,
		"`id`",
		`.a; .b`,
		`select(.a; .b)`,
		`.a # comment`,
		`"unterminated`,

		// Non-string-literal arguments to string-predicate builtins
		`has(.key)`,
		`has(env)`,
		`has(1)`,
		`has()`,
		`has("a", "b")`,
		`has`,
		`startswith(.prefix)`,
		`startswith()`,
		`startswith`,
		`endswith(.suffix)`,
		`endswith()`,
		`endswith`,

		// Disallowed @-formatters and template forms
		`@sh`,
		`@uri`,
		`@base64`,
		`@base64d`,
		`@html`,
		`@tsv "a"`,
		`@`,

		// Wrong arity / unknown builtins / accidental filenames
		`length(.a)`,
		`select`,
		`select()`,
		`map`,
		`map()`,
		`sort_by()`,
		`file.json`,
		`keys.json`,
		`values.yaml`,
		`strings.xml`,
		`objects.json`,
		`first.json`,
		`last.log`,
		`type.ts`,
		`min.js`,

		// Malformed syntax / operators / numbers / slices
		`.a.`,
		`.[0].`,
		`. .a`,
		`. []`,
		`.0`,
		`.a??`,
		`.a || .b`,
		`!.a`,
		`.a / .b`,
		`-.a`,
		`--1`,
		`1.`,
		`1.2.3`,
		`123abc`,
		`()`,
		`{a: .a,}`,
		`{: .a}`,
		`{a:}`,
		`{if}`,
		`{and}`,
		`{true}`,
		`and`,
		`or`,
		`.a == .b == .c`,
		`.items[:]`,
		`.items[-]`,
		`.items[--1]`,
		`.items[1:2:3]`,
		`.items[1:-]`,
		`.items[-:2]`,
		`.items[::]`,
		`.items[0.5]`,
		`.items[0:1.5]`,
		`.items[.a]`,
		`.items[env]`,

		// Exceeding depth and byte limits
		strings.Repeat("(", maxJqFilterDepth+1) + "." + strings.Repeat(")", maxJqFilterDepth+1),
		strings.Repeat("[", maxJqFilterDepth+1) + "." + strings.Repeat("]", maxJqFilterDepth+1),
		strings.Repeat("map(", maxJqFilterDepth+1) + "." + strings.Repeat(")", maxJqFilterDepth+1),
		"." + strings.Repeat("a", maxJqFilterBytes),
	}
	for _, expr := range rejected {
		if isSafeJqFilterExpr(expr) {
			t.Errorf("isSafeJqFilterExpr(%q) = true, want false", expr)
		}
	}
}

func TestStreamFilterAndGitHubQueryJqProjections(t *testing.T) {
	allowedStream := [][]string{
		{"jq", ".number, .title"},
		{"jq", ".items[] | .id, .name"},
		{"jq", "[.[] | .number]"},
		{"jq", "-r", ".[] | [.id, .title] | @tsv"},
		{"jq", ".[] | {number, title}"},
		{"jq", "{id: .id, count: (.items | length)}"},
		{"jq", `.[] | select(.state == "open" and .draft == false) | .number`},
		{"jq", `.name // .id`},
		{"jq", `."dev-dependencies"`},
		{"jq", `.headers["content-type"]`},
		{"jq", `.[] | select(has("url") and (.url | startswith("https://"))) | @json`},
		{"jq", `group_by(.kind) | map({kind: .[0].kind, count: length})`},
	}
	for _, w := range allowedStream {
		if !StreamFilter(w) {
			t.Errorf("StreamFilter(%q) = false, want true", w)
		}
		if !JqFilterWithExpr(w) {
			t.Errorf("JqFilterWithExpr(%q) = false, want true", w)
		}
	}

	refusedStream := [][]string{
		{"jq", `.[] | select(env)`},
		{"jq", `.[] | {a: debug}`},
		{"jq", `.a = "x"`},
		{"jq", `.a |= .`},
		{"jq", `"\(env)"`},
		{"jq", `..`},
		{"jq", `import "x" as $a; .`},
		{"jq", `keys.json`},
	}
	for _, w := range refusedStream {
		if StreamFilter(w) {
			t.Errorf("StreamFilter(%q) = true, want false", w)
		}
	}

	if !GitHubQuery([]string{"api", "repos/o/r/pulls", "--jq", `.[] | select(.state == "open" and .draft == false) | [.number, .title] | @tsv`}) {
		t.Error("GitHubQuery(api --jq projection) = false, want true")
	}
	if GitHubQuery([]string{"api", "repos/o/r/pulls", "--jq", `.[] | select(env) | .number`}) {
		t.Error("GitHubQuery(api --jq env) = true, want false")
	}
	if !YqQuery([]string{"yq", "-r", `.items[] | select(.active == true) | .name`}) {
		t.Error("YqQuery(safe projection) = false, want true")
	}
	if YqQuery([]string{"yq", "-r", `.items[] | load("secret.yaml")`}) {
		t.Error("YqQuery(load) = true, want false")
	}
	if YqQuery([]string{"yq", "-r", `.a = "x"`}) {
		t.Error("YqQuery(assignment) = true, want false")
	}
}
