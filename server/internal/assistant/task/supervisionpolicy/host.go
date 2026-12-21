// Package supervisionpolicy is the policy an assistant conversation's process starts with (docs/assistant/assistant.md
// "Role-scoped supervision instructions (#8251)", internal/prompts/assistant/supervision_instructions.md): on each
// send, start, warm start and refresh the manager decides whether the conversation supervises (the main conversation,
// the background supervisor, a direction's leader, or a side conversation with an open task of its own) and as which
// role, and writes that role's policy, the leader's direct launch and the conversation's tone card into the node's
// parameters, overwriting whatever the caller put there. A role change waits for a send that finds the conversation
// idle. It also says which runtime sessions take a separate policy at all. It moved out of the root package as one
// component (docs/server/architecture.md "The assistant root package"; the move plan on #19908): it reaches the rest
// of the assistant only through its Host, and the root reaches it only through its exported names. The settings, the
// to-do book, the supervisor registry, a direction's notes, the guests, the conversations' origins and the tone cards
// stay in the root. task/supervision, the supervision's digest policy, is another thing.
//
//persona:layer application
package supervisionpolicy

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Settings is one snapshot of the assistant's settings, as the policy reads them. The root answers it with a row over
// its Settings, read once per call, and takes that row back in DirectionMachine and LeaderPolicy, so one decision
// reads one snapshot.
type Settings interface {
	// Main is the owner's main conversation's id; "" when there is none.
	Main() string
	// MainMachine is the computer the main conversation is routed to (the setting, else the assistant's computer).
	MainMachine() string
	// Machine is the assistant's computer.
	Machine() string
	// Background is the background supervisor's conversation id; "" when there is none.
	Background() string
	// BackgroundMachine is the computer the background supervisor's conversation runs on, as the settings name it.
	BackgroundMachine() string
	// PolicyFor is role's policy as these settings select it (guided or autonomous orchestration, the direct
	// prompt profile, the saved lead acceptance override).
	PolicyFor(role supervisionrole.Role) string
}

// Host is what the policy takes from the rest of the assistant (docs/server/architecture.md "The assistant root
// package"): the settings, the supervisor registry, the to-do book's open supervision, the guests, a direction's
// machine and notes, the conversations' origins and roles, the node's announcement of tone cards and the tone cards
// themselves, and the platform.Base method it uses (Session), named here rather than embedding the whole base. No root
// type is in it. The root's supervision_instructions.go implements it.
type Host interface {
	// Session is one session as its machine lists it; false when there is none.
	Session(ctx context.Context, machine, id string) (proto.Session, bool)
	// Settings is the assistant's settings as they are now, one snapshot.
	Settings(ctx context.Context) Settings
	// SupervisionRoleOf is conversation id's role in the supervisor registry.
	SupervisionRoleOf(ctx context.Context, id string) supervisionrole.Role
	// SameMachine says whether a and b name one computer.
	SameMachine(a, b string) bool
	// DirectionMachine is the computer hosting conversation id under cfg, a snapshot Settings answered.
	DirectionMachine(ctx context.Context, cfg Settings, id string) string
	// IsBackgroundCallerOn says that machine's session is a background supervisor's caller.
	IsBackgroundCallerOn(ctx context.Context, machine, session string) bool
	// IsBackgroundSession says that conversation id is a background supervisor.
	IsBackgroundSession(ctx context.Context, id string) bool
	// OwnsOpenSupervision says that conversation id supervises an open to-do. Its error is the to-do book's failure to
	// load: ownership is then unknown.
	OwnsOpenSupervision(ctx context.Context, id string) (bool, error)
	// GuestOf says that machine's session is a guest's conversation; an error when the guests cannot be read.
	GuestOf(ctx context.Context, machine, session string) (bool, error)
	// LeadIdle says that a send now finds conversation c idle, as its computer lists it (known false: not listed).
	LeadIdle(c proto.Session, known bool) bool
	// RecordSupervisionRole keeps role as the one a send to machine's conversation id starts it with.
	RecordSupervisionRole(ctx context.Context, machine, id string, role supervisionrole.Role) error
	// WorkingSupervisionRole is the role machine's conversation id runs on now; false when none was recorded.
	WorkingSupervisionRole(ctx context.Context, machine, id string) (supervisionrole.Role, bool)
	// LeaderPolicy is policy as it is in effect for conversation id: with a leader's direction notes, and the notes
	// and role that a busy send keeps. idle says the send finds the conversation idle; cfg is the snapshot Settings
	// answered.
	LeaderPolicy(ctx context.Context, id, policy string, idle bool, role supervisionrole.Role, cfg Settings) (string, error)
	// LeaderDirectOn says that direction leader id takes the direct prompt profile's launch.
	LeaderDirectOn(ctx context.Context, id string) bool
	// NodeAnnounced says that machine's node announced capability, as the physical devices know it.
	NodeAnnounced(machine, capability string) bool
	// ConversationOriginOf is where conversation id came from, as the manager noted it (found false: not noted); an
	// error when the notes cannot be read.
	ConversationOriginOf(ctx context.Context, machine, id string) (origin, ref, ext string, found bool, err error)
	// RunsScheduledTask says that session is a scheduled task's own conversation.
	RunsScheduledTask(ctx context.Context, session string) bool
	// TwinPlace is the Inbox place of conversation sessionID's twin (twin: an Inbox conversation) and its first card;
	// known false when it has none, busy true while the Inbox's book is held.
	TwinPlace(sessionID string, twin bool) (place assistantwire.TonePlace, first proto.ToneCardRef, known, busy bool)
	// ToneRevision is the tone cards' revision; 0 while no set was ever saved.
	ToneRevision(ctx context.Context) assistantwire.ToneRevision
	// ToneBlock is the tone card block for the conversation v describes (tonecards.Component.SessionBlock).
	ToneBlock(ctx context.Context, v tonecards.Session) (block, owner string, carries bool)
}

// Startup marks a manager-authorized start before its conversation id exists: the start's context carries the
// supervisionrole.Role under it. It is never read from RPC parameters or inferred from a model purpose supplied by a
// caller.
type Startup struct{}

// Component is the policy on its Host. It holds no state, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the policy on h.
func New(h Host) *Component { return &Component{host: h} }

// FollowsSetting: conversation id is a direction's leader or the background supervisor, the conversations that follow
// Main chat's model setting (follows_setting, part of the node's process key) on every message. A start with no id yet
// answers for the role the start was authorized for (Startup).
func (s *Component) FollowsSetting(ctx context.Context, id string) bool {
	if id == "" {
		role, ok := ctx.Value(Startup{}).(supervisionrole.Role)
		return ok && (role == supervisionrole.RoleLeader() || role == supervisionrole.RoleBackground())
	}
	if s.host.SupervisionRoleOf(ctx, id).IsLeader() {
		return true
	}
	cfg := s.host.Settings(ctx)
	return id != cfg.Main() && id == cfg.Background()
}
