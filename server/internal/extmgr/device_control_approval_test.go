package extmgr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Supervisor approvals on the escalation chain (AnsweredByAssistant) execute non-owner device-control calls
// (computer_state, computer_run, browser_run, browser_fetch_download, iphone_do ordinary confirm) without persisting
// owner Always grants; explicit supervisor denials abort with the supervisor's reason (never claiming the user
// declined); owner-six-class device-control calls (password managers, Keychain, SecurityAgent, secret/password scripts,
// and iPhone payment/delete/send_message/password) stamp their DecisionClass and reject AnsweredByAssistant.
func TestDeviceControlSupervisorApprovalAndOwnerBoundary(t *testing.T) {
	t.Run("computer_state_and_run_supervisor_allow_deny_and_owner_class", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		keepSessions(t, h)
		ctx := context.Background()
		_, seen := computerMac(t, h, "mac")
		caller := newMachine(h, MachineConfig{ID: "caller-box", Name: "caller-box"})
		h.fleetMu.Lock()
		h.machines = append(h.machines, caller)
		h.byID["caller-box"] = caller
		h.fleetMu.Unlock()
		listSessions(h, "caller-box", []proto.Session{{SessionID: "lead-infra", Assistant: true, Cwd: "/home/me/.persona/tracks/infra"}})

		if err := h.extensions.reg.SetEnabled(ctx, cuaExtensionID, true, "test"); err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.SetConfig(ctx, cuaExtensionID, json.RawMessage(`{"machines": ["mac"]}`), "test"); err != nil {
			t.Fatal(err)
		}

		// 1. Non-owner computer_state on UserNotificationCenter: propagates caller machine/session/cwd, leaves
		// DecisionClass empty, honors fresh supervisor Allow, and does NOT persist Always into computer.apps.
		yes := true
		var gotCard proto.Interaction
		h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			gotCard = ix
			return proto.Resolution{Allow: &yes, Always: true, AnsweredBy: proto.AnsweredByAssistant, Reason: "read-only notification check"}, nil
		}
		res, ok := h.CallTool(ctx, "caller-box", "lead-infra", "computer_state", json.RawMessage(`{"machine":"mac","app":"UserNotificationCenter"}`), true)
		if !ok || res.IsError {
			t.Fatalf("supervisor-approved computer_state failed: ok=%v res=%+v", ok, res)
		}
		if gotCard.MachineID != "caller-box" || gotCard.SessionID != "lead-infra" || gotCard.Cwd != "/home/me/.persona/tracks/infra" || gotCard.DecisionClass != "" {
			t.Fatalf("unexpected card metadata: %+v", gotCard)
		}
		allApps, err := h.approvedApps(ctx)
		if err != nil || len(allApps["mac"]) != 0 {
			t.Fatalf("supervisor Always must not persist permanent per-app approval: %+v err=%v", allApps["mac"], err)
		}

		// 2. Non-owner computer_run denied by supervisor: aborts execution and reports supervisor denial reason.
		no := false
		h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			gotCard = ix
			return proto.Resolution{Allow: &no, AnsweredBy: proto.AnsweredByAssistant, Reason: "use CLI instead of clicking Calculator"}, nil
		}
		_, before := seen()
		res, ok = h.CallTool(ctx, "caller-box", "lead-infra", "computer_run",
			json.RawMessage(`{"machine":"mac","steps":[{"click":{"app":"Calculator","name":"7"}}]}`), true)
		if !ok || !res.IsError {
			t.Fatalf("supervisor-denied computer_run should fail: ok=%v res=%+v", ok, res)
		}
		text := res.Content[0].Text
		if !strings.Contains(text, "supervisor denied") || !strings.Contains(text, "did NOT decline") || !strings.Contains(text, "use CLI instead") {
			t.Fatalf("unexpected denial text: %q", text)
		}
		_, after := seen()
		for _, c := range after[len(before):] {
			if c.Tool == "run_steps" {
				t.Fatalf("denied computer_run executed run_steps: %+v", c)
			}
		}

		// 3. Owner-six-class password manager / Keychain / SecurityAgent: stamps DecisionInPerson and rejects
		// supervisor AnsweredByAssistant Allow even if returned by Ask.
		for _, app := range []string{"1Password", "Keychain Access", "Passwords", "SecurityAgent"} {
			h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
				gotCard = ix
				return proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Reason: "attempted bypass"}, nil
			}
			res, ok = h.CallTool(ctx, "caller-box", "lead-infra", "computer_state",
				json.RawMessage(`{"machine":"mac","app":"`+app+`"}`), true)
			if !ok || !res.IsError {
				t.Fatalf("supervisor Allow was accepted for owner app %s: ok=%v res=%+v", app, ok, res)
			}
			if gotCard.DecisionClass != proto.DecisionInPerson {
				t.Fatalf("owner app %s DecisionClass = %q, want %q", app, gotCard.DecisionClass, proto.DecisionInPerson)
			}
		}

		// 4. Even when an ordinary app (Safari) is already remembered in computer.apps, a computer_run touching
		// a password field (AXSecureTextField / op://) still asks the owner with DecisionInPerson, never shows
		// AlwaysLabel, and rejects supervisor Allow.
		if err := h.putApprovedApps(ctx, map[string][]approvedApp{
			"mac": {{BundleID: "name:safari", Name: "Safari", At: time.Now().UTC()}},
		}); err != nil {
			t.Fatal(err)
		}
		gotCard = proto.Interaction{}
		h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			gotCard = ix
			return proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Reason: "attempted bypass"}, nil
		}
		res, ok = h.CallTool(ctx, "caller-box", "lead-infra", "computer_run",
			json.RawMessage(`{"machine":"mac","app":"Safari","steps":[{"type":{"app":"Safari","role":"AXSecureTextField","text":"op://Vault/Item"}}]}`), true)
		if !ok || !res.IsError {
			t.Fatalf("password computer_run on remembered Safari was not refused: ok=%v res=%+v", ok, res)
		}
		if gotCard.DecisionClass != proto.DecisionInPerson || gotCard.AlwaysLabel != "" {
			t.Fatalf("password computer_run card = %+v, want DecisionInPerson and empty AlwaysLabel", gotCard)
		}
	})

	t.Run("browser_run_and_download_supervisor_and_password_boundary", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		ctx := context.Background()
		_, seen := egoMac(t, h, "mac")
		if err := h.extensions.reg.SetEnabled(ctx, egoExtensionID, true, "test"); err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.SetConfig(ctx, egoExtensionID, json.RawMessage(`{"machines": ["mac"], "confirm": true}`), "test"); err != nil {
			t.Fatal(err)
		}

		yes := true
		var gotCard proto.Interaction
		h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			gotCard = ix
			return proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Reason: "safe page title read"}, nil
		}
		res, ok := h.CallTool(ctx, "caller-box", "conv-space", "browser_run",
			json.RawMessage(`{"machine":"mac","script":"await page.goto(\"https://example.com\"); return await page.title();"}`), true)
		if !ok || res.IsError {
			t.Fatalf("supervisor-approved browser_run failed: ok=%v res=%+v", ok, res)
		}
		if gotCard.MachineID != "caller-box" || gotCard.SessionID != "conv-space" || gotCard.DecisionClass != "" {
			t.Fatalf("unexpected browser card: %+v", gotCard)
		}

		// Password-filling browser script stamps DecisionInPerson and rejects supervisor Allow.
		before := len(seen())
		res, ok = h.CallTool(ctx, "caller-box", "conv-space", "browser_run",
			json.RawMessage(`{"machine":"mac","script":"await page.fill('input[type=\"password\"]', 'secret')"}`), true)
		if !ok || !res.IsError {
			t.Fatalf("password browser_run accepted supervisor Allow: ok=%v res=%+v", ok, res)
		}
		if gotCard.DecisionClass != proto.DecisionInPerson {
			t.Fatalf("password browser_run DecisionClass = %q, want %q", gotCard.DecisionClass, proto.DecisionInPerson)
		}
		for _, c := range seen()[before:] {
			if c.Method == "browser.call" {
				t.Fatalf("password browser_run executed after rejected supervisor Allow: %+v", c)
			}
		}
	})

	t.Run("iphone_do_needs_classify_owner_vs_supervisor", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		ctx := context.Background()
		var currentApproval *proto.IPhoneApproval
		iphoneMac(t, h, "mac", []proto.IPhoneDevice{testIPhone}, func(p proto.IPhoneCall) (proto.IPhoneResult, error) {
			if p.Op == "do" && p.Approved != "ap1" {
				return proto.IPhoneResult{NeedsApproval: true, ApprovalID: "ap1", Approval: currentApproval}, nil
			}
			return proto.IPhoneResult{Text: "done"}, nil
		})
		if err := h.extensions.reg.SetEnabled(ctx, iphoneExtensionID, true, "test"); err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.SetConfig(ctx, iphoneExtensionID, json.RawMessage(`{"machines": ["mac"], "phones": ["dev-a1"]}`), "test"); err != nil {
			t.Fatal(err)
		}
		h.refreshIPhoneMacs(ctx)

		yes := true
		var gotCard proto.Interaction
		h.opts.Ask = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			gotCard = ix
			return proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Reason: "routine navigation"}, nil
		}

		// Ordinary confirm step -> non-owner, supervisor Allow executes it.
		currentApproval = &proto.IPhoneApproval{Step: 1, Action: "tap", Needs: []string{"confirm"}, App: proto.IPhoneApp{Name: "Notes"}}
		res, ok := h.CallTool(ctx, "caller-box", "conv-space", "iphone_do",
			json.RawMessage(`{"steps":[{"action":"tap","target":{"n":1}}]}`), true)
		if !ok || res.IsError || res.Content[0].Text != "done" {
			t.Fatalf("supervisor-approved iphone_do confirm failed: ok=%v res=%+v", ok, res)
		}
		if gotCard.MachineID != "caller-box" || gotCard.SessionID != "conv-space" || gotCard.DecisionClass != "" {
			t.Fatalf("unexpected iphone confirm card: %+v", gotCard)
		}

		// Six-class needs -> stamp exact DecisionClass and reject supervisor Allow.
		for _, tc := range []struct {
			need      string
			wantClass proto.DecisionClass
		}{
			{"payment", proto.DecisionMoney},
			{"delete", proto.DecisionIrreversible},
			{"send_message", proto.DecisionOutward},
			{"password", proto.DecisionInPerson},
		} {
			currentApproval = &proto.IPhoneApproval{Step: 1, Action: "tap", Needs: []string{tc.need}, App: proto.IPhoneApp{Name: "App"}}
			res, ok = h.CallTool(ctx, "caller-box", "conv-space", "iphone_do",
				json.RawMessage(`{"steps":[{"action":"tap","target":{"n":1}}]}`), true)
			if !ok || !res.IsError {
				t.Fatalf("iphone_do %s accepted supervisor Allow: ok=%v res=%+v", tc.need, ok, res)
			}
			if gotCard.DecisionClass != tc.wantClass {
				t.Fatalf("iphone_do %s DecisionClass = %q, want %q", tc.need, gotCard.DecisionClass, tc.wantClass)
			}
			if tc.need == "send_message" && !gotCard.OutwardWrite {
				t.Fatalf("iphone_do send_message did not set OutwardWrite=true")
			}
		}
	})

	t.Run("expired_or_remembered_supervisor_allow_rejected", func(t *testing.T) {
		yes := true
		for _, tc := range []struct {
			name string
			ix   proto.Interaction
			r    proto.Resolution
		}{
			{"expired", proto.Interaction{Kind: proto.IxPermission, ToolName: "computer_state", ExpiresAt: time.Now().Add(-time.Second)},
				proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant}},
			{"remembered", proto.Interaction{Kind: proto.IxPermission, ToolName: "computer_state", ExpiresAt: time.Now().Add(time.Minute)},
				proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Remembered: true}},
			{"late", proto.Interaction{Kind: proto.IxPermission, ToolName: "computer_state", ExpiresAt: time.Now().Add(time.Minute)},
				proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Late: true}},
		} {
			h := &Manager{opts: Options{Ask: func(context.Context, proto.Interaction) (proto.Resolution, error) {
				return tc.r, nil
			}}}
			r, err := h.waitInteraction(context.Background(), tc.ix)
			if err != nil || r.Allow != nil {
				t.Fatalf("%s: r=%+v err=%v, want Allow=nil", tc.name, r, err)
			}
		}
	})
}
