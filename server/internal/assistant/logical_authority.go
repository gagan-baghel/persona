package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/toolnodewait"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func checkReservedWebBundleSessions(ids ...string) error {
	if slices.ContainsFunc(ids, extwire.IsWebBundleReviewSession) {
		return i18n.Err("web-bundle.restricted_session")
	}
	return nil
}

type logicalAuthenticatedKey struct{}

// logicalAuthenticated is an immutable proof that a call came from the active segment of a logical conversation at
// Epoch, checked against Postgres in one short read (#18578). Live is closed when the verifying call returns: a
// goroutine that outlives it is verified again instead of inheriting the proof.
type logicalAuthenticated struct {
	Machine, Session, PhysicalMachine, PhysicalSession string
	Epoch                                              int64
	Live                                               <-chan struct{}
}

// current: the verifying call is still running.
func (a logicalAuthenticated) current() bool {
	if a.Live == nil {
		return false
	}
	select {
	case <-a.Live:
		return false
	default:
		return true
	}
}

func (s *Service) Tool(ctx context.Context, call ToolCall) proto.ToolResult {
	if extwire.IsWebBundleReviewSession(call.SessionID) {
		return proto.TextResult(i18n.T(s.lang(ctx), "web-bundle.restricted_session"), true)
	}
	ctx = toolnodewait.AsToolCall(s.moduleRuntime.Capture(ctx)) // a model waits on it: its node calls are bounded
	if caller, ok := ctx.Value(logicalAuthenticatedKey{}).(logicalAuthenticated); ok && caller.Machine == call.MachineID && caller.Session == call.SessionID {
		if caller.current() {
			return s.tool(ctx, call)
		}
		call.MachineID, call.SessionID = caller.PhysicalMachine, caller.PhysicalSession
	}
	machine, session, c, err := s.logicalCaller(ctx, call.MachineID, call.SessionID)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if c == nil {
		return s.tool(ctx, call)
	}
	st := s.store().(logicalConversationStore)
	current, err := checkLogicalEpoch(ctx, st, machine, session, c.Epoch)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	active, ok := current.Active()
	if !ok || !s.physicalSameMachine(active.MachineID, call.MachineID) || active.SessionID != call.SessionID {
		return proto.TextResult(logicalRefusal(ctx, "retired").Error(), true)
	}
	// No transaction stays open while the tool runs: its node calls take their own leases at the boundary.
	live := make(chan struct{})
	defer close(live)
	verified := logicalAuthenticated{machine, session, call.MachineID, call.SessionID, current.Epoch, live}
	call.MachineID, call.SessionID = machine, session
	return s.tool(context.WithValue(ctx, logicalAuthenticatedKey{}, verified), call)
}

type logicalNodeHandler func(context.Context, string, string, json.RawMessage) (any, bool, error)

type logicalInteractionStore interface {
	ReserveConversationInteraction(context.Context, proto.Interaction, string, string, string, string, int64) error
	ConversationInteraction(context.Context, string) (*db.ConversationInteractionRoute, error)
	FinishConversationInteraction(context.Context, string) error
}

func (s *Service) logicalNodeRequest(ctx context.Context, machine, method string, raw json.RawMessage, next logicalNodeHandler) (any, bool, error) {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil {
		return next(ctx, machine, method, raw)
	}
	var session string
	_ = json.Unmarshal(envelope["session_id"], &session)
	var ix proto.Interaction
	if method == "interaction.create" {
		_ = json.Unmarshal(envelope["interaction"], &ix)
		session = ix.SessionID
	}
	if session == "" {
		return next(ctx, machine, method, raw)
	}
	rootMachine, rootSession, c, err := s.logicalCaller(ctx, machine, session)
	if err != nil {
		return nil, true, err
	}
	if c == nil {
		return next(ctx, machine, method, raw)
	}
	var out any
	var handled bool
	st := s.store().(logicalConversationStore)
	// One short read authenticates the caller; nothing is held while the request runs or a person answers its
	// card. A pending card fences a switch in SQL (interactions.status='pending'), and a send's own lease fences
	// the physical delivery it carries.
	current, err := checkLogicalEpoch(ctx, st, rootMachine, rootSession, c.Epoch)
	reserved := false
	if err == nil {
		err = s.logicalProjectNodeRequest(ctx, current, rootMachine, rootSession, machine, session, method, envelope, &ix)
		reserved = err == nil && method == "interaction.create"
	}
	if err == nil {
		live := make(chan struct{})
		verified := logicalAuthenticated{rootMachine, rootSession, machine, session, current.Epoch, live}
		var projected json.RawMessage
		projected, err = json.Marshal(envelope)
		if err == nil {
			authorized := context.WithValue(ctx, logicalAuthenticatedKey{}, verified)
			if method == "assistant.context" && current.ClearFloorSeq != nil {
				if seat, _ := s.activeSupervisor(ctx, rootSession); !seat.IsSpace() {
					authorized, err = directionClearContext(authorized, st, current)
				}
			}
			if err == nil {
				out, handled, err = next(authorized, rootMachine, method, projected)
			}
		}
		close(live)
		if err == nil && method == "interaction.create" {
			// Automatic grants need the same final authority check as UI answers.
			// A switch may have started while the request prepared its card.
			var now *db.LogicalConversation
			if now, err = checkLogicalEpoch(ctx, st, rootMachine, rootSession, c.Epoch); err == nil {
				err = s.logicalSegmentCurrent(ctx, now, machine, session, true)
			}
			if err != nil {
				out = nil
			}
		}
	}
	if reserved && !s.logicalInteractionStillPending(ix.ID, out) {
		if routes, ok := s.store().(logicalInteractionStore); ok {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_ = routes.FinishConversationInteraction(cleanup, ix.ID)
		}
	}
	return out, handled || err != nil, err
}

// logicalInteractionStillPending reports whether an interaction reserved by
// interaction.create remains pending after the RPC returns (for example a
// detached approval in approvalWaitingWindow, a polling replay returning
// Pending: true, a resumable card in orphan reconnect grace, or an existing
// live occurrence preserved after a reused-ID rejection).
func (s *Service) logicalInteractionStillPending(id string, out any) bool {
	if res, ok := out.(proto.Resolution); ok && res.Pending {
		return true
	}
	if id == "" {
		return false
	}
	s.fleet.mu.Lock()
	_, live := s.fleet.interactions[id]
	s.fleet.mu.Unlock()
	return live
}

// logicalSegmentCurrent refuses unless (machine, session) is still c's active segment and, when switching matters,
// no switch is under way.
func (s *Service) logicalSegmentCurrent(ctx context.Context, c *db.LogicalConversation, machine, session string, noSwitch bool) error {
	active, ok := c.Active()
	if !ok || !s.physicalSameMachine(active.MachineID, machine) || active.SessionID != session {
		return logicalRefusal(ctx, "retired")
	}
	if noSwitch && c.Switch != nil && c.Switch.Phase != "active" {
		return logicalRefusal(ctx, "busy")
	}
	return nil
}

// logicalProjectNodeRequest checks a node request against current and rewrites envelope to the public root:
// an interaction's route is reserved, a tool call's permission proof is rebound or dropped.
func (s *Service) logicalProjectNodeRequest(ctx context.Context, current *db.LogicalConversation, rootMachine, rootSession, machine, session, method string, envelope map[string]json.RawMessage, ix *proto.Interaction) error {
	if err := s.logicalSegmentCurrent(ctx, current, machine, session, false); err != nil {
		return err
	}
	if method == "interaction.create" {
		if reservedCard(*ix) {
			return errReservedCard
		}
		if current.Switch != nil && current.Switch.Phase != "active" {
			return logicalRefusal(ctx, "busy")
		}
		// Keep the authenticated physical destination apart from public identity.
		if routes, ok := s.store().(logicalInteractionStore); ok {
			if err := routes.ReserveConversationInteraction(ctx, *ix, rootMachine, rootSession, machine, session, current.Epoch); err != nil {
				return err
			}
		}
		ix.MachineID, ix.SessionID = rootMachine, rootSession
		envelope["interaction"], _ = json.Marshal(*ix)
		return nil
	}
	// Verify permission against the authenticated physical call before
	// translating its session identity for logical tool dispatch.
	if method == "mcp.call" {
		var permission proto.SourcePermission
		_ = json.Unmarshal(envelope["source_permission"], &permission)
		var name string
		_ = json.Unmarshal(envelope["name"], &name)
		if permission.Matches(session, name, envelope["args"]) {
			permission.Session = rootSession
			envelope["source_permission"], _ = json.Marshal(permission)
		} else {
			// A proof already naming the public root was never bound to
			// this physical caller; it must not become valid after remap.
			delete(envelope, "source_permission")
		}
	}
	envelope["session_id"], _ = json.Marshal(rootSession)
	return nil
}

func (s *Service) logicalInteractionAnswer(ctx context.Context, id string, r proto.Resolution, next func() error) error {
	routes, ok := s.store().(logicalInteractionStore)
	if !ok {
		return next()
	}
	lookup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	route, err := routes.ConversationInteraction(lookup, id)
	cancel()
	if err != nil {
		return err
	}
	if route == nil {
		return next()
	}
	st := s.store().(logicalConversationStore)
	// The answer travels to the node under a short control lease: no switch can begin between this check and its
	// delivery, and no connection is held while it goes (#18578).
	lease, c, err := s.acquireLogicalLease(ctx, st, route.MachineID, route.SessionID, route.Epoch, db.LeaseControl, "interaction.answer", "", false)
	if err != nil {
		return err
	}
	defer lease.release()
	if err := s.logicalSegmentCurrent(ctx, c, route.PhysicalMachine, route.PhysicalSession, true); err != nil {
		return err
	}
	return next()
}

func (s *Service) NodeAnswer(ctx context.Context, machine, method string, params json.RawMessage) (any, bool, error) {
	return s.logicalNodeRequest(ctx, machine, method, params, s.nodeAnswer)
}

func (s *Service) NodeRequest(ctx context.Context, machine, method string, params json.RawMessage) (any, bool, error) {
	if method == assistantwire.NodeTerminalReclaim {
		return s.nodeRequest(ctx, machine, method, params)
	}
	// A direction or quiet-send request's session_id names the outside coding Agent it reports for (#8236), files
	// (#22440), reads the filing of (#33333) or references (#22439), never the calling conversation, so it is not
	// remapped or refused as a logical caller.
	if method == "direction.create" || method == "direction.progress" || method == "direction.file" ||
		method == assistantwire.MethodDirectionFiling || method == "conversation.quiet_send" {
		return s.nodeRequest(ctx, machine, method, params)
	}
	return s.logicalNodeRequest(ctx, machine, method, params, s.nodeRequest)
}

// Publication occurs after the ordinary card pipeline has validated and cleaned
// node input, expiry, Always policy and privacy. A route-only reservation is not
// an approval: if a switch wins before publication, no actionable card appears.
func (s *Service) logicalPublishInteraction(ctx context.Context, ix proto.Interaction) (bool, error) {
	caller, authenticated := ctx.Value(logicalAuthenticatedKey{}).(logicalAuthenticated)
	if !authenticated || caller.Machine != ix.MachineID || caller.Session != ix.SessionID {
		// Ordinary and manager-owned cards keep their existing lifetime,
		// including owner proposals whose caller has already disconnected.
		return false, nil
	}
	routes, ok := s.store().(logicalInteractionStore)
	if !ok {
		return false, nil
	}
	route, err := routes.ConversationInteraction(ctx, ix.ID)
	if err != nil || route == nil {
		return false, err
	}
	if !s.physicalSameMachine(caller.PhysicalMachine, route.PhysicalMachine) || caller.PhysicalSession != route.PhysicalSession || caller.Epoch != route.Epoch {
		return false, logicalRefusal(ctx, "retired")
	}
	sameOwnerOperation := func(other proto.Interaction) bool {
		return persistentOwnerProposal(ix) && persistentOwnerProposal(other) &&
			ix.MachineID == other.MachineID && ix.SessionID == other.SessionID &&
			ix.ApprovalBatchID == other.ApprovalBatchID && ix.ApprovalItemID == other.ApprovalItemID
	}
	sameOccurrence := func(other proto.Interaction) bool {
		// Legacy zero-time non-resumable duplicates retain ID-only joining.
		return (!ix.Detachable && ix.CreatedAt.IsZero()) || sameApprovalOccurrence(ix, other) || sameOwnerOperation(other)
	}
	s.fleet.mu.Lock()
	live := s.fleet.interactions[ix.ID]
	if live != nil {
		if live.local != nil || !sameOccurrence(live.ix) {
			s.fleet.mu.Unlock()
			return false, fmt.Errorf("%w: %s", errInteractionIDReused, ix.ID)
		}
		if live.graceEnded {
			s.fleet.mu.Unlock()
			return false, nil
		}
	}
	s.fleet.mu.Unlock()
	st := s.store().(logicalConversationStore)
	cards, ok := s.store().(interface {
		InteractionRecord(context.Context, string) (*db.InteractionRecord, error)
		InsertInteractionOccurrence(context.Context, proto.Interaction) error
		FinishInteractionOccurrence(context.Context, proto.Interaction, string, *proto.Resolution) (bool, bool, error)
	})
	if !ok {
		return false, logicalRefusal(ctx, "unavailable")
	}
	fresh := false
	// A short control lease covers the read-check-insert below: a switch cannot begin between the freshness check
	// and the insertion, and once the pending card is in, it fences the switch itself. Only database statements
	// run under it; no transaction stays open.
	lease, c, err := s.acquireLogicalLease(ctx, st, route.MachineID, route.SessionID, route.Epoch, db.LeaseControl, "interaction.publish", "", false)
	if err != nil {
		return false, err
	}
	defer lease.release()
	err = func() error {
		if ix.MachineID != route.MachineID || ix.SessionID != route.SessionID {
			return logicalRefusal(ctx, "retired")
		}
		if err := s.logicalSegmentCurrent(ctx, c, route.PhysicalMachine, route.PhysicalSession, true); err != nil {
			return err
		}
		record, err := cards.InteractionRecord(ctx, ix.ID)
		if err != nil {
			return err
		}
		// A genuinely new occurrence replacing terminal history must announce;
		// only a replay of the same pending occurrence is restart restoration.
		fresh = record == nil || (record.Status != "pending" && !sameOccurrence(record.Interaction))
		if record != nil && record.Status == "pending" && !sameOccurrence(record.Interaction) {
			return fmt.Errorf("%w: %s", errInteractionIDReused, ix.ID)
		}
		if ix.Kind == proto.IxElicitation && !s.elicitationReachable(ix) {
			if live != nil {
				// The fleet resolver participates in the live answer claim and owns
				// legacy zero-time resolution; never contradict it with a DB write.
				return nil
			}
			if record != nil && record.Status == "pending" {
				completed := ix
				if !ix.Detachable && ix.CreatedAt.IsZero() {
					completed = record.Interaction
				}
				matched, _, err := cards.FinishInteractionOccurrence(ctx, completed, "dismissed", &proto.Resolution{Dismiss: true})
				if err != nil {
					return err
				}
				if !matched {
					return fmt.Errorf("%w: %s", errInteractionIDReused, ix.ID)
				}
			}
			return nil
		}
		if record != nil && record.Status != "pending" && sameOccurrence(record.Interaction) &&
			(record.Status != "cancelled" || record.Resolution != nil || ix.Resumable) {
			// A terminal outcome for this exact operation wins over a replay whose
			// display timestamp was refreshed. Only a different occurrence may
			// replace terminal history, apart from the legacy cancelled reopen.
			return nil
		}
		if err := cards.InsertInteractionOccurrence(ctx, ix); err != nil {
			return err
		}
		// The conditional upsert cannot replace a different pending winner.
		// Reading the winner back closes the freshness-read/insertion gap.
		record, err = cards.InteractionRecord(ctx, ix.ID)
		if err != nil {
			return err
		}
		if record == nil || !sameOccurrence(record.Interaction) {
			return fmt.Errorf("%w: %s", errInteractionIDReused, ix.ID)
		}
		return nil
	}()
	return fresh, err
}
