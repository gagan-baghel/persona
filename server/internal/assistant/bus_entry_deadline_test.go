package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// slowBusDevices is a node that keeps a session.send until released (or its ctx ends).
type slowBusDevices struct {
	*resourceDevs
	entered chan struct{}
	release chan struct{}
}

func (d *slowBusDevices) Request(ctx context.Context, method string, _ json.RawMessage) (any, bool, error) {
	if method != devicewire.MethodCall {
		return nil, false, nil
	}
	select {
	case d.entered <- struct{}{}:
	default:
	}
	select {
	case <-d.release:
		return json.RawMessage(`{}`), true, nil
	case <-ctx.Done():
		return nil, true, ctx.Err()
	}
}

// entryDeadlineHub is a service on a database of its own (a migrated copy) whose foreground pool has one connection,
// behind a bus whose node is slowBusDevices.
func entryDeadlineHub(t *testing.T) (*Service, *BusHub, *slowBusDevices, *db.DB) {
	t.Helper()
	database, err := db.Open(context.Background(), newMigratedDatabase(t, db.ManagerSet), db.ManagerSet, db.WithPoolRole(db.PoolForeground),
		db.WithMaxConns(1), db.WithRolePool(db.PoolBackground, 2), db.WithRolePool(db.PoolControl, 1), db.WithLogf(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	s, _, d := admissionHubOn(t, database)
	devices := &slowBusDevices{resourceDevs: d, entered: make(chan struct{}, 1), release: make(chan struct{})}
	b := NewBusHub(BusOptions{Devices: devices})
	b.svc = s
	close(b.helloed)
	return s, b, devices, database
}

func sendCall(t *testing.T, timeoutMS int64) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(devicewire.NodeCall{MachineID: "busy", Method: "session.send", Params: json.RawMessage(`{"session_id":"work-0000-0001","text":"hi"}`), TimeoutMS: timeoutMS})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// #18578: a devices.call with timeout_ms answers in about that time even when the database its tombstone check
// reads cannot hand out a connection (the foreground pool full), with CodeDeadline, instead of holding the caller for
// the pool's whole wait.
func TestBusCallTimeoutBoundsTheChecksBeforeTheNode(t *testing.T) {
	_, b, devices, database := entryDeadlineHub(t)
	held, release := make(chan struct{}), make(chan struct{})
	holding := make(chan error, 1)
	go func() {
		holding <- database.Transaction(context.Background(), func(pgx.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer func() { close(release); <-holding }()
	start := time.Now()
	_, err := b.request(context.Background(), devicewire.MethodCall, sendCall(t, 200))
	took := time.Since(start)
	if took > time.Second {
		t.Fatalf("a call with timeout_ms=200 answered after %s (err %v)", took, err)
	}
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != devicewire.CodeDeadline {
		t.Fatalf("err = %v, want %s", err, devicewire.CodeDeadline)
	}
	select {
	case <-devices.entered:
		t.Fatal("the call reached the node after its checks ran out of time")
	default:
	}
}

// #18578: while a conversation write is out on a slow node, conversationWrites is not held (a deletion's Lock, and the
// writes queued behind it, do not wait on the node), and deleting that very conversation answers conversation_busy
// instead of deleting under the write.
func TestBusCallHoldsNoWriteLockAcrossTheNodeCall(t *testing.T) {
	shorten(t, &conversationDeleteDrain, 50*time.Millisecond, 2*time.Second) // the check after it answers busy, not its length
	s, b, devices, _ := entryDeadlineHub(t)
	done := make(chan error, 1)
	go func() {
		_, err := b.request(context.Background(), devicewire.MethodCall, sendCall(t, 0))
		done <- err
	}()
	select {
	case <-devices.entered:
	case err := <-done:
		t.Fatalf("the send never reached the node: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the send never reached the node")
	}
	if !s.conversationWrites.TryLock() {
		close(devices.release)
		<-done
		t.Fatal("conversationWrites is held across the node call: a deletion would wait on the node")
	}
	s.conversationWrites.Unlock()
	start := time.Now()
	err := s.deleteConversation(context.Background(), "busy", "work-0000-0001")
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "conversation_busy" {
		t.Fatalf("deleting a conversation with a write out = %v, want conversation_busy", err)
	}
	if took := time.Since(start); took > conversationDeleteDrain+3*time.Second {
		t.Fatalf("the deletion waited %s", took)
	}
	close(devices.release)
	if err := <-done; err != nil {
		t.Fatalf("send: %v", err)
	}
	if s.conversationsOut.busy("work-0000-0001") {
		t.Fatal("the write is still counted after it came back")
	}
}
