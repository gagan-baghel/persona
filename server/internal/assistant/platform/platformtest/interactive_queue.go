package platformtest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type InteractiveQueue struct {
	mu     sync.Mutex
	row    *db.AssistantTurn
	Reject bool
}

func (queue *InteractiveQueue) EnqueueAssistantTurn(_ context.Context, row db.AssistantTurn) (*db.AssistantTurn, error) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.Reject {
		return nil, errors.New("store unavailable")
	}
	if queue.row == nil {
		row.State = "queued"
		queue.row = &row
	}
	copy := *queue.row
	return &copy, nil
}

func (queue *InteractiveQueue) AssistantTurn(_ context.Context, id string) (*db.AssistantTurn, error) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.row == nil || queue.row.ID != id {
		return nil, nil
	}
	copy := *queue.row
	return &copy, nil
}

func (queue *InteractiveQueue) ClaimAssistantTurn(context.Context) (*db.AssistantTurn, error) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.row == nil || queue.row.State != "queued" && queue.row.State != "recording" {
		return nil, nil
	}
	queue.row.State = "running"
	copy := *queue.row
	return &copy, nil
}

func (queue *InteractiveQueue) SettleAssistantTurn(_ context.Context, _ db.AssistantTurn, state string, result json.RawMessage, _ time.Duration) error {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.row.State, queue.row.Result = state, result
	return nil
}

func (queue *InteractiveQueue) RecoverAssistantTurns(context.Context, time.Time, time.Time) error {
	return nil
}
