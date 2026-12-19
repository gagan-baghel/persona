package ext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSourceTodoAndConfirmationClient(t *testing.T) {
	paths := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/todos/from-source":
			var in SourceTodoRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.SourceKey != "message-42" {
				t.Errorf("request: %+v %v", in, err)
			}
			_ = json.NewEncoder(w).Encode(SourceTodoResult{TodoID: "todo_42", Created: true})
		default:
			_ = json.NewEncoder(w).Encode(TodoConfirmation{ID: "confirmation_42", State: "pending"})
		}
	}))
	defer srv.Close()
	c, err := NewHubHTTPClient(srv.URL, "pext_fixture")
	if err != nil {
		t.Fatal(err)
	}
	req := SourceTodoRequest{Source: "connector-A", SourceKey: "message-42", Title: "Follow up"}
	if out, err := c.CreateSourceTodo(context.Background(), req); err != nil || out.TodoID != "todo_42" {
		t.Fatalf("create: %+v %v", out, err)
	}
	if out, err := c.RequestTodoConfirmation(context.Background(), TodoConfirmationRequest{SourceTodoRequest: req}); err != nil || out.State != "pending" {
		t.Fatalf("confirm: %+v %v", out, err)
	}
	if out, err := c.GetTodoConfirmation(context.Background(), "confirmation_42"); err != nil || out.ID != "confirmation_42" {
		t.Fatalf("poll: %+v %v", out, err)
	}
	if _, err := c.GetTodoConfirmation(context.Background(), ""); err == nil {
		t.Fatal("empty id accepted")
	}
	want := []string{"POST /api/v1/todos/from-source", "POST /api/v1/bots/feishu/todo-confirmations", "GET /api/v1/bots/feishu/todo-confirmations/confirmation_42"}
	if len(paths) != len(want) {
		t.Fatal(paths)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("paths: %v", paths)
		}
	}
}
