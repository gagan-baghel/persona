package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A cancelled switch callback must roll back its preparing row, release the
// logical row lock and pooled connection, and preserve the physical failure.
func TestConversationTransactionCancellationRollsBackAndReleases(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	d, err := Open(ctx, url, ManagerSet, WithMaxConns(1), WithDefaultAcquireWait(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.AdoptConversation(ctx, "server", "cancel-switch", "cancel-source", "claude", "history-1"); err != nil {
		t.Fatal(err)
	}
	obs, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer obs.Close(context.Background())

	txCtx, cancel := context.WithCancel(ctx)
	cause := errors.New("physical preparation cancelled")
	err = conversationTransaction(txCtx, d, func(ctx context.Context, tx pgx.Tx) error {
		var epoch int64
		if err := tx.QueryRow(ctx, `SELECT epoch FROM logical_conversations WHERE machine_id='server' AND session_id='cancel-switch' FOR UPDATE`).Scan(&epoch); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversation_switches(logical_machine,logical_session,operation_id,expected_epoch,source_segment,request,phase) VALUES('server','cancel-switch','cancel-operation',1,'cancel-source',$1,'preparing')`, []byte(json.RawMessage(`{}`))); err != nil {
			return err
		}
		cancel()
		return cause
	})
	if !errors.Is(err, cause) {
		t.Errorf("transaction error = %v, want the physical cause", err)
	}

	var epoch int64
	if err := obs.QueryRow(ctx, `SELECT epoch FROM logical_conversations WHERE machine_id='server' AND session_id='cancel-switch' FOR UPDATE NOWAIT`).Scan(&epoch); err != nil || epoch != 1 {
		t.Fatalf("row lock or epoch after cancellation: epoch=%d err=%v", epoch, err)
	}
	var unfinished bool
	if err := obs.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_switches WHERE logical_machine='server' AND logical_session='cancel-switch' AND operation_id='cancel-operation')`).Scan(&unfinished); err != nil || unfinished {
		t.Fatalf("preparing row survived rollback: exists=%v err=%v", unfinished, err)
	}
	var one int
	if err := d.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("pool did not recover after cancellation: one=%d err=%v", one, err)
	}
	if got := d.PoolStats().Pools[0].Acquired; got != 0 {
		t.Fatalf("acquired connections after cancellation = %d, want 0", got)
	}
	c, err := d.LogicalConversation(ctx, "server", "cancel-switch")
	if err != nil || c == nil || c.Switch != nil || c.Epoch != 1 {
		t.Fatalf("conversation consistency after cancellation: c=%+v err=%v", c, err)
	}
	active, ok := c.Active()
	if !ok || active.ID != "cancel-source" {
		t.Fatalf("source segment after cancellation: %+v", c.Segments)
	}
}
