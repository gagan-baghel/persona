package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

type workAnswerDeliveryHub struct {
	Hub     Hub
	mu      sync.Mutex
	owners  []bool
	ids     []string
	failure error
}

func (h *workAnswerDeliveryHub) deviceCall(ctx context.Context, call DeviceCall) (json.RawMessage, error) {
	if call.Method == DeviceSessionSend {
		var p struct {
			ID string `json:"client_msg_id"`
		}
		_ = json.Unmarshal(call.Params, &p)
		h.mu.Lock()
		h.owners = append(h.owners, devicewire.IsOwnerAnswer(ctx))
		h.ids = append(h.ids, p.ID)
		err := h.failure
		h.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return h.Hub.DeviceCall(ctx, call)
}

func workAnswerDeliveryFixture(t *testing.T) (*fleetTest, *workAnswerDeliveryHub, proto.Interaction) {
	t.Helper()
	ft := newFleetTest(t)
	h := &workAnswerDeliveryHub{Hub: ft.f}
	ft.s.hub = &hubOver{Hub: ft.f, deviceCall: h.deviceCall}
	ft.s.devs = &devicesOver{Devices: ft.d, callNode: func(ctx context.Context, machine, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == DeviceSessionSend {
			return h.deviceCall(ctx, DeviceCall{Device: machine, Method: method, Params: raw})
		}
		return ft.d.CallNode(ctx, machine, method, raw)
	}}
	now := time.Now().UTC()
	row := proto.Session{SessionID: "s1", Agent: "claude", Status: proto.StatusIdle, UpdatedAt: now,
		Capabilities: &proto.SessionCapabilities{Send: true, Read: true}}
	ft.d.setSessions("mac", []proto.Session{row})
	ft.f.setSessions("mac", row)
	w := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, TurnAt: now, Questions: []proto.Question{{Question: "Which color?", Options: []proto.QuestionOption{{Label: "Blue"}, {Label: "Green"}}}}}
	ix := workCard("mac", row, w, "work_delivery")
	w.InteractionID = wireids.InteractionID(ix.ID)
	ft.s.work.mu.Lock()
	ft.s.work.init()
	ft.s.work.loaded = true
	ft.s.work.entries[[2]string{"mac", "s1"}] = &db.SessionWork{MachineID: "mac", SessionID: "s1", TurnAt: now, InteractionID: ix.ID, Work: w}
	ft.s.work.cards[ix.ID] = ix
	ft.s.work.mu.Unlock()
	ft.s.askOnPhone([]proto.Interaction{ix})
	ft.waitPending(1)
	t.Cleanup(func() { ft.s.askOnPhone(nil); ft.s.waitWorkEvents(); ft.s.fleet.resolvedRuns.Wait() })
	return ft, h, ix
}

func resolveWorkAnswerBus(t *testing.T, ft *fleetTest, ix proto.Interaction, owner bool, answer string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"answers": map[string]string{"Which color?": answer}, "owner_input": true, "owner_answer": true})
	res, err := serveHTTP(context.Background(), ft.s.fleetHandler(http.NotFoundHandler()), assistantwire.HTTPRequest{
		Method: http.MethodPost, Path: "/api/v1/interactions/" + ix.ID + "/resolve", OwnerAnswer: owner,
		Header: http.Header{"Owner-Answer": {"true"}}, Body: body}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Status
}

func TestWorkAnswerDeliveryPreservesVerifiedOwner(t *testing.T) {
	for _, owner := range []bool{true, false} {
		for _, answer := range []string{"Blue", "Use the neutral shade instead"} {
			t.Run(answer+map[bool]string{true: " owner", false: " untrusted"}[owner], func(t *testing.T) {
				ft, h, ix := workAnswerDeliveryFixture(t)
				if code := resolveWorkAnswerBus(t, ft, ix, owner, answer); code != http.StatusOK {
					t.Fatalf("status %d", code)
				}
				h.mu.Lock()
				defer h.mu.Unlock()
				if len(h.owners) != 1 || h.owners[0] != owner {
					t.Fatalf("delivery at HTTP completion: owners=%v want [%t]", h.owners, owner)
				}
				if len(h.ids) != 1 || !strings.Contains(h.ids[0], ix.ID) {
					t.Fatalf("missing stable answer identity: %v", h.ids)
				}
			})
		}
	}
}

func TestWorkAnswerDeliveryFailureKeepsOriginalCard(t *testing.T) {
	for _, code := range []string{"peer_held", "peer_unconfirmed", "input_draft"} {
		t.Run(code, func(t *testing.T) {
			ft, h, ix := workAnswerDeliveryFixture(t)
			h.failure = &rpc.Error{Code: code, Message: "answer not delivered", Data: json.RawMessage(`{"delivered":"unknown"}`)}
			if status := resolveWorkAnswerBus(t, ft, ix, true, "Blue"); status < 400 {
				t.Fatalf("failure acknowledged: %d", status)
			}
			if _, ok := ft.s.pendingIx(ix.ID); !ok {
				t.Fatal("original card no longer pending")
			}
			if cards := ft.s.workCards(); len(cards) != 1 || cards[0].ID != ix.ID {
				t.Fatalf("card identity changed: %+v", cards)
			}
			status, _, _ := ft.st.InteractionOutcome(context.Background(), ix.ID)
			if status != "pending" {
				t.Fatalf("failed answer recorded as %q", status)
			}
			ft.s.deliverAnswers()
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.owners) != 1 {
				t.Fatalf("uncertain answer resent: %v", h.owners)
			}
		})
	}
}

func TestWorkAnswerDeliveryStorageFailureRetriesSameMessage(t *testing.T) {
	for _, answer := range []string{"Blue", "Green"} {
		t.Run(answer, func(t *testing.T) {
			ft, h, ix := workAnswerDeliveryFixture(t)
			faults := &questionFaults{failFinish: true}
			store := faults.store(ft.st)
			ft.s.setStore(func() Store { return store })
			if code := resolveWorkAnswerBus(t, ft, ix, true, "Blue"); code < 400 {
				t.Fatalf("unsaved outcome acknowledged: %d", code)
			}
			if cards := ft.s.workCards(); len(cards) != 1 || cards[0].ID != ix.ID {
				t.Fatalf("unsaved outcome lost card: %+v", cards)
			}
			faults.mu.Lock()
			faults.failFinish = false
			faults.mu.Unlock()
			if code := resolveWorkAnswerBus(t, ft, ix, true, answer); code != http.StatusOK {
				t.Fatalf("retry: %d", code)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.ids) != 2 || h.ids[0] == "" || (h.ids[0] == h.ids[1]) != (answer == "Blue") {
				t.Fatalf("delivery identity does not bind the answer: %v", h.ids)
			}
		})
	}
}

func TestWorkAnswerDeliveryFailureNotifiesSupervisor(t *testing.T) {
	ft, h, ix := workAnswerDeliveryFixture(t)
	setSettings(t, ft.s, func(v *Settings) { v.Main = "supervisor"; v.MachineID = "mac" })
	h.failure = &rpc.Error{Code: "peer_held", Message: "held for approval", Data: json.RawMessage(`{"delivered":"unknown"}`)}
	if code := resolveWorkAnswerBus(t, ft, ix, true, "Blue"); code < 400 {
		t.Fatalf("held answer acknowledged: %d", code)
	}
	ft.s.relays.mu.Lock()
	defer ft.s.relays.mu.Unlock()
	messages := ft.s.relays.st.Queue["supervisor"]
	if len(messages) != 1 || !strings.Contains(messages[0].Text, ix.ID) || !messages[0].Internal || messages[0].Owner {
		t.Fatalf("missing failure notice: %+v", messages)
	}
}

func TestWorkAnswerDeliveryDelegatedAnswerNeverBecomesOwner(t *testing.T) {
	ft, h, ix := workAnswerDeliveryFixture(t)
	err := ft.s.resolveApproved(devicewire.WithOwnerAnswer(context.Background()), ix.ID,
		proto.Resolution{Answers: map[string]string{"Which color?": "Blue"}, AnsweredBy: proto.AnsweredByAssistant, Reason: "Delegated choice"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.owners) != 1 || h.owners[0] {
		t.Fatalf("delegated answer became owner: %v", h.owners)
	}
}

func TestWorkAnswerLegacyUncertainNeverQueuesRetry(t *testing.T) {
	ft, _, ix := workAnswerDeliveryFixture(t)
	err := &rpc.Error{Code: "peer_held", Message: "held", Data: json.RawMessage(`{"delivered":"unknown"}`)}
	if ft.s.keepAnswer(Action{Op: "answer", InteractionID: ix.ID}, err, ix.ExpiresAt) || ft.s.answerKept(ix.ID) {
		t.Fatal("uncertain legacy answer scheduled for another send")
	}
}

func TestWorkAnswerDeliverySnapshotKeepsInflightCard(t *testing.T) {
	ft, h, ix := workAnswerDeliveryFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	ft.f.onSend = func(*fakeHub, map[string]any) { close(entered); <-release }
	done := make(chan int, 1)
	go func() { done <- resolveWorkAnswerBus(t, ft, ix, true, "Blue") }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not start")
	}
	cards := ft.s.workCards()
	if len(cards) != 1 || cards[0].ID != ix.ID {
		t.Fatalf("in-flight snapshot withdrew its answer waiter: %+v", cards)
	}
	ft.s.askOnPhone(cards)
	unblock.Do(func() { close(release) })
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("resolve %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not finish")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.ids) != 1 {
		t.Fatalf("snapshot duplicated answer: %v", h.ids)
	}
}
