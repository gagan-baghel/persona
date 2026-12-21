package larkxdm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"

	"github.com/nwverse/persona/server/internal/guestworkspace"
)

func TestWorkspaceGrantDefaultOffAndExactPair(t *testing.T) {
	c := config{enabled: true, mode: modeShadow, senders: map[string]bool{"u1": true, "u2": true},
		workspaceGrants: []workspaceGrant{{Sender: "u1", Chat: "dm1", Profile: "example", CodeRead: true}}}
	if _, ok := c.workspaceGrant("u1", "dm1"); ok {
		t.Fatal("default settings activated a workspace grant")
	}
	c.workspaceEnabled = true
	grant, ok := c.workspaceGrant("u1", "dm1")
	if !ok {
		t.Fatal("exact sender and chat were refused")
	}
	if names := grant.tools(); len(names) != 1 || names[0] != guestworkspace.CodeRead {
		t.Fatalf("grant exposed unexpected tools: %v", names)
	}
	if grant.AutoSend {
		t.Fatal("a grant without explicit auto-send sent automatically")
	}
	grant.AutoSend = true
	c.workspaceGrants[0].AutoSend = true
	if g, ok := c.workspaceGrant("u1", "dm1"); !ok || !g.AutoSend {
		t.Fatal("the exact grant lost its auto-send setting")
	}
	if _, ok := c.workspaceGrant("u1", "dm2"); ok {
		t.Fatal("same visitor in a different chat inherited permission")
	}
	if _, ok := c.workspaceGrant("u2", "dm1"); ok {
		t.Fatal("another visitor inherited permission")
	}
	c.workspaceGrants[0].CodeRead = false
	if _, ok := c.workspaceGrant("u1", "dm1"); ok {
		t.Fatal("grant without an enabled tool was accepted")
	}
}

func TestApplyWorkspaceConfigIgnoresLegacyBackend(t *testing.T) {
	var c config
	raw := json.RawMessage(`{"guest_dm_workspace_enabled":true,"guest_dm_workspace_backend":"worker",
		"guest_dm_workspace_grants":[{"sender_id":"u1","chat_id":"dm1","profile":"example","code_read":true}]}`)
	applyWorkspaceConfig(&c, raw)
	if !c.workspaceEnabled || len(c.workspaceGrants) != 1 {
		t.Fatalf("legacy backend value broke config loading: %+v", c)
	}
}

func TestCancelWorkspaceScopedToChannelAndProvider(t *testing.T) {
	var s Service
	ctx1, finish1 := s.withWorkspaceContext(context.Background())
	defer finish1()
	ctx2, finish2 := s.withWorkspaceContext(context.Background())
	defer finish2()
	s.CancelWorkspace("unrelated")
	if ctx1.Err() != nil || ctx2.Err() != nil {
		t.Fatal("unrelated change canceled workspace access")
	}
	s.CancelWorkspace(WorkspaceProviderID)
	if ctx1.Err() != context.Canceled || ctx2.Err() != context.Canceled {
		t.Fatal("provider change did not immediately revoke running access")
	}
}

func TestClassifyParseErrorReasons(t *testing.T) {
	cases := map[string]string{
		"query window must be at most 15 minutes": "window_too_wide",
		"path is outside the workspace scope":     "path_out_of_scope",
		"invalid source line range":               "invalid_line_range",
		"invalid search keyword":                  "invalid_keyword",
		"invalid template key":                    "invalid_template_key",
		"workspace parameter is not allowed":      "invalid_parameters",
		"missing workspace parameter":             "invalid_parameters",
		"workspace tool is not allowed":           "tool_not_allowed",
		"something else":                          "parse_invalid",
	}
	for in, want := range cases {
		if got := classifyParseError(&errStub{msg: in}, assistantwire.LarkxWorkspaceQuery{}, assistantwire.LarkxWorkspaceRequest{}); got != want {
			t.Errorf("classifyParseError(%q) = %q, want %q", in, got, want)
		}
	}
	if got := classifyParseError(nil, assistantwire.LarkxWorkspaceQuery{}, assistantwire.LarkxWorkspaceRequest{}); got != "parse_request_mismatch" {
		t.Fatalf("nil error reason = %q", got)
	}
}

type errStub struct{ msg string }

func (e *errStub) Error() string { return e.msg }
