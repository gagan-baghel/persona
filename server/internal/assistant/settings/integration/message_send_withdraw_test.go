package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/approvaldurable"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type withdrawMemStore struct {
	*stale410Store
	lcMu    sync.Mutex
	lcRows  map[string]db.PreparedApprovalLifecycle
	recs    map[string]*db.InteractionRecord
	logical map[[2]string]*db.LogicalConversation
	sends   map[string]string
	sent    []db.SentAsUser
	nextSeq int64
}

func newWithdrawMemStore(t *testing.T) *withdrawMemStore {
	t.Helper()
	return &withdrawMemStore{
		stale410Store: newStale410Store(t),
		lcRows:        map[string]db.PreparedApprovalLifecycle{},
		recs:          map[string]*db.InteractionRecord{},
		logical:       map[[2]string]*db.LogicalConversation{},
		sends:         map[string]string{},
	}
}

func (st *withdrawMemStore) InsertInteraction(_ context.Context, ix proto.Interaction) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if _, exists := st.recs[ix.ID]; !exists {
		st.recs[ix.ID] = &db.InteractionRecord{Interaction: ix, Status: "pending"}
	}
	return nil
}

func (st *withdrawMemStore) FinishInteraction(ctx context.Context, id, status string, res *proto.Resolution) error {
	_ = st.stale410Store.FinishInteraction(ctx, id, status, res)
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if rec, ok := st.recs[id]; ok {
		rec.Status = status
		if res != nil {
			cp := *res
			rec.Resolution = &cp
		}
	}
	return nil
}

func (st *withdrawMemStore) FinishInteractionOccurrence(ctx context.Context, ix proto.Interaction, status string, res *proto.Resolution) (bool, bool, error) {
	_, _, _ = st.stale410Store.FinishInteractionOccurrence(ctx, ix, status, res)
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec := st.recs[ix.ID]
	if rec == nil {
		rec = &db.InteractionRecord{Interaction: ix}
		st.recs[ix.ID] = rec
	}
	rec.Status = status
	if res != nil {
		cp := *res
		rec.Resolution = &cp
	}
	return true, false, nil
}

func (st *withdrawMemStore) InteractionRecord(_ context.Context, id string) (*db.InteractionRecord, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec := st.recs[id]
	if rec == nil {
		return nil, nil
	}
	cp := *rec
	if rec.Resolution != nil {
		r := *rec.Resolution
		cp.Resolution = &r
	}
	return &cp, nil
}

func (st *withdrawMemStore) SavePreparedApproval(ctx context.Context, id string, createdAt, expiresAt time.Time, family, toolName, machineID, sessionID, token string, envelope []byte) error {
	return st.SavePreparedApprovalTracked(ctx, db.PreparedApprovalLifecycle{
		InteractionID: id, CreatedAt: createdAt, ExpiresAt: expiresAt,
		Family: family, ToolName: toolName, MachineID: machineID, SessionID: sessionID,
		IdempotencyToken: token, Envelope: envelope,
	})
}

func (st *withdrawMemStore) SavePreparedApprovalTracked(_ context.Context, rec db.PreparedApprovalLifecycle) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if old, ok := st.lcRows[rec.InteractionID]; ok {
		if old.State == db.PreparedApprovalComposing || old.State == db.PreparedApprovalPending || old.State == db.PreparedApprovalExecuting || old.State == db.PreparedApprovalWithdrawn || !old.CreatedAt.Before(rec.CreatedAt) {
			return errors.New("already active, withdrawn, or newer")
		}
	}
	rec.State = db.PreparedApprovalPending
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.ExpiresAt = rec.ExpiresAt.UTC()
	rec.Envelope = slices.Clone(rec.Envelope)
	st.lcRows[rec.InteractionID] = rec
	return nil
}

func (st *withdrawMemStore) ReservePreparedApprovalComposing(_ context.Context, rec db.PreparedApprovalLifecycle) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if _, ok := st.lcRows[rec.InteractionID]; ok {
		return errors.New("already exists")
	}
	rec.State = db.PreparedApprovalComposing
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.ExpiresAt = rec.ExpiresAt.UTC()
	if len(rec.Envelope) == 0 {
		rec.Envelope = []byte(`{}`)
	}
	st.lcRows[rec.InteractionID] = rec
	return nil
}

func (st *withdrawMemStore) CancelComposingPreparedApproval(_ context.Context, id string, createdAt time.Time) (bool, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok || !rec.CreatedAt.Truncate(time.Microsecond).Equal(createdAt.UTC().Truncate(time.Microsecond)) || rec.State != db.PreparedApprovalComposing {
		return false, nil
	}
	rec.State = db.PreparedApprovalCancelled
	st.lcRows[id] = rec
	return true, nil
}

func (st *withdrawMemStore) PromotePreparedApprovalFromComposing(_ context.Context, id string, createdAt, expiresAt time.Time, envelope []byte) (bool, string, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok || !rec.CreatedAt.Truncate(time.Microsecond).Equal(createdAt.UTC().Truncate(time.Microsecond)) {
		return false, "", nil
	}
	if rec.State != db.PreparedApprovalComposing {
		return false, rec.State, nil
	}
	rec.State = db.PreparedApprovalPending
	rec.ExpiresAt = expiresAt.UTC()
	rec.Envelope = slices.Clone(envelope)
	st.lcRows[id] = rec
	return true, rec.State, nil
}

func (st *withdrawMemStore) UpdatePreparedApprovalExpiry(_ context.Context, id string, _, expiresAt time.Time, envelope []byte) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok || rec.State != db.PreparedApprovalPending {
		return errors.New("not pending")
	}
	rec.ExpiresAt = expiresAt.UTC()
	if len(envelope) > 0 {
		rec.Envelope = slices.Clone(envelope)
	}
	st.lcRows[id] = rec
	return nil
}

func (st *withdrawMemStore) GetPreparedApproval(_ context.Context, id string) (string, time.Time, time.Time, []byte, bool, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	return rec.State, rec.CreatedAt, rec.ExpiresAt, slices.Clone(rec.Envelope), ok, nil
}

func (st *withdrawMemStore) ClaimPreparedApprovalExecution(_ context.Context, id string, _, now time.Time) (bool, string, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok {
		return false, "", nil
	}
	if rec.State != db.PreparedApprovalPending || !rec.ExpiresAt.After(now.UTC()) {
		return false, rec.State, nil
	}
	rec.State = db.PreparedApprovalExecuting
	st.lcRows[id] = rec
	return true, rec.State, nil
}

func (st *withdrawMemStore) FinishPreparedApproval(_ context.Context, id string, _ time.Time, state string) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok {
		return nil
	}
	switch rec.State {
	case db.PreparedApprovalComposing, db.PreparedApprovalPending, db.PreparedApprovalExecuting:
		rec.State = state
		st.lcRows[id] = rec
	}
	return nil
}

func (st *withdrawMemStore) ScanPreparedApprovalsByState(_ context.Context, state string, visit func(string, time.Time, time.Time, []byte) error) error {
	st.lcMu.Lock()
	var list []db.PreparedApprovalLifecycle
	for _, rec := range st.lcRows {
		if rec.State == state {
			list = append(list, rec)
		}
	}
	st.lcMu.Unlock()
	for _, rec := range list {
		if err := visit(rec.InteractionID, rec.CreatedAt, rec.ExpiresAt, slices.Clone(rec.Envelope)); err != nil {
			return err
		}
	}
	return nil
}

func (st *withdrawMemStore) WithdrawPreparedApproval(_ context.Context, id, reason string, now time.Time) (bool, db.PreparedApprovalLifecycle, bool, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	if !ok {
		return false, db.PreparedApprovalLifecycle{}, false, nil
	}
	if rec.State == db.PreparedApprovalComposing || (rec.State == db.PreparedApprovalPending && rec.ExpiresAt.After(now.UTC())) {
		rec.State = db.PreparedApprovalWithdrawn
		rec.WithdrawReason = reason
		rec.UpdatedAt = now.UTC()
		st.lcRows[id] = rec
		return true, rec, true, nil
	}
	return false, rec, true, nil
}

func (st *withdrawMemStore) GetPreparedApprovalLifecycle(_ context.Context, id string) (db.PreparedApprovalLifecycle, bool, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	rec, ok := st.lcRows[id]
	return rec, ok, nil
}

func (st *withdrawMemStore) FindActiveMessageSendByOrigin(_ context.Context, lms []string, ls, targetKey, draftHash, sendID string, now time.Time) (*db.PreparedApprovalLifecycle, *db.PreparedApprovalLifecycle, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if len(lms) == 0 || ls == "" {
		return nil, nil, nil
	}
	var bySend, byHash *db.PreparedApprovalLifecycle
	for _, rec := range st.lcRows {
		if rec.Family != approvalops.FamilyMessageSend || !slices.Contains(lms, rec.LogicalMachine) || rec.LogicalSession != ls {
			continue
		}
		if sendID != "" && rec.SendID == sendID {
			cp := rec
			if bySend == nil || rec.CreatedAt.After(bySend.CreatedAt) {
				bySend = &cp
			}
		}
		active := rec.State == db.PreparedApprovalComposing || (rec.State == db.PreparedApprovalPending && rec.ExpiresAt.After(now.UTC()))
		if active && targetKey != "" && draftHash != "" && rec.TargetKey == targetKey && rec.DraftPayloadHash == draftHash {
			cp := rec
			if byHash == nil || rec.CreatedAt.After(byHash.CreatedAt) {
				byHash = &cp
			}
		}
	}
	return bySend, byHash, nil
}

func (st *withdrawMemStore) ListActiveMessageSendApprovalsForOrigin(_ context.Context, lms []string, ls string, now time.Time, limit int) ([]db.PreparedApprovalLifecycle, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	var out []db.PreparedApprovalLifecycle
	for _, rec := range st.lcRows {
		if rec.Family != approvalops.FamilyMessageSend || !slices.Contains(lms, rec.LogicalMachine) || rec.LogicalSession != ls {
			continue
		}
		if rec.State == db.PreparedApprovalComposing || (rec.State == db.PreparedApprovalPending && rec.ExpiresAt.After(now.UTC())) {
			out = append(out, rec)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (st *withdrawMemStore) LogicalConversation(_ context.Context, machine, session string) (*db.LogicalConversation, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	return st.logical[[2]string{machine, session}], nil
}

func (st *withdrawMemStore) ClaimSend(_ context.Context, id, _, _ string) (string, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if existing, ok := st.sends[id]; ok {
		return existing, nil
	}
	st.sends[id] = db.SendStateUnknown
	return "", nil
}

func (st *withdrawMemStore) SettleSend(_ context.Context, id, state string) error {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	if state == "" {
		delete(st.sends, id)
	} else {
		st.sends[id] = state
	}
	return nil
}

func (st *withdrawMemStore) RecordSentAsUser(_ context.Context, s db.SentAsUser) (int64, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	st.nextSeq++
	s.ID = st.nextSeq
	st.sent = append(st.sent, s)
	return s.ID, nil
}

func (st *withdrawMemStore) SetSentAsUserOutcome(_ context.Context, _ int64, _ string) error {
	return nil
}

func (st *withdrawMemStore) SentAsUsersForInteractions(_ context.Context, ids []string, _ time.Time) ([]db.SentAsUser, error) {
	st.lcMu.Lock()
	defer st.lcMu.Unlock()
	var out []db.SentAsUser
	for _, row := range st.sent {
		for _, id := range ids {
			if strings.Contains(string(row.LetThrough), id) {
				out = append(out, row)
				break
			}
		}
	}
	return out, nil
}

type withdrawBusEnv struct {
	svc       *assistant.Service
	peer      *rpc.Peer
	cards     chan proto.Interaction
	sendCount atomic.Int32
	sendDelay func()
}

func newWithdrawBusEnv(t *testing.T, st assistant.Store, sessions ...proto.Session) *withdrawBusEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	env := &withdrawBusEnv{cards: make(chan proto.Interaction, 32)}
	var seenMu sync.Mutex
	seen := map[string]bool{}
	peerReady := make(chan *rpc.Peer, 1)

	fleetHub := newFleetTestHub(false, assistant.Device{ID: "server", Online: true, Reachable: true})
	if len(sessions) == 0 {
		sessions = []proto.Session{
			{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusIdle},
			{MachineID: "server", SessionID: "conv2", Assistant: true, Status: proto.StatusIdle},
			{MachineID: "server", SessionID: "main-1", Assistant: true, Status: proto.StatusIdle},
		}
	}
	fleetHub.sessions["server"] = sessions
	devs := stale410Devices{menuDevices{&fleetTestDevices{hub: fleetHub}}}

	wsSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		conn := bus.NewConn(r.Context(), ws)
		peer := rpc.New("hub", conn)
		peer.OnEvent = func(method string, params json.RawMessage) {
			if method != w.EventFleetInteraction {
				return
			}
			var fi w.FleetInteraction
			if json.Unmarshal(params, &fi) == nil && fi.Interaction.ID != "" {
				seenMu.Lock()
				if !seen[fi.Interaction.ID] {
					seen[fi.Interaction.ID] = true
					select {
					case env.cards <- fi.Interaction:
					default:
					}
				}
				seenMu.Unlock()
			}
		}
		peer.OnRequest = func(reqCtx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case w.MethodHello:
				select {
				case peerReady <- peer:
				default:
				}
				return assistant.Hello{
					Owner:     "owner",
					Locale:    "en",
					Assistant: assistant.Placement{MachineID: "server", Machines: []string{"server"}, Launcher: "claude"},
				}, nil
			case w.MethodApp:
				var call assistant.AppCall
				_ = json.Unmarshal(params, &call)
				if call.AppID == w.AppInbox {
					switch call.Method {
					case w.InboxConfigMethod:
						return w.InboxConfig{}, nil
					case w.InboxOutboundPrepare:
						return w.InboxOutboundPrepareResult{
							HasCapOutboundSend: true,
							Options: []w.InboxOutboundOption{{
								Key:            proto.SenderKey("larkcli:bot"),
								Connector:      "larkcli",
								OptionKey:      "bot",
								Label:          "Bot (larkcli)",
								Identity:       connectorwire.OutboundIdentityBot,
								ChatScope:      connectorwire.OutboundChatScopeGroup,
								DispatchTarget: "oc_group_1",
								ResolvedTarget: "oc_group_1",
								ResolvedName:   "Release Group",
							}},
						}, nil
					case w.InboxOutboundSend:
						if env.sendDelay != nil {
							env.sendDelay()
						}
						env.sendCount.Add(1)
						return w.InboxOutboundSendResult{Outcome: connectorwire.OutboundOutcomeSent, MessageRef: "om_sent_1"}, nil
					case w.InboxChatTitle:
						return map[string]string{"title": "Release Group"}, nil
					}
				}
				return json.RawMessage(`{}`), nil
			case w.MethodDevice:
				var call assistant.DeviceCall
				if err := json.Unmarshal(params, &call); err != nil {
					return nil, err
				}
				return fleetHub.DeviceCall(reqCtx, call)
			default:
				return map[string]any{"ok": true}, nil
			}
		}
		_ = peer.Serve(r.Context(), conn)
	}))

	bh := assistant.NewBusHub(assistant.BusOptions{
		ID: "assistant", Hub: wsSrv.URL, Token: "test-token", Devices: devs, Logf: safeBatchLogf(t),
	})
	svc := assistant.New(assistant.Options{
		ID: "assistant", Hub: bh, Devices: devs, Store: func() assistant.Store { return st },
		Modules: []modapi.Module{}, Logf: safeBatchLogf(t),
	})
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = bh.Serve(ctx, svc)
	}()
	t.Cleanup(func() {
		cancel()
		wsSrv.Close()
		<-serveDone
	})
	select {
	case env.peer = <-peerReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for BusHub peer")
	}
	var probe w.HTTPResponse
	if err := env.peer.Call(ctx, w.MethodHTTP, w.HTTPRequest{
		Method: http.MethodGet, Path: "/api/v1/interactions/history",
		Header: map[string][]string{assistant.RoleHeader: {"full"}},
	}, &probe); err != nil {
		t.Fatalf("bus readiness probe: %v", err)
	}
	env.svc = svc
	return env
}

func (e *withdrawBusEnv) httpPost(t *testing.T, path, lang, body string) (int, map[string]any) {
	t.Helper()
	hdr := map[string][]string{
		assistant.RoleHeader: {"full"},
		w.DeviceIDHeader:     {"dev_phone"},
		w.ClientHeader:       {"web/1"},
	}
	if lang != "" {
		hdr["Accept-Language"] = []string{lang}
	}
	var resp w.HTTPResponse
	if err := e.peer.Call(t.Context(), w.MethodHTTP, w.HTTPRequest{
		OwnerAnswer: true, Method: http.MethodPost, Path: path, Header: hdr, Body: []byte(body),
	}, &resp); err != nil {
		t.Fatalf("http POST %s: %v", path, err)
	}
	var out map[string]any
	_ = json.Unmarshal(resp.Body, &out)
	return resp.Status, out
}

func (e *withdrawBusEnv) startMessageSend(t *testing.T, ctx context.Context, session, key, text string) (proto.Interaction, <-chan proto.ToolResult) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"channel": "larkcli", "target": "oc_group_1", "text": text, "idempotency_key": key,
	})
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- e.svc.Tool(ctx, assistant.ToolCall{Name: "message_send", MachineID: "server", SessionID: session, Arguments: raw})
	}()
	select {
	case card := <-e.cards:
		return card, done
	case res := <-done:
		t.Fatalf("expected message_send card, got immediate result: %s", labResultText(res))
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for message_send card")
	}
	return proto.Interaction{}, nil
}

func callWithdraw(ctx context.Context, svc *assistant.Service, session, id, reason string) proto.ToolResult {
	args := map[string]any{"interaction_id": id}
	if reason != "" {
		args["reason"] = reason
	}
	raw, _ := json.Marshal(args)
	return svc.Tool(ctx, assistant.ToolCall{Name: "ask_user_withdraw", MachineID: "server", SessionID: session, Arguments: raw})
}

func TestMessageSendWithdrawOwnCardHTTP410AndFeishuNoCheckmark(t *testing.T) {
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})
	env := newWithdrawBusEnv(t, st)

	card, done := env.startMessageSend(t, t.Context(), "conv1", "key-w1", "Release v2 is ready.")

	// Cross-origin probes (even with empty reason!) MUST return not_owner without leaking state.
	for _, other := range []string{"main-1", "conv2"} {
		res := callWithdraw(t.Context(), env.svc, other, card.ID, "")
		if !res.IsError || !strings.Contains(labResultText(res), "not_owner") {
			t.Fatalf("cross-origin probe (%s) = err:%v %q, want not_owner", other, res.IsError, labResultText(res))
		}
	}
	// Own origin with empty reason is rejected without mutating state.
	emptyRes := callWithdraw(t.Context(), env.svc, "conv1", card.ID, "")
	if !emptyRes.IsError || !strings.Contains(labResultText(emptyRes), "reason is required") {
		t.Fatalf("empty reason = err:%v %q", emptyRes.IsError, labResultText(emptyRes))
	}

	// Own origin withdraws with reason -> succeeds and unblocks waiter with zero sends.
	okRes := callWithdraw(t.Context(), env.svc, "conv1", card.ID, "superseded by hotfix")
	if okRes.IsError {
		t.Fatalf("own withdraw failed: %s", labResultText(okRes))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(labResultText(okRes)), &body); err != nil {
		t.Fatalf("withdraw JSON %q: %v", labResultText(okRes), err)
	}
	if body["status"] != approvaldurable.WithdrawStatusWithdrawn || body["withdrawn"] != true || body["reason"] != "superseded by hotfix" {
		t.Fatalf("withdraw body = %+v", body)
	}
	select {
	case toolRes := <-done:
		if !toolRes.IsError || !strings.Contains(labResultText(toolRes), "withdrawn") {
			t.Fatalf("unblocked message_send = %+v", toolRes)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("message_send waiter did not unblock on withdraw")
	}
	if env.sendCount.Load() != 0 {
		t.Fatalf("withdrawn card sent %d messages", env.sendCount.Load())
	}

	// Repeated withdrawal is idempotent and preserves original reason.
	repeat := callWithdraw(t.Context(), env.svc, "conv1", card.ID, "second reason")
	if repeat.IsError {
		t.Fatalf("repeat withdraw failed: %s", labResultText(repeat))
	}
	var repeatBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(repeat)), &repeatBody)
	if repeatBody["status"] != approvaldurable.WithdrawStatusWithdrawn || repeatBody["idempotent"] != true || repeatBody["reason"] != "superseded by hotfix" {
		t.Fatalf("repeat withdraw body = %+v", repeatBody)
	}
	// Cross-origin probe after terminal withdrawal still returns not_owner.
	if crossAfter := callWithdraw(t.Context(), env.svc, "main-1", card.ID, "probe"); !crossAfter.IsError || !strings.Contains(labResultText(crossAfter), "not_owner") {
		t.Fatalf("post-withdraw cross-origin = %+v, want not_owner", crossAfter)
	}

	// Late HTTP Allow returns HTTP 410 approval_cancelled / withdrawn (no send!).
	code, httpBody := env.httpPost(t, "/api/v1/interactions/"+card.ID+"/resolve", "zh-Hans", `{"allow":true}`)
	assertGone410Body(t, "late withdrawn HTTP", code, httpBody, "approval_cancelled", "withdrawn", "这张卡片已经撤回了")
	if env.sendCount.Load() != 0 {
		t.Fatalf("late HTTP Allow after withdraw sent %d messages", env.sendCount.Load())
	}

	// Late Feishu callback returns warning toast + closed card without checkmark.
	ev, _ := json.Marshal(map[string]any{
		"action":  map[string]any{"value": map[string]any{"a": "ix", "id": card.ID, "allow": "1"}},
		"context": map[string]any{"open_message_id": "om_wd_cb", "open_chat_id": "oc_wd"},
	})
	resp, err := env.svc.FeishuAction(t.Context(), assistant.FeishuAction{Event: ev, Action: "owner_wd"})
	if err != nil || resp == nil || resp.Toast == nil || resp.Card == nil {
		t.Fatalf("FeishuAction after withdraw = (%+v, %v)", resp, err)
	}
	if resp.Toast.Type != "warning" || resp.Toast.Content != "This card was withdrawn" {
		t.Fatalf("withdrawn toast = %+v", resp.Toast)
	}
	rawCard, _ := json.Marshal(resp.Card.Data)
	if cs := string(rawCard); strings.Contains(cs, "✓") || !strings.Contains(cs, "This card was withdrawn") {
		t.Fatalf("withdrawn card = %s", cs)
	}
}

func TestMessageSendWithdrawOwnerEngagedAlreadySentDeniedAndWhitelist(t *testing.T) {
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})
	env := newWithdrawBusEnv(t, st)

	// 1. Owner engaged via clarify -> returns owner_engaged (while cross-origin still returns not_owner!).
	card1, done1 := env.startMessageSend(t, t.Context(), "conv1", "key-eng", "Question draft.")
	qCode, qBody := env.httpPost(t, "/api/v1/interactions/"+card1.ID+"/clarify", "en", `{"text":"Wait, which env?"}`)
	if qCode != http.StatusOK {
		t.Fatalf("clarify question = (%d, %+v)", qCode, qBody)
	}
	clarRes := <-done1
	if clarRes.IsError || !strings.Contains(labResultText(clarRes), card1.ID) || !strings.Contains(labResultText(clarRes), "ask_user_withdraw") {
		t.Fatalf("clarified message_send return = %q, want interaction_id + ask_user_withdraw", labResultText(clarRes))
	}
	if cross := callWithdraw(t.Context(), env.svc, "conv2", card1.ID, ""); !cross.IsError || !strings.Contains(labResultText(cross), "not_owner") {
		t.Fatalf("cross-origin during owner_engaged = %+v, want not_owner", cross)
	}
	engRes := callWithdraw(t.Context(), env.svc, "conv1", card1.ID, "never mind")
	if engRes.IsError {
		t.Fatalf("owner_engaged returned error: %s", labResultText(engRes))
	}
	var engBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(engRes)), &engBody)
	if engBody["status"] != approvaldurable.WithdrawStatusOwnerEngaged || engBody["withdrawn"] != false {
		t.Fatalf("owner_engaged body = %+v", engBody)
	}

	// 2. Owner approves card1 -> later withdraw returns already_sent with outbound_event_id!
	allowCode, allowBody := env.httpPost(t, "/api/v1/interactions/"+card1.ID+"/resolve", "en", `{"allow":true}`)
	if allowCode != http.StatusOK {
		t.Fatalf("allow card1 = (%d, %+v)", allowCode, allowBody)
	}
	sentRes := callWithdraw(t.Context(), env.svc, "conv1", card1.ID, "too late")
	if sentRes.IsError {
		t.Fatalf("already_sent returned error: %s", labResultText(sentRes))
	}
	var sentBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(sentRes)), &sentBody)
	if sentBody["status"] != approvaldurable.WithdrawStatusAlreadySent || sentBody["withdrawn"] != false || !strings.HasPrefix(sentBody["outbound_event_id"].(string), "obe_") {
		t.Fatalf("already_sent body = %+v", sentBody)
	}

	// 3. Owner denies card2 -> later withdraw returns already_denied!
	card2, done2 := env.startMessageSend(t, t.Context(), "conv1", "key-den", "Denied draft.")
	denyCode, denyBody := env.httpPost(t, "/api/v1/interactions/"+card2.ID+"/resolve", "en", `{"allow":false}`)
	if denyCode != http.StatusOK {
		t.Fatalf("deny card2 = (%d, %+v)", denyCode, denyBody)
	}
	<-done2
	denRes := callWithdraw(t.Context(), env.svc, "conv1", card2.ID, "too late")
	if denRes.IsError {
		t.Fatalf("already_denied returned error: %s", labResultText(denRes))
	}
	var denBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(denRes)), &denBody)
	if denBody["status"] != approvaldurable.WithdrawStatusAlreadyDenied || denBody["withdrawn"] != false {
		t.Fatalf("already_denied body = %+v", denBody)
	}

	// 4. Non-whitelisted persona_settings approval card is strictly rejected even from same origin.
	setDone := make(chan proto.ToolResult, 1)
	go func() {
		setDone <- callSettingsTool(t.Context(), env.svc, "conv1", json.RawMessage(menuSet))
	}()
	setCard := <-env.cards
	if setWD := callWithdraw(t.Context(), env.svc, "conv1", setCard.ID, "obsolete"); !setWD.IsError {
		t.Fatalf("persona_settings withdrawal unexpectedly succeeded: %s", labResultText(setWD))
	}
	_, _ = env.httpPost(t, "/api/v1/interactions/"+setCard.ID+"/resolve", "en", `{"allow":false}`)
	<-setDone
}

func TestMessageSendD2CoalescingSelfViewAndCompactRecovery(t *testing.T) {
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "conv1"})
	env := newWithdrawBusEnv(t, st)

	card1, done1 := env.startMessageSend(t, t.Context(), "conv1", "d2-k1", "Deploy v3 at 15:00.")

	// Self-view in <persona-context>: own conversation sees card1; unrelated conversation does not.
	ownCtx := env.svc.Context(t.Context(), assistant.ContextParams{MachineID: "server", SessionID: "conv1"})
	if !strings.Contains(ownCtx.Text, card1.ID) || !strings.Contains(ownCtx.Text, "ask_user_withdraw") {
		t.Fatalf("own context missing pending message_send summary: %q", ownCtx.Text)
	}
	otherCtx := env.svc.Context(t.Context(), assistant.ContextParams{MachineID: "server", SessionID: "conv2"})
	if strings.Contains(otherCtx.Text, card1.ID) {
		t.Fatalf("other conversation context leaked card1 %s: %q", card1.ID, otherCtx.Text)
	}
	// Compact recovery Waits includes card1 for conv1.
	recCtx := env.svc.Context(t.Context(), assistant.ContextParams{MachineID: "server", SessionID: "conv1", RecoveryOnly: true, RecoveryID: "rec-d2"})
	if !strings.Contains(recCtx.Recovery, card1.ID) {
		t.Fatalf("compact recovery missing pending message_send %s: %q", card1.ID, recCtx.Recovery)
	}

	// Same key + same payload -> coalesces onto card1.
	rawSame, _ := json.Marshal(map[string]any{"channel": "larkcli", "target": "oc_group_1", "text": "Deploy v3 at 15:00.", "idempotency_key": "d2-k1"})
	coal1 := env.svc.Tool(t.Context(), assistant.ToolCall{Name: "message_send", MachineID: "server", SessionID: "conv1", Arguments: rawSame})
	if coal1.IsError {
		t.Fatalf("same key/payload coalesce error: %s", labResultText(coal1))
	}
	var c1 map[string]any
	_ = json.Unmarshal([]byte(labResultText(coal1)), &c1)
	if c1["coalesced"] != true || c1["interaction_id"] != card1.ID || c1["pending_action_id"] != card1.ID {
		t.Fatalf("coalesce(same key) = %+v, want interaction_id=%s", c1, card1.ID)
	}

	// Same key + DIFFERENT payload -> explicit conflict error!
	rawDiff, _ := json.Marshal(map[string]any{"channel": "larkcli", "target": "oc_group_1", "text": "Deploy v4 at 16:00.", "idempotency_key": "d2-k1"})
	conflict := env.svc.Tool(t.Context(), assistant.ToolCall{Name: "message_send", MachineID: "server", SessionID: "conv1", Arguments: rawDiff})
	if !conflict.IsError || !strings.Contains(labResultText(conflict), "conflict") {
		t.Fatalf("same key different payload = err:%v %q, want conflict", conflict.IsError, labResultText(conflict))
	}

	// NEW key + SAME payload from SAME origin -> coalesces onto card1!
	rawNewKey, _ := json.Marshal(map[string]any{"channel": "larkcli", "target": "oc_group_1", "text": "Deploy v3 at 15:00.", "idempotency_key": "d2-k2"})
	coal2 := env.svc.Tool(t.Context(), assistant.ToolCall{Name: "message_send", MachineID: "server", SessionID: "conv1", Arguments: rawNewKey})
	if coal2.IsError {
		t.Fatalf("new key same payload coalesce error: %s", labResultText(coal2))
	}
	var c2 map[string]any
	_ = json.Unmarshal([]byte(labResultText(coal2)), &c2)
	if c2["coalesced"] != true || c2["interaction_id"] != card1.ID {
		t.Fatalf("coalesce(new key) = %+v, want interaction_id=%s", c2, card1.ID)
	}

	// Cross-session SAME target + SAME payload -> NEVER coalesces (gets its own card2)!
	card2, done2 := env.startMessageSend(t, t.Context(), "conv2", "d2-other", "Deploy v3 at 15:00.")
	if card2.ID == card1.ID {
		t.Fatalf("cross-session coalesced onto %s", card1.ID)
	}
	_ = callWithdraw(t.Context(), env.svc, "conv2", card2.ID, "cleanup")
	<-done2

	// Withdraw card1 -> self-view is clean, and resubmitting with SAME key d2-k1 creates a fresh card!
	if wd := callWithdraw(t.Context(), env.svc, "conv1", card1.ID, "revised timing"); wd.IsError {
		t.Fatalf("withdraw card1: %s", labResultText(wd))
	}
	<-done1
	afterCtx := env.svc.Context(t.Context(), assistant.ContextParams{MachineID: "server", SessionID: "conv1"})
	if strings.Contains(afterCtx.Text, "Pending message_send approvals") {
		t.Fatalf("context still shows pending summary after withdraw: %q", afterCtx.Text)
	}
	card3, done3 := env.startMessageSend(t, t.Context(), "conv1", "d2-k1", "Deploy v3 at 15:00.")
	if card3.ID == card1.ID {
		t.Fatalf("fresh card after withdraw reused ID %s", card1.ID)
	}
	// Approve card3 -> completed. New key with SAME text is NOT coalesced onto completed card3!
	if code, _ := env.httpPost(t, "/api/v1/interactions/"+card3.ID+"/resolve", "en", `{"allow":true}`); code != http.StatusOK {
		t.Fatalf("approve card3 failed: %d", code)
	}
	<-done3
	card4, done4 := env.startMessageSend(t, t.Context(), "conv1", "d2-k3", "Deploy v3 at 15:00.")
	if card4.ID == card3.ID {
		t.Fatalf("new key coalesced onto completed card %s", card3.ID)
	}
	_ = callWithdraw(t.Context(), env.svc, "conv1", card4.ID, "cleanup")
	<-done4
}

func TestMessageSendWithdrawAcrossLogicalRotationAndRealPostgresCAS(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	st := repositorystore.New(database)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})

	// Create a logical conversation (server, conv-rot) with retired segment conv-rot and active segment seg-2.
	ctx := t.Context()
	if _, err := observer.Exec(ctx, `
		INSERT INTO logical_conversations (machine_id, session_id, epoch, history, projection_version, revision)
		VALUES ('server', 'conv-rot', 2, 'h1', 1, 1);
		INSERT INTO conversation_segments (id, logical_machine, logical_session, ordinal, machine_id, session_id, engine, source_history, seq_offset, state)
		VALUES
			('seg_old', 'server', 'conv-rot', 1, 'server', 'conv-rot', 'claude', 'h1', 0, 'retired'),
			('seg_new', 'server', 'conv-rot', 2, 'server', 'seg-2', 'claude', 'h2', 10, 'active');
	`); err != nil {
		t.Fatalf("seed logical conversation: %v", err)
	}

	// 0. Seed an orphaned composing row BEFORE booting the manager so startup FleetUp ->
	// restoreInteractions -> ReconcileInterruptedWithAbort cancels it on real Postgres.
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := database.ReservePreparedApprovalComposing(ctx, db.PreparedApprovalLifecycle{
		InteractionID: "ix_pg_orphan_1", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		Family: approvalops.FamilyMessageSend, ToolName: "message_send",
		MachineID: "server", SessionID: "seg-2",
		LogicalMachine: "server", LogicalSession: "conv-rot",
		TargetKey:        approvaldurable.MessageSendTargetKey("larkcli", "oc_group_1", "", false, ""),
		DraftPayloadHash: "hash-orphan-1", SendID: "outbound:orphan1", IdempotencyToken: "outbound:orphan1:ix_pg_orphan_1",
	}); err != nil {
		t.Fatalf("ReservePreparedApprovalComposing(orphan): %v", err)
	}

	env := newWithdrawBusEnv(t, st,
		proto.Session{MachineID: "server", SessionID: "conv-rot", Assistant: true, Status: proto.StatusIdle},
		proto.Session{MachineID: "server", SessionID: "seg-2", Assistant: true, Status: proto.StatusIdle},
		proto.Session{MachineID: "server", SessionID: "conv-other", Assistant: true, Status: proto.StatusIdle},
	)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		orphanRow, found, err := database.GetPreparedApprovalLifecycle(ctx, "ix_pg_orphan_1")
		if err == nil && found && orphanRow.State == db.PreparedApprovalCancelled {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("startup did not reconcile orphan composing row: found=%v state=%q err=%v", found, orphanRow.State, err)
		case <-ticker.C:
		}
	}

	// 1. Seed a live composing reservation originally created on retired segment conv-rot (same logical root conv-rot).
	if err := database.ReservePreparedApprovalComposing(ctx, db.PreparedApprovalLifecycle{
		InteractionID: "ix_pg_comp_1", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		Family: approvalops.FamilyMessageSend, ToolName: "message_send",
		MachineID: "server", SessionID: "conv-rot",
		LogicalMachine: "server", LogicalSession: "conv-rot",
		TargetKey:        approvaldurable.MessageSendTargetKey("larkcli", "oc_group_1", "", false, ""),
		DraftPayloadHash: "hash-rot-1", SendID: "outbound:rot1", IdempotencyToken: "outbound:rot1:ix_pg_comp_1",
	}); err != nil {
		t.Fatalf("ReservePreparedApprovalComposing: %v", err)
	}

	// Retired segment calling directly is rejected!
	if ret := callWithdraw(ctx, env.svc, "conv-rot", "ix_pg_comp_1", "retired attempt"); !ret.IsError {
		t.Fatalf("retired segment was allowed to withdraw: %s", labResultText(ret))
	}
	// Active segment seg-2 of the SAME logical conversation succeeds in withdrawing ix_pg_comp_1!
	actRes := callWithdraw(ctx, env.svc, "seg-2", "ix_pg_comp_1", "rotated segment withdrew")
	if actRes.IsError {
		t.Fatalf("active rotated segment withdraw failed: %s", labResultText(actRes))
	}
	var actBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(actRes)), &actBody)
	if actBody["status"] != approvaldurable.WithdrawStatusWithdrawn || actBody["withdrawn"] != true {
		t.Fatalf("rotated withdraw body = %+v", actBody)
	}
	// Late promotion on withdrawn composing row MUST fail (anti-resurrection!).
	promoted, state, err := database.PromotePreparedApprovalFromComposing(ctx, "ix_pg_comp_1", now, now.Add(2*time.Hour), []byte(`{"ok":true}`))
	if err != nil || promoted || state != db.PreparedApprovalWithdrawn {
		t.Fatalf("Promote after withdraw = (promoted=%v, state=%q, err=%v), want (false, withdrawn, nil)", promoted, state, err)
	}

	// 2. Concurrent Allow vs Withdraw race on real Postgres: strictly at most one winner!
	card, done := env.startMessageSend(t, ctx, "seg-2", "pg-race-1", "Race draft.")
	start := make(chan struct{})
	var httpCode int
	var httpBody map[string]any
	var wdRes proto.ToolResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		httpCode, httpBody = env.httpPost(t, "/api/v1/interactions/"+card.ID+"/resolve", "en", `{"allow":true}`)
	}()
	go func() {
		defer wg.Done()
		<-start
		wdRes = callWithdraw(ctx, env.svc, "seg-2", card.ID, "race withdraw")
	}()
	close(start)
	wg.Wait()
	<-done

	var wdBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(wdRes)), &wdBody)
	sends := env.sendCount.Load()
	switch {
	case sends == 1:
		if httpCode != http.StatusOK || wdBody["status"] != approvaldurable.WithdrawStatusAlreadySent {
			t.Fatalf("send won race but inconsistent outcomes: http=%d body=%+v wd=%+v", httpCode, httpBody, wdBody)
		}
	case sends == 0:
		if httpCode != http.StatusGone || wdBody["status"] != approvaldurable.WithdrawStatusWithdrawn {
			t.Fatalf("withdraw won race but inconsistent outcomes: http=%d body=%+v wd=%+v", httpCode, httpBody, wdBody)
		}
	default:
		t.Fatalf("unexpected send count %d", sends)
	}
}

func TestMessageSendWithdrawOneShotQuestionMap(t *testing.T) {
	// P1-3: Session "oneshot-conv" is NOT listed in fleetHub.sessions -> waitPreparedCard falls back
	// to waitOneShotPreparedCard -> s.ask (card stored in s.questions.m).
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})
	env := newWithdrawBusEnv(t, st)

	card, done := env.startMessageSend(t, t.Context(), "oneshot-conv", "os-k1", "One-shot message draft.")

	// Cross-origin probe MUST return uniform not_owner without leaking "is a permission".
	cross := callWithdraw(t.Context(), env.svc, "conv2", card.ID, "")
	if !cross.IsError || !strings.Contains(labResultText(cross), "not_owner") || strings.Contains(labResultText(cross), "permission") {
		t.Fatalf("cross-origin one-shot withdraw = err:%v %q, want uniform not_owner", cross.IsError, labResultText(cross))
	}
	// Same-origin with empty reason is rejected.
	empty := callWithdraw(t.Context(), env.svc, "oneshot-conv", card.ID, "")
	if !empty.IsError || !strings.Contains(labResultText(empty), "reason is required") {
		t.Fatalf("same-origin empty reason = err:%v %q", empty.IsError, labResultText(empty))
	}
	// Same-origin with reason withdraws cleanly, wakes s.ask, and never sends.
	okRes := callWithdraw(t.Context(), env.svc, "oneshot-conv", card.ID, "no longer needed")
	if okRes.IsError {
		t.Fatalf("same-origin one-shot withdraw failed: %s", labResultText(okRes))
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(labResultText(okRes)), &body)
	if body["status"] != approvaldurable.WithdrawStatusWithdrawn || body["withdrawn"] != true {
		t.Fatalf("one-shot withdraw body = %+v", body)
	}
	<-done
	if env.sendCount.Load() != 0 {
		t.Fatalf("sendCount = %d after one-shot withdraw, want 0", env.sendCount.Load())
	}
}

func TestMessageSendD2ConcurrentCallsProduceSingleCard(t *testing.T) {
	// P1-6: Concurrent identical message_send calls from the same origin serialize check+persist
	// so strictly 1 card is created and all sibling calls coalesce onto its interaction_id.
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})
	env := newWithdrawBusEnv(t, st)

	const n = 4
	start := make(chan struct{})
	results := make(chan proto.ToolResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{
				"channel": "larkcli", "target": "oc_group_1",
				"text": "Concurrent D2 draft.", "idempotency_key": "d2-conc-" + string(rune('a'+idx)),
			})
			<-start
			results <- env.svc.Tool(t.Context(), assistant.ToolCall{Name: "message_send", MachineID: "server", SessionID: "conv1", Arguments: raw})
		}(i)
	}
	close(start)

	var card proto.Interaction
	select {
	case card = <-env.cards:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for single D2 card")
	}

	// Collect the n-1 coalesced sibling calls BEFORE withdrawing the winner card!
	coalesced := 0
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for coalesced < n-1 {
		select {
		case res := <-results:
			if res.IsError {
				t.Fatalf("concurrent D2 call errored: %s", labResultText(res))
			}
			var body map[string]any
			_ = json.Unmarshal([]byte(labResultText(res)), &body)
			if body["coalesced"] != true || body["interaction_id"] != card.ID {
				t.Fatalf("sibling result = %+v, want coalesced onto %s", body, card.ID)
			}
			coalesced++
		case extra := <-env.cards:
			t.Fatalf("duplicate card created concurrently: %s (first was %s)", extra.ID, card.ID)
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d coalesced siblings (got %d)", n-1, coalesced)
		}
	}
	// Withdraw the single card so the winning caller finishes cleanly.
	if wd := callWithdraw(t.Context(), env.svc, "conv1", card.ID, "done"); wd.IsError {
		t.Fatalf("withdraw cleanup failed: %s", labResultText(wd))
	}
	wg.Wait()
	select {
	case extra := <-env.cards:
		t.Fatalf("unexpected extra card %s after cleanup", extra.ID)
	default:
	}
}

func TestMessageSendWithdrawDuringSlowAllowReturnsExecutionInProgress(t *testing.T) {
	// P1-8: While Allow's outbound send is actively executing, ask_user_withdraw returns
	// execution_in_progress promptly rather than blocking indefinitely or fabricating cancelled.
	st := newWithdrawMemStore(t)
	g.Put(t, st, settings.ProfileKey, assistant.Settings{PinnedDirectionsMigrated: true, MachineID: "server", Main: "main-1"})
	env := newWithdrawBusEnv(t, st)
	inSend := make(chan struct{})
	releaseSend := make(chan struct{})
	var closeOnce sync.Once
	env.sendDelay = func() {
		closeOnce.Do(func() { close(inSend) })
		<-releaseSend
	}

	card, done := env.startMessageSend(t, t.Context(), "conv1", "slow-allow-1", "Slow send draft.")
	allowDone := make(chan int, 1)
	go func() {
		code, _ := env.httpPost(t, "/api/v1/interactions/"+card.ID+"/resolve", "en", `{"allow":true}`)
		allowDone <- code
	}()
	select {
	case <-inSend:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for slow Allow to enter send")
	}

	wdRes := callWithdraw(t.Context(), env.svc, "conv1", card.ID, "try withdraw mid-send")
	if wdRes.IsError {
		close(releaseSend)
		t.Fatalf("withdraw during slow allow errored: %s", labResultText(wdRes))
	}
	var wdBody map[string]any
	_ = json.Unmarshal([]byte(labResultText(wdRes)), &wdBody)
	if wdBody["status"] != approvaldurable.WithdrawStatusExecutionInProgress || wdBody["withdrawn"] != false {
		close(releaseSend)
		t.Fatalf("withdraw during slow allow = %+v, want execution_in_progress", wdBody)
	}
	close(releaseSend)
	if code := <-allowDone; code != http.StatusOK {
		t.Fatalf("slow allow HTTP = %d, want 200", code)
	}
	<-done
}
