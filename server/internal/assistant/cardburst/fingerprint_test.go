package cardburst

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func bashPermission(id, session, cmd string) proto.Interaction {
	raw, _ := json.Marshal(map[string]string{"command": cmd})
	return proto.Interaction{
		ID:        id,
		MachineID: "host-a",
		SessionID: session,
		Kind:      proto.IxPermission,
		ToolName:  "Bash",
		ToolInput: raw,
	}
}

func TestPatternGroupsSameCommandShapeAcrossDynamicValues(t *testing.T) {
	cases := []struct {
		name string
		a, b proto.Interaction
	}{
		{
			name: "curl downloads with varying URLs and output files",
			a:    bashPermission("ix1", "s1", "curl -sL https://cdn.example.com/assets/item-101.png -o /tmp/item-101.png"),
			b:    bashPermission("ix2", "s1", "curl -sL https://cdn.example.com/assets/item-202.png -o /tmp/item-202.png"),
		},
		{
			name: "gh pr view across PR numbers",
			a:    bashPermission("ix1", "s1", "gh pr view 101 --json title,body"),
			b:    bashPermission("ix2", "s1", "gh pr view 999 --json title,body"),
		},
		{
			name: "git fetch across branch names",
			a:    bashPermission("ix1", "s1", "git fetch origin feature-alpha"),
			b:    bashPermission("ix2", "s1", "git fetch origin feature-beta"),
		},
		{
			name: "WebFetch across different URLs",
			a: proto.Interaction{
				ID: "ix1", SessionID: "s1", Kind: proto.IxPermission, ToolName: "WebFetch",
				ToolInput: json.RawMessage(`{"url":"https://docs.example.com/page/1"}`),
			},
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxPermission, ToolName: "WebFetch",
				ToolInput: json.RawMessage(`{"url":"https://docs.example.com/page/2"}`),
			},
		},
		{
			name: "repeated question with varying item numbers",
			a: proto.Interaction{
				ID: "ix1", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: "Retry downloading item 1 from https://example.com/1?"}},
			},
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: "Retry downloading item 42 from https://example.com/42?"}},
			},
		},
		{
			name: "repeated screen command dialogs with different targets",
			a: proto.Interaction{
				ID: "scr1", SessionID: "s1", Kind: proto.IxScreen,
				Dialog: &dialogwire.Dialog{
					Question: "Allow command?",
					Command:  "curl -s https://example.com/a.tar.gz -o /tmp/a.tar.gz",
					Options:  []dialogwire.Option{{Label: "Yes"}, {Label: "No"}},
				},
			},
			b: proto.Interaction{
				ID: "scr2", SessionID: "s1", Kind: proto.IxScreen,
				Dialog: &dialogwire.Dialog{
					Question: "Allow command?",
					Command:  "curl -s https://example.com/b.tar.gz -o /tmp/b.tar.gz",
					Options:  []dialogwire.Option{{Label: "Yes"}, {Label: "No"}},
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fpA, labelA, _ := Pattern(tc.a)
			fpB, labelB, _ := Pattern(tc.b)
			if fpA != fpB {
				t.Fatalf("expected matching fingerprint:\n  a=%s (%s)\n  b=%s (%s)", fpA, labelA, fpB, labelB)
			}
		})
	}
}

func TestPatternNeverConflatesDistinctActionsOrRiskClasses(t *testing.T) {
	baseCurl := bashPermission("ix1", "s1", "curl -s https://api.example.com/items/1")
	outwardCurl := baseCurl
	outwardCurl.OutwardWrite = true
	irreversibleCurl := baseCurl
	irreversibleCurl.DecisionClass = proto.DecisionIrreversible
	moneyCurl := baseCurl
	moneyCurl.DecisionClass = proto.DecisionMoney
	secretCurl := baseCurl
	secretCurl.Secret = true
	privateCurl := baseCurl
	privateCurl.Private = true
	gatedRead := baseCurl
	gatedRead.GatedCommand = &proto.GatedCommandSummary{Risk: proto.GatedCommandRead}
	gatedWrite := baseCurl
	gatedWrite.GatedCommand = &proto.GatedCommandSummary{Risk: proto.GatedCommandWrite}
	gatedScript := baseCurl
	gatedScript.GatedCommand = &proto.GatedCommandSummary{Risk: proto.GatedCommandWrite, Script: true}

	cases := []struct {
		name string
		a, b proto.Interaction
	}{
		{
			name: "curl GET vs curl DELETE",
			a:    baseCurl,
			b:    bashPermission("ix2", "s1", "curl -s -X DELETE https://api.example.com/items/1"),
		},
		{
			name: "curl GET vs curl POST with data",
			a:    baseCurl,
			b:    bashPermission("ix2", "s1", "curl -s -X POST -d '{\"ok\":true}' https://api.example.com/items/1"),
		},
		{
			name: "rm vs rm -rf",
			a:    bashPermission("ix1", "s1", "rm /tmp/foo.txt"),
			b:    bashPermission("ix2", "s1", "rm -rf /tmp/foo.txt"),
		},
		{
			name: "ls vs rm on same path",
			a:    bashPermission("ix1", "s1", "ls /tmp/foo.txt"),
			b:    bashPermission("ix2", "s1", "rm /tmp/foo.txt"),
		},
		{
			name: "git fetch vs git push",
			a:    bashPermission("ix1", "s1", "git fetch origin main"),
			b:    bashPermission("ix2", "s1", "git push origin main"),
		},
		{
			name: "git push vs git push --force",
			a:    bashPermission("ix1", "s1", "git push origin main"),
			b:    bashPermission("ix2", "s1", "git push --force origin main"),
		},
		{
			name: "gh pr view vs gh pr merge",
			a:    bashPermission("ix1", "s1", "gh pr view 42"),
			b:    bashPermission("ix2", "s1", "gh pr merge 42"),
		},
		{
			name: "plain command vs output redirection",
			a:    bashPermission("ix1", "s1", "cat /tmp/a.txt"),
			b:    bashPermission("ix2", "s1", "cat /tmp/a.txt > /tmp/b.txt"),
		},
		{
			name: "plain command vs command substitution",
			a:    bashPermission("ix1", "s1", "echo hello"),
			b:    bashPermission("ix2", "s1", "echo $(rm -rf /tmp/x)"),
		},
		{
			name: "Read tool vs Write tool",
			a:    proto.Interaction{ID: "ix1", SessionID: "s1", Kind: proto.IxPermission, ToolName: "Read"},
			b:    proto.Interaction{ID: "ix2", SessionID: "s1", Kind: proto.IxPermission, ToolName: "Write"},
		},
		{
			name: "MCP tool distinct action verbs",
			a: proto.Interaction{
				ID: "ix1", SessionID: "s1", Kind: proto.IxPermission, ToolName: "mcp__tracker__issue",
				ToolInput: json.RawMessage(`{"action":"read","id":"1"}`),
			},
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxPermission, ToolName: "mcp__tracker__issue",
				ToolInput: json.RawMessage(`{"action":"delete","id":"1"}`),
			},
		},
		{name: "OutwardWrite gate separation", a: baseCurl, b: outwardCurl},
		{name: "DecisionIrreversible gate separation", a: baseCurl, b: irreversibleCurl},
		{name: "DecisionMoney vs DecisionIrreversible", a: moneyCurl, b: irreversibleCurl},
		{name: "Secret flag separation", a: baseCurl, b: secretCurl},
		{name: "Private flag separation", a: baseCurl, b: privateCurl},
		{name: "GatedCommand read vs write", a: gatedRead, b: gatedWrite},
		{name: "GatedCommand non-script vs script", a: gatedWrite, b: gatedScript},
		{
			name: "owner-decides bash script vs ordinary bash script",
			a:    bashPermission("ix1", "s1", "python3 build.py"),
			b:    bashPermission("ix2", "s1", "python3 delete.py"),
		},
		{
			name: "owner-decides plan vs ordinary plan sharing first line",
			a: proto.Interaction{
				ID: "ix1", SessionID: "s1", Kind: proto.IxPlan,
				Plan: "Release checklist\n1. Run unit tests",
			},
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxPlan,
				Plan: "Release checklist\n1. Delete stale production records",
			},
		},
		{
			name: "distinct questions",
			a: proto.Interaction{
				ID: "ix1", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: "Which storage backend should we configure?"}},
			},
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: "Should we deploy the release to staging now?"}},
			},
		},
		{
			name: "permission vs question",
			a:    baseCurl,
			b: proto.Interaction{
				ID: "ix2", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "Bash",
				Questions: []proto.Question{{Question: "curl -s https://api.example.com/items/1"}},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fpA, labelA, _ := Pattern(tc.a)
			fpB, labelB, _ := Pattern(tc.b)
			if fpA == fpB {
				t.Fatalf("expected distinct fingerprints but both were %s (%s vs %s)", fpA, labelA, labelB)
			}
		})
	}
}

func TestEligibleExcludesDedicatedFlows(t *testing.T) {
	if Eligible(proto.Interaction{Kind: proto.IxPermission}) {
		t.Fatal("empty SessionID must not be eligible")
	}
	if Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, OwnerProposal: true}) {
		t.Fatal("OwnerProposal must not be eligible")
	}
	if Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, ApprovalBatchID: "b1"}) {
		t.Fatal("ApprovalBatchID must not be eligible")
	}
	if Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, ContinueApprovalID: "a1"}) {
		t.Fatal("ContinueApprovalID must not be eligible")
	}
	if Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, ToolName: proto.SecretHandoffTool}) {
		t.Fatal("SecretHandoffTool must not be eligible")
	}
	if Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, MirrorOf: "orig"}) {
		t.Fatal("MirrorOf display copy must not be eligible")
	}
	if !Eligible(proto.Interaction{SessionID: "s1", Kind: proto.IxPermission, ToolName: "Bash"}) {
		t.Fatal("ordinary permission card must be eligible")
	}
}

func TestPositiveResolutionSemantics(t *testing.T) {
	allow := true
	deny := false
	perm := proto.Interaction{Kind: proto.IxPermission}
	plan := proto.Interaction{Kind: proto.IxPlan}
	q := proto.Interaction{Kind: proto.IxQuestion}
	scr := proto.Interaction{Kind: proto.IxScreen}

	if !PositiveResolution(perm, proto.Resolution{Allow: &allow}, "resolved") {
		t.Fatal("permission Allow=true must be positive")
	}
	if PositiveResolution(perm, proto.Resolution{Allow: &deny}, "resolved") {
		t.Fatal("permission Allow=false must NOT be positive")
	}
	if PositiveResolution(perm, proto.Resolution{Allow: &allow, Dismiss: true}, "resolved") {
		t.Fatal("dismissed permission must NOT be positive")
	}
	if PositiveResolution(perm, proto.Resolution{Allow: &allow}, "expired") {
		t.Fatal("expired permission must NOT be positive")
	}
	if !PositiveResolution(plan, proto.Resolution{Approve: &allow}, "resolved") {
		t.Fatal("plan Approve=true must be positive")
	}
	if PositiveResolution(plan, proto.Resolution{Approve: &deny}, "resolved") {
		t.Fatal("plan Approve=false must NOT be positive")
	}
	if !PositiveResolution(q, proto.Resolution{Answers: map[string]string{"Q": "A"}}, "resolved") {
		t.Fatal("answered question must be positive")
	}
	if PositiveResolution(q, proto.Resolution{Cancel: true}, "resolved") {
		t.Fatal("cancelled question must NOT be positive")
	}
	if !PositiveResolution(scr, proto.Resolution{Option: "1"}, "resolved") {
		t.Fatal("answered screen dialog must be positive")
	}
}

// An outward send's fingerprint keeps where it goes and drops what it says (#23404): sends to different chats or
// people never count as one repeated request, and repeated sends to one place still do.
func TestPatternKeepsOutwardRecipientButNotText(t *testing.T) {
	message := func(chat, text string) proto.Interaction {
		return proto.Interaction{Kind: proto.IxPermission, SessionID: "s1", ToolName: "message_send", OutwardWrite: true,
			DecisionClass: proto.DecisionOutward, EditableText: text,
			Summary: "Send this message?\nChannel: chat\nChat: " + chat + "\nSender: Bot\n\nMessage:\n" + text}
	}
	mail := func(to, body, key string) proto.Interaction {
		raw, _ := json.Marshal(map[string]string{"to": to, "subject": "Hi " + body, "body": body, "idempotency_key": key})
		return proto.Interaction{Kind: proto.IxPermission, SessionID: "s1", ToolName: "mail_send", ToolInput: raw}
	}
	fp := func(ix proto.Interaction) string { f, _, _ := Pattern(ix); return f }

	for _, tc := range []struct {
		name string
		a, b proto.Interaction
		same bool
	}{
		{"one chat, two texts", message("Release Group", "Build is green."), message("Release Group", "Deploy starts now."), true},
		{"two chats, one text", message("Release Group", "Build is green."), message("Design Group", "Build is green."), false},
		{"a text naming the chat", message("Release Group", "Release Group"), message("Release Group", "Other words"), true},
		{"one address, two mails", mail("a@example.test", "first", "k1"), mail("a@example.test", "second", "k2"), true},
		{"two addresses, one mail", mail("a@example.test", "same", "k1"), mail("b@example.test", "same", "k1"), false},
	} {
		if got := fp(tc.a) == fp(tc.b); got != tc.same {
			t.Errorf("%s: same fingerprint = %v, want %v", tc.name, got, tc.same)
		}
	}

	// Not an outward send: two targets of one ordinary tool still coalesce as before.
	read := func(target string) proto.Interaction {
		raw, _ := json.Marshal(map[string]string{"target": target})
		return proto.Interaction{Kind: proto.IxPermission, SessionID: "s1", ToolName: "inspect_status", ToolInput: raw}
	}
	if fp(read("one")) != fp(read("two")) {
		t.Error("a non-outward tool's targets now split its pattern")
	}
	// The hash, not the address, is what the fingerprint holds.
	if f := fp(mail("a@example.test", "x", "k")); strings.Contains(f, "example.test") {
		t.Errorf("fingerprint carries the recipient in clear: %q", f)
	}
}
