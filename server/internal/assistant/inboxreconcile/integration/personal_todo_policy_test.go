package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type originErrorStore struct {
	*failingReconcileStore
	originErr error
}

func (s *originErrorStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == "assistant.origins" && s.originErr != nil {
		return false, s.originErr
	}
	return s.failingReconcileStore.Setting(ctx, key, out)
}

type personalTodoPolicyTestHub struct {
	*deliveryTestHub
	readProfile    string
	connectorTools []string
	configErr      error
}

func (h *personalTodoPolicyTestHub) AppCall(ctx context.Context, call assistant.AppCall) (json.RawMessage, error) {
	if call.Method == w.InboxConfigMethod {
		h.mu.Lock()
		h.configCalls++
		err := h.configErr
		profile := h.readProfile
		tools := h.connectorTools
		h.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return json.Marshal(w.InboxConfig{
			Agent: w.InboxAgentConfig{
				Enabled:        true,
				ReadProfile:    profile,
				ConnectorTools: tools,
			},
		})
	}
	return h.deliveryTestHub.AppCall(ctx, call)
}

func newPersonalTodoPolicyHarness(t *testing.T, mods []modapi.Module) (*assistant.Service, *personalTodoPolicyTestHub, *failingReconcileStore) {
	t.Helper()
	st := &failingReconcileStore{}
	if err := st.PutSetting(t.Context(), "assistant.origins", map[string]any{
		"s-inbox": map[string]any{
			"machine_id": "server",
			"origin":     assistant.OriginInbox,
			"ref":        "event-policy-1",
			"by":         "start",
			"at":         time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC),
		},
	}); err != nil {
		t.Fatal(err)
	}
	hub := &personalTodoPolicyTestHub{
		deliveryTestHub: newDeliveryTestHub(
			proto.Session{MachineID: "server", SessionID: "s-inbox", Assistant: true, Status: proto.StatusWorking},
			proto.Session{MachineID: "server", SessionID: "s-owner", Assistant: true, Status: proto.StatusIdle},
		),
	}
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Devices: mcpTestDevices{machine: "server"},
		Modules: mods,
		Logf:    safeTestLogf(t),
	})
	return svc, hub, st
}

func callInboxPolicyMCP(t *testing.T, svc *assistant.Service, session, origin, name string, args json.RawMessage) proto.ToolResult {
	t.Helper()
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(map[string]any{
		"session_id": session,
		"assistant":  true,
		"origin":     origin,
		"name":       name,
		"args":       args,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, handled, err := svc.NodeRequest(t.Context(), "server", "mcp.call", raw)
	if err != nil || !handled {
		t.Fatalf("mcp.call(%s): handled=%v err=%v", name, handled, err)
	}
	res, ok := out.(proto.ToolResult)
	if !ok {
		t.Fatalf("mcp.call(%s): unexpected result type %T", name, out)
	}
	return res
}

func policyResultText(res proto.ToolResult) string {
	var parts []string
	for _, block := range res.Content {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestInboxPolicyPersonalTodoReadOnlyAndMutatingBoundary(t *testing.T) {
	mutating := []string{
		"personal_todo_create",
		"personal_todo_update",
		"personal_todo_complete",
		"personal_todo_delegate",
	}

	t.Run("default_profile_allows_list_and_denies_mutations", func(t *testing.T) {
		svc, hub, _ := newPersonalTodoPolicyHarness(t, []modapi.Module{})

		// Default profile: personal_todo_list passes inboxModelRefusal (fetches fresh config, not refused by Inbox policy).
		res := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, "personal_todo_list", nil)
		text := policyResultText(res)
		for _, forbidden := range []string{"Inbox conversations cannot call", "Use inbox_suggest", "Inbox read policy", "Inbox read profile"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("personal_todo_list was refused by Inbox policy: %q", text)
			}
		}
		hub.mu.Lock()
		callsAfterList := hub.configCalls
		hub.mu.Unlock()
		if callsAfterList == 0 {
			t.Fatal("personal_todo_list did not reach the fresh Inbox config check")
		}

		// All four mutating/delegating tools fail closed with Use inbox_suggest before any config lookup.
		for _, name := range mutating {
			t.Run(name, func(t *testing.T) {
				hub.mu.Lock()
				before := hub.configCalls
				hub.mu.Unlock()
				got := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, name, nil)
				gotText := policyResultText(got)
				if !got.IsError || !strings.Contains(gotText, "Use inbox_suggest") {
					t.Fatalf("%s was not refused with Use inbox_suggest: isError=%v text=%q", name, got.IsError, gotText)
				}
				hub.mu.Lock()
				after := hub.configCalls
				hub.mu.Unlock()
				if after != before {
					t.Fatalf("%s unexpectedly queried Inbox config before refusing (%d -> %d)", name, before, after)
				}
			})
		}
	})

	t.Run("source_only_and_unknown_profiles_refuse_personal_todo_list", func(t *testing.T) {
		for _, profile := range []string{"source_only", "unknown_profile"} {
			t.Run(profile, func(t *testing.T) {
				svc, hub, _ := newPersonalTodoPolicyHarness(t, []modapi.Module{})
				hub.mu.Lock()
				hub.readProfile = profile
				hub.connectorTools = []string{"lark_messages"}
				hub.mu.Unlock()

				for _, name := range []string{"personal_todo_list", "task_list", "todo_list"} {
					got := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, name, nil)
					gotText := policyResultText(got)
					want := "This Inbox read profile does not allow " + name
					if !got.IsError || !strings.Contains(gotText, want) {
						t.Fatalf("profile=%q tool=%s: isError=%v text=%q, want substring %q", profile, name, got.IsError, gotText, want)
					}
				}
			})
		}
	})

	t.Run("unavailable_config_fails_closed", func(t *testing.T) {
		svc, hub, _ := newPersonalTodoPolicyHarness(t, []modapi.Module{})
		hub.mu.Lock()
		hub.configErr = errors.New("simulated hub config outage")
		hub.mu.Unlock()

		got := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, "personal_todo_list", nil)
		gotText := policyResultText(got)
		if !got.IsError || !strings.Contains(gotText, "Inbox read policy is temporarily unavailable") {
			t.Fatalf("personal_todo_list with unavailable config: isError=%v text=%q", got.IsError, gotText)
		}

		// Mutating tools still fail closed directly with Use inbox_suggest even while config is unavailable.
		for _, name := range mutating {
			res := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, name, nil)
			resText := policyResultText(res)
			if !res.IsError || !strings.Contains(resText, "Use inbox_suggest") {
				t.Fatalf("%s with unavailable config: isError=%v text=%q, want Use inbox_suggest", name, res.IsError, resText)
			}
		}
	})

	t.Run("origin_unknown_fails_closed_under_read_profile", func(t *testing.T) {
		st := &originErrorStore{
			failingReconcileStore: &failingReconcileStore{},
			originErr:             errors.New("simulated origins store outage"),
		}
		hub := &personalTodoPolicyTestHub{
			deliveryTestHub: newDeliveryTestHub(
				proto.Session{MachineID: "server", SessionID: "s-inbox", Assistant: true, Status: proto.StatusWorking},
			),
			readProfile:    "source_only",
			connectorTools: []string{"lark_messages"},
		}
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Devices: mcpTestDevices{machine: "server"},
			Modules: []modapi.Module{},
			Logf:    safeTestLogf(t),
		})

		// Session-less svc.Tool bypasses asideAuthority's per-session lookup and directly exercises
		// inboxModelRefusal's originUnknown + ReadProfile fail-closed branch.
		gotTool := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server",
			SessionID: "",
			Name:      "personal_todo_list",
			Arguments: json.RawMessage(`{}`),
		})
		gotToolText := policyResultText(gotTool)
		if !gotTool.IsError || !strings.Contains(gotToolText, "The conversation origin is temporarily unavailable") {
			t.Fatalf("Tool personal_todo_list with unknown origin: isError=%v text=%q", gotTool.IsError, gotToolText)
		}

		// Mutating personal to-do tools still fail closed directly with Use inbox_suggest before config/origin checks.
		for _, name := range mutating {
			resTool := svc.Tool(t.Context(), assistant.ToolCall{
				MachineID: "server",
				SessionID: "",
				Name:      name,
				Arguments: json.RawMessage(`{}`),
			})
			if !resTool.IsError || !strings.Contains(policyResultText(resTool), "Use inbox_suggest") {
				t.Fatalf("Tool %s with unknown origin: isError=%v text=%q, want Use inbox_suggest", name, resTool.IsError, policyResultText(resTool))
			}
		}

		// Session-scoped Tool and mcp.call with empty origin hint also fail closed while origins are unreadable.
		for _, name := range append([]string{"personal_todo_list"}, mutating...) {
			resScoped := svc.Tool(t.Context(), assistant.ToolCall{
				MachineID: "server",
				SessionID: "s-inbox",
				Name:      name,
				Arguments: json.RawMessage(`{}`),
			})
			if !resScoped.IsError {
				t.Fatalf("scoped Tool %s with unknown origin unexpectedly succeeded: %+v", name, resScoped)
			}
			resMCP := callInboxPolicyMCP(t, svc, "s-inbox", "", name, nil)
			if !resMCP.IsError {
				t.Fatalf("mcp.call %s with unknown origin unexpectedly succeeded: %+v", name, resMCP)
			}
		}
	})
}
