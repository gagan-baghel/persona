package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// sendHub counts physical inbox.reply app calls and blocks the first call so
// concurrent requests overlap inside the per-item send mutex.
type sendHub struct {
	config   assistantwire.InboxConfig
	calls    atomic.Int32
	entered  chan struct{}
	release  chan struct{}
	blockOne sync.Once
}

func (h *sendHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Locale: "en", Assistant: assistantwire.Placement{MachineID: "mac"}}, nil
}
func (h *sendHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *sendHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *sendHub) AppCall(_ context.Context, call assistant.AppCall) (json.RawMessage, error) {
	if call.Method == assistantwire.InboxConfigMethod {
		return json.Marshal(h.config)
	}
	if call.Method == assistantwire.InboxReply {
		n := h.calls.Add(1)
		if n == 1 && h.entered != nil {
			h.blockOne.Do(func() { close(h.entered) })
			<-h.release
		}
		return json.Marshal(assistantwire.InboxSent{MessageRef: "msg-1"})
	}
	return json.RawMessage(`{}`), nil
}
func (h *sendHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (h *sendHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *sendHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (h *sendHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *sendHub) Tell(string, any) error                                   { return nil }

type sendMemStore struct {
	platformtest.MemStore
	mu   sync.Mutex
	rows map[string][]byte
}

func newSendMemStore() *sendMemStore { return &sendMemStore{rows: map[string][]byte{}} }
func (s *sendMemStore) PutInboxItem(_ context.Context, id string, data []byte, _ time.Time, _ *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[id] = append([]byte(nil), data...)
	return nil
}
func (s *sendMemStore) InboxItems(_ context.Context, _ time.Time, each func([]byte) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, raw := range s.rows {
		if err := each(append([]byte(nil), raw...)); err != nil {
			return err
		}
	}
	return nil
}
func (s *sendMemStore) StoredInboxSources(context.Context) ([]string, error) { return nil, nil }
func (s *sendMemStore) StoredInboxSourceLabels(context.Context) ([]db.InboxSourceLabel, error) {
	return nil, nil
}
func (s *sendMemStore) DeleteInboxSource(context.Context, string, []string) ([]string, error) {
	return nil, nil
}
func (s *sendMemStore) DoneInboxItems(context.Context, db.InboxDoneQuery) ([]db.InboxRow, error) {
	return nil, nil
}
func (s *sendMemStore) DoneInboxDays(context.Context, string, bool) ([]db.InboxDay, error) {
	return nil, nil
}
func (s *sendMemStore) DoneInboxItemsByID(context.Context, []string) ([][]byte, error) {
	return nil, nil
}
func (s *sendMemStore) PurgeInboxItems(context.Context, time.Time) (int64, error) { return 0, nil }

func seedSendItem(t *testing.T, st *sendMemStore, it *assistant.InboxItem) {
	t.Helper()
	raw, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutInboxItem(context.Background(), it.ID, raw, it.UpdatedAt, nil); err != nil {
		t.Fatal(err)
	}
}

func postReply(t *testing.T, s *assistant.Service, id, clientID string) int {
	t.Helper()
	body := `{"text":"please reply","client_id":"` + clientID + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+id+"/reply", strings.NewReader(body))
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code
}

// TestConcurrentDuplicateSendGoesOutOnce drives two same-client replies through the
// real HTTP route with the physical send blocked inside the per-item mutex. The
// second request waits, then is recognized as the repeat and never calls the source.
func TestConcurrentDuplicateSendGoesOutOnce(t *testing.T) {
	hub := &sendHub{entered: make(chan struct{}), release: make(chan struct{})}
	st := newSendMemStore()
	at := time.Now().UTC()
	seedSendItem(t, st, &assistant.InboxItem{
		ID: "send1", Source: "example", Kind: assistant.KindDM, Title: "Example thread",
		Account: "acc", UpdatedAt: at, Last: "m1", Tier: assistant.TierAction,
		Connector: &assistant.InboxConnector{Thread: "thread-1", CanReply: true},
	})
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Logf: func(string, ...any) {}})

	codes := make(chan int, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes <- postReply(t, s, "send1", "same-client")
		}()
	}
	close(start)
	select {
	case <-hub.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first send did not enter the source call")
	}
	// Releasing the first send lets both paths finish. Whether the second request
	// queued on the per-item mutex or arrived after the first reply was filed, the
	// same-client repeat fence must suppress its physical call; no fixed sleep is
	// needed because the mutex and repeat check make the outcome deterministic.
	close(hub.release)
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != http.StatusOK {
			t.Fatalf("reply status=%d want 200", code)
		}
	}
	if got := hub.calls.Load(); got != 1 {
		t.Fatalf("physical inbox.reply calls=%d, want exactly 1", got)
	}
}
