package integration_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/workspaceboard"
)

// boardIntegrationStore is the durable batch store with a workspace board, for the tests whose settings read it.
type boardIntegrationStore struct {
	*durableBatchMemStore
	board workspaceboard.State
}

func newBoardIntegrationStore(cards ...workspaceboard.Card) *boardIntegrationStore {
	return &boardIntegrationStore{
		durableBatchMemStore: newDurableBatchMemStore(),
		board:                workspaceboard.State{Cards: cards},
	}
}

func (st *boardIntegrationStore) WorkspaceBoard(context.Context) (workspaceboard.State, error) {
	return st.board, nil
}
func (st *boardIntegrationStore) SaveWorkspaceBoard(_ context.Context, _ int64, state workspaceboard.State) (workspaceboard.State, error) {
	st.board = state
	return state, nil
}
func (st *boardIntegrationStore) ListWorkspaceSnapshots(context.Context) ([]db.WorkspaceSnapshotRow, error) {
	return nil, nil
}
func (st *boardIntegrationStore) SaveWorkspaceSnapshot(context.Context, string, json.RawMessage) error {
	return nil
}

// boardKBHub is the batch test hub with an (empty) knowledge base configured.
type boardKBHub struct {
	*batchTestHub
}

func (h *boardKBHub) Hello(ctx context.Context) (assistant.Hello, error) {
	hello, err := h.batchTestHub.Hello(ctx)
	hello.KB = &assistant.KBSettings{}
	return hello, err
}

func newBoardIntegrationService(t *testing.T, hub *batchTestHub, store assistant.Store) *assistant.Service {
	t.Helper()
	return assistant.New(assistant.Options{
		Hub:     &boardKBHub{batchTestHub: hub},
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
}
