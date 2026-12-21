package supervisionpolicy

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole/supervisionroleadapt"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// runtimeSessionSupportsSupervisionPolicy reports an explicit capability, never an inference from a launcher name.
func runtimeSessionSupportsSupervisionPolicy(c proto.Session) bool {
	return c.SourceKind == proto.SourceRuntime && c.Capabilities != nil && c.Capabilities.SupervisionPolicy
}

// RuntimeLacks reports a session hosted by the runtime protocol whose runtime has not
// advertised supervision_policy support. Absent or unknown capability stays conservatively unsupported (#10338, #11173).
func RuntimeLacks(c proto.Session) bool {
	return c.SourceKind == proto.SourceRuntime && !runtimeSessionSupportsSupervisionPolicy(c)
}

// RuntimeWith reports a known runtime session with an explicit separate policy channel.
func (s *Component) RuntimeWith(ctx context.Context, machine, id string) bool {
	c, ok := s.host.Session(ctx, machine, id)
	return ok && runtimeSessionSupportsSupervisionPolicy(c)
}

// RuntimeWithout reports a known session hosted by a runtime that lacks a separate policy channel.
// Launcher names and agent kinds alone do not identify that execution path.
func (s *Component) RuntimeWithout(ctx context.Context, machine, id string) bool {
	if id == "" {
		return false
	}
	c, ok := s.host.Session(ctx, machine, id)
	return ok && RuntimeLacks(c)
}

// Instructions is the policy a send to machine's conversation id carries now: "" when it does not supervise, or for
// a start whose id does not exist yet.
func (s *Component) Instructions(ctx context.Context, machine, id string) (string, error) {
	text, _, err := s.supervisionInstructionsWithRole(ctx, machine, id)
	return text, err
}

// supervisionInstructionsWithRole is Instructions with the role the policy was written for, as the node's
// supervision_role names it (SupervisionRoleNone with no policy). It reads one Settings snapshot.
func (s *Component) supervisionInstructionsWithRole(ctx context.Context, machine, id string) (string, assistantwire.SupervisionRole, error) {
	cfg := s.host.Settings(ctx)
	if id == "" {
		return "", assistantwire.SupervisionRoleNone, nil
	}
	main := id == cfg.Main()
	if main {
		if machine != cfg.MainMachine() {
			return "", assistantwire.SupervisionRoleNone, nil
		}
	} else if machine != cfg.Machine() && !(s.host.SupervisionRoleOf(ctx, id).IsLeader() && s.host.SameMachine(machine, s.host.DirectionMachine(ctx, cfg, id))) {
		return "", assistantwire.SupervisionRoleNone, nil
	}
	c, known := s.host.Session(ctx, machine, id)
	if known && RuntimeLacks(c) {
		return "", assistantwire.SupervisionRoleNone, nil
	}
	background := (id == cfg.Background() && cfg.BackgroundMachine() == machine) || s.host.IsBackgroundCallerOn(ctx, machine, id)
	leader := s.host.SupervisionRoleOf(ctx, id).IsLeader()
	if !main && !background && !leader {
		// Side chats genuinely supervise their own open tasks (#4669). Sharing the
		// directory, a scheduled purpose, or the ability to plan is not a role.
		if known && !c.Assistant {
			return "", assistantwire.SupervisionRoleNone, nil
		}
		owns, err := s.host.OwnsOpenSupervision(ctx, id)
		if err != nil {
			return "", assistantwire.SupervisionRoleNone, err // unknown ownership must not silently demote a side supervisor
		}
		if !owns {
			return "", assistantwire.SupervisionRoleNone, nil
		}
	}
	// Only a candidate supervisor needs this fail-closed check. An unreadable guest
	// registry must not stop ordinary chats that would receive no role policy anyway.
	if guest, err := s.host.GuestOf(ctx, machine, id); err != nil {
		return "", assistantwire.SupervisionRoleNone, err
	} else if guest {
		return "", assistantwire.SupervisionRoleNone, nil
	}
	role := supervisionrole.RoleSide()
	switch {
	case main:
		role = supervisionrole.RoleMain()
	case background:
		role = supervisionrole.RoleBackground()
	case leader:
		role = supervisionrole.RoleLeader()
	}
	idle := s.host.LeadIdle(c, known)
	if idle {
		if err := s.host.RecordSupervisionRole(ctx, machine, id, role); err != nil {
			// Role persistence must not add a new owner-send failure mode. Without a durable baseline, retain the legacy
			// complete policy for this send and retry the compact selection on a later idle send.
			policy := prompts.RenderSupervisionInstructions()
			text, lerr := s.host.LeaderPolicy(ctx, id, policy, false, role, cfg)
			return text, assistantwire.SupervisionRole(supervisionroleadapt.Store(role).Role), lerr
		}
	}
	policyRole := role
	if known && !idle {
		if held, ok := s.host.WorkingSupervisionRole(ctx, machine, id); ok {
			policyRole = held
		} else {
			// A pre-role-filtering process has no baseline. Keep its complete legacy policy until an idle send instead of
			// presenting a new fingerprint that the node must refuse as busy.
			policy := prompts.RenderSupervisionInstructions()
			text, lerr := s.host.LeaderPolicy(ctx, id, policy, false, role, cfg)
			return text, assistantwire.SupervisionRole(supervisionroleadapt.Store(role).Role), lerr
		}
	}
	policy := cfg.PolicyFor(policyRole)
	// A leader's own direction notes and leader/side role changes follow its role policy (the root's direction_notes.go):
	// both wait for an idle send and roll back together if that send is refused. Former leaders keep remaining tasks as
	// side supervisors.
	text, err := s.host.LeaderPolicy(ctx, id, policy, idle, role, cfg)
	return text, assistantwire.SupervisionRole(supervisionroleadapt.Store(policyRole).Role), err
}

// PutInstructions writes into p, the params of a send, start or warm start to machine's conversation id, the policy it
// carries (supervision_instructions), its role (supervision_role), the direct launch of a leader (direct_leader) and
// its tone card (style_instructions), overwriting the caller's. A start whose id does not exist yet takes the role its
// context carries under Startup.
func (s *Component) PutInstructions(ctx context.Context, machine, id string, p map[string]any) error {
	// Always overwrite caller input, including empty roles, so demotion clears the node's
	// process fingerprint instead of retaining an earlier conversation's policy.
	text, wireRole, err := s.supervisionInstructionsWithRole(ctx, machine, id)
	if err != nil {
		return err
	}
	if id == "" && p["guest"] == nil {
		if startup := ctx.Value(Startup{}); startup != nil {
			role, ok := startup.(supervisionrole.Role)
			if !ok {
				return fmt.Errorf("invalid supervision startup role %T", startup)
			}
			text = s.host.Settings(ctx).PolicyFor(role)
			wireRole = assistantwire.SupervisionRole(supervisionroleadapt.Store(role).Role)
		}
	}
	p["supervision_instructions"] = text
	if wireRole != assistantwire.SupervisionRoleNone {
		p["supervision_role"] = string(wireRole)
	} else {
		delete(p, "supervision_role")
	}
	putDirectLeader(p, wireRole == assistantwire.SupervisionRoleLeader && s.host.LeaderDirectOn(ctx, id))
	// A tone card rides style_instructions (docs/assistant/tone-cards.md), never the caller's: left out (the node keeps what
	// it has) on a node that cannot take it and wherever ToneSessionBlock cannot tell; "" clears one where none applies.
	delete(p, "style_instructions")
	if s.host.NodeAnnounced(machine, nodeproto.AssistantStyleInstructions) {
		if block, _, carries := s.ToneSessionBlock(ctx, machine, id, p, true); carries {
			p["style_instructions"] = block
		}
	}
	return nil
}

// ToneSessionBlock is conversation id's tone card block for its system layer and, when the owner reads it, for its live
// context (the root's context.go); carries is false while no card is stored, where the manager cannot tell and for a
// start that never carries one (tonecards.Session). p is the send's (nil for the context): a start's origin and role, a
// public mention's turn. placed: the caller puts it into the prompt (p's slot, else the snapshot): noted as its card
// (tonecards.Spoken).
func (s *Component) ToneSessionBlock(ctx context.Context, machine, id string, p map[string]any, placed bool) (block, owner string, carries bool) {
	if s.host.ToneRevision(ctx) == 0 { // nothing ever saved: every send stays as it was (a later empty set clears with "")
		return "", "", false
	}
	v := tonecards.NewSession(id).Public(p["public"] == true).Slot(placed && p != nil).Snapshot(placed && p == nil)
	if id == "" { // a start or a warm spare: what its params and the manager's start context say
		startup, _ := ctx.Value(Startup{}).(supervisionrole.Role)
		origin, _ := p["origin"].(string)
		v = v.Known(true).Origin(origin, "", "").Main(startup == supervisionrole.RoleMain()).Guest(p["guest"] != nil).
			Background(startup == supervisionrole.RoleBackground()).Scheduled(origin == conversationhistory.OriginTask && p["task_execution"] == true)
	} else {
		c, known := s.host.Session(ctx, machine, id)
		cfg := s.host.Settings(ctx)
		origin, ref, ext, found, oerr := s.host.ConversationOriginOf(ctx, machine, id)
		if !found { // not noted: as the node lists it ("" never carries a card unless main or a direction)
			origin, ref, ext = c.Origin, c.OriginRef, c.OpenedBy
		}
		guest, gerr := s.host.GuestOf(ctx, machine, id) // unreadable origins or guests: unknown, the node keeps its card
		v = v.Known(known && c.Assistant && oerr == nil && gerr == nil).Origin(origin, ref, ext).Guest(guest).
			Main(id == cfg.Main() && machine == cfg.MainMachine() || s.host.SupervisionRoleOf(ctx, id).IsLeader() && s.host.SameMachine(machine, s.host.DirectionMachine(ctx, cfg, id))).
			Background(s.host.IsBackgroundSession(ctx, id) || s.host.IsBackgroundCallerOn(ctx, machine, id)).
			Scheduled(origin == conversationhistory.OriginTask && s.host.RunsScheduledTask(ctx, id))
		if place, first, known, busy := s.host.TwinPlace(id, origin == conversationhistory.OriginInbox); busy {
			return "", "", false // the Inbox's book is held: leave the twin's card as it is
		} else if known {
			v = v.Item(place).First(first)
		}
	}
	return s.host.ToneBlock(ctx, v)
}

// putDirectLeader tells the node that a leader takes the direct launch (leaderDirectOn), the same decision its
// per-turn context follows; any caller's value is overwritten. Without it (an older manager included) a leader keeps the
// standard launch.
func putDirectLeader(p map[string]any, on bool) {
	if on {
		p["direct_leader"] = true
	} else {
		delete(p, "direct_leader")
	}
}
