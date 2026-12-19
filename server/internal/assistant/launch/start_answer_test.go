package launch_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

const startAnswerSessionID = "sess-new"

// startAnswerHub is a fake hub that waits for release to close before handing received snapshots to the test and replying to manager.snapshot.
type startAnswerHub struct {
	release         <-chan struct{}
	testDone        <-chan struct{}
	snapshotStarted chan struct{}
	firstSnapshot   sync.Once
	snapshots       chan assistant.Snapshot
}

func (*startAnswerHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Assistant: assistant.Placement{MachineID: "host-a"}}, nil
}

func (*startAnswerHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceDevicesList:
		return json.RawMessage(`{"devices":[{"id":"host-a","name":"Host A","online":true,"reachable":true}]}`), nil
	case assistant.DeviceAssistantPrepare:
		return json.RawMessage(`{"cwd":"/home/me/.persona/assistant"}`), nil
	case assistant.DeviceAssistantSend:
		return json.RawMessage(`{"session_id":"` + startAnswerSessionID + `"}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (*startAnswerHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*startAnswerHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*startAnswerHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*startAnswerHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*startAnswerHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*startAnswerHub) Tell(string, any) error                                   { return nil }

func (h *startAnswerHub) Snapshot(_ context.Context, snapshot assistant.Snapshot) (assistant.SnapshotResult, error) {
	h.firstSnapshot.Do(func() { close(h.snapshotStarted) })
	<-h.release
	select {
	case h.snapshots <- snapshot:
	case <-h.testDone:
	}
	return assistant.SnapshotResult{}, nil
}

// This regression test for #23537 verifies that a new conversation responds without waiting for the hub to acknowledge its snapshot.
// The snapshot is still sent with the session's origin.
func TestNewConversationAnswersBeforeTheHubAcknowledgesTheSnapshot(t *testing.T) {
	const timeout = 5 * time.Second
	release := make(chan struct{})
	releaseSnapshot := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseSnapshot)
	hub := &startAnswerHub{
		release:         release,
		testDone:        t.Context().Done(),
		snapshotStarted: make(chan struct{}),
		snapshots:       make(chan assistant.Snapshot),
	}
	store := &platformtest.MemStore{}
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/assistant/conversations", strings.NewReader(`{"prompt":"hello"}`))
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		service.ServeHTTP(response, request)
		answered <- response
	}()

	var response *httptest.ResponseRecorder
	select {
	case response = <-answered:
	case <-time.After(timeout):
		t.Fatal("new conversation did not answer while the snapshot acknowledgment was blocked")
	}
	if response.Code != http.StatusOK {
		t.Fatalf("new conversation returned %d, want 200: %s", response.Code, response.Body)
	}
	var result struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode new conversation response: %v", err)
	}
	if got := result.Session.SessionID; got != startAnswerSessionID {
		t.Fatalf("new conversation session ID = %q, want %q", got, startAnswerSessionID)
	}

	deadline := time.After(timeout)
	select {
	case <-hub.snapshotStarted:
	case <-deadline:
		t.Fatal("no snapshot reached the hub after the new conversation answered")
	}
	releaseSnapshot()
	for {
		select {
		case snapshot := <-hub.snapshots:
			for _, session := range snapshot.Sessions {
				if session.SessionID == startAnswerSessionID && session.Origin == assistant.OriginUser {
					return
				}
			}
		case <-deadline:
			t.Fatalf("hub did not receive a snapshot with session %q and origin %q", startAnswerSessionID, assistant.OriginUser)
		}
	}
}
