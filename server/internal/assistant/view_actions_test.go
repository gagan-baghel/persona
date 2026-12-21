//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestViewActionRouteUsesStoredReplyAndPreservesOutbox(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	f := newFakeHub().withMachine()
	conversation := "actions-" + randomHex(8)
	s := newServiceOn(t, f, database)
	at := time.Now().UTC()
	id := "view_" + randomHex(8)
	v := db.AssistantViewRow{ID: id, Conversation: conversation, MachineID: "server", Version: 1, CreatedAt: at, UpdatedAt: at, View: json.RawMessage(`{"fallback":"Choose","sections":[{"items":[{"type":"button","title":"Yes","action":{"id":"yes","reply":"Trusted reply"}}]}]}`)}
	feed := db.FeedRow{ID: "feed_" + id, Conversation: conversation, Kind: "view", Ref: id, At: at}
	if err := database.CreateAssistantView(ctx, v, feed); err != nil {
		t.Fatal(err)
	}
	request := func(body, role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/assistant/conversations/"+conversation+"/views/"+id+"/actions", strings.NewReader(body))
		if role != "" {
			r.Header.Set(RoleHeader, role)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := request(`{"action":"yes","client_msg_id":"client","reply":"forged"}`, ""); w.Code != 400 {
		t.Fatalf("client reply override: %d %s", w.Code, w.Body.String())
	}
	if w := request(`{"action":"yes","client_msg_id":"client"}`, "answer"); w.Code != http.StatusForbidden {
		t.Fatalf("read-only: %d", w.Code)
	}
	body := `{"action":"yes","client_msg_id":"client"}`
	if w := request(body, ""); w.Code != 200 {
		t.Fatalf("submit %d %s", w.Code, w.Body.String())
	}
	a, err := database.AssistantViewAction(ctx, conversation, id)
	if err != nil || a == nil || !strings.HasPrefix(a.Text, "Trusted reply") || a.MessageID == "client" {
		t.Fatalf("%+v %v", a, err)
	}
	if w := request(body, ""); w.Code != 200 {
		t.Fatalf("retry %d %s", w.Code, w.Body.String())
	}
	if w := request(`{"action":"yes","client_msg_id":"other"}`, ""); w.Code != 409 {
		t.Fatalf("second device %d %s", w.Code, w.Body.String())
	}
	list, err := database.AssistantViewActions(ctx, conversation)
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	// Wait for the bounded delivery attempt before closing its test database.
	deadline := time.Now().Add(3 * time.Second)
	for {
		current, err := database.AssistantViewAction(ctx, conversation, id)
		if err != nil {
			t.Fatal(err)
		}
		if current.Error != "" {
			if current.Status != "pending" {
				t.Fatalf("missing source delivery: %+v", current)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("delivery attempt did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The fake has no such live session: delivery must stay pending, never start a new conversation.
	if f.sent() != 0 {
		t.Fatal("missing source conversation received a message")
	}
}

type memViewActionStore struct {
	feedScopeViewsStore
	mu      sync.Mutex
	rows    map[string]*db.AssistantViewActionRow
	settled chan db.AssistantViewActionRow
}

func newMemViewActionStore(rows ...db.AssistantViewActionRow) *memViewActionStore {
	st := &memViewActionStore{
		rows:    map[string]*db.AssistantViewActionRow{},
		settled: make(chan db.AssistantViewActionRow, 16),
	}
	for _, r := range rows {
		cp := r
		if cp.Status == "" {
			cp.Status = "pending"
		}
		st.rows[cp.Conversation+"\x00"+cp.Key] = &cp
	}
	return st
}

func (m *memViewActionStore) AssistantViewAction(_ context.Context, conversation, key string) (*db.AssistantViewActionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[conversation+"\x00"+key]
	if !ok {
		return nil, nil
	}
	cp := *r
	return &cp, nil
}

func (m *memViewActionStore) AssistantViewActions(_ context.Context, conversation string) ([]db.AssistantViewActionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []db.AssistantViewActionRow
	for _, r := range m.rows {
		if r.Conversation == conversation {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (m *memViewActionStore) ClaimAssistantViewDelivery(_ context.Context, conversation, key string, until time.Time) (*db.AssistantViewActionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[conversation+"\x00"+key]
	if !ok || r.Status != "pending" {
		return nil, nil
	}
	now := time.Now().UTC()
	if !r.LeaseUntil.IsZero() && !r.LeaseUntil.Before(now) {
		return nil, nil
	}
	r.LeaseUntil = until.UTC().Truncate(time.Microsecond)
	r.UpdatedAt = now
	cp := *r
	return &cp, nil
}

func (m *memViewActionStore) SettleAssistantViewDelivery(_ context.Context, conversation, key string, lease time.Time, status, reason string) error {
	m.mu.Lock()
	r, ok := m.rows[conversation+"\x00"+key]
	if !ok || r.Status != "pending" || !r.LeaseUntil.Equal(lease) {
		m.mu.Unlock()
		return errors.New("assistant action delivery lease changed")
	}
	r.Status = status
	r.Error = reason
	r.Revision++
	r.LeaseUntil = time.Time{}
	r.UpdatedAt = time.Now().UTC()
	cp := *r
	m.mu.Unlock()
	select {
	case m.settled <- cp:
	default:
	}
	return nil
}

func (m *memViewActionStore) PendingAssistantViewActions(_ context.Context, limit int) ([]db.AssistantViewActionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	var out []db.AssistantViewActionRow
	for _, r := range m.rows {
		if r.Status != "pending" {
			continue
		}
		if !r.LeaseUntil.IsZero() && !r.LeaseUntil.Before(now) {
			continue
		}
		out = append(out, *r)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func TestDeliverViewActionRetriesBusyAndCompacting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantReason string
	}{
		{
			name:       "busy rpc error",
			err:        &rpc.Error{Code: assistantwire.CodeConversationBusy, Message: "conversation is busy"},
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.busy"),
		},
		{
			name:       "wrapped busy rpc error",
			err:        fmt.Errorf("send once: %w", &rpc.Error{Code: assistantwire.CodeConversationBusy, Message: "busy"}),
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.busy"),
		},
		{
			name: "logical switching busy",
			err: &rpc.Error{
				Code:    assistantwire.CodeConversationBusy,
				Message: "switching",
				Data:    json.RawMessage(`{"reason":"` + logicalSwitchingReason + `"}`),
			},
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.switch_pending"),
		},
		{
			name:       "compacting rpc error",
			err:        &rpc.Error{Code: assistantwire.CodeConversationCompacting, Message: "conversation is compacting"},
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.compacting"),
		},
		{
			name:       "wrapped compacting rpc error",
			err:        fmt.Errorf("relay: %w", &rpc.Error{Code: assistantwire.CodeConversationCompacting, Message: "compacting"}),
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.compacting"),
		},
		{
			name:       "undelivered ahead rpc error",
			err:        &rpc.Error{Code: assistantwire.CodeUndeliveredAhead, Message: "older messages waiting"},
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.behind"),
		},
		{
			name:       "adapter busy rpc error",
			err:        &rpc.Error{Code: "adapter_busy", Message: "adapter busy"},
			wantReason: i18n.T(i18n.ZhHans, "assistant-undelivered.busy"),
		},
		{
			name:       "node reconnecting rpc error",
			err:        &rpc.Error{Code: devicewire.CodeNodeReconnecting, Message: "reconnecting"},
			wantReason: i18n.T(i18n.ZhHans, "assistant-view_actions.waiting_machine"),
		},
		{
			name:       "direct apierr offline",
			err:        apierr.ErrOffline,
			wantReason: i18n.T(i18n.ZhHans, "assistant-view_actions.waiting_machine"),
		},
		{
			name:       "bus wrapped offline codedError",
			err:        busError(&rpc.Error{Code: assistantwire.CodeMachineOffline, Message: "offline"}),
			wantReason: i18n.T(i18n.ZhHans, "assistant-view_actions.waiting_machine"),
		},
		{
			name:       "bus wrapped no device codedError",
			err:        busError(&rpc.Error{Code: assistantwire.CodeNoDevice, Message: "no device"}),
			wantReason: i18n.T(i18n.ZhHans, "assistant-view_actions.waiting_machine"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			conv := "main-1"
			key := "view_busy"
			msgID := "view-reply-" + randomHex(8)
			row := db.AssistantViewActionRow{
				Conversation: conv,
				Key:          key,
				Action:       "yes",
				ClientMsgID:  "client-1",
				MessageID:    msgID,
				MachineID:    "server",
				Text:         "Trusted reply",
				Status:       "pending",
				At:           time.Now().UTC(),
			}
			st := newMemViewActionStore(row)
			f := newFakeHub().withMachine()
			f.setSessions("server", proto.Session{SessionID: conv, MachineID: "server", Assistant: true, Status: proto.StatusWorking})

			var mu sync.Mutex
			sendErr := tc.err
			var sentIDs []string
			f.answerNode(DeviceSessionSendOnce, func(_ string, raw json.RawMessage) (any, error) {
				var p map[string]any
				_ = json.Unmarshal(raw, &p)
				mu.Lock()
				id, _ := p["client_msg_id"].(string)
				sentIDs = append(sentIDs, id)
				err := sendErr
				mu.Unlock()
				if err != nil {
					return nil, err
				}
				return map[string]any{}, nil
			})

			s := newServiceOn(t, f, st)
			s.viewsComp().DeliverViewAction(ctx, conv, key)

			got, err := st.AssistantViewAction(ctx, conv, key)
			if err != nil || got == nil {
				t.Fatalf("AssistantViewAction: %+v %v", got, err)
			}
			if got.Status != "pending" {
				t.Fatalf("status after retryable error = %q (error=%q), want pending", got.Status, got.Error)
			}
			if got.Error != tc.wantReason {
				t.Fatalf("waiting reason = %q, want %q", got.Error, tc.wantReason)
			}

			mu.Lock()
			sendErr = nil
			mu.Unlock()

			s.viewsComp().DeliverViewAction(ctx, conv, key)

			got, err = st.AssistantViewAction(ctx, conv, key)
			if err != nil || got == nil {
				t.Fatalf("AssistantViewAction after retry: %+v %v", got, err)
			}
			if got.Status != "sent" || got.Error != "" {
				t.Fatalf("after retry got status=%q error=%q, want sent with empty error", got.Status, got.Error)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(sentIDs) != 2 || sentIDs[0] != msgID || sentIDs[1] != msgID {
				t.Fatalf("sent client_msg_ids = %v, want [%s %s]", sentIDs, msgID, msgID)
			}
		})
	}
}

func TestViewActionLoopWakesOnIdleAndCompactionSettled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		firstErr   error
		stillBusy  proto.Session
		settledSes proto.Session
	}{
		{
			name:       "busy_to_idle",
			firstErr:   &rpc.Error{Code: assistantwire.CodeConversationBusy, Message: "busy"},
			stillBusy:  proto.Session{SessionID: "main-wake", MachineID: "server", Assistant: true, Status: proto.StatusWorking},
			settledSes: proto.Session{SessionID: "main-wake", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		},
		{
			name:     "compacting_to_done",
			firstErr: &rpc.Error{Code: assistantwire.CodeConversationCompacting, Message: "compacting"},
			stillBusy: proto.Session{
				SessionID:  "main-wake",
				MachineID:  "server",
				Assistant:  true,
				Status:     proto.StatusIdle,
				Compaction: &proto.Compaction{State: proto.CompactionRunning},
			},
			settledSes: proto.Session{
				SessionID:  "main-wake",
				MachineID:  "server",
				Assistant:  true,
				Status:     proto.StatusIdle,
				Compaction: &proto.Compaction{State: proto.CompactionDone},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tick, _ := views.ViewActionWaits()
			oldTick := *tick
			*tick = time.Hour
			t.Cleanup(func() { *tick = oldTick })

			conv := "main-wake"
			key := "view_wake"
			st := newMemViewActionStore(db.AssistantViewActionRow{
				Conversation: conv,
				Key:          key,
				Action:       "go",
				ClientMsgID:  "client-wake",
				MessageID:    "view-reply-wake",
				MachineID:    "server",
				Text:         "Proceed",
				Status:       "pending",
				At:           time.Now().UTC(),
			})
			f := newFakeHub().withMachine()
			f.setSessions("server", tc.stillBusy)

			var mu sync.Mutex
			sendErr := tc.firstErr
			calls := 0
			f.answerNode(DeviceSessionSendOnce, func(_ string, _ json.RawMessage) (any, error) {
				mu.Lock()
				calls++
				err := sendErr
				mu.Unlock()
				if err != nil {
					return nil, err
				}
				return map[string]any{}, nil
			})

			s := newServiceOn(t, f, st)
			loopCtx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.viewsComp().ViewActionLoop(loopCtx)
			}()
			t.Cleanup(func() {
				cancel()
				<-done
			})

			// Wait for initial pass to observe busy/compacting and settle as pending.
			select {
			case first := <-st.settled:
				if first.Status != "pending" {
					t.Fatalf("initial status = %q, want pending", first.Status)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for initial viewActionLoop pass")
			}

			// Reporting the conversation as still busy/compacting must not wake the loop.
			s.SessionsChanged(context.Background(), DeviceSessions{MachineID: "server", Sessions: []proto.Session{tc.stillBusy}})

			// Conversation settles and node accepts the message: SessionsChanged wakes ViewActionLoop immediately.
			mu.Lock()
			sendErr = nil
			mu.Unlock()
			f.setSessions("server", tc.settledSes)
			s.SessionsChanged(context.Background(), DeviceSessions{MachineID: "server", Sessions: []proto.Session{tc.settledSes}})

			select {
			case second := <-st.settled:
				if second.Status != "sent" || second.Error != "" {
					t.Fatalf("settled status = %q error = %q, want sent with empty error", second.Status, second.Error)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for viewActionLoop wake-on-idle retry")
			}

			mu.Lock()
			gotCalls := calls
			mu.Unlock()
			if gotCalls != 2 {
				t.Fatalf("sendOnce calls = %d, want 2", gotCalls)
			}
		})
	}
}

func TestDeliverViewActionTerminalFailuresAndGiveUp(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"permission denied", &rpc.Error{Code: "permission_denied", Message: "forbidden"}},
		{"session not found", &rpc.Error{Code: codeSessionNotFound, Message: "session not found"}},
		{"bad request", &rpc.Error{Code: CodeBadRequest, Message: "invalid params"}},
		{"uncoded uncertain error", errors.New("delivery interrupted")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			conv := "main-fail"
			key := "view_fail"
			st := newMemViewActionStore(db.AssistantViewActionRow{
				Conversation: conv,
				Key:          key,
				Action:       "yes",
				ClientMsgID:  "client-fail",
				MessageID:    "view-reply-fail",
				MachineID:    "server",
				Text:         "Trusted reply",
				Status:       "pending",
				At:           time.Now().UTC(),
			})
			f := newFakeHub().withMachine()
			f.setSessions("server", proto.Session{SessionID: conv, MachineID: "server", Assistant: true, Status: proto.StatusIdle})

			calls := 0
			f.answerNode(DeviceSessionSendOnce, func(_ string, _ json.RawMessage) (any, error) {
				calls++
				return nil, tc.err
			})

			s := newServiceOn(t, f, st)
			s.viewsComp().DeliverViewAction(ctx, conv, key)
			s.viewsComp().DeliverViewAction(ctx, conv, key)

			got, err := st.AssistantViewAction(ctx, conv, key)
			if err != nil || got == nil {
				t.Fatalf("AssistantViewAction: %+v %v", got, err)
			}
			if got.Status != "failed" || !strings.Contains(got.Error, tc.err.Error()) {
				t.Fatalf("got status=%q error=%q, want failed containing %q", got.Status, got.Error, tc.err.Error())
			}
			if calls != 1 {
				t.Fatalf("sendOnce calls = %d, want 1", calls)
			}
		})
	}

	t.Run("give up after retry TTL expires on busy", func(t *testing.T) {
		ctx := context.Background()
		_, giveUp := views.ViewActionWaits()
		conv := "main-expired"
		key := "view_expired"
		st := newMemViewActionStore(db.AssistantViewActionRow{
			Conversation: conv,
			Key:          key,
			Action:       "yes",
			ClientMsgID:  "client-exp",
			MessageID:    "view-reply-exp",
			MachineID:    "server",
			Text:         "Trusted reply",
			Status:       "pending",
			At:           time.Now().UTC().Add(-*giveUp - time.Minute),
		})
		f := newFakeHub().withMachine()
		f.setSessions("server", proto.Session{SessionID: conv, MachineID: "server", Assistant: true, Status: proto.StatusWorking})
		f.answerNode(DeviceSessionSendOnce, func(_ string, _ json.RawMessage) (any, error) {
			return nil, &rpc.Error{Code: assistantwire.CodeConversationBusy, Message: "still busy"}
		})

		s := newServiceOn(t, f, st)
		s.viewsComp().DeliverViewAction(ctx, conv, key)

		got, err := st.AssistantViewAction(ctx, conv, key)
		if err != nil || got == nil {
			t.Fatalf("AssistantViewAction: %+v %v", got, err)
		}
		if got.Status != "failed" || !strings.Contains(got.Error, "still busy") {
			t.Fatalf("expired busy got status=%q error=%q, want failed", got.Status, got.Error)
		}
	})

	t.Run("give up after retry TTL expires when session offline", func(t *testing.T) {
		ctx := context.Background()
		_, giveUp := views.ViewActionWaits()
		conv := "main-expired-offline"
		key := "view_expired_offline"
		st := newMemViewActionStore(db.AssistantViewActionRow{
			Conversation: conv,
			Key:          key,
			Action:       "yes",
			ClientMsgID:  "client-exp-off",
			MessageID:    "view-reply-exp-off",
			MachineID:    "server",
			Text:         "Trusted reply",
			Status:       "pending",
			At:           time.Now().UTC().Add(-*giveUp - time.Minute),
		})
		f := newFakeHub().withMachine()
		s := newServiceOn(t, f, st)
		s.viewsComp().DeliverViewAction(ctx, conv, key)

		got, err := st.AssistantViewAction(ctx, conv, key)
		if err != nil || got == nil {
			t.Fatalf("AssistantViewAction: %+v %v", got, err)
		}
		if got.Status != "failed" {
			t.Fatalf("expired offline got status=%q error=%q, want failed", got.Status, got.Error)
		}
	})
}

type viewSendHub struct {
	Hub       Hub
	lock      sync.Mutex
	sendError error
	sent      []map[string]any
}

func (h *viewSendHub) deviceCall(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
	if p.Method != DeviceSessionSendOnce {
		return h.Hub.DeviceCall(ctx, p)
	}
	h.lock.Lock()
	defer h.lock.Unlock()
	var params map[string]any
	_ = json.Unmarshal(p.Params, &params)
	h.sent = append(h.sent, params)
	return json.RawMessage(`{}`), h.sendError
}

func TestViewOutboxDeliveryAndSafeRetry(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	for _, tc := range []struct {
		name       string
		firstError error
		retry      bool
		want       string
		calls      int
	}{
		{"success", nil, false, "sent", 1},
		{"offline", apierr.ErrOffline, true, "sent", 2},
		{"uncertain", errors.New("delivery interrupted"), true, "failed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conversation := "outbox-" + randomHex(8)
			id := "view_" + randomHex(8)
			at := time.Now().UTC()
			f := newFakeHub().withMachine()
			f.setSessions("server", proto.Session{SessionID: conversation, Assistant: true})
			hub := &viewSendHub{Hub: f, sendError: tc.firstError}
			s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: hub.deviceCall}, Store: func() Store { return database }, Logf: testLogf(t)}))
			v := db.AssistantViewRow{ID: id, Conversation: conversation, MachineID: "server", Version: 1, View: json.RawMessage(`{"fallback":"Example","sections":[]}`), CreatedAt: at, UpdatedAt: at}
			feed := db.FeedRow{ID: "feed_" + id, Conversation: conversation, Kind: "view", Ref: id, At: at}
			if err := database.CreateAssistantView(ctx, v, feed); err != nil {
				t.Fatal(err)
			}
			a := db.AssistantViewActionRow{Conversation: conversation, Key: id, Action: "yes", ClientMsgID: "client", MessageID: "message-" + randomHex(8), MachineID: "server", Text: "Trusted reply", At: at}
			if _, _, err := database.BeginAssistantViewAction(ctx, a, 1); err != nil {
				t.Fatal(err)
			}
			s.viewsComp().DeliverViewAction(ctx, conversation, id)
			if tc.retry {
				hub.lock.Lock()
				hub.sendError = nil
				hub.lock.Unlock()
				s.viewsComp().DeliverViewAction(ctx, conversation, id)
			}
			s.viewsComp().DeliverViewAction(ctx, conversation, id)
			got, err := database.AssistantViewAction(ctx, conversation, id)
			if err != nil || got.Status != tc.want {
				t.Fatalf("%+v %v", got, err)
			}
			hub.lock.Lock()
			defer hub.lock.Unlock()
			if len(hub.sent) != tc.calls {
				t.Fatalf("delivery attempts: %d", len(hub.sent))
			}
			for _, params := range hub.sent {
				if params["client_msg_id"] != a.MessageID || params["session_id"] != conversation || params["text"] != a.Text || params["resume_only"] != true {
					t.Fatalf("send params %+v", params)
				}
			}
		})
	}
}
