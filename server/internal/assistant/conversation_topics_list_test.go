//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type countingTopicSummaryStore struct {
	Store
	calls atomic.Int32
	rows  []db.AssistantConversationTopicSummaryRow
	err   error
}

func (s *countingTopicSummaryStore) AssistantConversationTopicSummaries(_ context.Context, _ []string, space string, ids []string) ([]db.AssistantConversationTopicSummaryRow, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	var out []db.AssistantConversationTopicSummaryRow
	for _, row := range s.rows {
		if row.Space == space && slices.Contains(ids, row.LogicalConversationID) {
			out = append(out, row)
		}
	}
	return out, nil
}

func TestConversationTopicsListProjectionSingleBatchAndHonestFailure(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	f.hello.Assistant.MachineID = "mac"
	f.devices = []Device{{ID: "mac", Home: "/home/u"}}
	d := newFleetDevs()
	d.add("mac", "Mac")

	const totalChats = 25
	live := make([]proto.Session, totalChats)
	for i := range live {
		live[i] = proto.Session{
			MachineID: "mac",
			SessionID: fmt.Sprintf("conv-%02d", i),
			Cwd:       "/home/u/.persona/assistant",
			Assistant: true,
			Status:    proto.StatusIdle,
			Title:     fmt.Sprintf("Chat %02d", i),
		}
	}
	d.setSessions("mac", live)

	// 1. Store without conversationTopicSummaryStore (older/unready manager): omits topic_summary, 503 on ?topics=needs_action.
	baseStore := newFleetMem()
	sNoCap := New(Options{Hub: f, Devices: d, Store: func() Store { return baseStore }})
	setSettings(t, sNoCap, func(v *Settings) { v.MachineID = "mac" })
	w := serve(sNoCap, http.MethodGet, "/api/v1/assistant", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant without capability: %d %s", w.Code, w.Body)
	}
	if bytes.Contains(w.Body.Bytes(), []byte(`"topic_summary"`)) {
		t.Fatalf("unavailable store must omit topic_summary, got: %s", w.Body)
	}
	w = serve(sNoCap, http.MethodGet, "/api/v1/assistant?topics=needs_action", "")
	if w.Code != http.StatusServiceUnavailable || !bytes.Contains(w.Body.Bytes(), []byte(`conversation_topics_unavailable`)) {
		t.Fatalf("?topics=needs_action without capability = %d %s, want 503 conversation_topics_unavailable", w.Code, w.Body)
	}

	// 2. Capable store: executes exactly 1 batched read for all 25 conversations (zero N+1).
	spy := &countingTopicSummaryStore{
		Store: newFleetMem(),
		rows: []db.AssistantConversationTopicSummaryRow{
			{LogicalConversationID: "conv-02", MachineID: "mac", Space: "", Version: 3, Freshness: "fresh", NeedsAction: 2, HandedOff: 1, Resolved: 1, Total: 4},
			{LogicalConversationID: "conv-05", MachineID: "mac", Space: "", Version: 1, Freshness: "stale", NeedsAction: 0, Resolved: 2, Total: 2},
		},
	}
	s := New(Options{Hub: f, Devices: d, Store: func() Store { return spy }})
	setSettings(t, s, func(v *Settings) { v.MachineID = "mac" })

	w = serve(s, http.MethodGet, "/api/v1/assistant", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant: %d %s", w.Code, w.Body)
	}
	if gotCalls := spy.calls.Load(); gotCalls != 1 {
		t.Fatalf("batch query count for %d conversations = %d, want 1", totalChats, gotCalls)
	}
	var rawView struct {
		Conversations []map[string]json.RawMessage `json:"conversations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rawView); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]json.RawMessage{}
	for _, row := range rawView.Conversations {
		var sid string
		_ = json.Unmarshal(row["session_id"], &sid)
		byID[sid] = row
	}
	if _, has := byID["conv-00"]["topic_summary"]; has {
		t.Fatalf("chat without board must omit topic_summary: %s", byID["conv-00"]["topic_summary"])
	}
	if _, has := byID["conv-02"]["topic_summary"]; !has {
		t.Fatal("conv-02 missing topic_summary")
	}
	if _, has := byID["conv-05"]["topic_summary"]; !has {
		t.Fatal("conv-05 missing topic_summary")
	}

	// ?topics=needs_action returns only conv-02 in 1 batch call.
	spy.calls.Store(0)
	w = serve(s, http.MethodGet, "/api/v1/assistant?topics=needs_action", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant?topics=needs_action: %d %s", w.Code, w.Body)
	}
	if gotCalls := spy.calls.Load(); gotCalls != 1 {
		t.Fatalf("filtered query count = %d, want 1", gotCalls)
	}
	var filtered struct {
		Conversations []proto.Session `json:"conversations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Conversations) != 1 || filtered.Conversations[0].SessionID != "conv-02" {
		t.Fatalf("filtered conversations = %+v, want [conv-02]", filtered.Conversations)
	}
	if sum := filtered.Conversations[0].TopicSummary(); sum == nil || sum.NeedsAction != 2 || sum.Total != 4 || sum.Version != 3 || sum.Freshness != "fresh" {
		t.Fatalf("filtered conv-02 summary = %+v", sum)
	}

	// Extension role strips topic_summary on unfiltered reads and refuses ?topics=needs_action.
	extReq := httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil)
	extReq.Header.Set(RoleHeader, roleExtension)
	extW := httptest.NewRecorder()
	s.ServeHTTP(extW, extReq)
	if extW.Code != http.StatusOK {
		t.Fatalf("extension GET /api/v1/assistant: %d %s", extW.Code, extW.Body)
	}
	if bytes.Contains(extW.Body.Bytes(), []byte(`"topic_summary"`)) {
		t.Fatalf("extension role must not receive topic_summary: %s", extW.Body)
	}
	extFilterReq := httptest.NewRequest(http.MethodGet, "/api/v1/assistant?topics=needs_action", nil)
	extFilterReq.Header.Set(RoleHeader, roleExtension)
	extFilterW := httptest.NewRecorder()
	s.ServeHTTP(extFilterW, extFilterReq)
	if extFilterW.Code != http.StatusForbidden {
		t.Fatalf("extension ?topics=needs_action = %d, want 403", extFilterW.Code)
	}

	// Invalid filter value returns 400 conversation_topics_invalid.
	w = serve(s, http.MethodGet, "/api/v1/assistant?topics=unknown_mode", "")
	if w.Code != http.StatusBadRequest || !bytes.Contains(w.Body.Bytes(), []byte(`conversation_topics_invalid`)) {
		t.Fatalf("invalid topics filter = %d %s, want 400 conversation_topics_invalid", w.Code, w.Body)
	}

	// 3. Failing batch read: unfiltered list degrades gracefully (200, no topic_summary); filtered list fails closed (503).
	spy.err = errors.New("db temporarily unavailable")
	w = serve(s, http.MethodGet, "/api/v1/assistant", "")
	if w.Code != http.StatusOK {
		t.Fatalf("unfiltered list on db error = %d %s, want 200", w.Code, w.Body)
	}
	if bytes.Contains(w.Body.Bytes(), []byte(`"topic_summary"`)) {
		t.Fatalf("db error must omit topic_summary instead of fabricating 0: %s", w.Body)
	}
	w = serve(s, http.MethodGet, "/api/v1/assistant?topics=needs_action", "")
	if w.Code != http.StatusServiceUnavailable || !bytes.Contains(w.Body.Bytes(), []byte(`conversation_topics_unavailable`)) {
		t.Fatalf("filtered list on db error = %d %s, want 503 conversation_topics_unavailable", w.Code, w.Body)
	}
	_ = ctx
}

func TestConversationTopicsListProjectionRealPostgresEndToEnd(t *testing.T) {
	d := todoTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Use the fleet-enabled manager wiring (matching production assistant.New in main.go) so
	// viewWithSettingsAndTopics decorates conversations via decorateInventory with persisted
	// archive state and tags published through fleetTakeSnapshot.
	ft := newFleetTestOn(t, d)
	ft.d.add("server", "Server")
	ft.f.hello.Assistant.MachineID = "server"
	ft.f.hello.Assistant.Machines = []string{"server"}
	ft.f.devices = []Device{{ID: "server", Name: "Server", Home: "/home/u"}}
	setSettings(t, ft.s, func(v *Settings) { v.MachineID = "server" })
	s := ft.s

	for _, sid := range []string{"chat-pending", "chat-resolved", "chat-empty", "chat-archived"} {
		if err := d.AdoptConversation(ctx, "server", sid, "seg-"+sid, "claude", "h-"+sid); err != nil {
			t.Fatal(err)
		}
		if err := d.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: sid, Space: ""}}); err != nil {
			t.Fatal(err)
		}
	}
	ft.sessions("server",
		proto.Session{MachineID: "server", SessionID: "chat-pending", Assistant: true, Status: proto.StatusIdle, Title: "Release prep", Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "chat-resolved", Assistant: true, Status: proto.StatusIdle, Title: "Done review", Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "chat-empty", Assistant: true, Status: proto.StatusIdle, Title: "Quick hi", Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "chat-archived", Assistant: true, Status: proto.StatusIdle, Title: "Old pending", Cwd: "/home/u/.persona/assistant"},
	)
	if _, err := s.setArchived(ctx, "server", "chat-archived", true, titleByUser); err != nil {
		t.Fatal(err)
	}

	// Seed chat-pending with 2 live needs_action + 1 live resolved + 1 tombstoned needs_action.
	pendingKey := db.AssistantConversationTopicKey{MachineID: "server", Space: "", LogicalConversationID: "chat-pending"}
	snap, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, pendingKey, 0,
		db.AssistantConversationTopicBoardRow{LogicalConversationID: "chat-pending", MachineID: "server", Space: "", Goal: "Ship", Version: 1, CoveredThroughItemID: "item-1", Freshness: "fresh", UpdatedAt: now},
		[]db.AssistantConversationTopicRow{
			{LogicalConversationID: "chat-pending", ID: "t1", Title: "Cut tag", Status: "needs_action", SourceItemID: "item-1", UpdatedAt: now},
			{LogicalConversationID: "chat-pending", ID: "t2", Title: "Verify notes", Status: "needs_action", SourceItemID: "item-1", UpdatedAt: now},
			{LogicalConversationID: "chat-pending", ID: "t3", Title: "Pick owner", Status: "resolved", Resolution: "Assigned", SourceItemID: "item-1", UpdatedAt: now},
			{LogicalConversationID: "chat-pending", ID: "t4", Title: "Removed item", Status: "needs_action", SourceItemID: "item-1", UpdatedAt: now},
		})
	if err != nil {
		t.Fatal(err)
	}
	delAt := now.Add(time.Second)
	tombstone := snap.Topics[3]
	tombstone.DeletedAt = &delAt
	tombstone.UpdatedAt = delAt
	if _, err := d.ApplyAssistantConversationTopicUserPatch(ctx, pendingKey, snap.Board.Version, tombstone); err != nil {
		t.Fatal(err)
	}

	// Seed chat-resolved with 0 needs_action.
	resolvedKey := db.AssistantConversationTopicKey{MachineID: "server", Space: "", LogicalConversationID: "chat-resolved"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, resolvedKey, 0,
		db.AssistantConversationTopicBoardRow{LogicalConversationID: "chat-resolved", MachineID: "server", Space: "", Goal: "Closed", Version: 1, CoveredThroughItemID: "item-2", Freshness: "fresh", UpdatedAt: now},
		[]db.AssistantConversationTopicRow{
			{LogicalConversationID: "chat-resolved", ID: "r1", Title: "Wrap up", Status: "resolved", Resolution: "Finished", SourceItemID: "item-2", UpdatedAt: now},
		}); err != nil {
		t.Fatal(err)
	}

	// Seed chat-archived with 1 needs_action.
	archivedKey := db.AssistantConversationTopicKey{MachineID: "server", Space: "", LogicalConversationID: "chat-archived"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, archivedKey, 0,
		db.AssistantConversationTopicBoardRow{LogicalConversationID: "chat-archived", MachineID: "server", Space: "", Goal: "Archived", Version: 1, CoveredThroughItemID: "item-3", Freshness: "stale", UpdatedAt: now},
		[]db.AssistantConversationTopicRow{
			{LogicalConversationID: "chat-archived", ID: "a1", Title: "Revisit later", Status: "needs_action", SourceItemID: "item-3", UpdatedAt: now},
		}); err != nil {
		t.Fatal(err)
	}

	// Tag chat-pending to verify ?tag= + ?topics=needs_action composition.
	if _, err := s.setConversationTags(ctx, "server", "chat-pending", []string{"release"}, titleByUser); err != nil {
		t.Fatal(err)
	}

	readList := func(query string) []proto.Session {
		t.Helper()
		w := conversationTopicHTTP(t, s, http.MethodGet, "/api/v1/assistant"+query, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant%s: %d %s", query, w.Code, w.Body)
		}
		var out struct {
			Conversations []proto.Session `json:"conversations"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Conversations
	}

	unfiltered := readList("")
	byID := map[string]*proto.Session{}
	for i := range unfiltered {
		byID[unfiltered[i].SessionID] = &unfiltered[i]
	}
	if len(unfiltered) != 3 || byID["chat-archived"] != nil {
		t.Fatalf("unfiltered active conversations = %+v, want 3 non-archived chats", unfiltered)
	}
	if byID["chat-pending"].Tags == nil || !slices.Equal(*byID["chat-pending"].Tags, []string{"release"}) {
		t.Fatalf("chat-pending tags = %+v, want [release]", byID["chat-pending"].Tags)
	}
	if sum := byID["chat-pending"].TopicSummary(); sum == nil || sum.NeedsAction != 2 || sum.Resolved != 1 || sum.Total != 3 || sum.Freshness != "fresh" || sum.Version != 2 {
		t.Fatalf("chat-pending summary = %+v", sum)
	}
	if sum := byID["chat-resolved"].TopicSummary(); sum == nil || sum.NeedsAction != 0 || sum.Resolved != 1 || sum.Total != 1 || sum.Freshness != "fresh" {
		t.Fatalf("chat-resolved summary = %+v", sum)
	}
	if sum := byID["chat-empty"].TopicSummary(); sum != nil {
		t.Fatalf("chat-empty without board must have nil TopicSummary, got %+v", sum)
	}

	onlyPending := readList("?topics=needs_action")
	if len(onlyPending) != 1 || onlyPending[0].SessionID != "chat-pending" {
		t.Fatalf("?topics=needs_action = %+v, want [chat-pending]", onlyPending)
	}

	withArchived := readList("?archived=1&topics=needs_action")
	if len(withArchived) != 2 {
		t.Fatalf("?archived=1&topics=needs_action len = %d, want 2: %+v", len(withArchived), withArchived)
	}

	byTag := readList("?tag=release")
	if len(byTag) != 1 || byTag[0].SessionID != "chat-pending" {
		t.Fatalf("?tag=release = %+v, want [chat-pending]", byTag)
	}
	byTagAndTopics := readList("?tag=release&topics=needs_action")
	if len(byTagAndTopics) != 1 || byTagAndTopics[0].SessionID != "chat-pending" {
		t.Fatalf("?tag=release&topics=needs_action = %+v", byTagAndTopics)
	}
	byOtherTagAndTopics := readList("?tag=other&topics=needs_action")
	if len(byOtherTagAndTopics) != 0 {
		t.Fatalf("?tag=other&topics=needs_action = %+v, want empty", byOtherTagAndTopics)
	}
}
