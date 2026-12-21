package larkgateport

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRouteDecisions(t *testing.T) {
	deny := proto.LarkRule{Method: "post", Path: "items/*", Body: map[string]any{"private": true}, Action: "deny"}
	confirm := proto.LarkRule{Method: "POST", Path: "/items/**", Body: deny.Body, Action: "confirm"}
	allow := proto.LarkRule{Method: "POST", Path: "/items/**", Action: "allow"}
	matches := func(body map[string]any) bool { return body["private"] == true }
	miss := func(map[string]any) bool { return false }
	for _, test := range []struct {
		rules                          []proto.LarkRule
		bound, other, opaque, snapshot string
		bypassOpaque                   bool
	}{
		{[]proto.LarkRule{deny, allow}, "deny", "allow", "deny", "confirm", false},
		{[]proto.LarkRule{confirm, allow}, "confirm", "allow", "confirm", "confirm", false},
		{[]proto.LarkRule{allow, deny}, "allow", "allow", "allow", "allow", true},
		{nil, "confirm", "confirm", "confirm", "confirm", true},
	} {
		route := ForRoute("POST", "/items/42/", test.rules)
		if route.Decide(false, false, matches) != test.bound || route.Decide(false, false, miss) != test.other ||
			route.Decide(false, false, nil) != test.opaque || route.DecideSnapshot(miss, miss) != test.snapshot ||
			route.CanBypass(nil) != test.bypassOpaque {
			t.Errorf("unexpected decisions for %v", test.rules)
		}
	}
	route := ForRoute("POST", "/items/42", []proto.LarkRule{deny, allow})
	if route.DecideSnapshot(miss, matches) != "deny" || route.CanBypass(matches) || !route.CanBypass(miss) {
		t.Fatal("a matching restriction was lost or applied to a different body")
	}
	if rule, found := route.First(nil); !found || rule.Action != "allow" {
		t.Fatal("opaque attribution must ignore body-scoped rules")
	}
	if rule, found := ForRoute("POST", "/items/42/sub", []proto.LarkRule{deny, allow}).First(matches); !found || rule.Action != "allow" {
		t.Fatal("a one-segment wildcard matched a nested path")
	}
}

func TestRouteReadDefaults(t *testing.T) {
	for _, pattern := range []string{"**", "/**", "**/", "/**/"} {
		for _, match := range []func(map[string]any) bool{nil, func(map[string]any) bool { return true }} {
			route := ForRoute("GET", "/items/42", []proto.LarkRule{{Method: "*", Path: pattern, Action: "confirm"}})
			if route.Decide(true, false, match) != "allow" || route.Decide(true, true, match) != "confirm" {
				t.Errorf("read or deletion default changed for %q", pattern)
			}
			write := ForRoute("GET", "/items/42", []proto.LarkRule{{Method: "GET", Path: pattern, Action: "allow"}})
			if write.Decide(false, false, match) != "confirm" {
				t.Errorf("blanket GET allowed a write for %q", pattern)
			}
		}
	}
}

func TestMixedAccess(t *testing.T) {
	for _, test := range []struct {
		access                  Access
		bypass, full, inboxRead bool
	}{
		{AccessFor(proto.ModeBypass, true, false, false), true, true, false},
		{AccessFor(proto.ModeBypass, true, false, true), true, false, false},
		{AccessFor(proto.ModeBypass, true, true, false), false, false, false},
		{AccessFor(proto.ModeBypass, false, false, false), false, false, false},
		{AccessFor(proto.ModeDefault, true, false, true), false, false, true},
		{AccessFor(proto.ModePlan, true, false, true), false, false, false},
	} {
		access := test.access
		if access.Bypass() != test.bypass || access.FullAccess() != test.full || access.InboxReadOnly() != test.inboxRead {
			t.Errorf("unexpected access for %+v", access)
		}
		want := proto.CommandGateActionConfirm
		if test.full {
			want = proto.CommandGateActionAllow
		}
		if action, grant := access.Mixed(false, true, false, false); action != want || grant != test.full {
			t.Errorf("opaque command: %q grant=%t for %+v", action, grant, access)
		}
		if action, grant := access.Mixed(false, false, false, true); action != proto.CommandGateActionConfirm || grant {
			t.Errorf("suspected outbound: %q grant=%t for %+v", action, grant, access)
		}
		if action, grant := access.Mixed(false, true, true, false); action != proto.CommandGateActionConfirm || grant || access.BypassConfirmation(true, true, true) {
			t.Errorf("owner send: %q grant=%t for %+v", action, grant, access)
		}
		if action, grant := access.Mixed(false, false, false, false); action != "" || grant {
			t.Errorf("unrelated command: %q grant=%t for %+v", action, grant, access)
		}
		if action, grant := access.Mixed(true, true, false, false); (action == proto.CommandGateActionAllow) != test.bypass || grant {
			t.Errorf("classified command: %q grant=%t for %+v", action, grant, access)
		}
		if access.BypassConfirmation(false, false, false) != test.full || access.BypassConfirmation(false, true, false) != test.bypass {
			t.Errorf("unexpected per-call bypass for %+v", access)
		}
	}
	shortcut := AccessFor(proto.ModeBypass, false, false, false)
	if !shortcut.BypassConfirmation(true, true, false) || shortcut.BypassConfirmation(true, false, false) {
		t.Fatal("only a classified safe shortcut can use the non-Assistant bypass")
	}
}

func TestLarkGateLiteralQuery(t *testing.T) {
	literal := func(i int) bool { return true }
	for _, args := range [][]string{{"status"}, {"events", "list"}, {"--version"}} {
		if !LocalQuery("ol", args, nil, literal) || LocalQuery("other", args, nil, literal) || LocalQuery("ol", args, []string{"A=B"}, literal) || LocalQuery("ol", args, nil, func(i int) bool { return i < len(args)-1 }) {
			t.Error(args)
		}
	}
	for _, args := range [][]string{nil, {"events", "delete"}, {"events", "list", "--exec"}, {"POST", "/messages"}} {
		if LocalQuery("ol", args, nil, literal) {
			t.Error(args)
		}
	}
}

func TestSplitCLIArgs(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		unknown bool
	}{
		{[]string{"im", "--as", "user", "+messages-send"}, false},
		{[]string{"--help", "im", "+messages-send", "--", "extra"}, false},
		{[]string{"--unknown", "value", "im", "+messages-send"}, true},
	} {
		words, _, unknown := SplitCLIArgs(tc.args, map[string]bool{"--help": true}, map[string]bool{"--as": true})
		if unknown != tc.unknown || len(words) != 2 || words[0] != "im" || words[1] != "+messages-send" {
			t.Fatalf("%v: words=%v unknown=%v", tc.args, words, unknown)
		}
	}
}

func TestReadonlyArgs(t *testing.T) {
	switches := map[string]bool{"--help": true, "--version": true, "--keyword": true, "--json": true, "-h": true, "--fix": true}
	values := map[string]bool{"--query": true, "--keyword": true, "--params": true, "--doc": true}
	printOnly := map[string]bool{"doctor": true, "skills": true, "schema": true}
	check := func(command string, want bool) {
		t.Helper()
		if got := ReadonlyArgs(strings.Fields(command), switches, values, printOnly); got != want {
			t.Errorf("%q: got %v", command, got)
		}
	}
	for _, cmd := range []string{
		"drive +export", "drive +export-download", "drive +version-get", "drive +download", "drive +cover", "drive +preview",
		"docs +media-download", "docs +media-preview", "docs +resource-download", "minutes +download", "minutes +detail --transcript",
		"note +transcript", "slides +screenshot", "slides +xml-get", "base +record-download-attachment", "sheets +workbook-export",
		"sheets +export", "future +pull-items", "--unknown=1 docs get", "-xfoo docs get", "-x=foo docs get", "docs get --unknown=1",
		"doctor --fix", "skills install", "api POST /items", "api GET /items --params @input", "api HEAD /items --params=-",
		"api GET /items --params=@input", "api GET /items --params {} --params @second", "docs +fetch --doc @input",
	} {
		check(cmd, false)
	}
	for _, flag := range strings.Fields("--output-path --overwrite --allow-overwrite --if-exists --transcript --local-dir --output_as --file-name --config --body-file --patch-file --profile --file --data --output --output-dir --output-name --download-resources -o") {
		values[flag] = true
		check("api GET /items "+flag+"=test", false)
		check("docs +fetch "+flag+" test", false)
	}
	for _, cmd := range []string{
		"--version", "--help", "doctor", "skills list", "skills read example", "schema im.messages.get",
		"api GET /items --params {}", "api HEAD /items", "im +messages-search --query -todo", "docs +search --query -foo",
		"docs +fetch --doc example --keyword -out", "docs +search --query=-foo -- --output",
	} {
		check(cmd, true)
	}
	for _, flag := range []string{"--unknown=val", "-xfoo", "-x=foo", "-hx"} {
		if _, _, unknown := SplitCLIArgs([]string{flag, "docs", "get"}, switches, values); !unknown {
			t.Errorf("trusted %s", flag)
		}
	}
}

func TestReadonlyRisk(t *testing.T) {
	for _, flag := range []string{"--output", "--output-path", "--overwrite", "--output-dir", "--transcript", "-o"} {
		help := []byte("Risk: read\nFlags:\n  " + flag + " string")
		if ReadonlyRisk(help, RiskOf(help, nil), nil, false) == "read" {
			t.Errorf("accepted %s", flag)
		}
	}
	if ReadonlyRisk(nil, "read", nil, false) != "read" || ReadonlyRisk(nil, "write", nil, true) == "read" ||
		ReadonlyRisk(nil, "read", context.Canceled, true) == "read" || ReadonlyRisk(nil, "", nil, false) == "read" {
		t.Fatal("unexpected risk decision")
	}
}
