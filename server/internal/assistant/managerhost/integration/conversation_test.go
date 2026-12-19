package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/managerhost"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type conversationHub struct{ *assistant.BusHub }

func (conversationHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Assistant: assistant.Placement{MachineID: "node"}}, nil
}

func (conversationHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (conversationHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceDevicesList:
		return json.RawMessage(`{"devices":[{"id":"node","online":true,"reachable":true}]}`), nil
	case assistant.DeviceAssistantPrepare:
		return json.RawMessage(`{"cwd":"/workspace"}`), nil
	case assistant.DeviceAssistantSend:
		return json.RawMessage(`{"session_id":"new-conversation"}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (conversationHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func TestAssistantConversationAndToolDiscoveryWithoutHostReadiness(t *testing.T) {
	hub := conversationHub{assistant.NewBusHub(assistant.BusOptions{})}
	store := &platformtest.MemStore{}
	peers, fleet := managerhost.New(devices.Options{}, func(err error) { t.Errorf("host construction: %v", err) })
	service := assistant.New(assistant.Options{Hub: hub, Devices: fleet, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	host := peers.NewExtensions(extmgr.Options{Config: &extmgr.Config{}, Dir: t.TempDir(), Devices: fleet}, hub, service)
	if host == nil {
		t.Fatal("host missing")
	}
	service.SetExtensions(host)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/assistant/conversations", strings.NewReader(`{"prompt":"hello"}`))
	response := httptest.NewRecorder()
	service.ServeHTTP(response, request)
	var reply struct {
		Session proto.Session `json:"session"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &reply) != nil || reply.Session.SessionID != "new-conversation" {
		t.Fatalf("start conversation: %d %s", response.Code, response.Body)
	}
	query, err := json.Marshal(assistantwire.MCPToolsQuery{Assistant: true})
	if err != nil {
		t.Fatal(err)
	}
	result, handled, err := service.NodeRequest(ctx, "node", assistantwire.NodeMCPTools, query)
	if !handled || err != nil || ctx.Err() != nil {
		t.Fatalf("tool discovery: handled=%v err=%v context=%v", handled, err, ctx.Err())
	}
	raw, err := json.Marshal(result)
	var catalog assistantwire.MCPToolsReply
	if err != nil || json.Unmarshal(raw, &catalog) != nil || !slices.ContainsFunc(catalog.Tools, func(tool proto.Tool) bool { return tool.Name == "conversation_read" }) {
		t.Fatal("core conversation tools unavailable")
	}
}

type snapshotReadGate struct{}

type snapshotHub struct {
	conversationHub
	delivered chan<- uint64
}

func (h snapshotHub) Hello(ctx context.Context) (assistant.Hello, error) {
	if block, ok := ctx.Value(snapshotReadGate{}).(func()); ok {
		block()
	}
	return h.conversationHub.Hello(ctx)
}

func (h snapshotHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	if h.delivered != nil {
		h.delivered <- snap.Seq
	}
	return assistant.SnapshotResult{}, nil
}

func snapshotService(t testing.TB, delivered chan<- uint64) *assistant.Service {
	t.Helper()
	hub := snapshotHub{conversationHub{assistant.NewBusHub(assistant.BusOptions{})}, delivered}
	store := &platformtest.MemStore{}
	_, fleet := managerhost.New(devices.Options{}, func(err error) { t.Errorf("host construction: %v", err) })
	s := assistant.New(assistant.Options{Hub: hub, Devices: fleet, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	s.Resync(t.Context()) // warm the Fleet cache so the next read is inside snapshot construction
	return s
}

func TestSnapshotBuildDoesNotBlockFleetReconnect(t *testing.T) {
	const publishers = 16
	delivered := make(chan uint64, publishers+1)
	s := snapshotService(t, delivered)
	<-delivered
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	blocked := context.WithValue(ctx, snapshotReadGate{}, sync.OnceFunc(func() {
		close(entered)
		<-release
	}))
	var sends sync.WaitGroup
	sends.Go(func() { s.Resync(blocked) })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not reach the blocked read")
	}
	for range publishers - 1 {
		sends.Go(func() { s.Resync(ctx) })
	}
	reconnected := make(chan struct{})
	go func() {
		s.FleetUp(ctx)
		close(reconnected)
	}()
	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Error("fleet reconnect waited for an unrelated snapshot read")
	}
	select {
	case seq := <-delivered:
		t.Errorf("snapshot %d overtook the blocked build", seq)
	default:
	}
	unblock()
	sends.Wait()
	<-reconnected
	for seq := uint64(2); seq <= publishers+1; seq++ {
		if got := <-delivered; got != seq {
			t.Fatalf("delivered snapshot %d, want %d", got, seq)
		}
	}
}

func BenchmarkFleetReconnectDuringSnapshotBuild(b *testing.B) {
	s := snapshotService(b, nil)
	var reconnect time.Duration
	for b.Loop() {
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		ctx := context.WithValue(b.Context(), snapshotReadGate{}, sync.OnceFunc(func() {
			close(entered)
			<-release
		}))
		go func() {
			s.Resync(ctx)
			close(done)
		}()
		<-entered
		start := time.Now()
		time.AfterFunc(time.Millisecond, func() { close(release) })
		s.FleetUp(b.Context())
		reconnect += time.Since(start)
		<-done
	}
	b.ReportMetric(float64(reconnect.Nanoseconds())/float64(b.N), "reconnect-ns/op")
}
