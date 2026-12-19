package ext

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SourceTodoRequest identifies a message within this extension's source namespace.
// Retrying the same source and source_key returns the original ordinary personal to-do.
type SourceTodoRequest struct {
	Source    string `json:"source"`
	SourceKey string `json:"source_key"`
	Title     string `json:"title"`
	Notes     string `json:"notes,omitempty"`
}

type SourceTodoResult struct {
	TodoID  string `json:"todo_id"`
	Created bool   `json:"created"`
}

// CreateSourceTodo requires todos.write. Deleting the original to-do does not release its source key.
func (c *HubHTTPClient) CreateSourceTodo(ctx context.Context, in SourceTodoRequest) (SourceTodoResult, error) {
	var out SourceTodoResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/todos/from-source", nil, in, &out)
	if err == nil && out.TodoID == "" {
		err = errors.New("ext: hub response missing todo_id")
	}
	return out, err
}

// TodoConfirmationRequest asks in the paired owner's private Feishu/Lark bot chat without creating a to-do.
// ExpiresAt defaults to 24 hours and may be at most seven days ahead.
type TodoConfirmationRequest struct {
	SourceTodoRequest
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type TodoConfirmation struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
	TodoID    string    `json:"todo_id,omitempty"`
}

// RequestTodoConfirmation requires decisions.raise; accepting the card invokes the same source-idempotent create path.
func (c *HubHTTPClient) RequestTodoConfirmation(ctx context.Context, in TodoConfirmationRequest) (TodoConfirmation, error) {
	var out TodoConfirmation
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bots/feishu/todo-confirmations", nil, in, &out)
	if err == nil && out.ID == "" {
		err = errors.New("ext: hub response missing confirmation id")
	}
	return out, err
}

// GetTodoConfirmation reads only this caller's confirmation. There is no HTTP acceptance endpoint.
func (c *HubHTTPClient) GetTodoConfirmation(ctx context.Context, id string) (TodoConfirmation, error) {
	var out TodoConfirmation
	id = strings.TrimSpace(id)
	if id == "" {
		return out, errors.New("ext: confirmation id is required")
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bots/feishu/todo-confirmations/"+url.PathEscape(id), nil, nil, &out)
	if err == nil && out.ID == "" {
		err = errors.New("ext: hub response missing confirmation id")
	}
	return out, err
}
