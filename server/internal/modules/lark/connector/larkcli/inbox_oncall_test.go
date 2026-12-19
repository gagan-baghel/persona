package larkcli

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

func TestCardOncallSignalExtraction(t *testing.T) {
	auth := adapter.AuthStatus{OpenID: "ou_example_owner", AppID: "cli_example_persona", UserName: "Example Owner"}
	trusted := map[string]struct{}{"cli_example_oncall": {}}
	botSender := adapter.Sender{ID: "cli_example_oncall", AppID: "cli_example_oncall", SenderType: "app", Name: "Oncall Bot"}

	t.Run("trusted bot card with header P0 tag and ticket field emits active signal", func(t *testing.T) {
		card := map[string]any{
			"header": map[string]any{
				"title": map[string]any{"tag": "plain_text", "content": "[P0] Example Service Oncall Alert"},
			},
			"elements": []any{
				map[string]any{"tag": "markdown", "content": "Ticket: INC-9021"},
				map[string]any{"tag": "plain_text", "text": "On-call:"},
				map[string]any{"tag": "person", "user_id": "ou_example_owner"},
			},
		}
		raw, _ := json.Marshal(card)
		msg := adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: raw}
		sig, cand := extractCardOncall(msg, auth, "Oncall Notice", true, trusted, nil)
		if sig == nil || cand == nil {
			t.Fatalf("expected active signal and candidate, got sig=%+v cand=%+v", sig, cand)
		}
		if sig.Severity != connectorwire.OncallSeverityP0 || sig.TicketRef != "INC-9021" || sig.SenderApp != "cli_example_oncall" || !sig.Assigned {
			t.Fatalf("unexpected signal: %+v", sig)
		}
	})

	t.Run("trusted bot card with Chinese severity field P1 and direct mention", func(t *testing.T) {
		card := map[string]any{
			"elements": []any{
				map[string]any{"tag": "div", "text": map[string]any{"tag": "lark_md", "content": "**告警级别**：P1\n**工单号**：ONC-77"}},
				map[string]any{"tag": "at", "user_id": "ou_example_owner"},
			},
		}
		raw, _ := json.Marshal(card)
		msg := adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: raw}
		sig, _ := extractCardOncall(msg, auth, "Oncall Notice", false, trusted, nil)
		if sig == nil || sig.Severity != connectorwire.OncallSeverityP1 || sig.TicketRef != "ONC-77" || !sig.Mentioned {
			t.Fatalf("unexpected signal: %+v", sig)
		}
	})

	t.Run("untrusted bot emits candidate for Settings pre-fill but NEVER active Oncall signal", func(t *testing.T) {
		card := map[string]any{
			"header": map[string]any{"title": map[string]any{"content": "[P0] Example Alert"}},
			"elements": []any{
				map[string]any{"tag": "at", "user_id": "ou_example_owner"},
			},
		}
		raw, _ := json.Marshal(card)
		msg := adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: raw}
		sig, cand := extractCardOncall(msg, auth, "Oncall Notice", false, nil, nil)
		if sig != nil {
			t.Fatalf("untrusted bot must not emit active signal, got %+v", sig)
		}
		if cand == nil || cand.SenderApp != "cli_example_oncall" || cand.SenderName != "Oncall Bot" {
			t.Fatalf("expected candidate for Settings pre-fill, got %+v", cand)
		}
	})

	t.Run("optional chat whitelist filters trusted bot to allowed chats only", func(t *testing.T) {
		card := map[string]any{
			"header":   map[string]any{"title": map[string]any{"content": "[P0] Alert"}},
			"elements": []any{map[string]any{"tag": "at", "user_id": "ou_example_owner"}},
		}
		raw, _ := json.Marshal(card)
		msg := adapter.Message{MsgType: "interactive", ChatID: "oc_other", Sender: botSender, Content: raw}
		sig, _ := extractCardOncall(msg, auth, "Other Chat", false, trusted, map[string]struct{}{"oc_oncall": {}})
		if sig != nil {
			t.Fatalf("chat outside trusted_chats must not trigger, got %+v", sig)
		}
	})

	t.Run("plain free-text message never guesses severity", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]string{"text": "P0 incident please look"})
		msg := adapter.Message{MsgType: "text", Sender: botSender, Content: raw, Mentions: []adapter.Mention{{ID: "ou_example_owner"}}}
		if sig, _ := extractCardOncall(msg, auth, "Oncall Notice", true, trusted, nil); sig != nil {
			t.Fatalf("free text must not produce oncall signal, got %+v", sig)
		}
	})

	t.Run("interactive card without structured severity returns nil", func(t *testing.T) {
		card := map[string]any{
			"header":   map[string]any{"title": map[string]any{"content": "Notice"}},
			"elements": []any{map[string]any{"tag": "markdown", "content": "Looks urgent, maybe P0?"}, map[string]any{"tag": "at", "user_id": "ou_example_owner"}},
		}
		raw, _ := json.Marshal(card)
		msg := adapter.Message{MsgType: "interactive", Sender: botSender, Content: raw}
		if sig, _ := extractCardOncall(msg, auth, "Oncall Notice", true, trusted, nil); sig != nil {
			t.Fatalf("unstructured card prose must not produce oncall signal, got %+v", sig)
		}
	})

	t.Run("P2 card and resolved P0 card are rejected", func(t *testing.T) {
		p2, _ := json.Marshal(map[string]any{
			"header":   map[string]any{"title": map[string]any{"content": "[P2] Disk 80%"}},
			"elements": []any{map[string]any{"tag": "markdown", "content": "Severity: P0 when >99%"}, map[string]any{"tag": "at", "user_id": "ou_example_owner"}},
		})
		if sig, _ := extractCardOncall(adapter.Message{MsgType: "interactive", Sender: botSender, Content: p2}, auth, "Oncall", false, trusted, nil); sig != nil {
			t.Fatalf("P2 card must not produce signal, got %+v", sig)
		}
		res, _ := json.Marshal(map[string]any{
			"header":   map[string]any{"title": map[string]any{"content": "Resolved [P0] Example"}},
			"elements": []any{map[string]any{"tag": "at", "user_id": "ou_example_owner"}},
		})
		if sig, _ := extractCardOncall(adapter.Message{MsgType: "interactive", Sender: botSender, Content: res}, auth, "Oncall", false, trusted, nil); sig != nil {
			t.Fatalf("resolved card must not produce signal, got %+v", sig)
		}
	})

	t.Run("multi-column table preserves cell boundaries for severity, ticket, and resolution", func(t *testing.T) {
		// Schema 2.0 table with Severity: P0 in first cell and Ticket in second cell.
		p0Table, _ := json.Marshal(map[string]any{
			"schema": "2.0",
			"header": map[string]any{"title": map[string]any{"tag": "plain_text", "content": "Checkout Alert"}},
			"body": map[string]any{
				"elements": []any{
					map[string]any{
						"tag": "table",
						"columns": []any{
							map[string]any{"name": "sev", "display_name": "Level"},
							map[string]any{"name": "ref", "display_name": "Reference"},
							map[string]any{"name": "svc", "display_name": "Service"},
						},
						"rows": []any{
							map[string]any{
								"sev": map[string]any{"tag": "lark_md", "content": "**Severity:** P0"},
								"ref": map[string]any{"tag": "lark_md", "content": "Ticket: INC-9021"},
								"svc": "pay.gateway.worker",
							},
						},
					},
					map[string]any{"tag": "at", "user_id": "ou_example_owner"},
				},
			},
		})
		sig, _ := extractCardOncall(adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: p0Table}, auth, "Oncall", false, trusted, nil)
		if sig == nil || sig.Severity != connectorwire.OncallSeverityP0 || sig.TicketRef != "INC-9021" {
			t.Fatalf("multi-column P0 table failed: got %+v, want P0 + INC-9021", sig)
		}

		// Non-first cells carry Severity: P1 and Chinese ticket ID.
		p1Table, _ := json.Marshal(map[string]any{
			"elements": []any{
				map[string]any{
					"tag": "table",
					"columns": []any{
						map[string]any{"name": "svc", "display_name": "Service"},
						map[string]any{"name": "ref", "display_name": "Ref"},
						map[string]any{"name": "sev", "display_name": "Sev"},
					},
					"rows": []any{
						map[string]any{
							"svc": "checkout-api",
							"ref": "工单号：ONC-77",
							"sev": "告警级别：P1",
						},
					},
				},
				map[string]any{"tag": "at", "user_id": "ou_example_owner"},
			},
		})
		sig, _ = extractCardOncall(adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: p1Table}, auth, "Oncall", false, trusted, nil)
		if sig == nil || sig.Severity != connectorwire.OncallSeverityP1 || sig.TicketRef != "ONC-77" {
			t.Fatalf("multi-column P1 table failed: got %+v, want P1 + ONC-77", sig)
		}

		// Resolution status in a non-first table cell suppresses alerting even with [P0] header or body Severity: P0.
		for _, tc := range []struct {
			name     string
			header   string
			resValue string
		}{
			{"Status: resolved in col 3 suppresses body P0", "Service Alert", "Status: resolved"},
			{"standalone 已恢复 in col 2 suppresses header [P0]", "[P0] Service Alert", "已恢复"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resolvedTable, _ := json.Marshal(map[string]any{
					"header": map[string]any{"title": map[string]any{"tag": "plain_text", "content": tc.header}},
					"elements": []any{
						map[string]any{
							"tag": "table",
							"columns": []any{
								map[string]any{"name": "svc", "display_name": "Service"},
								map[string]any{"name": "sev", "display_name": "Info"},
								map[string]any{"name": "state", "display_name": "State"},
							},
							"rows": []any{
								map[string]any{
									"svc":   "checkout-api",
									"sev":   "Severity: P0",
									"state": tc.resValue,
								},
							},
						},
						map[string]any{"tag": "at", "user_id": "ou_example_owner"},
					},
				})
				if got, _ := extractCardOncall(adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: resolvedTable}, auth, "Oncall", false, trusted, nil); got != nil {
					t.Fatalf("resolved table cell %q must suppress alert, got %+v", tc.resValue, got)
				}
			})
		}

		// Conflicting Severity: P2 in a multi-column table suppresses Severity: P0 fail-safe.
		conflictTable, _ := json.Marshal(map[string]any{
			"elements": []any{
				map[string]any{
					"tag": "table",
					"columns": []any{
						map[string]any{"name": "a", "display_name": "A"},
						map[string]any{"name": "b", "display_name": "B"},
					},
					"rows": []any{
						map[string]any{"a": "Severity: P0", "b": "Severity: P2"},
					},
				},
				map[string]any{"tag": "at", "user_id": "ou_example_owner"},
			},
		})
		if got, _ := extractCardOncall(adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: conflictTable}, auth, "Oncall", false, trusted, nil); got != nil {
			t.Fatalf("P2 cell in multi-column table must suppress P0 fail-safe, got %+v", got)
		}

		// A column header titled "Resolved" with a non-resolved cell value must NOT falsely suppress [P0].
		headerNamedResolved, _ := json.Marshal(map[string]any{
			"header": map[string]any{"title": map[string]any{"tag": "plain_text", "content": "[P0] Checkout Alert"}},
			"elements": []any{
				map[string]any{
					"tag": "table",
					"columns": []any{
						map[string]any{"name": "svc", "display_name": "Service"},
						map[string]any{"name": "res", "display_name": "Resolved"},
					},
					"rows": []any{
						map[string]any{"svc": "checkout-api", "res": "No"},
					},
				},
				map[string]any{"tag": "at", "user_id": "ou_example_owner"},
			},
		})
		sig, _ = extractCardOncall(adapter.Message{MsgType: "interactive", ChatID: "oc_oncall", Sender: botSender, Content: headerNamedResolved}, auth, "Oncall", false, trusted, nil)
		if sig == nil || sig.Severity != connectorwire.OncallSeverityP0 {
			t.Fatalf("column display_name 'Resolved' falsely suppressed active P0 alert: %+v", sig)
		}
	})
}
