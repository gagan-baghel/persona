//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetcount/fleetcountadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type branchTestNode struct {
	fakeDevices
	mu              sync.Mutex
	items           map[string][]proto.Item
	history         map[string]string
	offline         bool
	rewindErr       error
	rewindCalls     []map[string]any
	nodeBranches    map[string][]proto.BranchPoint
	nodeSubtrees    map[string][]proto.Item
	rawNodeSubtree  json.RawMessage
	branchCallCount int
	sessions        map[string]proto.Session
}

func newBranchTestNode() *branchTestNode {
	return &branchTestNode{
		items:        map[string][]proto.Item{},
		history:      map[string]string{},
		nodeBranches: map[string][]proto.BranchPoint{},
		nodeSubtrees: map[string][]proto.Item{},
		sessions:     map[string]proto.Session{},
	}
}

func (n *branchTestNode) Canonical(id string) string { return id }

func (n *branchTestNode) Session(machine, sid string) (proto.Session, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	s, ok := n.sessions[machine+"/"+sid]
	return s, ok
}

func (n *branchTestNode) bumpRev(key string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if s, ok := n.sessions[key]; ok {
		s.Rev++
		n.sessions[key] = s
	}
}

func (n *branchTestNode) dispatch(method string, params json.RawMessage) (json.RawMessage, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offline {
		return nil, errors.New("node offline")
	}
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	sid, _ := p["session_id"].(string)

	switch method {
	case DeviceSessionItems:
		items := slices.Clone(n.items[sid])
		if items == nil {
			items = []proto.Item{}
		}
		h := n.history[sid]
		if h == "" {
			h = "h1"
		}
		toSeq := 0
		for _, it := range items {
			toSeq = max(toSeq, it.Seq)
		}
		raw, err := json.Marshal(map[string]any{
			"items":    items,
			"history":  h,
			"from_seq": 0,
			"to_seq":   toSeq,
			"has_more": false,
		})
		return raw, err

	case assistantwire.DeviceSessionItem:
		itemID, _ := p["item_id"].(string)
		for _, it := range n.items[sid] {
			if it.ID == itemID {
				return json.Marshal(it)
			}
		}
		return nil, &rpc.Error{Code: "not_found", Message: "item not found"}

	case assistantwire.DeviceSessionRewind:
		n.rewindCalls = append(n.rewindCalls, p)
		if n.rewindErr != nil {
			return nil, n.rewindErr
		}
		targetID, _ := p["target_item_id"].(string)
		cur := n.items[sid]
		cut := -1
		if targetID != "" {
			for i, it := range cur {
				if it.ID == targetID {
					cut = i
					break
				}
			}
		}
		if cut < 0 {
			prompt, _ := p["prompt"].(string)
			for i := len(cur) - 1; i >= 0; i-- {
				if cur[i].Role == "user" && strings.TrimSpace(cur[i].Text) == strings.TrimSpace(prompt) {
					cut = i
					break
				}
			}
		}
		if cut < 0 {
			return nil, &rpc.Error{Code: "rewind_mismatch", Message: "target not found"}
		}
		targetPrompt := cur[cut].Text
		n.items[sid] = slices.Clone(cur[:cut])
		n.history[sid] = n.history[sid] + ".r1"
		return json.Marshal(map[string]any{
			"prompt":        targetPrompt,
			"restore":       "conversation",
			"code_restored": false,
			"input_cleared": true,
			"history":       n.history[sid],
			"first_message": cut == 0,
		})

	case assistantwire.DeviceSessionBranches:
		n.branchCallCount++
		return json.Marshal(map[string]any{"branches": n.nodeBranches[sid]})

	case assistantwire.DeviceSessionBranchSubtree:
		if n.rawNodeSubtree != nil {
			return n.rawNodeSubtree, nil
		}
		rootUUID, _ := p["root_uuid"].(string)
		items := slices.Clone(n.nodeSubtrees[rootUUID])
		if items == nil {
			return nil, &rpc.Error{Code: "not_found", Message: "subtree not found"}
		}
		return json.Marshal(map[string]any{
			"root_uuid": rootUUID,
			"items":     items,
			"partial":   false,
		})

	case DeviceSessionSend, DeviceAssistantSend:
		return json.Marshal(map[string]any{"ok": true})

	default:
		return json.RawMessage(`{}`), nil
	}
}

func (n *branchTestNode) CallNode(_ context.Context, _, method string, params json.RawMessage) (json.RawMessage, error) {
	return n.dispatch(method, params)
}

func (n *branchTestNode) Request(_ context.Context, method string, params json.RawMessage) (any, bool, error) {
	if method == devicewire.MethodCall || method == devicewire.MethodReadCall {
		var nc devicewire.NodeCall
		if err := json.Unmarshal(params, &nc); err != nil {
			return nil, true, err
		}
		out, err := n.dispatch(nc.Method, nc.Params)
		return out, true, err
	}
	return nil, false, nil
}

func newBranchTestHarness(t *testing.T, database *db.DB) (*Service, *fakeHub, *BusHub, *branchTestNode) {
	t.Helper()
	f := newFakeHub().withMachine()
	node := newBranchTestNode()
	var storeFn func() Store
	if database != nil {
		storeFn = func() Store { return database }
	}
	s := withSettings(t, f, New(Options{
		Hub:     f,
		Store:   storeFn,
		Devices: node,
		Logf:    testLogf(t),
	}))
	setSettings(t, s, func(cfg *Settings) { cfg.Main = "main-chat" })
	node.sessions["server/main-chat"] = proto.Session{
		MachineID: "server", SessionID: "main-chat", Assistant: true, Status: proto.StatusIdle, Rev: 100,
		Capabilities: &proto.SessionCapabilities{Rewind: proto.Bool(true), EditInPlace: true},
	}
	node.sessions["server/agent-1"] = proto.Session{
		MachineID: "server", SessionID: "agent-1", Assistant: false, PaneID: "p1", Status: proto.StatusIdle, Rev: 100,
		Capabilities: &proto.SessionCapabilities{Rewind: proto.Bool(true), EditInPlace: true},
	}
	for _, method := range []string{
		DeviceSessionItems,
		assistantwire.DeviceSessionItem,
		assistantwire.DeviceSessionRewind,
		assistantwire.DeviceSessionBranches,
		assistantwire.DeviceSessionBranchSubtree,
		DeviceSessionSend,
		DeviceAssistantSend,
	} {
		m := method
		f.answerNode(m, func(_ string, raw json.RawMessage) (any, error) {
			out, err := node.dispatch(m, raw)
			if err != nil {
				return nil, err
			}
			return out, nil
		})
	}
	bh := NewBusHub(BusOptions{Hub: "http://127.0.0.1:1", Token: "test-only", Devices: node})
	bh.helloOnce.Do(func() { close(bh.helloed) })
	bh.svc = s
	return s, f, bh, node
}

func busNodeCall(t *testing.T, bh *BusHub, machine, method string, params any) (json.RawMessage, error) {
	t.Helper()
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	req, err := json.Marshal(devicewire.NodeCall{MachineID: machine, Method: method, Params: rawParams})
	if err != nil {
		t.Fatal(err)
	}
	out, err := bh.request(context.Background(), devicewire.MethodCall, req)
	if err != nil {
		return nil, err
	}
	if raw, ok := out.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := json.Marshal(out)
	return b, err
}

func getBranchHTTP(t *testing.T, s *Service, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set(RoleHeader, roleFull)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// End-to-end real Postgres test covering:
// - pre-rewind pending snapshot + rollback on node failure
// - commit on node success + active assistant_feed filtering
// - multi-edit branch_group overlay (v1 -> v2 -> v3)
// - offline on-demand GET .../branches/{branch_id} with default fold_work=1, fold_work=0, lazy_images=1, archived feed
// - session.item archived fallback with branch_ref
func TestConversationBranchesPreRewindSnapshotOverlayOfflineAndFallbackPostgres(t *testing.T) {
	database := todoTestDB(t)
	s, _, bh, node := newBranchTestHarness(t, database)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	node.items["main-chat"] = []proto.Item{
		{ID: "u1#0", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "Hi"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Hello!"},
		{ID: "u2_v1#0", Seq: 3, TS: base.Add(10 * time.Second), Role: "user", Kind: proto.KindText, Text: "Plan a 2-day Osaka trip", Image: &proto.Image{Mime: "image/png", Data: "AAAA"}},
		{ID: "t2_think#0", Seq: 4, TS: base.Add(11 * time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Checking Osaka options"},
		{ID: "t2_use#0", Seq: 5, TS: base.Add(12 * time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolName: "web_search", ToolUseID: "tu1", ToolInput: json.RawMessage(`{"q":"osaka"}`)},
		{ID: "t2_res#0", Seq: 6, TS: base.Add(13 * time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu1", Text: "results"},
		{ID: "a2_v1#0", Seq: 7, TS: base.Add(14 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Here is an Osaka plan."},
	}
	node.history["main-chat"] = "h1"

	// Append two assistant_feed cards: one before u2_v1 (stays active) and one during u2_v1's turn (moves to branch).
	if err := database.AppendFeed(ctx, db.FeedRow{ID: "feed_keep", Conversation: "main-chat", At: base.Add(2 * time.Second), Kind: "conclusion", Body: []byte(`{"text":"keep"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := database.AppendFeed(ctx, db.FeedRow{ID: "feed_old_turn", Conversation: "main-chat", At: base.Add(12 * time.Second), Kind: "conclusion", Body: []byte(`{"text":"old osaka summary"}`)}); err != nil {
		t.Fatal(err)
	}

	// 1. Node failure rolls back the pending snapshot cleanly (zero rows in Postgres).
	node.rewindErr = &rpc.Error{Code: "rewind_busy", Message: "busy"}
	if _, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":     "main-chat",
		"target_item_id": "u2_v1#0",
		"restore":        "conversation",
		"reason":         "edit",
	}); err == nil {
		t.Fatal("expected rewind failure")
	}
	if list, err := database.ListCommittedBranches(ctx, "server", "main-chat"); err != nil || len(list) != 0 {
		t.Fatalf("failed rewind must leave 0 committed branches, got %+v err=%v", list, err)
	}
	// Verify pending row itself was deleted too.
	if br, _, err := database.GetCommittedBranch(ctx, "server", "main-chat", "br_nonexistent"); err != nil || br != nil {
		t.Fatalf("unexpected branch: %+v err=%v", br, err)
	}

	// 2. Node succeeds: commits pre-rewind snapshot & returns branch_id + branch_group_id.
	node.rewindErr = nil
	rewindRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":     "main-chat",
		"target_item_id": "u2_v1#0",
		"restore":        "conversation",
		"reason":         "edit",
	})
	if err != nil {
		t.Fatalf("rewind v1 failed: %v", err)
	}
	var rewRes struct {
		BranchID      proto.BranchID      `json:"branch_id"`
		BranchGroupID proto.BranchGroupID `json:"branch_group_id"`
	}
	if err := json.Unmarshal(rewindRaw, &rewRes); err != nil || rewRes.BranchID == "" || rewRes.BranchGroupID == "" {
		t.Fatalf("expected branch_id and branch_group_id in rewind reply, got %s", rewindRaw)
	}

	// Active feed hides feed_old_turn while preserving feed_keep.
	activeFeed, err := s.feedItems(ctx, "main-chat", time.Time{})
	if err != nil {
		t.Fatalf("feedItems: %v", err)
	}
	if len(activeFeed) != 1 || activeFeed[0].ID != "feed_keep" {
		t.Fatalf("expected only feed_keep in active feed, got %+v", activeFeed)
	}
	paged, _, err := s.pagedFeed(ctx, "main-chat", time.Time{}, "")
	if err != nil {
		t.Fatalf("pagedFeed: %v", err)
	}
	if len(paged) != 1 || paged[0].ID != "feed_keep" {
		t.Fatalf("expected only feed_keep in pagedFeed, got %+v", paged)
	}

	// 3. Replacement message sent with edit_group_id -> session.items binds and overlays branch_group (2/2).
	if _, err := busNodeCall(t, bh, "server", DeviceSessionSend, map[string]any{
		"session_id":    "main-chat",
		"text":          "Plan a 3-day Kyoto trip",
		"edit_group_id": rewRes.BranchGroupID,
	}); err != nil {
		t.Fatalf("send replacement: %v", err)
	}
	node.items["main-chat"] = append(node.items["main-chat"],
		proto.Item{ID: "u2_v2#0", Seq: 7, TS: base.Add(30 * time.Second), Role: "user", Kind: proto.KindText, Text: "Plan a 3-day Kyoto trip"},
		proto.Item{ID: "a2_v2#0", Seq: 8, TS: base.Add(31 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Kyoto plan"},
	)
	node.bumpRev("server/main-chat")
	itemsRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatalf("session.items after v2: %v", err)
	}
	var page struct {
		Items        []proto.Item          `json:"items"`
		TailBranches []proto.BranchSummary `json:"tail_branches"`
	}
	if err := json.Unmarshal(itemsRaw, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.TailBranches) != 0 {
		t.Fatalf("expected empty tail_branches once replacement landed, got %+v", page.TailBranches)
	}
	u2v2 := page.Items[2]
	if u2v2.ID != "u2_v2#0" || u2v2.BranchGroup == nil {
		t.Fatalf("expected branch_group on u2_v2#0, got %+v", u2v2)
	}
	if u2v2.BranchGroup.GroupID != rewRes.BranchGroupID || u2v2.BranchGroup.CurrentIndex != 2 || u2v2.BranchGroup.Total != 2 || len(u2v2.BranchGroup.Versions) != 2 {
		t.Fatalf("unexpected branch_group: %+v", u2v2.BranchGroup)
	}
	if u2v2.BranchGroup.Versions[0].BranchID != rewRes.BranchID || u2v2.BranchGroup.Versions[0].Source != proto.BranchSourceHub || !u2v2.BranchGroup.Versions[1].Current {
		t.Fatalf("unexpected versions: %+v", u2v2.BranchGroup.Versions)
	}

	// 4. Multi-edit u2_v2#0 -> u2_v3#0 reuses same group_id and yields 3/3.
	rewRaw2, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":     "main-chat",
		"target_item_id": "u2_v2#0",
		"restore":        "conversation",
		"reason":         "edit",
	})
	if err != nil {
		t.Fatalf("rewind v2 failed: %v", err)
	}
	var rewRes2 struct {
		BranchID      proto.BranchID      `json:"branch_id"`
		BranchGroupID proto.BranchGroupID `json:"branch_group_id"`
	}
	_ = json.Unmarshal(rewRaw2, &rewRes2)
	if rewRes2.BranchGroupID != rewRes.BranchGroupID {
		t.Fatalf("multi-edit must reuse group_id %s, got %s", rewRes.BranchGroupID, rewRes2.BranchGroupID)
	}
	node.items["main-chat"] = append(node.items["main-chat"],
		proto.Item{ID: "u2_v3#0", Seq: 9, TS: base.Add(60 * time.Second), Role: "user", Kind: proto.KindText, Text: "Plan a 4-day Nara trip"},
		proto.Item{ID: "a2_v3#0", Seq: 10, TS: base.Add(61 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Nara plan"},
	)
	node.bumpRev("server/main-chat")
	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items, page.TailBranches = nil, nil
	_ = json.Unmarshal(itemsRaw, &page)
	u2v3 := page.Items[2]
	if u2v3.BranchGroup == nil || u2v3.BranchGroup.CurrentIndex != 3 || u2v3.BranchGroup.Total != 3 || len(u2v3.BranchGroup.Versions) != 3 {
		t.Fatalf("expected 3/3 branch_group after multi-edit, got %+v", u2v3.BranchGroup)
	}

	// 5. Turn the node OFFLINE: on-demand GET .../branches/{branch_id} STILL succeeds from Postgres!
	node.mu.Lock()
	node.offline = true
	node.mu.Unlock()

	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/"+string(rewRes.BranchID))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline GET branch failed: %d %s", rec.Code, rec.Body.String())
	}
	var brResp assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &brResp); err != nil {
		t.Fatal(err)
	}
	if !brResp.ReadOnly || brResp.Source != proto.BranchSourceHub || brResp.BranchID != rewRes.BranchID || brResp.ItemCount != 5 {
		t.Fatalf("unexpected branch response metadata: %+v", brResp)
	}
	if brResp.VersionIndex != 1 || brResp.Total != 3 || brResp.ReturnVersionIndex != 3 {
		t.Fatalf("expected offline history version 1/3 and return 3/3, got %+v", brResp)
	}
	// Default fold_work=1 folds thinking + tool_use + tool_result into a work fold (Super Rule 2): 3 items (u2_v1, fold, a2_v1).
	if len(brResp.Items) != 3 || brResp.Items[1].Fold == nil {
		t.Fatalf("expected default fold_work=1 to fold tool execution, got %+v", brResp.Items)
	}
	if len(brResp.Feed) != 1 || brResp.Feed[0].ID != "feed_old_turn" {
		t.Fatalf("expected archived feed_old_turn in branch response, got %+v", brResp.Feed)
	}

	// fold_work=0 & lazy_images=1 returns all 5 unfolded items with stripped image bytes.
	recUnfolded := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/"+string(rewRes.BranchID)+"?fold_work=0&lazy_images=1")
	if recUnfolded.Code != http.StatusOK {
		t.Fatalf("unfolded GET branch failed: %d %s", recUnfolded.Code, recUnfolded.Body.String())
	}
	var brUnfolded assistantwire.ConversationBranchResponse
	_ = json.Unmarshal(recUnfolded.Body.Bytes(), &brUnfolded)
	if len(brUnfolded.Items) != 5 {
		t.Fatalf("expected 5 unfolded items, got %d", len(brUnfolded.Items))
	}
	if brUnfolded.Items[0].Image == nil || brUnfolded.Items[0].Image.Data != "" || !brUnfolded.Items[0].Image.Lazy {
		t.Fatalf("expected lazy_images=1 to strip image data, got %+v", brUnfolded.Items[0].Image)
	}

	// 6. session.item fallback recovers truncated u2_v1#0 even offline and attaches branch_ref (1/3).
	itemRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionItem, map[string]any{
		"session_id": "main-chat",
		"item_id":    "u2_v1#0",
	})
	if err != nil {
		t.Fatalf("session.item fallback failed: %v", err)
	}
	var recovered proto.Item
	if err := json.Unmarshal(itemRaw, &recovered); err != nil {
		t.Fatal(err)
	}
	if recovered.ID != "u2_v1#0" || recovered.BranchRef == nil ||
		recovered.BranchRef.BranchID != rewRes.BranchID ||
		recovered.BranchRef.GroupID != rewRes.BranchGroupID ||
		recovered.BranchRef.VersionIndex != 1 || recovered.BranchRef.Total != 3 {
		t.Fatalf("unexpected fallback item/branch_ref: %+v", recovered)
	}
}

func TestConversationBranchesPureRewindTailAndFirstMessagePostgres(t *testing.T) {
	database := todoTestDB(t)
	_, _, bh, node := newBranchTestHarness(t, database)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	node.items["main-chat"] = []proto.Item{
		{ID: "u1#0", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First prompt"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
		{ID: "u2#0", Seq: 3, TS: base.Add(2 * time.Second), Role: "user", Kind: proto.KindText, Text: "Second prompt"},
		{ID: "a2#0", Seq: 4, TS: base.Add(3 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Second reply"},
	}
	node.history["main-chat"] = "h1"

	// Rewind u2#0 -> tail_branches shows u2#0's detached branch anchored at a1#0.
	if _, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u2#0", "restore": "conversation", "reason": "rewind",
	}); err != nil {
		t.Fatal(err)
	}
	// Before sending anything, rewind EVEN EARLIER to u1#0 (first message, anchor="").
	rawFirst, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u1#0", "restore": "conversation", "reason": "rewind",
	})
	if err != nil {
		t.Fatal(err)
	}
	var firstRes struct {
		BranchID proto.BranchID `json:"branch_id"`
	}
	_ = json.Unmarshal(rawFirst, &firstRes)

	// Active items are now empty; ONLY the first-message detached branch appears in tail_branches (not the orphaned a1#0 branch).
	itemsRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items        []proto.Item          `json:"items"`
		TailBranches []proto.BranchSummary `json:"tail_branches"`
	}
	_ = json.Unmarshal(itemsRaw, &page)
	if len(page.Items) != 0 {
		t.Fatalf("expected 0 active items after first-message rewind, got %d", len(page.Items))
	}
	if len(page.TailBranches) != 1 || page.TailBranches[0].BranchID != firstRes.BranchID || page.TailBranches[0].AnchorItemID != "" {
		t.Fatalf("expected only first-message tail_branch, got %+v", page.TailBranches)
	}

	// Sending a replacement first message binds the detached branch and clears tail_branches.
	node.items["main-chat"] = []proto.Item{
		{ID: "u1_v2#0", Seq: 5, TS: base.Add(30 * time.Second), Role: "user", Kind: proto.KindText, Text: "Better first prompt"},
	}
	node.bumpRev("server/main-chat")
	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items, page.TailBranches = nil, nil
	_ = json.Unmarshal(itemsRaw, &page)
	if len(page.TailBranches) != 0 {
		t.Fatalf("expected tail_branches cleared after replacement first message, got %+v", page.TailBranches)
	}
	if len(page.Items) != 1 || page.Items[0].BranchGroup == nil || page.Items[0].BranchGroup.Total != 2 || page.Items[0].BranchGroup.AnchorItemID != "" {
		t.Fatalf("expected branch_group 2/2 on u1_v2#0, got %+v", page.Items)
	}
}

func TestConversationBranchesNodeMergeDeduplicationAndSubtree(t *testing.T) {
	database := todoTestDB(t)
	s, _, bh, node := newBranchTestHarness(t, database)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	// No rewinds & no .r suffix -> zero session.branches calls (zero overhead on ordinary reads).
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#0", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "Hi"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Hello"},
		{ID: "u2_new#0", Seq: 5, TS: base.Add(10 * time.Second), Role: "user", Kind: proto.KindText, Text: "Manual rewrite"},
	}
	node.history["main-chat"] = "h1"
	if _, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80}); err != nil {
		t.Fatal(err)
	}
	if node.branchCallCount != 0 {
		t.Fatalf("expected 0 session.branches calls for unrewound session, got %d", node.branchCallCount)
	}

	// Simulate manual terminal /rewind: history gains .r1 suffix and node reports 1 sibling branch.
	node.history["main-chat"] = "h1.r1"
	node.bumpRev("server/main-chat")
	node.nodeBranches["main-chat"] = []proto.BranchPoint{{
		RootUUID:       "u2_manual",
		AnchorUUID:     "a1",
		SupersededUUID: "u2_new",
		ReplacedItemID: "u2_manual#0",
		Preview:        "Old terminal prompt",
		ItemCount:      2,
		Manual:         true,
		CreatedAt:      base.Add(5 * time.Second),
	}}
	node.nodeSubtrees["u2_manual"] = []proto.Item{
		{ID: "u2_manual#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Old terminal prompt"},
		{ID: "a2_manual#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Old terminal answer"},
	}

	itemsRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []proto.Item `json:"items"`
	}
	_ = json.Unmarshal(itemsRaw, &page)
	bg := page.Items[2].BranchGroup
	if bg == nil || bg.Total != 2 || bg.Versions[0].BranchID != "node:u2_manual" || bg.Versions[0].Source != proto.BranchSourceNode {
		t.Fatalf("expected merged node branch_group, got %+v", bg)
	}

	// Fetching node:<root_uuid> proxies to session.branch_subtree with real GroupID, AnchorItemID, VersionIndex, and SupersededByItemID.
	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/node:u2_manual")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET node branch failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp assistantwire.ConversationBranchResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if !resp.ReadOnly || resp.Source != proto.BranchSourceNode || len(resp.Items) != 2 || resp.Items[0].ID != "u2_manual#0" ||
		resp.GroupID != bg.GroupID || resp.AnchorItemID != "a1#0" || resp.ReplacedItemID != "u2_manual#0" ||
		resp.SupersededByItemID != "u2_new#0" || resp.VersionIndex != 1 || resp.Total != 2 || resp.ReturnVersionIndex != 2 {
		t.Fatalf("unexpected node branch response: %+v", resp)
	}

	// If Hub ALSO has a committed branch with ReplacedItemID == u2_manual#0, deduplicate (Hub wins, total stays 2).
	if _, err := database.CreatePendingBranch(context.Background(), db.ConversationBranchSnapshot{
		ID: "br_hub_dup", GroupID: "bg_hub_dup", MachineID: "server", SessionID: "main-chat",
		AnchorItemID: "a1#0", ReplacedItemID: "u2_manual#0", Kind: proto.BranchKindEdit, Preview: "Old terminal prompt",
		Items: []proto.Item{{ID: "u2_manual#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Old terminal prompt"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CommitBranch(context.Background(), "br_hub_dup"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.BindBranchReplacement(context.Background(), "server", "main-chat", "bg_hub_dup", "u2_new#0"); err != nil {
		t.Fatal(err)
	}
	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items = nil
	_ = json.Unmarshal(itemsRaw, &page)
	bg = page.Items[2].BranchGroup
	if bg == nil || bg.Total != 2 || bg.Versions[0].BranchID != "br_hub_dup" || bg.Versions[0].Source != proto.BranchSourceHub {
		t.Fatalf("expected Hub branch to deduplicate node branch, got %+v", bg)
	}
}

func TestConversationBranchesSuppressInterruptOnlyVersions(t *testing.T) {
	s, _, _, node := newBranchTestHarness(t, nil)
	ctx := context.Background()
	node.nodeBranches["agent-1"] = []proto.BranchPoint{
		{RootUUID: "interrupted-empty", AnchorUUID: "anchor", SupersededUUID: "current"},
		{RootUUID: "interrupted-identical", AnchorUUID: "anchor", SupersededUUID: "current", Preview: "Current prompt", ItemCount: 2},
		{RootUUID: "interrupted-partial", AnchorUUID: "anchor", SupersededUUID: "current", Preview: "Other prompt", ItemCount: 3},
		{RootUUID: "empty-manual", AnchorUUID: "anchor", SupersededUUID: "current", Manual: true},
	}
	if _, err := s.logicalHistory().SnapshotBranch(ctx, db.ConversationBranchSnapshot{
		ID: "br_empty", GroupID: "bg_edit", MachineID: "server", SessionID: "agent-1",
		AnchorItemID: "anchor#0", ReplacedItemID: "empty#0", Kind: proto.BranchKindRewind,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.logicalHistory().CommitPendingBranch(ctx, "br_empty"); err != nil {
		t.Fatal(err)
	}
	params := json.RawMessage(`{"session_id":"agent-1","limit":80}`)
	page := json.RawMessage(`{"history":"h1.r4","items":[
		{"id":"anchor#0","seq":1,"role":"assistant","kind":"text","text":"Previous reply"},
		{"id":"current#0","seq":8,"role":"user","kind":"text","text":"Current prompt"}
	]}`)
	if got := s.logicalHistory().OverlayBranches(ctx, "server", params, page); !bytes.Equal(got, page) {
		t.Fatalf("interrupt-only branches changed the page: %s", got)
	}
	node.nodeBranches["agent-1"] = append(node.nodeBranches["agent-1"], proto.BranchPoint{
		RootUUID: "edited", AnchorUUID: "anchor", SupersededUUID: "current", Preview: "Original prompt", ItemCount: 1, Manual: true,
	})
	got := s.logicalHistory().OverlayBranches(ctx, "server", params, page)
	var projected historyPage
	if err := json.Unmarshal(got, &projected); err != nil {
		t.Fatal(err)
	}
	group := projected.Items[1].BranchGroup
	if group == nil || group.CurrentIndex != 2 || group.Total != 2 || group.Versions[0].BranchID != "node:edited" {
		t.Fatalf("expected only the recorded edit, got %+v", group)
	}
}

func TestConversationBranchesNodeSnapshotDropsStreamingState(t *testing.T) {
	s, _, _, node := newBranchTestHarness(t, nil)
	node.rawNodeSubtree = json.RawMessage(`{"root_uuid":"edited","streaming":"live preview","items":[
		{"id":"edited#0","seq":1,"role":"user","kind":"text","text":"Original prompt"},
		{"id":"reply#0","seq":2,"role":"assistant","kind":"text","text":"Recorded partial reply","streaming":true}
	]}`)
	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/agent-1/branches/node:edited")
	if rec.Code != http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte(`"streaming"`)) {
		t.Fatalf("expected a static snapshot, got %d %s", rec.Code, rec.Body.String())
	}
	var response assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.ReadOnly || len(response.Items) != 2 || response.Items[1].Text != "Recorded partial reply" {
		t.Fatalf("snapshot must retain the transcript text: %+v", response)
	}
}

func TestConversationBranchesQuoteSupersedePreservesAuditPostgres(t *testing.T) {
	database := todoTestDB(t)
	s, _, bh, node := newBranchTestHarness(t, database)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	node.items["main-chat"] = []proto.Item{
		{ID: "u1#0", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "Keep this"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Kept"},
		{ID: "u2#0", Seq: 3, TS: base.Add(2 * time.Second), Role: "user", Kind: proto.KindText, Text: "Old requirement"},
		{ID: "a2#0", Seq: 4, TS: base.Add(3 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Working on it"},
	}

	// Keep two quotes in assistant.quotes: one for u1#0 (retained) and one for u2#0 (truncated).
	s.keepQuote(ctx, "main-chat", relayRequest{BriefRequest: BriefRequest{Text: "Keep this", At: base, Conversation: "main-chat", MessageID: "u1#0"}})
	s.keepQuote(ctx, "main-chat", relayRequest{BriefRequest: BriefRequest{Text: "Old requirement", At: base.Add(2 * time.Second), Conversation: "main-chat", MessageID: "u2#0"}})
	if s.verifiedQuote(ctx, "main-chat", "u2#0") == nil {
		t.Fatal("expected quote for u2#0 verified before rewind")
	}

	// Existing TaskPlan brief snapshot stays immutable.
	planTasks := json.RawMessage(`[{"title":"T1","brief":{"goal":"Ship it","request":{"text":"Old requirement","conversation":"main-chat","message_id":"u2#0"}}}]`)
	if err := database.CreateTaskPlan(ctx, db.TaskPlanRow{
		ID: "plan-1", Conversation: "main-chat", State: "open", Tasks: planTasks, CreatedAt: base, UpdatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u2#0", "restore": "conversation", "reason": "edit",
	}); err != nil {
		t.Fatalf("rewind failed: %v", err)
	}

	// Truncated u2#0 quote is now superseded (blocked for future relays), while u1#0 quote stays valid.
	if got := s.verifiedQuote(ctx, "main-chat", "u2#0"); got != nil {
		t.Fatalf("expected truncated u2#0 quote superseded, got %+v", got)
	}
	if got := s.verifiedQuote(ctx, "main-chat", "u1#0"); got == nil || got.Text != "Keep this" {
		t.Fatalf("expected untouched u1#0 quote still valid, got %+v", got)
	}
	// Reloading quotes from Postgres keeps the superseded state durable across restarts.
	s.quotes.mu.Lock()
	s.quotes.loaded = false
	s.quotes.m = nil
	s.quotes.mu.Unlock()
	if got := s.verifiedQuote(ctx, "main-chat", "u2#0"); got != nil {
		t.Fatalf("expected superseded quote to stay blocked after reload, got %+v", got)
	}
	// Existing task_plans audit brief is never mutated.
	savedPlan, err := database.TaskPlan(ctx, "plan-1")
	if err != nil || !strings.Contains(string(savedPlan.Tasks), "Old requirement") {
		t.Fatalf("existing task brief must remain immutable, got %s err=%v", string(savedPlan.Tasks), err)
	}
}

func TestConversationBranchesOperationalKillSwitch(t *testing.T) {
	database := todoTestDB(t)
	s, f, bh, node := newBranchTestHarness(t, database)
	ctx := context.Background()

	// 1. Default ownConfig (assistant_rewind_enabled omitted) leaves Assistant rewind enabled.
	cfgPath := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(cfgPath, []byte(`{"assistant":{"owner":"Alex"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := readOwnConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	hDefault := own.Over(Hello{})
	if hDefault.Assistant.AssistantRewindOff {
		t.Fatal("expected assistant_rewind_enabled default true (AssistantRewindOff=false)")
	}

	// Explicit false disables Assistant rewind.
	if err := os.WriteFile(cfgPath, []byte(`{"assistant":{"assistant_rewind_enabled":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ownOff, err := readOwnConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	hOff := ownOff.Over(Hello{})
	if !hOff.Assistant.AssistantRewindOff {
		t.Fatal("expected assistant_rewind_enabled=false to set AssistantRewindOff=true")
	}

	// Pre-populate a committed historical branch BEFORE toggling kill switch off.
	if _, err := database.CreatePendingBranch(ctx, db.ConversationBranchSnapshot{
		ID: "br_existing", GroupID: "bg_existing", MachineID: "server", SessionID: "main-chat",
		ReplacedItemID: "u1#0", Kind: proto.BranchKindEdit,
		Items: []proto.Item{{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "saved earlier"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CommitBranch(ctx, "br_existing"); err != nil {
		t.Fatal(err)
	}

	// Turn off Assistant rewind on Service.
	f.setHello(func(h *Hello) { h.Assistant.AssistantRewindOff = hOff.Assistant.AssistantRewindOff })
	if s.logicalHistory().RewindOn(ctx) {
		t.Fatal("expected assistantRewindEnabled=false")
	}

	// Assistant row capabilities are stripped; Agent row capabilities are untouched.
	asstRow := proto.Session{Assistant: true, Capabilities: &proto.SessionCapabilities{Rewind: proto.Bool(true), EditInPlace: true}}
	agentRow := proto.Session{Assistant: false, Capabilities: &proto.SessionCapabilities{Rewind: proto.Bool(true), EditInPlace: true}}
	s.logicalHistory().ApplyRewindSwitch(ctx, &asstRow)
	s.logicalHistory().ApplyRewindSwitch(ctx, &agentRow)
	if asstRow.Capabilities.Rewind == nil || *asstRow.Capabilities.Rewind || asstRow.Capabilities.EditInPlace {
		t.Fatalf("expected Assistant rewind capabilities stripped when disabled, got %+v", asstRow.Capabilities)
	}
	if agentRow.Capabilities.Rewind == nil || !*agentRow.Capabilities.Rewind || !agentRow.Capabilities.EditInPlace {
		t.Fatalf("Agent rewind capabilities must stay intact when Assistant kill switch is off, got %+v", agentRow.Capabilities)
	}

	// Assistant rewind is refused with rewind_unsupported without reaching node.
	node.items["main-chat"] = []proto.Item{{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "hi"}}
	node.items["agent-1"] = []proto.Item{{ID: "au1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "code"}}
	_, err = busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u1#0", "restore": "conversation",
	})
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "rewind_unsupported" {
		t.Fatalf("expected rewind_unsupported for disabled Assistant rewind, got %v", err)
	}
	if len(node.rewindCalls) != 0 {
		t.Fatalf("disabled Assistant rewind must not reach node, got %+v", node.rewindCalls)
	}

	// Agent rewind still works when Assistant kill switch is off.
	if _, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "agent-1", "target_item_id": "au1#0", "restore": "conversation",
	}); err != nil {
		t.Fatalf("Agent rewind must remain unaffected by Assistant kill switch: %v", err)
	}

	// Already saved historical branches remain readable even while kill switch is off.
	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/br_existing")
	if rec.Code != http.StatusOK {
		t.Fatalf("read-only branch view must stay available when kill switch is off: %d %s", rec.Code, rec.Body.String())
	}
}

func TestConversationBranchesLogicalRetiredSegmentAndBusyGuardsPostgres(t *testing.T) {
	database := todoTestDB(t)
	_, _, bh, node := newBranchTestHarness(t, database)
	ctx := context.Background()

	// Set up a 2-segment logical conversation: seg1 (retired, server/main-chat) -> seg2 (active, server/seg-two).
	if err := database.AdoptConversationAliases(ctx, "server", "main-chat", "seg1", "claude", "h-seg1", nil); err != nil {
		t.Fatal(err)
	}
	if err := database.BeginConversationSwitch(ctx, "server", "main-chat", db.ConversationSwitch{
		OperationID: "op-1", ExpectedEpoch: 1, SourceSegment: "seg1", Request: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	var seg2 logwire.Segment
	seg2.ID = "seg2"
	seg2.MachineID = "server"
	seg2.SessionID = "seg-two"
	seg2.Engine = "claude"
	seg2.SourceHistory = "h-seg2"
	seg2.Launcher = "claude"
	if err := database.PrepareConversationSegment(ctx, "server", "main-chat", "op-1", seg2, db.SegmentRoute{}, 2); err != nil {
		t.Fatal(err)
	}
	// While switch is in 'prepared' phase, rewind MUST be rejected with rewind_busy.
	_, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u1#0", "restore": "conversation",
	})
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "rewind_busy" {
		t.Fatalf("expected rewind_busy during switch, got %v", err)
	}

	// Activate segment 2.
	if err := database.ActivateConversationSegment(ctx, "server", "main-chat", "op-1", 1); err != nil {
		t.Fatal(err)
	}
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Before switch"},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Old reply"},
	}
	node.history["main-chat"] = "h-seg1"
	node.items["seg-two"] = []proto.Item{
		{ID: "u2#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "After switch"},
		{ID: "a2#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "New reply"},
	}
	node.history["seg-two"] = "h-seg2"

	// session.items marks retired segment 1 items with retired_segment=true and active segment 2 items false.
	itemsRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatalf("logical session.items: %v", err)
	}
	var page struct {
		Items   []proto.Item `json:"items"`
		History string       `json:"history"`
	}
	_ = json.Unmarshal(itemsRaw, &page)
	if len(page.Items) != 4 {
		t.Fatalf("expected 4 items across 2 segments, got %d: %+v", len(page.Items), page.Items)
	}
	if !page.Items[0].RetiredSegment || !page.Items[1].RetiredSegment {
		t.Fatalf("expected retired segment items marked retired_segment=true, got %+v", page.Items[:2])
	}
	wantActiveID := proto.SegmentItemID("seg2", "u2#0")
	if page.Items[2].RetiredSegment || page.Items[2].ID != wantActiveID {
		t.Fatalf("expected active segment item %s with retired_segment=false, got %+v", wantActiveID, page.Items[2])
	}

	// Rewinding a retired segment item returns rewind_retired_segment.
	_, err = busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id": "main-chat", "target_item_id": "u1#0", "restore": "conversation",
	})
	if !errors.As(err, &rpcErr) || rpcErr.Code != proto.CodeRewindRetiredSegment {
		t.Fatalf("expected %s for retired segment item, got %v", proto.CodeRewindRetiredSegment, err)
	}

	// Rewinding an active segment item translates segment:seg2:u2#0 -> u2#0 for physical node and commits snapshot under public ID.
	rewRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":       "main-chat",
		"target_item_id":   wantActiveID,
		"expected_history": page.History,
		"restore":          "conversation",
		"reason":           "edit",
	})
	if err != nil {
		t.Fatalf("active segment rewind failed: %v", err)
	}
	if len(node.rewindCalls) != 1 || node.rewindCalls[0]["session_id"] != "seg-two" || node.rewindCalls[0]["target_item_id"] != "u2#0" {
		t.Fatalf("unexpected physical rewind params: %+v", node.rewindCalls)
	}
	var rewRes struct {
		BranchID proto.BranchID `json:"branch_id"`
	}
	_ = json.Unmarshal(rewRaw, &rewRes)
	if rewRes.BranchID == "" {
		t.Fatalf("expected committed branch_id, got %s", rewRaw)
	}
	// Branch snapshot retains public anchor (a1#0) and public replaced item (segment:seg2:u2#0).
	br, stored, err := database.GetCommittedBranch(ctx, "server", "main-chat", rewRes.BranchID)
	if err != nil || br == nil || br.AnchorItemID != "a1#0" || br.ReplacedItemID != proto.ItemID(wantActiveID) || len(stored) != 2 {
		t.Fatalf("unexpected logical branch snapshot: br=%+v len=%d err=%v", br, len(stored), err)
	}

	// Segment-2 replacement turn with a different block suffix (#1 vs #0) still deduplicates Hub br_* against node:u2.
	node.items["seg-two"] = []proto.Item{
		{ID: "u2_v2#1", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Edited after switch"},
		{ID: "a2_v2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Edited reply"},
	}
	node.history["seg-two"] = "h-seg2.r1"
	node.nodeBranches["seg-two"] = []proto.BranchPoint{{
		RootUUID:       "u2",
		AnchorUUID:     "",
		SupersededUUID: "u2_v2",
		ReplacedItemID: "u2#1",
		Preview:        "After switch",
		ItemCount:      2,
	}}
	node.bumpRev("server/seg-two")
	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatalf("logical session.items after edit: %v", err)
	}
	page.Items = nil
	_ = json.Unmarshal(itemsRaw, &page)
	if len(page.Items) != 4 || page.Items[2].BranchGroup == nil || page.Items[2].BranchGroup.Total != 2 ||
		page.Items[2].BranchGroup.Versions[0].BranchID != rewRes.BranchID {
		t.Fatalf("expected deduplicated 2/2 branch_group on logical segment 2, got %+v", page.Items)
	}
}

// Consumes spec/fixtures/rewind-edit/branch_view.json (PR A0 shared contract) to verify nested branch_group
// projection inside historical branch views and active overlay alignment.
func TestConversationBranchesMatchesSharedBranchViewFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "rewind-edit", "branch_view.json"))
	if err != nil {
		t.Fatalf("read branch_view.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name  string `json:"name"`
			Input struct {
				ActiveItems    []proto.Item                                        `json:"active_items"`
				BranchPayloads map[string]assistantwire.ConversationBranchResponse `json:"branch_payloads"`
			} `json:"input"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse branch_view.json: %v", err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("expected branch_view.json cases")
	}

	// Verify nested edit case: inner branch_group is preserved inside outer historical branch response.
	database := todoTestDB(t)
	s, _, _, _ := newBranchTestHarness(t, database)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	// Inner edit happened on u2 (v1 -> v2), then outer edit happened on u1 (archiving u1_v1..u2_v2).
	if _, err := database.CreatePendingBranch(ctx, db.ConversationBranchSnapshot{
		ID: "br_inner_v1", GroupID: "bg_inner", MachineID: "server", SessionID: "main-chat",
		AnchorItemID: "a1_v1#0", ReplacedItemID: "u2_v1#0", Kind: proto.BranchKindEdit, Preview: "inner v1",
		Items:     []proto.Item{{ID: "u2_v1#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "inner v1"}},
		CreatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CommitBranch(ctx, "br_inner_v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.BindBranchReplacement(ctx, "server", "main-chat", "bg_inner", "u2_v2#0"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreatePendingBranch(ctx, db.ConversationBranchSnapshot{
		ID: "br_outer_v1", GroupID: "bg_outer", MachineID: "server", SessionID: "main-chat",
		AnchorItemID: "", ReplacedItemID: "u1_v1#0", Kind: proto.BranchKindEdit, Preview: "outer v1",
		Items: []proto.Item{
			{ID: "u1_v1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "outer v1"},
			{ID: "a1_v1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "outer reply"},
			{ID: "u2_v2#0", Seq: 5, Role: "user", Kind: proto.KindText, Text: "inner v2"},
		},
		CreatedAt: base.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CommitBranch(ctx, "br_outer_v1"); err != nil {
		t.Fatal(err)
	}

	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/br_outer_v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET outer branch failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 3 || resp.Items[2].BranchGroup == nil || resp.Items[2].BranchGroup.GroupID != "bg_inner" || resp.Items[2].BranchGroup.Total != 2 {
		t.Fatalf("expected nested inner branch_group preserved on u2_v2#0 inside outer branch, got %+v", resp.Items)
	}
}

func TestConversationBranchesPersonaContextDedupAndNodeSubtreeMetaPostgres(t *testing.T) {
	database := todoTestDB(t)
	s, _, bh, node := newBranchTestHarness(t, database)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	// Claude Assistant conversation where block #0 is <persona-context> so user text lands at #1,
	// and assistant reply a1 has multi-block items (thinking #0 + text #1).
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#1", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First ask"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Thinking..."},
		{ID: "a1#1", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
		{ID: "u2_v1#1", Seq: 3, TS: base.Add(2 * time.Second), Role: "user", Kind: proto.KindText, Text: "Original prompt"},
		{ID: "a2_v1#0", Seq: 4, TS: base.Add(3 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Original answer"},
	}
	node.history["main-chat"] = "h1"

	// 1. Edit u2_v1#1 via Hub: Hub snapshots ReplacedItemID="u2_v1#1", AnchorItemID="a1#1".
	rewRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":     "main-chat",
		"target_item_id": "u2_v1#1",
		"restore":        "conversation",
		"reason":         "edit",
	})
	if err != nil {
		t.Fatalf("rewind u2_v1#1 failed: %v", err)
	}
	var rewRes struct {
		BranchID      proto.BranchID      `json:"branch_id"`
		BranchGroupID proto.BranchGroupID `json:"branch_group_id"`
	}
	_ = json.Unmarshal(rewRaw, &rewRes)
	if rewRes.BranchID == "" || rewRes.BranchGroupID == "" {
		t.Fatalf("expected branch_id and branch_group_id, got %s", rewRaw)
	}

	// Replacement turn lands at u2_v2#1; history gains .r1.
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#1", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First ask"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Thinking..."},
		{ID: "a1#1", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
		{ID: "u2_v2#1", Seq: 5, TS: base.Add(10 * time.Second), Role: "user", Kind: proto.KindText, Text: "Edited prompt"},
		{ID: "a2_v2#0", Seq: 6, TS: base.Add(11 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Edited answer"},
	}
	node.history["main-chat"] = "h1.r1"
	node.bumpRev("server/main-chat")

	// 1a. Even if an older node still reports ReplacedItemID="u2_v1#0", deduplication by entry UUID ("u2_v1")
	// prevents duplicating Hub br_* + node:u2_v1, keeping ‹ 2/2 › (NOT ‹ 3/3 ›).
	node.nodeBranches["main-chat"] = []proto.BranchPoint{{
		RootUUID:       "u2_v1",
		AnchorUUID:     "a1",
		SupersededUUID: "u2_v2",
		ReplacedItemID: "u2_v1#0",
		Preview:        "Original prompt",
		ItemCount:      2,
		CreatedAt:      base.Add(2 * time.Second),
	}}
	itemsRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []proto.Item `json:"items"`
	}
	_ = json.Unmarshal(itemsRaw, &page)
	bg := page.Items[3].BranchGroup
	if bg == nil || bg.Total != 2 || bg.CurrentIndex != 2 || len(bg.Versions) != 2 ||
		bg.Versions[0].BranchID != rewRes.BranchID || bg.Versions[0].Source != proto.BranchSourceHub ||
		bg.Versions[1].ItemID != "u2_v2#1" || !bg.Versions[1].Current {
		t.Fatalf("expected deduplicated ‹ 2/2 › branch_group when node reports #0 vs Hub #1, got %+v", bg)
	}

	// 1b. Updated node reporting ReplacedItemID="u2_v1#1" also deduplicates cleanly to ‹ 2/2 ›.
	node.nodeBranches["main-chat"][0].ReplacedItemID = "u2_v1#1"
	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items = nil
	_ = json.Unmarshal(itemsRaw, &page)
	bg = page.Items[3].BranchGroup
	if bg == nil || bg.Total != 2 || bg.CurrentIndex != 2 || len(bg.Versions) != 2 || bg.Versions[0].BranchID != rewRes.BranchID {
		t.Fatalf("expected deduplicated ‹ 2/2 › branch_group when node reports #1, got %+v", bg)
	}

	// 2. Manual terminal /rewind adds a second historical branch (u2_v2 -> u2_v3#1) in the same group:
	// Hub br_* (v1) + node:u2_v2 (v2) + current u2_v3#1 (v3).
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#1", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First ask"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Thinking..."},
		{ID: "a1#1", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
		{ID: "u2_v3#1", Seq: 7, TS: base.Add(20 * time.Second), Role: "user", Kind: proto.KindText, Text: "Third version"},
		{ID: "a2_v3#0", Seq: 8, TS: base.Add(21 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Third answer"},
	}
	node.history["main-chat"] = "h1.r2"
	node.bumpRev("server/main-chat")
	node.nodeBranches["main-chat"] = []proto.BranchPoint{
		{
			RootUUID:       "u2_v1",
			AnchorUUID:     "a1",
			SupersededUUID: "u2_v3",
			ReplacedItemID: "u2_v1#1",
			Preview:        "Original prompt",
			ItemCount:      2,
			CreatedAt:      base.Add(2 * time.Second),
		},
		{
			RootUUID:       "u2_v2",
			AnchorUUID:     "a1",
			SupersededUUID: "u2_v3",
			ReplacedItemID: "u2_v2#1",
			Preview:        "Edited prompt",
			ItemCount:      2,
			Manual:         true,
			CreatedAt:      base.Add(10 * time.Second),
		},
	}
	node.nodeSubtrees["u2_v2"] = []proto.Item{
		{ID: "u2_v2#1", Seq: 5, TS: base.Add(10 * time.Second), Role: "user", Kind: proto.KindText, Text: "Edited prompt"},
		{ID: "a2_v2#0", Seq: 6, TS: base.Add(11 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Edited answer"},
	}

	itemsRaw, err = busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "main-chat", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items = nil
	_ = json.Unmarshal(itemsRaw, &page)
	bg = page.Items[3].BranchGroup
	if bg == nil || bg.GroupID != rewRes.BranchGroupID || bg.AnchorItemID != "a1#1" || bg.Total != 3 || bg.CurrentIndex != 3 ||
		len(bg.Versions) != 3 || bg.Versions[0].BranchID != rewRes.BranchID || bg.Versions[1].BranchID != "node:u2_v2" ||
		bg.Versions[1].VersionIndex != 2 {
		t.Fatalf("expected mixed 3-version branch_group [hub v1, node v2, current v3], got %+v", bg)
	}

	// GET /branches/node:u2_v2 returns real VersionIndex=2, AnchorItemID="a1#1", GroupID=rewRes.BranchGroupID,
	// ReplacedItemID="u2_v2#1", SupersededByItemID="u2_v3#1", and CreatedAt.
	rec := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/node:u2_v2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET node:u2_v2 failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.BranchID != "node:u2_v2" || resp.GroupID != rewRes.BranchGroupID || resp.AnchorItemID != "a1#1" ||
		resp.ReplacedItemID != "u2_v2#1" || resp.SupersededByItemID != "u2_v3#1" || resp.VersionIndex != 2 ||
		resp.Total != bg.Total || resp.ReturnVersionIndex != bg.CurrentIndex ||
		!resp.CreatedAt.Equal(base.Add(10*time.Second)) || resp.Source != proto.BranchSourceNode || !resp.ReadOnly {
		t.Fatalf("unexpected node:u2_v2 metadata: %+v", resp)
	}
	recHub := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/main-chat/branches/"+string(rewRes.BranchID))
	if recHub.Code != http.StatusOK {
		t.Fatalf("GET hub version failed: %d %s", recHub.Code, recHub.Body.String())
	}
	var hubVersion assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(recHub.Body.Bytes(), &hubVersion); err != nil {
		t.Fatal(err)
	}
	if hubVersion.VersionIndex != 1 || hubVersion.Total != bg.Total ||
		hubVersion.ReturnVersionIndex != bg.CurrentIndex || hubVersion.SupersededByItemID != "u2_v3#1" {
		t.Fatalf("expected hub version 1/3 with the same return target as the node version, got %+v", hubVersion)
	}

	// 3. Multi-block user message (attributed skill-instructions #1 + user text #2):
	// handleSessionRewind anchors to a1#1 (not u2_v3#1) and snapshots both blocks of u2_v3.
	node.items["main-chat"] = []proto.Item{
		{ID: "u1#1", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First ask"},
		{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Thinking..."},
		{ID: "a1#1", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
		{ID: "u2_v4#1", Seq: 9, TS: base.Add(30 * time.Second), Role: "user", Kind: proto.KindText, Text: `<persona-context kind="skill-instructions">Use review</persona-context>`},
		{ID: "u2_v4#2", Seq: 9, TS: base.Add(30 * time.Second), Role: "user", Kind: proto.KindText, Text: "Review the diff"},
		{ID: "a2_v4#0", Seq: 10, TS: base.Add(31 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Looks good"},
	}
	rewMultiRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
		"session_id":     "main-chat",
		"target_item_id": "u2_v4#2",
		"restore":        "conversation",
		"reason":         "edit",
	})
	if err != nil {
		t.Fatalf("rewind u2_v4#2 failed: %v", err)
	}
	var rewMulti struct {
		BranchID proto.BranchID `json:"branch_id"`
	}
	_ = json.Unmarshal(rewMultiRaw, &rewMulti)
	br, stored, err := database.GetCommittedBranch(context.Background(), "server", "main-chat", rewMulti.BranchID)
	if err != nil || br == nil || br.AnchorItemID != "a1#1" || br.ReplacedItemID != "u2_v4#2" || len(stored) != 3 || stored[0].ID != "u2_v4#1" {
		t.Fatalf("expected multi-block rewind anchor=a1#1 replaced=u2_v4#2 with all 3 tail items, got br=%+v stored=%+v err=%v", br, stored, err)
	}

	// 4. Pure node-only multi-version group on a separate session (no Hub rows):
	// two manual terminal /rewinds at anchor a10#1 produce VersionIndex 1 and 2 with real AnchorItemID and GroupID.
	node.items["agent-term"] = []proto.Item{
		{ID: "u10#1", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "Start"},
		{ID: "a10#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindThinking, Text: "Plan"},
		{ID: "a10#1", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Ready"},
		{ID: "u11_v3#1", Seq: 7, TS: base.Add(20 * time.Second), Role: "user", Kind: proto.KindText, Text: "Third try"},
	}
	node.history["agent-term"] = "h10.r2"
	node.nodeBranches["agent-term"] = []proto.BranchPoint{
		{
			RootUUID: "u11_v1", AnchorUUID: "a10", SupersededUUID: "u11_v3", ReplacedItemID: "u11_v1#1",
			Preview: "First try", ItemCount: 2, Manual: true, CreatedAt: base.Add(5 * time.Second),
		},
		{
			RootUUID: "u11_v2", AnchorUUID: "a10", SupersededUUID: "u11_v3", ReplacedItemID: "u11_v2#1",
			Preview: "Second try", ItemCount: 2, Manual: true, CreatedAt: base.Add(10 * time.Second),
		},
	}
	node.nodeSubtrees["u11_v1"] = []proto.Item{
		{ID: "u11_v1#1", Seq: 3, Role: "user", Kind: proto.KindText, Text: "First try"},
		{ID: "a11_v1#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "First answer"},
	}
	node.nodeSubtrees["u11_v2"] = []proto.Item{
		{ID: "u11_v2#1", Seq: 5, Role: "user", Kind: proto.KindText, Text: "Second try"},
		{ID: "a11_v2#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Second answer"},
	}
	termRaw, err := busNodeCall(t, bh, "server", DeviceSessionItems, map[string]any{"session_id": "agent-term", "limit": 80})
	if err != nil {
		t.Fatal(err)
	}
	page.Items = nil
	_ = json.Unmarshal(termRaw, &page)
	termBG := page.Items[3].BranchGroup
	if termBG == nil || termBG.GroupID != "bg_node_a10" || termBG.AnchorItemID != "a10#1" || termBG.Total != 3 || termBG.CurrentIndex != 3 {
		t.Fatalf("expected 3-version pure node branch_group anchored at a10#1, got %+v", termBG)
	}
	rec2 := getBranchHTTP(t, s, "/api/v1/assistant/conversations/server/agent-term/branches/node:u11_v2")
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET node:u11_v2 failed: %d %s", rec2.Code, rec2.Body.String())
	}
	var resp2 assistantwire.ConversationBranchResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.GroupID != "bg_node_a10" || resp2.AnchorItemID != "a10#1" || resp2.ReplacedItemID != "u11_v2#1" ||
		resp2.SupersededByItemID != "u11_v3#1" || resp2.VersionIndex != 2 {
		t.Fatalf("unexpected pure node v2 response: %+v", resp2)
	}
}

func TestOfflineAssistantConversationsStateProjectionRewindAndEdit(t *testing.T) {
	s, _, bh, node := newBranchTestHarness(t, nil)
	base := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)

	// Main, direction leader, and ordinary assistant conversations at rest all report StatusOffline
	// with rewind/edit_in_place capabilities; verify hub projection -> StateOffline + view.reason.kind=not_running,
	// and verify handleSessionRewind + follow-up edit send succeed while offline (#22457).
	convs := []struct {
		id     string
		origin string
	}{
		{id: "main-chat", origin: ""},
		{id: "leader-chat", origin: "direction"},
		{id: "ordinary-chat", origin: ""},
	}
	list := make([]proto.Session, 0, len(convs))
	for _, c := range convs {
		sess := proto.Session{
			MachineID: "server",
			SessionID: c.id,
			Assistant: true,
			Origin:    c.origin,
			Status:    proto.StatusOffline,
			UpdatedAt: base,
			Capabilities: &proto.SessionCapabilities{
				Read:        true,
				Send:        true,
				Rewind:      proto.Bool(true),
				RewindCode:  proto.Bool(false),
				EditInPlace: true,
			},
		}
		sess.State = agentState(sess, base)
		if sess.State != proto.StateOffline {
			t.Fatalf("%s: expected agentState(StatusOffline) = %q, got %q", c.id, proto.StateOffline, sess.State)
		}
		list = append(list, sess)
		node.sessions["server/"+c.id] = sess
		node.items[c.id] = []proto.Item{
			{ID: "u1#0", Seq: 1, TS: base, Role: "user", Kind: proto.KindText, Text: "First ask"},
			{ID: "a1#0", Seq: 2, TS: base.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "First reply"},
			{ID: "u2#0", Seq: 3, TS: base.Add(2 * time.Second), Role: "user", Kind: proto.KindText, Text: "Second ask"},
			{ID: "a2#0", Seq: 4, TS: base.Add(3 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "Second reply"},
		}
		node.history[c.id] = "h1"
	}

	fleetcountadapt.AttachViews(list, func(*proto.Session) bool { return false }, nil)
	for _, sess := range list {
		v := sess.View()
		if v == nil || v.Phase != "idle" || v.Reason == nil || v.Reason.Kind != "not_running" {
			t.Fatalf("%s: expected view {phase: idle, reason: not_running}, got %+v", sess.SessionID, v)
		}
	}

	for _, c := range convs {
		rewRaw, err := busNodeCall(t, bh, "server", assistantwire.DeviceSessionRewind, map[string]any{
			"session_id":       c.id,
			"target_item_id":   "u2#0",
			"expected_history": "h1",
			"restore":          "conversation",
			"reason":           "edit",
		})
		if err != nil {
			t.Fatalf("%s: handleSessionRewind while offline failed: %v", c.id, err)
		}
		var rew struct {
			Prompt        string              `json:"prompt"`
			BranchID      proto.BranchID      `json:"branch_id"`
			BranchGroupID proto.BranchGroupID `json:"branch_group_id"`
			History       string              `json:"history"`
		}
		if err := json.Unmarshal(rewRaw, &rew); err != nil {
			t.Fatalf("%s: unmarshal rewind reply: %v", c.id, err)
		}
		if rew.Prompt != "Second ask" || rew.BranchID == "" || rew.BranchGroupID == "" || rew.History != "h1.r1" {
			t.Fatalf("%s: unexpected offline rewind reply: %+v", c.id, rew)
		}
		if _, err := busNodeCall(t, bh, "server", DeviceSessionSend, map[string]any{
			"session_id":    c.id,
			"text":          "Edited second ask",
			"edit_group_id": string(rew.BranchGroupID),
		}); err != nil {
			t.Fatalf("%s: follow-up edit send while offline failed: %v", c.id, err)
		}
		if got := s.logicalHistory().PendingEditGroup("server", c.id); got != rew.BranchGroupID {
			t.Fatalf("%s: expected pending edit_group_id %q recorded for resend, got %q", c.id, rew.BranchGroupID, got)
		}
	}
}
