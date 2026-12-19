package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s *instrumentedLaterStore) PromoteRelayLater(_ context.Context, conversation string, ids []int64, expected int64, raw json.RawMessage) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSettle != nil {
		return 0, false, s.failSettle
	}
	if s.revs[testRelaySettingKey] != expected {
		return 0, false, nil
	}
	for _, id := range ids {
		if row, ok := s.items[id]; !ok || row.ConversationID != conversation {
			return 0, false, nil
		}
	}
	for _, id := range ids {
		delete(s.items, id)
	}
	s.revs[testRelaySettingKey]++
	s.settings[testRelaySettingKey] = append([]byte(nil), raw...)
	return s.revs[testRelaySettingKey], true, nil
}

func deliverRequest(s *assistant.Service, id, role string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+id+"/relays/deliver", nil)
	req.Header.Set(assistant.RoleHeader, role)
	out := httptest.NewRecorder()
	s.ServeHTTP(out, req)
	return out
}

func TestDeliverKeptRelaysBusyAndRepeated(t *testing.T) {
	st := newInstrumentedLaterStore()
	svc, hub := newTestService(st, proto.Session{SessionID: "receiver", MachineID: "server", Assistant: true, Status: proto.StatusWorking, Title: "Receiver"})
	for _, text := range []string{"first quiet note", "second quiet note"} {
		if res := postQuiet(svc, "receiver", `{"text":"`+text+`"}`); res.Code != http.StatusAccepted {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	var wg sync.WaitGroup
	counts := make(chan int, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := deliverRequest(svc, "receiver", "full")
			if res.Code != http.StatusOK {
				t.Errorf("deliver: %d %s", res.Code, res.Body.String())
				return
			}
			var out assistantwire.RelaysDeliverReply
			if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
				t.Error(err)
			}
			counts <- out.QueuedCount
		}()
	}
	wg.Wait()
	close(counts)
	total := 0
	for n := range counts {
		total += n
	}
	if total != 2 {
		t.Fatalf("promoted %d, want 2", total)
	}
	if len(st.itemsForConv("receiver")) != 0 {
		t.Fatal("quiet rows retained")
	}
	var state struct {
		Queue map[string][]struct{ Text string } `json:"queue"`
	}
	if _, err := st.Setting(context.Background(), testRelaySettingKey, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Queue["receiver"]) != 1 || !strings.Contains(state.Queue["receiver"][0].Text, "first quiet note") || !strings.Contains(state.Queue["receiver"][0].Text, "second quiet note") {
		t.Fatalf("queue: %+v", state)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.sent["receiver"]) != 0 {
		t.Fatal("interrupted busy receiver")
	}
}

func TestDeliverKeptRelaysFailureKeepsMessages(t *testing.T) {
	st := newInstrumentedLaterStore()
	svc, _ := newTestService(st, proto.Session{SessionID: "receiver", MachineID: "server", Assistant: true, Status: proto.StatusWorking})
	if res := postQuiet(svc, "receiver", `{"text":"keep me"}`); res.Code != http.StatusAccepted {
		t.Fatal(res.Code, res.Body.String())
	}
	st.mu.Lock()
	st.failSettle = errors.New("injected transaction failure")
	st.mu.Unlock()
	if res := deliverRequest(svc, "receiver", "full"); res.Code < 400 {
		t.Fatal("transaction failure accepted")
	}
	if len(st.itemsForConv("receiver")) != 1 {
		t.Fatal("message lost")
	}
	st.mu.Lock()
	st.failSettle = nil
	st.mu.Unlock()
	if res := deliverRequest(svc, "receiver", "full"); res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
}

func TestDeliverKeptRelaysAuthorization(t *testing.T) {
	svc, _ := newTestService(newInstrumentedLaterStore())
	for _, role := range []string{"readonly", "answer", "extension", "scoped"} {
		if res := deliverRequest(svc, "receiver", role); res.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", role, res.Code, res.Body.String())
		}
	}
	if res := deliverRequest(svc, "missing", "full"); res.Code != http.StatusNotFound {
		t.Fatal(res.Code, res.Body.String())
	}
}

func TestDeliverKeptRelaysCancelsDeadlineAndSurvivesRestart(t *testing.T) {
	svc, _, st := newDeadlineService(t, deadlineIdleSession("sender"), deadlineWorkingSession("receiver"))
	deadlineToolSend(t, svc, "sender", `{"id":"receiver","text":"deferred payload","wake_by":"1h"}`)
	if len(deadlineFanoutWaits(t, st)) != 1 {
		t.Fatal("missing deadline")
	}
	if res := deliverRequest(svc, "receiver", "full"); res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
	if len(deadlineFanoutWaits(t, st)) != 0 {
		t.Fatal("deadline was not cancelled")
	}
	restarted, hub := newTestService(st, deadlineIdleSession("sender"), deadlineIdleSession("receiver"))
	// An empty repeated owner request also retries the already-durable queue after a restart.
	if res := deliverRequest(restarted, "receiver", "full"); res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
	waitUntilDeadline(t, 5*time.Second, func() bool { return hubSentContains(hub, "receiver", "deferred payload") }, "promoted payload after restart")
	if hubMarkerSendCount(hub, "receiver", "deferred payload") != 1 {
		t.Fatal("duplicate resumed delivery")
	}
}

func TestDeliverKeptRelaysWakesIdle(t *testing.T) {
	st := newInstrumentedLaterStore()
	svc, hub := newTestService(st, proto.Session{SessionID: "receiver", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	if res := postQuiet(svc, "receiver", `{"text":"deliver this note"}`); res.Code != http.StatusAccepted {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := deliverRequest(svc, "receiver", "full"); res.Code != http.StatusOK {
		t.Fatal(res.Code, res.Body.String())
	}
	waitUntilDeadline(t, 5*time.Second, func() bool { return hubSentContains(hub, "receiver", "deliver this note") }, "idle receiver woken")
	if n := hubMarkerSendCount(hub, "receiver", "deliver this note"); n != 1 {
		t.Fatalf("sent %d times", n)
	}
}

func TestDeliverKeptRelaysReservedCarry(t *testing.T) {
	st := newInstrumentedLaterStore()
	svc, _ := newTestService(st, deadlineWorkingSession("receiver"))
	if res := postQuiet(svc, "receiver", `{"text":"already reserved"}`); res.Code != http.StatusAccepted {
		t.Fatal(res.Code, res.Body.String())
	}
	rows := st.itemsForConv("receiver")
	payload, err := json.Marshal(map[string]any{"at": time.Now(), "text": "reserved", "items": []json.RawMessage{rows[0].Payload}})
	if err != nil {
		t.Fatal(err)
	}
	row := db.RelayLaterSendRow{CarryKey: `["receiver","owner-id"]`, ConversationID: "receiver", ReservedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), Payload: payload}
	if err := st.PutRelayLaterSend(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	// A rebuilt manager sees a durable reservation even though the old in-flight marker is gone.
	restarted, _ := newTestService(st, deadlineWorkingSession("receiver"))
	if res := deliverRequest(restarted, "receiver", "full"); res.Code != http.StatusConflict {
		t.Fatal(res.Code, res.Body.String())
	}
	if len(st.itemsForConv("receiver")) != 1 {
		t.Fatal("reserved message moved")
	}
}
