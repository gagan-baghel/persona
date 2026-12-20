package integration_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

type a2aStoreMem struct {
	*platformtest.MemStore
	mu     sync.Mutex
	tracks []db.Track
	rows   map[string]db.A2ARow
	byReq  map[[2]string]string
}

func (st *a2aStoreMem) Tracks(context.Context) ([]db.Track, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.tracks), nil
}
func (st *a2aStoreMem) taskCount() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.rows)
}
func (st *a2aStoreMem) taskByID(id string) (db.A2ARow, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	r, ok := st.rows[id]
	return r, ok
}
func (st *a2aStoreMem) A2ACreate(_ context.Context, row db.A2ARow) (*db.A2ARow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if id, ok := st.byReq[[2]string{row.Owner, row.Request}]; ok {
		got := st.rows[id]
		return &got, nil
	}
	row.Revision, row.Created = 1, time.Now().UTC()
	st.rows[row.ID] = row
	st.byReq[[2]string{row.Owner, row.Request}] = row.ID
	got := row
	return &got, nil
}
func (st *a2aStoreMem) A2ARequest(_ context.Context, owner, req string) (*db.A2ARow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	id, ok := st.byReq[[2]string{owner, req}]
	if !ok {
		return nil, nil
	}
	got := st.rows[id]
	return &got, nil
}
func (st *a2aStoreMem) A2AGet(_ context.Context, id string) (*db.A2ARow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	r, ok := st.rows[id]
	if !ok {
		return nil, nil
	}
	return &r, nil
}
func (st *a2aStoreMem) A2AList(context.Context, string, string, string, string, string, string, bool, *time.Time, int) ([]db.A2ARow, error) {
	return nil, nil
}
func (st *a2aStoreMem) A2ACount(context.Context, string, string, string, string, string, *time.Time) (int, error) {
	return st.taskCount(), nil
}
func (st *a2aStoreMem) A2AUpdate(_ context.Context, row *db.A2ARow, _ time.Time, _ *time.Time) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cur, ok := st.rows[row.ID]
	if !ok || cur.Revision != row.Revision {
		return false, nil
	}
	row.Revision++
	st.rows[row.ID] = *row
	return true, nil
}
func (st *a2aStoreMem) A2AClaim(context.Context, int) ([]db.A2ARow, error) { return nil, nil }
func (st *a2aStoreMem) A2AReady(context.Context, string, string) error     { return nil }
func (st *a2aStoreMem) A2ADispatches(context.Context, string, string, string, time.Time) ([]db.A2ARow, error) {
	return nil, nil
}
func (st *a2aStoreMem) A2ALaunchesForTargets(context.Context, string, []string) ([]db.A2ARow, error) {
	return nil, nil
}

type a2aSpyHub struct {
	mu       sync.Mutex
	hello    assistantwire.Hello
	devices  []assistantwire.Device
	sessions map[string][]proto.Session
	seenCard map[string]bool
	cards    chan proto.Interaction
	starts   int
}

func (h *a2aSpyHub) setLaunchAllowed(v bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hello.Agents.A2A.Launch = &v
}
func (h *a2aSpyHub) Hello(context.Context) (assistantwire.Hello, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hello, nil
}
func (h *a2aSpyHub) DeviceCall(_ context.Context, call assistantwire.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch call.Method {
	case assistantwire.DeviceDevicesList:
		return json.Marshal(map[string]any{"devices": h.devices, "complete": true})
	case assistantwire.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	case assistantwire.DeviceSessionGet:
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &req)
		for _, sess := range h.sessions[call.Device] {
			if sess.SessionID == req.SessionID {
				return json.Marshal(map[string]any{"ok": true, "session": sess})
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case assistantwire.DeviceLaunchersList:
		return json.Marshal(map[string]any{"launchers": []proto.Launcher{{Name: "claude", Agent: "claude"}}})
	case assistantwire.DeviceLaunchersModels:
		return json.Marshal(proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: "claude-default"}}})
	case assistantwire.DeviceSessionStart:
		h.starts++
		return json.Marshal(map[string]any{"ok": true, "session": proto.Session{SessionID: "started-0001", Status: proto.StatusIdle}})
	default:
		return json.RawMessage(`{}`), nil
	}
}
func (*a2aSpyHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*a2aSpyHub) AppCall(context.Context, assistantwire.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*a2aSpyHub) NotifyRequest(context.Context, assistantwire.NotifyRequest) (assistantwire.NotifyResult, error) {
	return assistantwire.NotifyResult{OK: true}, nil
}
func (*a2aSpyHub) Broadcast(context.Context, assistantwire.Broadcast)       {}
func (*a2aSpyHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *a2aSpyHub) recordCard(ix proto.Interaction) {
	if ix.ID == "" {
		return
	}
	h.mu.Lock()
	if !h.seenCard[ix.ID] {
		h.seenCard[ix.ID] = true
		select {
		case h.cards <- ix:
		default:
		}
	}
	h.mu.Unlock()
}
func (h *a2aSpyHub) Tell(event string, payload any) error {
	if event == assistantwire.EventFleetInteraction {
		if fi, ok := payload.(assistantwire.FleetInteraction); ok {
			h.recordCard(fi.Interaction)
		}
	}
	return nil
}
func (h *a2aSpyHub) Snapshot(_ context.Context, snap assistantwire.Snapshot) (assistantwire.SnapshotResult, error) {
	for _, ix := range snap.Interactions {
		h.recordCard(ix)
	}
	return assistantwire.SnapshotResult{}, nil
}
func (h *a2aSpyHub) cardCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.seenCard)
}
func (h *a2aSpyHub) startCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.starts
}

type a2aSpyDevices struct {
	assistant.Devices
	hub *a2aSpyHub
}

func (*a2aSpyDevices) Canonical(id string) string { return id }
func (*a2aSpyDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}
func (*a2aSpyDevices) ConnectedAt(string) time.Time       { return time.Time{} }
func (*a2aSpyDevices) Shown(string) (devices.Shown, bool) { return devices.Shown{}, false }
func (*a2aSpyDevices) Watched(string, string) bool        { return false }
func (d *a2aSpyDevices) Has(id string) bool               { _, ok := d.Summary(id); return ok }
func (d *a2aSpyDevices) List() []devices.Summary {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	out := make([]devices.Summary, 0, len(d.hub.devices))
	for _, dev := range d.hub.devices {
		out = append(out, devices.Summary{ID: dev.ID, Name: dev.Name, Home: dev.Home, Online: dev.Online, Reachable: dev.Reachable})
	}
	return out
}
func (d *a2aSpyDevices) Summary(id string) (devices.Summary, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, dev := range d.hub.devices {
		if dev.ID == id {
			return devices.Summary{ID: dev.ID, Name: dev.Name, Home: dev.Home, Online: dev.Online, Reachable: dev.Reachable}, true
		}
	}
	return devices.Summary{}, false
}
func (d *a2aSpyDevices) Sessions(id string) ([]proto.Session, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	rows, ok := d.hub.sessions[id]
	return slices.Clone(rows), ok
}
func (d *a2aSpyDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(dst, rows...), ok
}
func (d *a2aSpyDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	out := rows[:0]
	for i := range rows {
		if keep(&rows[i]) {
			out = append(out, rows[i])
		}
	}
	return out, ok
}
func (d *a2aSpyDevices) Session(id, session string) (proto.Session, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, row := range d.hub.sessions[id] {
		if row.SessionID == session {
			return row, true
		}
	}
	return proto.Session{}, false
}
func (d *a2aSpyDevices) CallNode(ctx context.Context, machine, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.hub.DeviceCall(ctx, assistantwire.DeviceCall{Device: machine, Method: method, Params: params})
}

func newA2AConfirmService(t *testing.T) (*assistant.Service, *a2aSpyHub, *a2aStoreMem) {
	t.Helper()
	st := &a2aStoreMem{
		MemStore: &platformtest.MemStore{},
		tracks:   []db.Track{{Slug: "qa-money", Kind: "space", Title: "QA money", Template: "space", DefaultCategories: []string{"finance"}, Revision: 1}},
		rows:     map[string]db.A2ARow{},
		byReq:    map[[2]string]string{},
	}
	ctx := t.Context()
	if err := st.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "mac", Main: "main-0001"}); err != nil {
		t.Fatal(err)
	}
	rec := models.ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-default"}}
	for _, id := range []string{"assistant", "agent.new"} {
		if err := st.PutSetting(ctx, models.ModelRecordKey(id), rec); err != nil {
			t.Fatal(err)
		}
	}
	hub := &a2aSpyHub{
		hello: assistantwire.Hello{
			Owner:     "owner",
			Assistant: assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}},
			Agents:    assistantwire.AgentsConfig{A2A: assistantwire.A2AConfig{Machines: []string{"mac", "box"}}},
		},
		devices: []assistantwire.Device{
			{ID: "mac", Name: "Mac", Home: "/home/me", Online: true, Reachable: true},
			{ID: "box", Name: "Box", Home: "/home/me", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"mac": {
				{SessionID: "main-0001", MachineID: "mac", Cwd: "/home/me/.persona/assistant", Assistant: true, Status: proto.StatusIdle, Agent: "claude"},
				{SessionID: "health-0001", MachineID: "mac", Cwd: "/home/me/.persona/health", Assistant: true, Space: identity.SpaceHealth, Status: proto.StatusIdle, Agent: "claude", PermissionMode: "bypassPermissions"},
				{SessionID: "finance-0001", MachineID: "mac", Cwd: "/home/me/.persona/tracks/qa-money", Assistant: true, Space: "qa-money", Status: proto.StatusIdle, Agent: "claude", PermissionMode: "bypassPermissions"},
			},
			"box": {{SessionID: "peer-0001", MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle, Agent: "claude", Capabilities: &proto.SessionCapabilities{Send: true, Read: true}}},
		},
		seenCard: map[string]bool{},
		cards:    make(chan proto.Interaction, 32),
	}
	svc := assistant.New(assistant.Options{
		Hub: hub, Devices: &a2aSpyDevices{hub: hub}, Store: func() assistant.Store { return st }, Logf: func(string, ...any) {},
	})
	return svc, hub, st
}

func callA2ASend(t *testing.T, ctx context.Context, svc *assistant.Service, sessionID string, args map[string]any) (bool, string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"session_id": sessionID, "assistant": true, "name": "a2a_send", "args": args})
	if err != nil {
		t.Fatal(err)
	}
	out, handled, err := svc.NodeRequest(ctx, "mac", "mcp.call", raw)
	if err != nil || !handled {
		t.Fatalf("NodeRequest(mcp.call a2a_send) handled=%v err=%v", handled, err)
	}
	res := out.(proto.ToolResult)
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	return res.IsError, b.String()
}

// Isolated/health space calls to a2a_send with deterministically invalid launch directories or parameters
// must fail immediately with their clear error and create zero outbound confirmation cards.
func TestA2ASendRejectsInvalidLaunchBeforeConfirmInIsolatedSpaces(t *testing.T) {
	svc, hub, st := newA2AConfirmService(t)
	ctx := t.Context()

	cases := []struct {
		name, caller, wantErr string
		args                  map[string]any
	}{
		{"health_root_abs", "health-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "/home/me/.persona/health", "message_id": "m-hr-abs", "text": "Review synthetic sleep log."}},
		{"health_root_tilde", "health-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "~/.persona/health", "message_id": "m-hr-tilde", "text": "Review synthetic sleep log."}},
		{"assistant_root_abs", "health-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "/home/me/.persona/assistant", "message_id": "m-ar-abs", "text": "Review synthetic sleep log."}},
		{"assistant_root_tilde", "health-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "~/.persona/assistant", "message_id": "m-ar-tilde", "text": "Review synthetic sleep log."}},
		{"health_non_work_subdir", "health-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "/home/me/.persona/health/notes", "message_id": "m-h-notes", "text": "Review synthetic sleep log."}},
		{"isolated_space_root", "finance-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "/home/me/.persona/tracks/qa-money", "message_id": "m-f-root", "text": "Review synthetic budget."}},
		{"isolated_space_non_work", "finance-0001", "an assistant or space root folder cannot host an A2A Agent", map[string]any{"machine_id": "box", "cwd": "/home/me/.persona/tracks/qa-money/scratch", "message_id": "m-f-sub", "text": "Review synthetic budget."}},
		{"cwd_with_session_id", "health-0001", "invalid A2A request", map[string]any{"machine_id": "box", "session_id": "peer-0001", "cwd": "/code/app", "message_id": "m-sess", "text": "Check sleep."}},
		{"cwd_with_context_id", "health-0001", "invalid A2A request", map[string]any{"machine_id": "box", "context_id": "ctx-1", "cwd": "/code/app", "message_id": "m-ctx", "text": "Check sleep."}},
		{"blank_cwd", "health-0001", "A2A is unavailable for this session", map[string]any{"machine_id": "box", "cwd": "   ", "message_id": "m-blank", "text": "Check sleep."}},
		{"missing_machine_id", "health-0001", "A2A is unavailable for this session", map[string]any{"cwd": "/code/app", "message_id": "m-nomach", "text": "Check sleep."}},
		{"unknown_machine_id", "health-0001", "A2A is unavailable for this session", map[string]any{"machine_id": "ghost-box", "cwd": "/code/app", "message_id": "m-ghost", "text": "Check sleep."}},
		{"malformed_context_id", "health-0001", "invalid A2A request", map[string]any{"machine_id": "box", "session_id": "peer-0001", "context_id": "bad context", "message_id": "m-badctx", "text": "Check sleep."}},
		{"unattested_perm_escalation", "health-0001", "invalid A2A request", map[string]any{"machine_id": "box", "cwd": "/code/app", "permission_mode": "bypassPermissions", "message_id": "m-perm", "text": "Check sleep."}},
		{"deny_main_read_hidden", "health-0001", "A2A is unavailable for this session", map[string]any{"machine_id": "mac", "session_id": "finance-0001", "message_id": "m-hidden", "text": "Check sleep."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			isErr, got := callA2ASend(t, callCtx, svc, tc.caller, tc.args)
			if !isErr || !strings.Contains(got, tc.wantErr) {
				t.Fatalf("a2a_send(%s) isError=%v text=%q, want %q", tc.name, isErr, got, tc.wantErr)
			}
			if hub.cardCount() != 0 {
				t.Fatalf("a2a_send(%s) raised %d confirmation cards, want 0", tc.name, hub.cardCount())
			}
		})
	}

	t.Run("launch_disabled_config", func(t *testing.T) {
		hub.setLaunchAllowed(false)
		defer hub.setLaunchAllowed(true)
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		isErr, got := callA2ASend(t, callCtx, svc, "health-0001", map[string]any{"machine_id": "box", "cwd": "/code/app", "message_id": "m-disabled", "text": "Check sleep."})
		if !isErr || !strings.Contains(got, "starting new A2A subagent sessions is disabled by configuration") || hub.cardCount() != 0 {
			t.Fatalf("launch disabled isErr=%v cards=%d text=%q", isErr, hub.cardCount(), got)
		}
	})

	if st.taskCount() != 0 || hub.startCount() != 0 {
		t.Fatalf("invalid calls created tasks=%d or started agents=%d, want 0/0", st.taskCount(), hub.startCount())
	}
}

// Valid launch directories from the Health space must still trigger the owner outbound confirmation card
// and preserve both decline and approve paths as well as idempotent retry after approval.
func TestA2ASendValidLaunchStillConfirmsApproveAndDecline(t *testing.T) {
	svc, hub, st := newA2AConfirmService(t)
	ctx := t.Context()

	awaitCard := func(t *testing.T) proto.Interaction {
		t.Helper()
		select {
		case card := <-hub.cards:
			return card
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for outbound confirmation card")
			return proto.Interaction{}
		}
	}

	t.Run("decline_valid_work_subdir", func(t *testing.T) {
		type res struct {
			isErr bool
			text  string
		}
		done := make(chan res, 1)
		go func() {
			isErr, text := callA2ASend(t, ctx, svc, "health-0001", map[string]any{
				"machine_id": "box", "cwd": "/home/me/.persona/health/work/analysis", "message_id": "health-decline", "text": "Summarize synthetic sleep duration 7h.",
			})
			done <- res{isErr, text}
		}()
		card := awaitCard(t)
		if !card.OwnerProposal || card.ToolName != "a2a_send" || card.SessionID != "health-0001" {
			t.Fatalf("unexpected confirmation card: %+v", card)
		}
		if _, err := svc.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
			t.Fatalf("Action(decline): %v", err)
		}
		got := <-done
		if !got.isErr || !strings.Contains(got.text, "the user declined on the phone: nothing was sent") || st.taskCount() != 0 {
			t.Fatalf("declined launch isErr=%v tasks=%d text=%q", got.isErr, st.taskCount(), got.text)
		}
	})

	t.Run("approve_valid_tilde_cwd_and_idempotent_retry", func(t *testing.T) {
		type res struct {
			isErr bool
			text  string
		}
		args := map[string]any{"machine_id": "box", "cwd": "~/projects/health-tools", "message_id": "health-approve", "text": "Draft synthetic meal plan."}
		done := make(chan res, 1)
		go func() {
			isErr, text := callA2ASend(t, ctx, svc, "health-0001", args)
			done <- res{isErr, text}
		}()
		card := awaitCard(t)
		if !card.OwnerProposal || card.ToolName != "a2a_send" || card.SessionID != "health-0001" || !strings.Contains(card.Summary, "/home/me/projects/health-tools") {
			t.Fatalf("unexpected confirmation card: %+v", card)
		}
		if _, err := svc.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":true}`)}); err != nil {
			t.Fatalf("Action(approve): %v", err)
		}
		got := <-done
		var view struct {
			ID string `json:"task_id"`
		}
		if got.isErr || json.Unmarshal([]byte(got.text), &view) != nil || view.ID == "" {
			t.Fatalf("approved launch isErr=%v text=%q", got.isErr, got.text)
		}
		if row, ok := st.taskByID(view.ID); !ok || !strings.Contains(string(row.Body), "/home/me/projects/health-tools") {
			t.Fatalf("persisted task missing expanded cwd: ok=%v body=%s", ok, string(row.Body))
		}
		cardsBefore := hub.cardCount()
		hub.setLaunchAllowed(false)
		defer hub.setLaunchAllowed(true)
		retryErr, retryText := callA2ASend(t, ctx, svc, "health-0001", args)
		var retryView struct {
			ID string `json:"task_id"`
		}
		if retryErr || json.Unmarshal([]byte(retryText), &retryView) != nil || retryView.ID != view.ID || hub.cardCount() != cardsBefore {
			t.Fatalf("idempotent retry isErr=%v cards=%d->%d text=%q", retryErr, cardsBefore, hub.cardCount(), retryText)
		}
	})
}
