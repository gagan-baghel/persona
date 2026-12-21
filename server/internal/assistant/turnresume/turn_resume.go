package turnresume

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	turnResumeScanEvery = 15 * time.Second
	turnResumeMinAge    = 8 * time.Second
	turnResumeClaimTTL  = 2 * time.Minute
	turnResumeBatch     = 50
	// turnResumeStallAfterGone is how long a process-gone continuation with no
	// final answer is observed before it is handed to manual recovery. The clock
	// only starts once assistant.execution says the runtime is no longer live;
	// a running long-context request is never bounded by this timeout.
	turnResumeStallAfterGone = 30 * time.Second
)

// continuationProcessLive reports whether the node still owns the continuation
// process. Unknown is treated as live: a probe we cannot classify must not be
// used to declare the continuation dead while it may still be running.
func continuationProcessLive(state string) bool {
	switch state {
	case "", proto.ExecutionRunning, proto.ExecutionStarting, proto.ExecutionUnknown:
		return true
	default:
		return false
	}
}

// resumeStallManual decides whether a resuming row whose transcript still has
// no final answer may be handed to manual recovery. A live or unclassifiable
// process is never stalled by the clock; only a gone process after the grace
// window is.
func resumeStallManual(executionState string, sinceUpdate time.Duration) bool {
	if continuationProcessLive(executionState) {
		return false
	}
	return sinceUpdate > turnResumeStallAfterGone
}

// turnResumeLoop is active-only and deliberately slow: a live model request is
// reported running by assistant.execution and is never claimed. The durable
// ledger prevents overlapping managers from sending the same continuation.
func (c *Component) Loop(ctx context.Context) {
	if c.ledger() == nil {
		return
	}
	started := time.Now()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if !c.host.Hello(ctx).Assistant.Standby {
			c.Sweep(ctx, started)
		}
		timer.Reset(turnResumeScanEvery)
	}
}

func (c *Component) Sweep(ctx context.Context, started time.Time) {
	ledger := c.ledger()
	if ledger == nil || ctx.Err() != nil {
		return
	}
	rows, err := ledger.RecoverableTurns(ctx, "", "", turnResumeBatch)
	if err != nil {
		c.host.Logf("turn resume: scan: %v", err)
		return
	}
	for i := range rows {
		if ctx.Err() != nil {
			return
		}
		t := rows[i]
		// This startup worker only recovers inputs admitted by an earlier manager
		// incarnation. A normal empty answer from the current process belongs to
		// the existing missing-reply path, not a restart recovery.
		if t.CreatedAt.After(started) {
			continue
		}
		if time.Since(t.UpdatedAt) < turnResumeMinAge {
			continue
		}
		c.RecoverOne(ctx, t)
	}
}

type turnResumePage struct {
	Items   []proto.Item `json:"items"`
	HasMore bool         `json:"has_more"`
}

// turnResumeScopePages bounds how many exchange pages the recovery reads to find the owner's
// interrupted input after Persona-generated rounds (supervisor reports, context snapshots) that
// were inserted after the kill.
const turnResumeScopePages = 6

// fetchTurnResumeScope reads exchange pages from the tail until the owner's delivery id (or its
// hash-verified text) is in scope or the page history is exhausted. A single turns:1 page can be
// entirely an inserted supervisor round and hide the interrupted owner turn.
func (c *Component) fetchScope(ctx context.Context, machineID, physicalSession string) ([]proto.Item, bool, bool) {
	var merged []proto.Item
	seenID := map[string]bool{}
	beforeSeq := 0
	for range turnResumeScopePages {
		params := map[string]any{
			"session_id": physicalSession, "turns": 3, "lazy_images": true, "fold_work": false,
		}
		if beforeSeq > 0 {
			params["before_seq"] = beforeSeq
		}
		raw, err := c.host.ReadOnlyPhysical(ctx, machineID, assistantwire.DeviceSessionItems, params)
		if err != nil {
			return nil, false, false
		}
		var page turnResumePage
		if json.Unmarshal(raw, &page) != nil || len(page.Items) == 0 {
			return nil, false, false
		}
		for _, it := range page.Items {
			key := it.ID
			if key == "" {
				key = fmt.Sprintf("%d:%s:%s", it.Seq, it.Kind, it.ToolUseID)
			}
			if seenID[key] {
				continue
			}
			seenID[key] = true
			merged = append(merged, it)
		}
		if !page.HasMore {
			sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
			return merged, false, true
		}
		oldest := page.Items[0].Seq
		if oldest <= 0 || (beforeSeq > 0 && oldest >= beforeSeq) {
			sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
			return merged, true, true
		}
		beforeSeq = oldest
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	return merged, true, true
}

func (c *Component) RecoverOne(ctx context.Context, t db.TurnExecution) {
	ledger := c.ledger()
	if ledger == nil {
		return
	}
	st := c.logicalStore()
	if st == nil {
		return
	}
	conv, err := st.LogicalConversation(ctx, t.Machine, t.Session)
	if err != nil || conv == nil || conv.Deleted || conv.Epoch != t.Epoch {
		return
	}
	if ownerGen, stopGen, latest, cerr := ledger.ConversationTurnControls(ctx, t.Machine, t.Session); cerr == nil {
		if latest != t.ClientMsgID || ownerGen != t.OwnerGeneration {
			_, _ = ledger.FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, t.ClaimToken, db.TurnCancelled, db.TurnClaimNewInput)
			return
		}
		if stopGen != t.StopGeneration {
			_, _ = ledger.FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, t.ClaimToken, db.TurnCancelled, db.TurnClaimStop)
			return
		}
	} else {
		return
	}
	active, ok := conv.Active()
	if !ok || active.ID != t.SegmentID || active.MachineID != t.SegmentMachine || active.SessionID != t.SegmentSession {
		_, _ = ledger.FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, t.ClaimToken, db.TurnCancelled, db.TurnClaimEpoch)
		return
	}
	notifyChannel := !transcript.IsSystemTurnID(t.ClientMsgID)
	if len(t.ConfigFingerprint) == 32 && string(t.ConfigFingerprint) != string(turnConfigFingerprint(conv)) {
		c.manual(ctx, t, "execution configuration changed since the interrupted turn", notifyChannel)
		return
	}
	if proto.AssistantEngineKind(active.Engine) == "" && proto.AssistantEngineKind(active.Launcher) == "" {
		c.manual(ctx, t, "unsupported assistant engine", notifyChannel)
		return
	}
	var execution proto.AssistantExecution
	raw, err := c.host.ReadOnlyPhysical(ctx, active.MachineID, "assistant.execution", map[string]any{"session_id": active.SessionID})
	if err != nil || json.Unmarshal(raw, &execution) != nil {
		return // unknown liveness: do not start a second runtime
	}
	if t.State != db.TurnResuming {
		switch execution.State {
		case proto.ExecutionRunning, proto.ExecutionStarting, proto.ExecutionUnknown:
			return
		case proto.ExecutionOffline:
			if execution.Source == "runtime" {
				return // runtime companion (e.g. AGY) is still reconnecting; wait for next scan without burning budget
			}
		case proto.ExecutionStopped:
		default:
			return
		}
	}
	pageItems, hasMore, pageOK := c.fetchScope(ctx, active.MachineID, active.SessionID)
	if !pageOK {
		return
	}
	assess := func(items []proto.Item) (transcript.TurnResumeBoundary, transcript.TurnResumeReason) {
		if t.State == db.TurnResuming {
			return transcript.AssessTurnResumeSettled(items, t.ClientMsgID, int(t.CheckpointSeq), t.OwnerTextHash)
		}
		return transcript.AssessTurnResume(items, hasMore, t.ClientMsgID, t.OwnerTextHash)
	}
	boundary, reason := assess(pageItems)
	if reason == transcript.TurnResumeNoOwner && len(t.OwnerTextHash) == 32 && c.hydrateTruncatedUserItems(ctx, active.MachineID, active.SessionID, pageItems) {
		boundary, reason = assess(pageItems)
	}
	switch reason {
	case transcript.TurnResumeAlreadyAnswered:
		_, _ = ledger.FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, t.ClaimToken, db.TurnDone, "final answer observed")
		return
	case transcript.TurnResumeNewInput:
		_, _ = ledger.FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, "", db.TurnCancelled, string(reason))
		return
	case transcript.TurnResumeEligible:
		if t.State == db.TurnResuming {
			// A large-context continuation can stay in one model request for many
			// minutes. The stall bound only applies once the node no longer owns a
			// live process; a running/starting continuation is left for the turn-end
			// settlement and the next scan.
			if resumeStallManual(execution.State, time.Since(t.UpdatedAt)) {
				// The ordinary continuation was already sent and the channel read
				// layer spans it as the same turn; its watcher settles the topic.
				c.manual(ctx, t, "continuation ended without a final answer", false)
			}
			return
		}
	case transcript.TurnResumeStopped:
		// The owner stopped the turn; the channel watcher sends the stop ending.
		c.manual(ctx, t, string(reason), false)
		return
	case transcript.TurnResumeUnsafeTool,
		transcript.TurnResumeNoOwner, transcript.TurnResumeBadBoundary:
		c.manual(ctx, t, string(reason), notifyChannel)
		return
	default:
		return // truncated/cut page or an unclassified state: retry on the next scan, do not burn the budget
	}
	if boundary.LastItemID() == "" || boundary.LastSeq() <= 0 {
		c.manual(ctx, t, "missing checkpoint identity", notifyChannel)
		return
	}
	publicLastItemID := active.ItemID(boundary.LastItemID())
	ref := fmt.Sprintf("%s#%d", publicLastItemID, boundary.LastSeq())
	changed, err := ledger.MarkTurnCheckpoint(ctx, t, int64(boundary.LastSeq()), ref, db.TurnRecoverable, "")
	if err != nil || !changed {
		return
	}
	t.CheckpointSeq, t.CheckpointRef, t.State = int64(boundary.LastSeq()), ref, db.TurnRecoverable
	ownerGen, stopGen, latest, err := ledger.ConversationTurnControls(ctx, t.Machine, t.Session)
	if err != nil || latest != t.ClientMsgID {
		return
	}
	fence := db.TurnResumeFence{
		Machine: t.Machine, Session: t.Session, ClientMsgID: t.ClientMsgID,
		Epoch: t.Epoch, SegmentID: t.SegmentID, SegmentMachine: t.SegmentMachine, SegmentSession: t.SegmentSession, OwnerGeneration: ownerGen,
		StopGeneration: stopGen, CheckpointSeq: t.CheckpointSeq, CheckpointRef: ref,
	}
	token := randomTurnToken()
	claim, err := ledger.ClaimTurnResume(ctx, fence, token, turnResumeClaimTTL)
	if err != nil || claim == nil || claim.Reason != db.TurnClaimOK {
		return
	}
	ctx = context.WithValue(ctx, dispatchKey{}, &Dispatch{fence: fence, token: token})
	dangling := make([]prompts.AssistantAnswerAgainDangling, 0, len(boundary.DanglingCalls()))
	for _, call := range boundary.DanglingCalls() {
		dangling = append(dangling, prompts.AssistantAnswerAgainDangling{Name: call.Name(), Summary: call.Summary()})
	}
	resumeText := prompts.RenderAssistantAnswerAgain(prompts.AssistantAnswerAgain{
		Language:    c.host.Lang(ctx).Name(),
		Interrupted: true,
		Dangling:    dangling,
	})
	// The continuation is one ordinary, fully-tooled manager message sent through
	// the normal once-only send path. The node resumes the existing transcript
	// with every tool; calls that already have a recorded result stay in history
	// and are not re-executed. The unique turn-resume: id is recognized by the
	// channel read layer as the same turn's continuation, so the waiting Feishu/
	// Lark run keeps spanning it and posts the final answer to the original topic.
	continuationID := transcript.AutoResumeClientIDPrefix + token
	params := map[string]any{
		"session_id":    t.Session,
		"text":          resumeText,
		"client_msg_id": continuationID,
	}
	if active.Launcher != "" {
		params["launcher"] = active.Launcher
	}
	if active.PermissionMode != "" {
		params["permission_mode"] = active.PermissionMode
	}
	if active.Model != "" {
		params["model"] = active.Model
		if active.Effort != "" {
			params["effort"] = active.Effort
		}
	}
	// Re-check the durable fence immediately before the one send: a newer owner
	// message or Stop after the claim cancels the continuation.
	if ok, err := ledger.TurnResumeDispatchCurrent(ctx, fence, token); err != nil || !ok {
		c.host.Logf("turn resume %s: dispatch fence lost before send (ok=%v err=%v)", shortID(t.Session), ok, err)
		return
	}
	callErr := c.host.Call(ctx, t.Machine, assistantwire.DeviceSessionSendOnce, params, nil)
	if callErr != nil {
		// An uncertain transport error may still have reached the node. The claim
		// is never retried automatically; terminal reconciliation decides whether
		// the continuation produced an answer.
		c.host.Logf("turn resume %s: continuation send failed: %v", shortID(t.Session), callErr)
		return
	}
	c.host.Logf("turn resume %s: sent one tooled continuation after %d verified tool calls", shortID(t.Session), boundary.ToolCalls())
}

func (c *Component) SettleLedger(ctx context.Context, machine, physicalSession string, failed bool) {
	ledger := c.ledger()
	st := c.logicalStore()
	if ledger == nil || st == nil {
		return
	}
	var roots []db.LogicalConversation
	// A session-ending callback knows the physical node identity. Use its unique segment mapping when the store
	// provides it instead of loading every logical conversation just to find this one.
	if physical, ok := st.(interface {
		LogicalConversationForPhysicalSession(context.Context, string, string) (*db.LogicalConversation, error)
	}); ok {
		conv, err := physical.LogicalConversationForPhysicalSession(ctx, machine, physicalSession)
		if err != nil {
			return
		}
		if conv != nil {
			active, ok := conv.Active()
			if !ok || !c.host.SameMachine(active.MachineID, machine) || active.SessionID != physicalSession {
				conv = nil // stale/alias mapping: let the full index resolve the physical session below
			}
		}
		if conv != nil {
			roots = []db.LogicalConversation{*conv}
		} else {
			// The callback's physical machine may be an absorbed alias. The full index's SameMachine check below
			// still resolves that case, so only a definite mapping hit avoids the legacy scan.
			loaded, err := st.LogicalConversations(ctx)
			if err != nil {
				return
			}
			roots = loaded
		}
	} else {
		loaded, err := st.LogicalConversations(ctx)
		if err != nil {
			return
		}
		roots = loaded
	}
	for _, conv := range roots {
		if conv.Deleted {
			continue
		}
		active, ok := conv.Active()
		if !ok || !c.host.SameMachine(active.MachineID, machine) || active.SessionID != physicalSession {
			continue
		}
		rows, err := ledger.RecoverableTurns(ctx, conv.MachineID, conv.SessionID, 10)
		if err != nil {
			return
		}
		for _, t := range rows {
			if t.State != db.TurnResuming {
				state, reason := db.TurnDone, "runtime turn settled"
				if failed {
					state, reason = db.TurnNeedsManual, "runtime turn failed; not an orphaned request"
				}
				_, _ = ledger.FinishTurnExecution(ctx, conv.MachineID, conv.SessionID, t.ClientMsgID, "", state, reason)
				continue
			}
			if failed {
				// The continuation was already sent and the channel read layer
				// spans it as the same turn; its watcher reports the failed end.
				c.manual(ctx, t, "continuation failed without a verified final answer", false)
				continue
			}
			c.RecoverOne(ctx, t)
		}
		return
	}
}

// manual settles the turn as needing a human. notify asks this package to post
// one visible interruption notice to the originating channel topic when the
// turn can never be auto-resumed. Owner stops and a continuation already sent
// rely on the channel watcher's own ending, so they pass notify=false.
func (c *Component) manual(ctx context.Context, t db.TurnExecution, reason string, notify bool) {
	if t.State == db.TurnNeedsManual {
		return
	}
	if _, err := c.ledger().FinishTurnExecution(ctx, t.Machine, t.Session, t.ClientMsgID, t.ClaimToken, db.TurnNeedsManual, reason); err != nil {
		c.host.Logf("turn resume %s: mark needs_manual: %v", shortID(t.Session), err)
		return
	}
	c.host.Logf("turn resume %s: needs manual continuation: %s", shortID(t.Session), reason)
	if notify {
		c.notifyInterruptedChannel(ctx, t)
	}
}

func randomTurnToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type dispatchKey struct{}

// Dispatch is the claimed fence carried on the dispatch context.
type Dispatch struct {
	fence db.TurnResumeFence
	token string
}

// Fence returns the claimed fence.
func (d *Dispatch) Fence() db.TurnResumeFence { return d.fence }

// Token returns the claim token.
func (d *Dispatch) Token() string { return d.token }

// WithDispatch stores the claimed dispatch fence on ctx.
func WithDispatch(ctx context.Context, d *Dispatch) context.Context {
	return context.WithValue(ctx, dispatchKey{}, d)
}

// DispatchFrom returns the claimed fence, or nil.
func DispatchFrom(ctx context.Context) *Dispatch {
	d, _ := ctx.Value(dispatchKey{}).(*Dispatch)
	return d
}

func turnConfigFingerprint(c *db.LogicalConversation) []byte {
	a, ok := c.Active()
	if !ok {
		return nil
	}
	route := c.Route(a.ID)
	raw := a.Engine + "\x00" + a.Launcher + "\x00" + a.Model + "\x00" + a.Effort + "\x00" + a.PermissionMode + "\x00" + route.Runtime + "\x00" + route.Channel
	digest := sha256.Sum256([]byte(raw))
	return digest[:]
}

func shortID(id string) string { return textfmt.Short(id) }

const maxHydrateUserItems = 4

// hydrateTruncatedUserItems loads full text for at most maxHydrateUserItems
// clipped user items (such as long scheduled or inbox prompts without a
// client_msg_id) so hash matching can verify them accurately.
func (c *Component) hydrateTruncatedUserItems(ctx context.Context, machineID, physicalSession string, items []proto.Item) bool {
	hydrated := false
	checked := 0
	for i := len(items) - 1; i >= 0 && checked < maxHydrateUserItems; i-- {
		it := items[i]
		if it.Role != "user" || it.Kind != proto.KindText || it.ClientMsgID != "" || it.FullSize <= 0 || it.ID == "" {
			continue
		}
		checked++
		raw, err := c.host.ReadOnlyPhysical(ctx, machineID, "session.item", map[string]any{
			"session_id": physicalSession,
			"id":         it.ID,
		})
		if err != nil {
			continue
		}
		var full proto.Item
		if json.Unmarshal(raw, &full) != nil || full.Text == "" {
			continue
		}
		items[i].Text = full.Text
		items[i].FullSize = 0
		hydrated = true
	}
	return hydrated
}

// DispatchValid reports whether the carried dispatch matches the active segment
// and epoch and still holds its durable claim fence.
func DispatchValid(ctx context.Context, st any, d *Dispatch, segmentID string, epoch int64) bool {
	if d == nil || d.Fence().SegmentID != segmentID || d.Fence().Epoch != epoch {
		return false
	}
	l, ok := st.(Ledger)
	if !ok {
		return false
	}
	valid, err := l.TurnResumeDispatchCurrent(ctx, d.Fence(), d.Token())
	return err == nil && valid
}

// RecordStop records a user Stop for a logical conversation when a ledger exists.
func RecordStop(ctx context.Context, h Host, machine, session string) error {
	if l := h.Store(); l != nil {
		if led, ok := l.(Ledger); ok {
			return led.RecordTurnStop(ctx, machine, session)
		}
	}
	return nil
}
