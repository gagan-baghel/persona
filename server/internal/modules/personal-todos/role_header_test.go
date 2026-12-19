package personaltodos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

type stubTodoPort struct {
	modapi.TodoPort
	personal modapi.PersonalTodoPort
}

func (p stubTodoPort) Personal() modapi.PersonalTodoPort { return p.personal }

type spyPersonalPort struct {
	calls atomic.Int64
}

func (p *spyPersonalPort) List(context.Context) ([]modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return nil, nil
}

func (p *spyPersonalPort) Get(_ context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: id}, nil
}

func (p *spyPersonalPort) Create(_ context.Context, title, notes string, _ modapi.PersonalTodoPlan) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: "todo_created", Title: title, Notes: notes}, nil
}

func (p *spyPersonalPort) Edit(_ context.Context, id modapi.PersonalTodoID, _ modapi.PersonalTodoEdit) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: id}, nil
}

func (p *spyPersonalPort) Delegate(context.Context, modapi.PersonalTodoID) (modapi.PersonalTodoDelegation, error) {
	p.calls.Add(1)
	return modapi.PersonalTodoDelegation{TaskID: "task_1"}, nil
}

func (p *spyPersonalPort) HandoffOffers(context.Context, modapi.PersonalTodoID, bool) (modapi.PersonalTodoHandoffOffers, error) {
	p.calls.Add(1)
	return modapi.PersonalTodoHandoffOffers{}, nil
}

func (p *spyPersonalPort) Handoff(context.Context, modapi.PersonalTodoID, modapi.PersonalTodoHandoffRequest) (modapi.PersonalTodoHandoffResult, error) {
	p.calls.Add(1)
	return modapi.PersonalTodoHandoffResult{}, nil
}

func (p *spyPersonalPort) Delete(context.Context, modapi.PersonalTodoID) error {
	p.calls.Add(1)
	return nil
}

func (p *spyPersonalPort) Someday(_ context.Context, id modapi.PersonalTodoID, _ modapi.PersonalTodoTime) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: id}, nil
}

func (p *spyPersonalPort) ClearSomeday(_ context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: id}, nil
}

func (p *spyPersonalPort) Restore(_ context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	p.calls.Add(1)
	return modapi.PersonalTodo{ID: id}, nil
}

func (p *spyPersonalPort) ImportReminders(context.Context, []modapi.ImportedReminder) (modapi.ReminderImportResult, error) {
	p.calls.Add(1)
	return modapi.ReminderImportResult{}, nil
}

func (p *spyPersonalPort) Location(context.Context) *time.Location {
	p.calls.Add(1)
	return time.UTC
}

func TestRoleHeaderRejectsMultiValueAndMalformedHeaders(t *testing.T) {
	port := &spyPersonalPort{}
	h := &manifestHost{mux: http.NewServeMux(), todos: stubTodoPort{personal: port}}
	if err := (Module{}).Register(h); err != nil {
		t.Fatal(err)
	}

	type routeSpec struct {
		pattern   string
		method    string
		path      string
		body      string
		allowCode int
	}
	const items = modapi.PersonalTodosPath + "/items"
	routes := []routeSpec{
		{"GET " + items, http.MethodGet, items, "", http.StatusOK},
		{"POST " + items, http.MethodPost, items, `{"title":"x"}`, http.StatusCreated},
		{"GET " + items + "/{id}", http.MethodGet, items + "/todo_1", "", http.StatusOK},
		{"PATCH " + items + "/{id}", http.MethodPatch, items + "/todo_1", `{}`, http.StatusOK},
		{"DELETE " + items + "/{id}", http.MethodDelete, items + "/todo_1", "", http.StatusNoContent},
		{"PUT " + items + "/{id}/someday", http.MethodPut, items + "/todo_1/someday", `{}`, http.StatusOK},
		{"DELETE " + items + "/{id}/someday", http.MethodDelete, items + "/todo_1/someday", "", http.StatusOK},
		{"PUT " + items + "/{id}/restored", http.MethodPut, items + "/todo_1/restored", "", http.StatusOK},
		{"POST " + items + "/{id}/delegate", http.MethodPost, items + "/todo_1/delegate", "", http.StatusOK},
		{"GET " + items + "/{id}/handoff", http.MethodGet, items + "/todo_1/handoff", "", http.StatusOK},
		{"POST " + items + "/{id}/handoff", http.MethodPost, items + "/todo_1/handoff", `{}`, http.StatusOK},
		{"GET " + modapi.PersonalTodosPath + "/calendar", http.MethodGet, modapi.PersonalTodosPath + "/calendar?from=2026-11-01&to=2026-11-02", "", http.StatusOK},
		{"POST " + modapi.PersonalTodosPath + "/import/reminders", http.MethodPost, modapi.PersonalTodosPath + "/import/reminders", `{"items":[]}`, http.StatusOK},
	}
	if len(routes) != len(Module{}.Info().HubRoutes) {
		t.Fatalf("route table has %d entries, manifest declares %d", len(routes), len(Module{}.Info().HubRoutes))
	}

	send := func(rt routeSpec, setHeader func(http.Header)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		if setHeader != nil {
			setHeader(req.Header)
		}
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec
	}

	rejected := []struct {
		name      string
		setHeader func(http.Header)
	}{
		{"single_empty", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "") }},
		{"single_whitespace", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "   ") }},
		{"full_then_readonly", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "full")
			hdr.Add(assistantwire.RoleHeader, "readonly")
		}},
		{"empty_then_readonly", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "")
			hdr.Add(assistantwire.RoleHeader, "readonly")
		}},
		{"duplicate_full", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "full")
			hdr.Add(assistantwire.RoleHeader, "full")
		}},
		{"readonly_then_full", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "readonly")
			hdr.Add(assistantwire.RoleHeader, "full")
		}},
		{"duplicate_empty", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "")
			hdr.Add(assistantwire.RoleHeader, "")
		}},
		{"full_then_answer", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "full")
			hdr.Add(assistantwire.RoleHeader, "answer")
		}},
		{"empty_then_answer", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "")
			hdr.Add(assistantwire.RoleHeader, "answer")
		}},
		{"comma_joined", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "full, readonly") }},
		{"uppercase_full", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "FULL") }},
		{"mixed_case_full", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "Full") }},
		{"restricted_readonly", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "readonly") }},
		{"restricted_answer", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "answer") }},
		{"restricted_scoped", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "scoped") }},
		{"non_canonical_restricted", func(hdr http.Header) { hdr["x-persona-role"] = []string{"readonly"} }},
		{"non_canonical_empty", func(hdr http.Header) { hdr["x-persona-role"] = []string{""} }},
		{"non_canonical_dual_full_readonly", func(hdr http.Header) {
			hdr[assistantwire.RoleHeader] = []string{"full"}
			hdr["x-persona-role"] = []string{"readonly"}
		}},
		{"non_canonical_dual_full_full", func(hdr http.Header) {
			hdr[assistantwire.RoleHeader] = []string{"full"}
			hdr["x-persona-role"] = []string{"full"}
		}},
		{"non_canonical_two_mixed_cases", func(hdr http.Header) {
			hdr["x-persona-role"] = []string{"full"}
			hdr["X-PERSONA-ROLE"] = []string{"readonly"}
		}},
		{"empty_canonical_with_non_canonical_restricted", func(hdr http.Header) {
			hdr[assistantwire.RoleHeader] = []string{}
			hdr["x-persona-role"] = []string{"readonly"}
		}},
	}

	for _, rt := range routes {
		for _, tc := range rejected {
			t.Run(rt.pattern+"/reject/"+tc.name, func(t *testing.T) {
				before := port.calls.Load()
				rec := send(rt, tc.setHeader)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s (%s): status=%d body=%s, want 403", rt.pattern, tc.name, rec.Code, rec.Body.String())
				}
				if got := port.calls.Load(); got != before {
					t.Fatalf("%s (%s): port calls=%d, want 0 new calls", rt.pattern, tc.name, got-before)
				}
			})
		}
	}

	allowed := []struct {
		name      string
		setHeader func(http.Header)
	}{
		{"absent_header", nil},
		{"single_full", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "full") }},
		{"trimmed_full", func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "  full\t") }},
		{"full_with_empty_non_canonical_slice", func(hdr http.Header) {
			hdr[assistantwire.RoleHeader] = []string{"full"}
			hdr["x-persona-role"] = []string{}
		}},
	}

	for _, tc := range allowed {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			for _, rt := range routes {
				before := port.calls.Load()
				rec := send(rt, tc.setHeader)
				if rec.Code != rt.allowCode {
					t.Fatalf("%s (%s): status=%d body=%s, want %d", rt.pattern, tc.name, rec.Code, rec.Body.String(), rt.allowCode)
				}
				if port.calls.Load() <= before {
					t.Fatalf("%s (%s): expected port call, got none", rt.pattern, tc.name)
				}
			}
		})
	}
	t.Run("allow/nil_header_map", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, items, nil)
		req.Header = nil
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("nil Header map: status=%d body=%s, want 200", rec.Code, rec.Body.String())
		}
	})

	// The extension read grant is narrow: only the items collection itself.
	extensionHeader := func(hdr http.Header) { hdr.Add(assistantwire.RoleHeader, "extension") }
	t.Run("extension_allowed_only_on_items_list", func(t *testing.T) {
		for _, rt := range routes {
			before := port.calls.Load()
			rec := send(rt, extensionHeader)
			if rt.pattern == "GET "+items {
				if rec.Code != http.StatusOK {
					t.Fatalf("%s extension: status=%d body=%s, want 200", rt.pattern, rec.Code, rec.Body.String())
				}
				if port.calls.Load() <= before {
					t.Fatalf("%s extension: expected port call, got none", rt.pattern)
				}
				continue
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s extension: status=%d body=%s, want 403", rt.pattern, rec.Code, rec.Body.String())
			}
			if got := port.calls.Load(); got != before {
				t.Fatalf("%s extension: port calls=%d, want 0 new calls", rt.pattern, got-before)
			}
		}
	})

	extensionRejected := []struct {
		name      string
		setHeader func(http.Header)
	}{
		{"duplicate_extension", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "extension")
			hdr.Add(assistantwire.RoleHeader, "extension")
		}},
		{"comma_joined_extension_full", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "extension, full")
		}},
		{"mixed_case_extension", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "Extension")
		}},
		{"extension_then_readonly", func(hdr http.Header) {
			hdr.Add(assistantwire.RoleHeader, "extension")
			hdr.Add(assistantwire.RoleHeader, "readonly")
		}},
	}
	for _, tc := range extensionRejected {
		t.Run("items/reject_extension_shape/"+tc.name, func(t *testing.T) {
			before := port.calls.Load()
			rec := send(routeSpec{"GET " + items, http.MethodGet, items, "", http.StatusOK}, tc.setHeader)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("items (%s): status=%d body=%s, want 403", tc.name, rec.Code, rec.Body.String())
			}
			if got := port.calls.Load(); got != before {
				t.Fatalf("items (%s): port calls=%d, want 0 new calls", tc.name, got-before)
			}
		})
	}
}

func TestNilPersonalPortServesUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		todos modapi.TodoPort
	}{
		{"nil_todos_port", nil},
		{"nil_personal_subport", stubTodoPort{personal: nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &manifestHost{mux: http.NewServeMux(), todos: tc.todos}
			if err := (Module{}).Register(h); err != nil {
				t.Fatalf("Register: %v", err)
			}
			// Rejected role header still returns 403 before 503.
			badReq := httptest.NewRequest(http.MethodGet, modapi.PersonalTodosPath+"/items", nil)
			badReq.Header.Add(assistantwire.RoleHeader, "full")
			badReq.Header.Add(assistantwire.RoleHeader, "readonly")
			badRec := httptest.NewRecorder()
			h.mux.ServeHTTP(badRec, badReq)
			if badRec.Code != http.StatusForbidden {
				t.Fatalf("rejected role without port: %d, want 403", badRec.Code)
			}
			// Allowed role header returns 503 without panicking.
			okReq := httptest.NewRequest(http.MethodGet, modapi.PersonalTodosPath+"/items", nil)
			okReq.Header.Set(assistantwire.RoleHeader, "full")
			okRec := httptest.NewRecorder()
			h.mux.ServeHTTP(okRec, okReq)
			if okRec.Code != http.StatusServiceUnavailable {
				t.Fatalf("allowed role without port: %d, want 503", okRec.Code)
			}
			// Registered MCP tools return ErrPersonalTodoUnavailable without panicking.
			if len(h.mcpTools) != len(Module{}.Info().MCPTools) {
				t.Fatalf("registered %d tools, want %d", len(h.mcpTools), len(Module{}.Info().MCPTools))
			}
			for _, tool := range h.mcpTools {
				if _, err := tool.Run(t.Context(), modapi.ToolCall{Args: modapi.ToolArgs(`{}`)}); !errors.Is(err, modapi.ErrPersonalTodoUnavailable) {
					t.Fatalf("tool %s err=%v, want ErrPersonalTodoUnavailable", tool.Name, err)
				}
			}
		})
	}
}
