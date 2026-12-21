//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/topics"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/proto"
)

type conversationTopicIntegrationModel struct {
	mu      sync.Mutex
	results []topics.ConversationTopicModelResult
	calls   int
}

func (m *conversationTopicIntegrationModel) JSONRequest(_ context.Context, _ ai.Request, out any) error {
	m.mu.Lock()
	idx := m.calls
	m.calls++
	var result topics.ConversationTopicModelResult
	if idx < len(m.results) {
		result = m.results[idx]
	}
	m.mu.Unlock()
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (m *conversationTopicIntegrationModel) Calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func conversationTopicIntegrationFixture(t *testing.T) (*Service, *fakeHub, *db.DB, *historyRuntime, *conversationTopicIntegrationModel) {
	t.Helper()
	s, f, d, runtime := historyFixture(t)
	if err := d.AdoptConversation(t.Context(), "server", "side-chat", "one", "claude", "h1"); err != nil {
		t.Fatal(err)
	}
	if err := d.NoteConversationSpaces(t.Context(), []db.ConversationSpace{{MachineID: "server", SessionID: "side-chat", Space: ""}}); err != nil {
		t.Fatal(err)
	}
	model := &conversationTopicIntegrationModel{}
	s.topics().SetJSONModel(model)
	runtime.items = []proto.Item{{ID: "item-1", Seq: 1, TS: time.Now().UTC(), Role: "user", Kind: proto.KindText, Text: "Choose the release date"}}
	return s, f, d, runtime, model
}

func conversationTopicHTTP(t *testing.T, s *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestConversationTopicsMainConversationUsesBoundMachine(t *testing.T) {
	s, f, d, _, model := conversationTopicIntegrationFixture(t)
	ctx := t.Context()
	if err := d.AdoptConversation(ctx, "other", "remote-main", "remote-segment", "claude", "remote-history"); err != nil {
		t.Fatal(err)
	}
	if err := d.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "other", SessionID: "remote-main", Space: ""}}); err != nil {
		t.Fatal(err)
	}
	f.setSessions("other", proto.Session{SessionID: "remote-main", MachineID: "other", Assistant: true, Archived: true, Rev: 100})
	setSettings(t, s, func(cfg *Settings) { cfg.MachineID, cfg.Main, cfg.MainMachineID = "server", "remote-main", "other" })
	resolved, err := s.topics().TopicsFromRequest(ctx, "remote-main")
	if err != nil || resolved.Key.MachineID != "other" {
		t.Fatalf("main conversation resolved to %+v, %v", resolved.Key, err)
	}
	w := conversationTopicHTTP(t, s, http.MethodPost, "/api/v1/assistant/conversations/remote-main/topics/items",
		`{"expected_version":0,"title":"Owner-added topic","status":"needs_action"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("main conversation add: %d %s", w.Code, w.Body)
	}
	var read assistantwire.ConversationTopicsRead
	if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil || read.Board == nil || len(read.Board.Topics) != 1 || !read.Board.Persistent {
		t.Fatalf("main conversation add projection: %+v %v", read, err)
	}
	id := read.Board.Topics[0].ID
	w = conversationTopicHTTP(t, s, http.MethodPatch, "/api/v1/assistant/conversations/remote-main/topics/items/"+string(id),
		`{"expected_version":1,"title":"Updated on the bound machine"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("main conversation patch: %d %s", w.Code, w.Body)
	}
	w = conversationTopicHTTP(t, s, http.MethodGet, "/api/v1/assistant/conversations/remote-main/topics", "")
	read = assistantwire.ConversationTopicsRead{}
	if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil || w.Code != http.StatusOK || read.Board == nil || !read.Board.Persistent || model.Calls() != 0 {
		t.Fatalf("main conversation read: %d %+v %v calls=%d", w.Code, read, err, model.Calls())
	}
}

func TestConversationTopicsPersistentIncludesMainAndLeaders(t *testing.T) {
	s, _, _, _, _ := conversationTopicIntegrationFixture(t)
	setSettings(t, s, func(cfg *Settings) { cfg.Main, cfg.Leaders = "main-chat", nil })
	if read := platformtest.ReadConversationTopics(t, s); read.Board.Persistent {
		t.Fatal("an ordinary side conversation was marked persistent")
	}
	setSettings(t, s, func(cfg *Settings) { cfg.Leaders = []string{"side-chat"} })
	if read := platformtest.ReadConversationTopics(t, s); !read.Board.Persistent {
		t.Fatal("a leader conversation was not marked persistent")
	}
	setSettings(t, s, func(cfg *Settings) { cfg.Main, cfg.Leaders = "side-chat", nil })
	if read := platformtest.ReadConversationTopics(t, s); !read.Board.Persistent {
		t.Fatal("the main conversation was not marked persistent")
	}
}

type conversationTopicsDeviceMemoStore struct {
	*memHistoryStore
	*memConversationTopicStore
}

func (m *conversationTopicsDeviceMemoStore) ApplyAssistantConversationTopicUserAdd(ctx context.Context, key db.AssistantConversationTopicKey,
	version int64, topic db.AssistantConversationTopicRow) (*db.AssistantConversationTopicSnapshot, error) {
	snapshot, err := m.AssistantConversationTopics(ctx, key)
	if err != nil {
		return nil, err
	}
	return m.ApplyAssistantConversationTopicsAutomatic(ctx, key, version, snapshot.Board, append(snapshot.Topics, topic))
}

func TestConversationTopicsRequestDeviceMemo(t *testing.T) {
	const topicCount = 20
	const path = "/api/v1/assistant/conversations/main-chat/topics"
	var logical db.LogicalConversation
	if err := json.Unmarshal([]byte(`{"machine_id":"server","session_id":"main-chat","history":"h1","epoch":1,"projection_version":1,"segments":[{"id":"seg-1","ordinal":1,"machine_id":"server","session_id":"main-chat","source_history":"h1","state":"active"}]}`), &logical); err != nil {
		t.Fatal(err)
	}
	snapshot := &db.AssistantConversationTopicSnapshot{Board: db.AssistantConversationTopicBoardRow{Version: 1, Freshness: "fresh"}}
	items := make([]proto.Item, topicCount)
	for i := range items {
		items[i] = proto.Item{ID: fmt.Sprintf("item-%d", i+1), Seq: i + 1, TS: conversationTopicTestAt, Role: "user", Kind: proto.KindText, Text: "Discuss the release"}
		snapshot.Topics = append(snapshot.Topics, db.AssistantConversationTopicRow{
			LogicalConversationID: "main-chat", ID: fmt.Sprintf("topic-%d", i+1), Title: "Release topic",
			Status: "needs_action", SourceItemID: items[i].ID, UpdatedAt: conversationTopicTestAt,
		})
	}
	store := &conversationTopicsDeviceMemoStore{
		memHistoryStore:           newMemHistoryStore(),
		memConversationTopicStore: &memConversationTopicStore{logical: &logical, snapshot: snapshot},
	}
	// Durable history makes both checks of every source look up the machine's online state (#22794).
	if err := store.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "server", SessionID: "main-chat", History: "h1", Revision: 100,
		FromSeq: 1, ThroughSeq: len(items), Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.setSessions("server", proto.Session{SessionID: "main-chat", Assistant: true, Rev: 100})
	s := newServiceOn(t, f, store)
	if _, err := s.updateSettings(t.Context(), func(cfg *Settings) error { cfg.Main = "main-chat"; return nil }); err != nil {
		t.Fatal(err)
	}
	s.noteConversationSpaces(t.Context(), []db.ConversationSpace{{MachineID: "server", SessionID: "main-chat"}})

	for _, tc := range []struct {
		method, path, body string
		wantTopics         int
	}{
		{http.MethodGet, path, "", topicCount},
		{http.MethodPost, path + "/items", `{"expected_version":1,"id":"added","title":"Added topic","source_item_id":"item-1"}`, topicCount + 1},
	} {
		t.Run(tc.method, func(t *testing.T) {
			var calls []DeviceCall
			ctx := context.WithValue(t.Context(), deviceCallsForTest{}, &calls)
			r := httptest.NewRequestWithContext(ctx, tc.method, tc.path, strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			var read assistantwire.ConversationTopicsRead
			if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil || w.Code != http.StatusOK || read.Board == nil ||
				!read.Board.Persistent || len(read.Board.Topics) != tc.wantTopics {
				t.Fatalf("topic response = %d %s (decode: %v)", w.Code, w.Body, err)
			}
			for _, topic := range read.Board.Topics {
				wantPath := deeplink.At(deeplink.ConversationOf("main-chat", "server", s.id), string(topic.SourceItemID))
				if topic.SourceState != assistantwire.ConversationTopicSourceAvailable || topic.SourcePath != wantPath {
					t.Errorf("topic %s source = %s %q, want available %q", topic.ID, topic.SourceState, topic.SourcePath, wantPath)
				}
			}
			reads := 0
			for _, call := range calls {
				if call.Method == DeviceDevicesList {
					reads++
				}
			}
			if reads != 1 {
				t.Fatalf("devices.list calls = %d, want 1 for %d topics", reads, tc.wantTopics)
			}
		})
	}
}

func TestConversationTopicsOrdinarySingleSegmentLifecycleAndSwitchInheritance(t *testing.T) {
	s, f, d, runtime := historyFixture(t)
	ctx := t.Context()
	model := &conversationTopicIntegrationModel{}
	s.topics().SetJSONModel(model)

	const (
		ordinaryID = "ordinary-single-seg-01"
		agentID    = "coding-pane-agent-01"
		seg2ID     = "ordinary-single-seg-02"
		topicsPath = "/api/v1/assistant/conversations/" + ordinaryID + "/topics"
	)
	seg1Items := []proto.Item{
		{ID: "ord-1", Seq: 1, TS: time.Now().UTC(), Role: "user", Kind: proto.KindText, Text: "Decide the rollout checklist"},
	}
	seg2Items := []proto.Item{
		{ID: "seg2-1", Seq: 1, TS: time.Now().UTC(), Role: "user", Kind: proto.KindText, Text: "Confirm the fallback plan"},
	}
	var segMu sync.Mutex
	ordinary := proto.Session{SessionID: ordinaryID, Assistant: true, Agent: "claude", Rev: 10,
		SourceKind: proto.SourceRuntime, SourceInstanceID: "runtime-one"}
	seg2Rev := int64(1)
	f.answerNode(DeviceSessionItems, func(machine string, raw json.RawMessage) (any, error) {
		var p historyParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		segMu.Lock()
		defer segMu.Unlock()
		switch p.SessionID {
		case ordinaryID:
			runtime.mu.Lock()
			runtime.items = append([]proto.Item(nil), seg1Items...)
			runtime.history = "ord-h1"
			runtime.mu.Unlock()
			return runtime.page(machine, raw)
		case seg2ID:
			runtime.mu.Lock()
			runtime.items = append([]proto.Item(nil), seg2Items...)
			runtime.history = "ord-h2"
			runtime.mu.Unlock()
			return runtime.page(machine, raw)
		default:
			return runtime.page(machine, raw)
		}
	})
	f.answerNode("session.item", func(_ string, raw json.RawMessage) (any, error) {
		var p historyParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		segMu.Lock()
		defer segMu.Unlock()
		var list []proto.Item
		switch p.SessionID {
		case ordinaryID:
			list = seg1Items
		case seg2ID:
			list = seg2Items
		}
		for _, it := range list {
			if it.ID == p.ItemID {
				return it, nil
			}
		}
		return nil, errors.New("fake source item not found")
	})
	f.setSessions("server", ordinary,
		proto.Session{SessionID: agentID, Assistant: false, PaneID: "pane-1", Rev: 1},
	)

	readTopics := func() assistantwire.ConversationTopicsRead {
		t.Helper()
		w := conversationTopicHTTP(t, s, http.MethodGet, topicsPath, "")
		var read assistantwire.ConversationTopicsRead
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &read) != nil {
			t.Fatalf("GET /topics = %d %s", w.Code, w.Body)
		}
		return read
	}
	refresh := func() {
		t.Helper()
		if w := conversationTopicHTTP(t, s, http.MethodPost, topicsPath+"/refresh", ""); w.Code != http.StatusAccepted {
			t.Fatalf("POST /topics/refresh = %d %s", w.Code, w.Body)
		}
	}
	// Reading the board works before the ordinary conversation has a logical row.
	read := readTopics()
	if read.Capability != assistantwire.ConversationTopicsAvailable || read.Board == nil ||
		string(read.Board.LogicalConversationID) != ordinaryID || read.Board.Freshness != "unknown" ||
		read.Board.Persistent || len(read.Board.Topics) != 0 {
		t.Fatalf("unexpected empty ordinary read: %+v", read)
	}

	for _, id := range []string{agentID, "missing-conv-01"} {
		if w := conversationTopicHTTP(t, s, http.MethodGet, "/api/v1/assistant/conversations/"+id+"/topics", ""); w.Code != http.StatusNotFound {
			t.Fatalf("GET topics for %s = %d, want 404", id, w.Code)
		}
	}
	for _, off := range []struct {
		name  string
		value *bool
	}{{"unset", nil}, {"false", new(false)}} {
		setSettings(t, s, func(v *Settings) { v.ConversationTopicsAuto = off.value })
		s.topics().TurnSettled(ctx, "server", ordinaryID)
		workers := s.topics().WorkersState()
		workers.Mu.Lock()
		scheduled := workers.Running != nil
		workers.Mu.Unlock()
		logical, err := d.LogicalConversation(ctx, "server", ordinaryID)
		if scheduled || logical != nil || err != nil || model.Calls() != 0 {
			t.Fatalf("auto %s: scheduled=%t logical=%+v err=%v model calls=%d", off.name, scheduled, logical, err, model.Calls())
		}
	}

	// The first opted-in settle materializes the logical conversation and organizes the board.
	model.results = []topics.ConversationTopicModelResult{
		{Goal: "Roll out safely", Topics: []topics.ModelTopic{{ID: "ord-t1", Title: "Decide the rollout checklist", Status: "needs_action", SourceItemID: "ord-1"}}},
		{Goal: "Roll out safely", Topics: []topics.ModelTopic{{ID: "ord-t2", Title: "Review monitoring thresholds", Status: "needs_action", SourceItemID: "ord-2"}}},
		{Goal: "Roll out safely", Topics: []topics.ModelTopic{{ID: "ord-t3", Title: "Confirm the fallback plan", Status: "needs_action", SourceItemID: assistantwire.ConversationItemID(proto.SegmentItemID("seg-two", "seg2-1"))}}},
	}
	setSettings(t, s, func(v *Settings) { v.ConversationTopicsAuto = new(true) })
	s.topics().TurnSettled(ctx, "server", ordinaryID)
	waitForCondition(t, 10*time.Second, "ordinary conversation first automatic organization", func() bool {
		board := readTopics().Board
		return board != nil && board.Version == 1 && board.Freshness == "fresh" && len(board.Topics) == 1 && model.Calls() == 1
	})
	logicalBefore, err := d.LogicalConversation(ctx, "server", ordinaryID)
	if err != nil || logicalBefore == nil || len(logicalBefore.Segments) != 1 || logicalBefore.SessionID != ordinaryID {
		t.Fatalf("materialized single-segment logical row = %+v, %v", logicalBefore, err)
	}

	// Manual refresh still picks up appended history after auto is turned off again.
	setSettings(t, s, func(v *Settings) { v.ConversationTopicsAuto = new(false) })
	segMu.Lock()
	seg1Items = append(seg1Items, proto.Item{ID: "ord-2", Seq: 2, TS: time.Now().UTC(), Role: "assistant", Kind: proto.KindText, Text: "Review monitoring thresholds"})
	ordinary.Rev++
	segMu.Unlock()
	f.setSessions("server", ordinary)
	refresh()
	waitForCondition(t, 10*time.Second, "ordinary conversation refresh", func() bool {
		board := readTopics().Board
		return board != nil && board.Version == 2 && len(board.Topics) == 2 && model.Calls() == 2
	})

	// A subsequent segment switch inherits the logical conversation ID and preserves its topics.
	activeSeg, ok := logicalBefore.Active()
	if !ok || activeSeg.Engine != "claude|runtime:runtime-one" {
		t.Fatalf("active segment before switch = %+v, found = %t", activeSeg, ok)
	}
	if err := d.BeginConversationSwitch(ctx, "server", ordinaryID, db.ConversationSwitch{
		OperationID: "switch-op-1", ExpectedEpoch: logicalBefore.Epoch, SourceSegment: activeSeg.ID, Request: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	var nextSeg logwire.Segment
	nextSeg.ID = "seg-two"
	nextSeg.Ordinal = 2
	nextSeg.MachineID = "server"
	nextSeg.SessionID = seg2ID
	nextSeg.Engine = "codex"
	nextSeg.SourceHistory = "ord-h2"
	nextSeg.Offset = 2
	nextSeg.State = "prepared"
	if err := d.PrepareConversationSegment(ctx, "server", ordinaryID, "switch-op-1", nextSeg, db.SegmentRoute{}, 2); err != nil {
		t.Fatal(err)
	}
	if err := d.ActivateConversationSegment(ctx, "server", ordinaryID, "switch-op-1", logicalBefore.Epoch); err != nil {
		t.Fatal(err)
	}
	s.logicalChanged()
	f.setSessions("server", ordinary,
		proto.Session{SessionID: seg2ID, Assistant: true, Agent: "codex", Rev: seg2Rev},
	)
	logicalAfter, err := d.LogicalConversation(ctx, "server", ordinaryID)
	if err != nil || logicalAfter == nil || logicalAfter.SessionID != ordinaryID || len(logicalAfter.Segments) != 2 {
		t.Fatalf("switched logical row = %+v, %v", logicalAfter, err)
	}
	refresh()
	waitForCondition(t, 10*time.Second, "post-switch topic continuity", func() bool {
		board := readTopics().Board
		return board != nil && string(board.LogicalConversationID) == ordinaryID && board.Freshness == "fresh" && len(board.Topics) == 3
	})
}
