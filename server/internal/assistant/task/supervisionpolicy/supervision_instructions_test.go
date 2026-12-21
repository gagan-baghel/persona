package supervisionpolicy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole/supervisionroleadapt"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The fake's computers and conversations.
const (
	home = "home" // the assistant's computer
	away = "away" // another computer
	main = "main" // the main conversation
	bg   = "bg"   // the background supervisor
)

func word(r supervisionrole.Role) string { return supervisionroleadapt.Store(r).Role }

// snap is one Settings snapshot the fake hands out. n numbers them from 1, so a test sees which snapshot a policy was
// written from and which one DirectionMachine and LeaderPolicy were given.
type snap struct {
	n                                                         int
	main, mainMachine, machine, background, backgroundMachine string
}

func (s *snap) Main() string              { return s.main }
func (s *snap) MainMachine() string       { return s.mainMachine }
func (s *snap) Machine() string           { return s.machine }
func (s *snap) Background() string        { return s.background }
func (s *snap) BackgroundMachine() string { return s.backgroundMachine }
func (s *snap) PolicyFor(role supervisionrole.Role) string {
	return fmt.Sprintf("policy %s #%d", word(role), s.n)
}

// noted is a conversation's origin as the fake's ConversationOriginOf notes it.
type noted struct{ origin, ref, ext string }

// twin is the fake's TwinPlace answer for one conversation.
type twin struct {
	place       assistantwire.TonePlace
	first       proto.ToneCardRef
	known, busy bool
}

// fake is a Host that answers from its fields. It keeps every call it gets, in order and with its arguments (calls),
// and each view ToneBlock was given (views); every test compares both whole.
type fake struct {
	settings   snap // the template of each snapshot; n is set per call
	sessions   map[string]proto.Session
	leaders    map[string]bool
	directions map[string]string // DirectionMachine's answer by conversation
	bgCallers  map[string]bool   // by machine/id
	bgSessions map[string]bool
	owns       map[string]bool
	ownsErr    error
	guests     map[string]bool // by machine/id
	guestErr   error
	busy       map[string]bool // LeadIdle answers false for a known conversation listed here
	recordErr  error
	working    map[string]supervisionrole.Role // by machine/id
	leaderErr  error
	direct     map[string]bool
	announced  map[string]bool // by machine
	origins    map[string]noted
	originErr  error
	scheduled  map[string]bool
	twins      map[string]twin
	revision   assistantwire.ToneRevision
	block      string
	carries    bool

	snapshots int
	calls     []string
	views     []tonecards.Session
}

func newFake() *fake {
	return &fake{settings: snap{main: main, mainMachine: home, machine: home, background: bg, backgroundMachine: home}}
}

func (f *fake) record(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

// snapshot is the number of the snapshot cfg is, as the fake handed it out ("?" for any other value).
func snapshot(cfg Settings) string {
	if s, ok := cfg.(*snap); ok {
		return fmt.Sprintf("#%d", s.n)
	}
	return "#?"
}

func (f *fake) Session(_ context.Context, machine, id string) (proto.Session, bool) {
	f.record("Session %s/%s", machine, id)
	c, ok := f.sessions[machine+"/"+id]
	return c, ok
}

func (f *fake) Settings(context.Context) Settings {
	f.snapshots++
	s := f.settings
	s.n = f.snapshots
	f.record("Settings #%d", s.n)
	return &s
}

func (f *fake) SupervisionRoleOf(_ context.Context, id string) supervisionrole.Role {
	f.record("SupervisionRoleOf %s", id)
	if f.leaders[id] {
		return supervisionrole.RoleLeader()
	}
	return supervisionrole.RoleSide()
}

func (f *fake) SameMachine(a, b string) bool {
	f.record("SameMachine %s %s", a, b)
	return a == b
}

func (f *fake) DirectionMachine(_ context.Context, cfg Settings, id string) string {
	f.record("DirectionMachine %s %s", id, snapshot(cfg))
	return f.directions[id]
}

func (f *fake) IsBackgroundCallerOn(_ context.Context, machine, session string) bool {
	f.record("IsBackgroundCallerOn %s/%s", machine, session)
	return f.bgCallers[machine+"/"+session]
}

func (f *fake) IsBackgroundSession(_ context.Context, id string) bool {
	f.record("IsBackgroundSession %s", id)
	return f.bgSessions[id]
}

func (f *fake) OwnsOpenSupervision(_ context.Context, id string) (bool, error) {
	f.record("OwnsOpenSupervision %s", id)
	return f.owns[id], f.ownsErr
}

func (f *fake) GuestOf(_ context.Context, machine, session string) (bool, error) {
	f.record("GuestOf %s/%s", machine, session)
	return f.guests[machine+"/"+session], f.guestErr
}

func (f *fake) LeadIdle(c proto.Session, known bool) bool {
	f.record("LeadIdle %s %t", c.SessionID, known)
	return !known || !f.busy[c.SessionID]
}

func (f *fake) RecordSupervisionRole(_ context.Context, machine, id string, role supervisionrole.Role) error {
	f.record("RecordSupervisionRole %s/%s %s", machine, id, word(role))
	return f.recordErr
}

func (f *fake) WorkingSupervisionRole(_ context.Context, machine, id string) (supervisionrole.Role, bool) {
	f.record("WorkingSupervisionRole %s/%s", machine, id)
	r, ok := f.working[machine+"/"+id]
	return r, ok
}

func (f *fake) LeaderPolicy(_ context.Context, id, policy string, idle bool, role supervisionrole.Role, cfg Settings) (string, error) {
	f.record("LeaderPolicy %s %q idle=%t %s %s", id, policy, idle, word(role), snapshot(cfg))
	if f.leaderErr != nil {
		return "", f.leaderErr
	}
	return "led: " + policy, nil
}

func (f *fake) LeaderDirectOn(_ context.Context, id string) bool {
	f.record("LeaderDirectOn %s", id)
	return f.direct[id]
}

func (f *fake) NodeAnnounced(machine, capability string) bool {
	f.record("NodeAnnounced %s %s", machine, capability)
	return f.announced[machine]
}

func (f *fake) ConversationOriginOf(_ context.Context, machine, id string) (origin, ref, ext string, found bool, err error) {
	f.record("ConversationOriginOf %s/%s", machine, id)
	o, ok := f.origins[id]
	return o.origin, o.ref, o.ext, ok, f.originErr
}

func (f *fake) RunsScheduledTask(_ context.Context, session string) bool {
	f.record("RunsScheduledTask %s", session)
	return f.scheduled[session]
}

func (f *fake) TwinPlace(sessionID string, isTwin bool) (assistantwire.TonePlace, proto.ToneCardRef, bool, bool) {
	f.record("TwinPlace %s %t", sessionID, isTwin)
	t := f.twins[sessionID]
	return t.place, t.first, t.known, t.busy
}

func (f *fake) ToneRevision(context.Context) assistantwire.ToneRevision {
	f.record("ToneRevision")
	return f.revision
}

func (f *fake) ToneBlock(_ context.Context, v tonecards.Session) (block, owner string, carries bool) {
	f.record("ToneBlock")
	f.views = append(f.views, v)
	return f.block, "owner-" + f.block, f.carries
}

// assistantRow is a conversation the node lists as an assistant conversation on machine.
func assistantRow(machine, id string) proto.Session {
	return proto.Session{MachineID: machine, SessionID: id, Assistant: true}
}

func (f *fake) list(rows ...proto.Session) *fake {
	f.sessions = map[string]proto.Session{}
	for _, c := range rows {
		f.sessions[c.MachineID+"/"+c.SessionID] = c
	}
	return f
}

func sameCalls(t *testing.T, f *fake, want ...string) {
	t.Helper()
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls\n got %q\nwant %q", f.calls, want)
	}
}

func sameViews(t *testing.T, f *fake, want ...tonecards.Session) {
	t.Helper()
	if !reflect.DeepEqual(f.views, want) {
		t.Fatalf("views\n got %+v\nwant %+v", f.views, want)
	}
}

func TestRuntimeLacksNeedsTheExplicitCapability(t *testing.T) {
	for _, tc := range []struct {
		name  string
		c     proto.Session
		lacks bool
	}{
		{"not a runtime's", proto.Session{}, false},
		{"a runtime with no capabilities", proto.Session{SourceKind: proto.SourceRuntime}, true},
		{"a runtime without the policy channel", proto.Session{SourceKind: proto.SourceRuntime,
			Capabilities: &proto.SessionCapabilities{Send: true}}, true},
		{"a runtime with the policy channel", proto.Session{SourceKind: proto.SourceRuntime,
			Capabilities: &proto.SessionCapabilities{SupervisionPolicy: true}}, false},
	} {
		if got := RuntimeLacks(tc.c); got != tc.lacks {
			t.Errorf("%s: RuntimeLacks = %t, want %t", tc.name, got, tc.lacks)
		}
	}
}

func TestRuntimeWithAndWithoutReadTheListedSession(t *testing.T) {
	with := proto.Session{MachineID: home, SessionID: "with", SourceKind: proto.SourceRuntime,
		Capabilities: &proto.SessionCapabilities{SupervisionPolicy: true}}
	without := proto.Session{MachineID: home, SessionID: "without", SourceKind: proto.SourceRuntime}
	f := newFake().list(with, without, assistantRow(home, "plain"))
	c := New(f)
	ctx := context.Background()
	for _, tc := range []struct {
		id            string
		with, without bool
	}{
		{"with", true, false},
		{"without", false, true},
		{"plain", false, false},
		{"unlisted", false, false},
	} {
		if got := c.RuntimeWith(ctx, home, tc.id); got != tc.with {
			t.Errorf("RuntimeWith %s = %t, want %t", tc.id, got, tc.with)
		}
		if got := c.RuntimeWithout(ctx, home, tc.id); got != tc.without {
			t.Errorf("RuntimeWithout %s = %t, want %t", tc.id, got, tc.without)
		}
	}
	if c.RuntimeWithout(ctx, home, "") {
		t.Error("RuntimeWithout of no conversation = true")
	}
	sameCalls(t, f,
		"Session home/with", "Session home/with",
		"Session home/without", "Session home/without",
		"Session home/plain", "Session home/plain",
		"Session home/unlisted", "Session home/unlisted")
}

// role is the instructions and their role as the policy chooses them for machine's conversation id.
type role struct {
	text, role string
	err        error
}

func chosen(f *fake, machine, id string) role {
	text, r, err := New(f).supervisionInstructionsWithRole(context.Background(), machine, id)
	return role{text, string(r), err}
}

func TestInstructionsChooseTheRole(t *testing.T) {
	legacy := prompts.RenderSupervisionInstructions()
	errOwners := errors.New("to-do book unavailable")
	errGuests := errors.New("guests unreadable")
	errNotes := errors.New("notes unreadable")
	for _, tc := range []struct {
		name        string
		set         func(f *fake)
		machine, id string
		want        role
		calls       []string
	}{{
		name: "no conversation yet", machine: home, id: "",
		calls: []string{"Settings #1"},
	}, {
		name: "the main conversation, unlisted, so idle", machine: home, id: main,
		want: role{text: "led: policy main #1", role: "main"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`},
	}, {
		name: "the main conversation on another computer than its route", machine: away, id: main,
		calls: []string{"Settings #1"},
	}, {
		name: "the main conversation on its route's computer, not the assistant's", machine: away, id: main,
		set:  func(f *fake) { f.settings.mainMachine = away },
		want: role{text: "led: policy main #1", role: "main"},
		calls: []string{"Settings #1", "Session away/main", "IsBackgroundCallerOn away/main", "SupervisionRoleOf main",
			"GuestOf away/main", "LeadIdle  false", "RecordSupervisionRole away/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`},
	}, {
		name: "the main conversation on the assistant's computer, not its route's", machine: home, id: main,
		set:   func(f *fake) { f.settings.mainMachine = away },
		calls: []string{"Settings #1"},
	}, {
		name: "a conversation on another computer that leads no direction", machine: away, id: "side",
		calls: []string{"Settings #1", "SupervisionRoleOf side"},
	}, {
		name: "a leader away from its direction's computer", machine: away, id: "lead",
		set: func(f *fake) {
			f.leaders = map[string]bool{"lead": true}
			f.directions = map[string]string{"lead": home}
		},
		calls: []string{"Settings #1", "SupervisionRoleOf lead", "DirectionMachine lead #1", "SameMachine away home"},
	}, {
		name: "a leader on its direction's computer", machine: away, id: "lead",
		set: func(f *fake) {
			f.leaders = map[string]bool{"lead": true}
			f.directions = map[string]string{"lead": away}
			f.list(assistantRow(away, "lead"))
		},
		want: role{text: "led: policy leader #1", role: "leader"},
		calls: []string{"Settings #1", "SupervisionRoleOf lead", "DirectionMachine lead #1", "SameMachine away away",
			"Session away/lead", "IsBackgroundCallerOn away/lead", "SupervisionRoleOf lead", "GuestOf away/lead",
			"LeadIdle lead true", "RecordSupervisionRole away/lead leader",
			`LeaderPolicy lead "policy leader #1" idle=true leader #1`},
	}, {
		name: "a runtime without the policy channel", machine: home, id: main,
		set: func(f *fake) {
			f.list(proto.Session{MachineID: home, SessionID: main, SourceKind: proto.SourceRuntime})
		},
		calls: []string{"Settings #1", "Session home/main"},
	}, {
		name: "the background supervisor by the settings", machine: home, id: bg,
		want: role{text: "led: policy background #1", role: "background"},
		calls: []string{"Settings #1", "Session home/bg", "SupervisionRoleOf bg",
			"GuestOf home/bg", "LeadIdle  false", "RecordSupervisionRole home/bg background",
			`LeaderPolicy bg "policy background #1" idle=true background #1`},
	}, {
		name: "the background supervisor's id on a computer the settings do not name for it", machine: home, id: bg,
		set: func(f *fake) { f.settings.backgroundMachine = away },
		calls: []string{"Settings #1", "Session home/bg", "IsBackgroundCallerOn home/bg", "SupervisionRoleOf bg",
			"OwnsOpenSupervision bg"},
	}, {
		name: "the background supervisor's caller", machine: home, id: "round",
		set:  func(f *fake) { f.bgCallers = map[string]bool{"home/round": true} },
		want: role{text: "led: policy background #1", role: "background"},
		calls: []string{"Settings #1", "Session home/round", "IsBackgroundCallerOn home/round",
			"SupervisionRoleOf round", "GuestOf home/round", "LeadIdle  false",
			"RecordSupervisionRole home/round background",
			`LeaderPolicy round "policy background #1" idle=true background #1`},
	}, {
		name: "an Agent's session is no side supervisor", machine: home, id: "agent",
		set:   func(f *fake) { f.list(proto.Session{MachineID: home, SessionID: "agent"}) },
		calls: []string{"Settings #1", "Session home/agent", "IsBackgroundCallerOn home/agent", "SupervisionRoleOf agent"},
	}, {
		name: "a side conversation's unknown ownership is an error, not a demotion", machine: home, id: "side",
		set:  func(f *fake) { f.ownsErr = errOwners },
		want: role{err: errOwners},
		calls: []string{"Settings #1", "Session home/side", "IsBackgroundCallerOn home/side", "SupervisionRoleOf side",
			"OwnsOpenSupervision side"},
	}, {
		name: "a side conversation without an open task", machine: home, id: "side",
		calls: []string{"Settings #1", "Session home/side", "IsBackgroundCallerOn home/side", "SupervisionRoleOf side",
			"OwnsOpenSupervision side"},
	}, {
		name: "a side conversation that supervises an open task", machine: home, id: "side",
		set:  func(f *fake) { f.owns = map[string]bool{"side": true}; f.list(assistantRow(home, "side")) },
		want: role{text: "led: policy side #1", role: "side"},
		calls: []string{"Settings #1", "Session home/side", "IsBackgroundCallerOn home/side", "SupervisionRoleOf side",
			"OwnsOpenSupervision side", "GuestOf home/side", "LeadIdle side true",
			"RecordSupervisionRole home/side side", `LeaderPolicy side "policy side #1" idle=true side #1`},
	}, {
		name: "unreadable guests fail closed", machine: home, id: main,
		set:   func(f *fake) { f.guestErr = errGuests },
		want:  role{err: errGuests},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main", "GuestOf home/main"},
	}, {
		name: "a guest's conversation never supervises", machine: home, id: main,
		set:   func(f *fake) { f.guests = map[string]bool{"home/main": true} },
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main", "GuestOf home/main"},
	}, {
		name: "a role that cannot be kept keeps the complete legacy policy", machine: home, id: main,
		set:  func(f *fake) { f.recordErr = errors.New("store down") },
		want: role{text: "led: " + legacy, role: "main"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			fmt.Sprintf("LeaderPolicy main %q idle=false main #1", legacy)},
	}, {
		name: "a busy conversation keeps the role it runs on", machine: home, id: "side",
		set: func(f *fake) {
			f.owns = map[string]bool{"side": true}
			f.list(assistantRow(home, "side"))
			f.busy = map[string]bool{"side": true}
			f.working = map[string]supervisionrole.Role{"home/side": supervisionrole.RoleLeader()}
		},
		want: role{text: "led: policy leader #1", role: "leader"},
		calls: []string{"Settings #1", "Session home/side", "IsBackgroundCallerOn home/side", "SupervisionRoleOf side",
			"OwnsOpenSupervision side", "GuestOf home/side", "LeadIdle side true",
			"WorkingSupervisionRole home/side", `LeaderPolicy side "policy leader #1" idle=false side #1`},
	}, {
		name: "a busy conversation with no role kept keeps the complete legacy policy", machine: home, id: main,
		set: func(f *fake) {
			f.list(assistantRow(home, main))
			f.busy = map[string]bool{main: true}
		},
		want: role{text: "led: " + legacy, role: "main"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle main true", "WorkingSupervisionRole home/main",
			fmt.Sprintf("LeaderPolicy main %q idle=false main #1", legacy)},
	}, {
		name: "a direction's notes that cannot be read", machine: home, id: main,
		set:  func(f *fake) { f.leaderErr = errNotes },
		want: role{role: "main", err: errNotes},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			if tc.set != nil {
				tc.set(f)
			}
			if tc.want.role == "" && tc.want.err == nil {
				tc.want.role = string(assistantwire.SupervisionRoleNone)
			}
			got := chosen(f, tc.machine, tc.id)
			if got.text != tc.want.text || got.role != tc.want.role || !errors.Is(got.err, tc.want.err) ||
				(got.err == nil) != (tc.want.err == nil) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			sameCalls(t, f, tc.calls...)
			sameViews(t, f)
		})
	}
}

func TestInstructionsIsTheChosenText(t *testing.T) {
	f := newFake()
	text, err := New(f).Instructions(context.Background(), home, main)
	if err != nil || text != "led: policy main #1" {
		t.Fatalf("Instructions = %q, %v", text, err)
	}
	sameCalls(t, f, "Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
		"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
		`LeaderPolicy main "policy main #1" idle=true main #1`)
}

// callers is what a caller of PutInstructions put into a send's params; the policy overwrites every key of it.
func callers() map[string]any {
	return map[string]any{"supervision_instructions": "the caller's", "supervision_role": "main",
		"direct_leader": true, "style_instructions": "the caller's card", "text": "hello"}
}

func TestPutInstructionsOverwritesTheCallersKeys(t *testing.T) {
	for _, tc := range []struct {
		name        string
		set         func(f *fake)
		ctx         context.Context
		machine, id string
		params      map[string]any
		want        map[string]any
		err         string
		calls       []string
	}{{
		name: "no role clears the caller's", machine: away, id: "side", params: callers(),
		want:  map[string]any{"supervision_instructions": "", "text": "hello"},
		calls: []string{"Settings #1", "SupervisionRoleOf side", "NodeAnnounced away assistant_style_instructions"},
	}, {
		name: "a leader on the direct launch", machine: away, id: "lead", params: callers(),
		set: func(f *fake) {
			f.leaders = map[string]bool{"lead": true}
			f.directions = map[string]string{"lead": away}
			f.direct = map[string]bool{"lead": true}
		},
		want: map[string]any{"supervision_instructions": "led: policy leader #1", "supervision_role": "leader",
			"direct_leader": true, "text": "hello"},
		calls: []string{"Settings #1", "SupervisionRoleOf lead", "DirectionMachine lead #1", "SameMachine away away",
			"Session away/lead", "IsBackgroundCallerOn away/lead", "SupervisionRoleOf lead", "GuestOf away/lead",
			"LeadIdle  false", "RecordSupervisionRole away/lead leader",
			`LeaderPolicy lead "policy leader #1" idle=true leader #1`, "LeaderDirectOn lead",
			"NodeAnnounced away assistant_style_instructions"},
	}, {
		name: "a leader on the standard launch", machine: away, id: "lead", params: callers(),
		set: func(f *fake) {
			f.leaders = map[string]bool{"lead": true}
			f.directions = map[string]string{"lead": away}
		},
		want: map[string]any{"supervision_instructions": "led: policy leader #1", "supervision_role": "leader", "text": "hello"},
		calls: []string{"Settings #1", "SupervisionRoleOf lead", "DirectionMachine lead #1", "SameMachine away away",
			"Session away/lead", "IsBackgroundCallerOn away/lead", "SupervisionRoleOf lead", "GuestOf away/lead",
			"LeadIdle  false", "RecordSupervisionRole away/lead leader",
			`LeaderPolicy lead "policy leader #1" idle=true leader #1`, "LeaderDirectOn lead",
			"NodeAnnounced away assistant_style_instructions"},
	}, {
		name: "the main conversation is no leader on the direct launch", machine: home, id: main, params: callers(),
		set:  func(f *fake) { f.direct = map[string]bool{main: true} },
		want: map[string]any{"supervision_instructions": "led: policy main #1", "supervision_role": "main", "text": "hello"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`, "NodeAnnounced home assistant_style_instructions"},
	}, {
		name: "a node that takes tone cards, none ever saved", machine: home, id: main, params: callers(),
		set:  func(f *fake) { f.announced = map[string]bool{home: true}; f.block, f.carries = "a card", true },
		want: map[string]any{"supervision_instructions": "led: policy main #1", "supervision_role": "main", "text": "hello"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`, "NodeAnnounced home assistant_style_instructions",
			"ToneRevision"},
	}, {
		name: "a node that takes tone cards gets the conversation's", machine: home, id: main, params: callers(),
		set: func(f *fake) {
			f.announced = map[string]bool{home: true}
			f.revision, f.block, f.carries = 3, "a card", true
		},
		want: map[string]any{"supervision_instructions": "led: policy main #1", "supervision_role": "main",
			"style_instructions": "a card", "text": "hello"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`, "NodeAnnounced home assistant_style_instructions",
			"ToneRevision", "Session home/main", "Settings #2", "ConversationOriginOf home/main", "GuestOf home/main",
			"IsBackgroundSession main", "IsBackgroundCallerOn home/main", "TwinPlace main false", "ToneBlock"},
	}, {
		name: "a card that does not apply clears the node's", machine: home, id: main, params: callers(),
		set: func(f *fake) {
			f.announced = map[string]bool{home: true}
			f.revision, f.carries = 3, true
		},
		want: map[string]any{"supervision_instructions": "led: policy main #1", "supervision_role": "main",
			"style_instructions": "", "text": "hello"},
		calls: []string{"Settings #1", "Session home/main", "IsBackgroundCallerOn home/main", "SupervisionRoleOf main",
			"GuestOf home/main", "LeadIdle  false", "RecordSupervisionRole home/main main",
			`LeaderPolicy main "policy main #1" idle=true main #1`, "NodeAnnounced home assistant_style_instructions",
			"ToneRevision", "Session home/main", "Settings #2", "ConversationOriginOf home/main", "GuestOf home/main",
			"IsBackgroundSession main", "IsBackgroundCallerOn home/main", "TwinPlace main false", "ToneBlock"},
	}, {
		name: "a start takes its context's role from a second snapshot", machine: home, id: "", params: callers(),
		ctx: context.WithValue(context.Background(), Startup{}, supervisionrole.RoleBackground()),
		want: map[string]any{"supervision_instructions": "policy background #2", "supervision_role": "background",
			"text": "hello"},
		calls: []string{"Settings #1", "Settings #2", "NodeAnnounced home assistant_style_instructions"},
	}, {
		name: "a guest's start takes no role", machine: home, id: "",
		params: map[string]any{"guest": "g1", "supervision_role": "main"},
		ctx:    context.WithValue(context.Background(), Startup{}, supervisionrole.RoleMain()),
		want:   map[string]any{"guest": "g1", "supervision_instructions": ""},
		calls:  []string{"Settings #1", "NodeAnnounced home assistant_style_instructions"},
	}, {
		name: "a start with an unknown role fails", machine: home, id: "", params: callers(),
		ctx:   context.WithValue(context.Background(), Startup{}, "main"),
		want:  callers(),
		err:   "invalid supervision startup role string",
		calls: []string{"Settings #1"},
	}, {
		name: "unknown ownership changes nothing", machine: home, id: "side", params: callers(),
		set:  func(f *fake) { f.ownsErr = errors.New("to-do book unavailable") },
		want: callers(),
		err:  "to-do book unavailable",
		calls: []string{"Settings #1", "Session home/side", "IsBackgroundCallerOn home/side", "SupervisionRoleOf side",
			"OwnsOpenSupervision side"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			if tc.set != nil {
				tc.set(f)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			p := maps.Clone(tc.params)
			err := New(f).PutInstructions(ctx, tc.machine, tc.id, p)
			if got := fmt.Sprint(err); (tc.err == "" && err != nil) || (tc.err != "" && got != tc.err) {
				t.Fatalf("PutInstructions = %v, want %q", err, tc.err)
			}
			if !reflect.DeepEqual(p, tc.want) {
				t.Fatalf("params\n got %v\nwant %v", p, tc.want)
			}
			sameCalls(t, f, tc.calls...)
			var views []tonecards.Session
			if slices.Contains(tc.calls, "ToneBlock") {
				views = []tonecards.Session{tonecards.NewSession(main).Public(false).Slot(true).Snapshot(false).
					Known(false).Origin("", "", "").Guest(false).Main(true).Background(false).Scheduled(false)}
			}
			sameViews(t, f, views...)
		})
	}
}

func TestToneSessionBlockDescribesTheConversation(t *testing.T) {
	place := assistantwire.TonePlace{Surface: "inbox"}
	card := proto.ToneCardRef{ID: "card-1", Version: 2}
	for _, tc := range []struct {
		name        string
		set         func(f *fake)
		ctx         context.Context
		machine, id string
		p           map[string]any
		placed      bool
		want        tonecards.Session
		calls       []string
		none        bool // no block: ToneBlock is not asked
	}{{
		name: "no set ever saved", machine: home, id: main, placed: true,
		set:   func(f *fake) { f.revision = 0 },
		calls: []string{"ToneRevision"}, none: true,
	}, {
		name: "a start, as its params and context say", machine: home, id: "", placed: true,
		ctx: context.WithValue(context.Background(), Startup{}, supervisionrole.RoleMain()),
		p:   map[string]any{"origin": "task", "task_execution": true, "guest": "g1", "public": true},
		want: tonecards.NewSession("").Public(true).Slot(true).Snapshot(false).Known(true).Origin("task", "", "").
			Main(true).Guest(true).Background(false).Scheduled(true),
		calls: []string{"ToneRevision", "ToneBlock"},
	}, {
		name: "a background start, placed nowhere", machine: home, id: "",
		ctx: context.WithValue(context.Background(), Startup{}, supervisionrole.RoleBackground()),
		p:   map[string]any{"origin": "task"},
		want: tonecards.NewSession("").Known(true).Origin("task", "", "").Main(false).Guest(false).Background(true).
			Scheduled(false),
		calls: []string{"ToneRevision", "ToneBlock"},
	}, {
		name: "a leader's conversation for its live context, with its noted origin", machine: away, id: "lead", placed: true,
		set: func(f *fake) {
			f.list(assistantRow(away, "lead"))
			f.leaders = map[string]bool{"lead": true}
			f.directions = map[string]string{"lead": away}
			f.origins = map[string]noted{"lead": {"user", "ref-1", "ext-1"}}
		},
		want: tonecards.NewSession("lead").Snapshot(true).Known(true).Origin("user", "ref-1", "ext-1").Guest(false).
			Main(true).Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session away/lead", "Settings #1", "ConversationOriginOf away/lead",
			"GuestOf away/lead", "SupervisionRoleOf lead", "DirectionMachine lead #1", "SameMachine away away",
			"IsBackgroundSession lead", "IsBackgroundCallerOn away/lead", "TwinPlace lead false", "ToneBlock"},
	}, {
		name: "the main conversation on its route's computer, not the assistant's", machine: away, id: main, placed: true,
		set: func(f *fake) {
			f.settings.mainMachine = away
			f.list(assistantRow(away, main))
			f.origins = map[string]noted{main: {origin: "user"}}
		},
		want: tonecards.NewSession(main).Snapshot(true).Known(true).Origin("user", "", "").Guest(false).Main(true).
			Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session away/main", "Settings #1", "ConversationOriginOf away/main",
			"GuestOf away/main", "IsBackgroundSession main", "IsBackgroundCallerOn away/main", "TwinPlace main false",
			"ToneBlock"},
	}, {
		name: "the main conversation on the assistant's computer, not its route's", machine: home, id: main, placed: true,
		set: func(f *fake) {
			f.settings.mainMachine = away
			f.list(assistantRow(home, main))
			f.origins = map[string]noted{main: {origin: "user"}}
		},
		want: tonecards.NewSession(main).Snapshot(true).Known(true).Origin("user", "", "").Guest(false).Main(false).
			Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session home/main", "Settings #1", "ConversationOriginOf home/main",
			"GuestOf home/main", "SupervisionRoleOf main", "IsBackgroundSession main", "IsBackgroundCallerOn home/main",
			"TwinPlace main false", "ToneBlock"},
	}, {
		name: "an origin not noted is the one the node lists", machine: home, id: "chat", placed: true,
		p: map[string]any{},
		set: func(f *fake) {
			c := assistantRow(home, "chat")
			c.Origin, c.OriginRef, c.OpenedBy = "task", "t1", "ext-2"
			f.list(c)
			f.bgSessions = map[string]bool{"chat": true}
			f.scheduled = map[string]bool{"chat": true}
		},
		want: tonecards.NewSession("chat").Slot(true).Known(true).Origin("task", "t1", "ext-2").Guest(false).
			Main(false).Background(true).Scheduled(true),
		calls: []string{"ToneRevision", "Session home/chat", "Settings #1", "ConversationOriginOf home/chat",
			"GuestOf home/chat", "SupervisionRoleOf chat", "IsBackgroundSession chat", "RunsScheduledTask chat",
			"TwinPlace chat false", "ToneBlock"},
	}, {
		name: "an Inbox conversation speaks at its twin's place", machine: home, id: "twin", placed: true,
		set: func(f *fake) {
			f.list(assistantRow(home, "twin"))
			f.origins = map[string]noted{"twin": {origin: "inbox"}}
			f.twins = map[string]twin{"twin": {place: place, first: card, known: true}}
		},
		want: tonecards.NewSession("twin").Snapshot(true).Known(true).Origin("inbox", "", "").Guest(false).
			Main(false).Background(false).Scheduled(false).Item(place).First(card),
		calls: []string{"ToneRevision", "Session home/twin", "Settings #1", "ConversationOriginOf home/twin",
			"GuestOf home/twin", "SupervisionRoleOf twin", "IsBackgroundSession twin", "IsBackgroundCallerOn home/twin",
			"TwinPlace twin true", "ToneBlock"},
	}, {
		name: "an Inbox whose book is held keeps the twin's card", machine: home, id: "twin", placed: true,
		set: func(f *fake) {
			f.list(assistantRow(home, "twin"))
			f.origins = map[string]noted{"twin": {origin: "inbox"}}
			f.twins = map[string]twin{"twin": {busy: true}}
		},
		calls: []string{"ToneRevision", "Session home/twin", "Settings #1", "ConversationOriginOf home/twin",
			"GuestOf home/twin", "SupervisionRoleOf twin", "IsBackgroundSession twin", "IsBackgroundCallerOn home/twin",
			"TwinPlace twin true"},
		none: true,
	}, {
		name: "unreadable origins leave the conversation unknown", machine: home, id: main, placed: true,
		set: func(f *fake) {
			f.list(assistantRow(home, main))
			f.originErr = errors.New("origins unreadable")
		},
		want: tonecards.NewSession(main).Snapshot(true).Known(false).Origin("", "", "").Guest(false).Main(true).
			Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session home/main", "Settings #1", "ConversationOriginOf home/main",
			"GuestOf home/main", "IsBackgroundSession main", "IsBackgroundCallerOn home/main", "TwinPlace main false",
			"ToneBlock"},
	}, {
		name: "unreadable guests leave the conversation unknown", machine: home, id: main, placed: true,
		set: func(f *fake) {
			f.list(assistantRow(home, main))
			f.origins = map[string]noted{main: {origin: "user"}}
			f.guestErr = errors.New("guests unreadable")
		},
		want: tonecards.NewSession(main).Snapshot(true).Known(false).Origin("user", "", "").Guest(false).Main(true).
			Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session home/main", "Settings #1", "ConversationOriginOf home/main",
			"GuestOf home/main", "IsBackgroundSession main", "IsBackgroundCallerOn home/main", "TwinPlace main false",
			"ToneBlock"},
	}, {
		name: "an Agent's session is not known as a conversation", machine: home, id: "agent",
		set: func(f *fake) {
			f.list(proto.Session{MachineID: home, SessionID: "agent", Origin: "user"})
			f.guests = map[string]bool{"home/agent": true}
		},
		want: tonecards.NewSession("agent").Known(false).Origin("user", "", "").Guest(true).Main(false).
			Background(false).Scheduled(false),
		calls: []string{"ToneRevision", "Session home/agent", "Settings #1", "ConversationOriginOf home/agent",
			"GuestOf home/agent", "SupervisionRoleOf agent", "IsBackgroundSession agent",
			"IsBackgroundCallerOn home/agent", "TwinPlace agent false", "ToneBlock"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.revision, f.block, f.carries = 7, "the block", true
			if tc.set != nil {
				tc.set(f)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			block, owner, carries := New(f).ToneSessionBlock(ctx, tc.machine, tc.id, tc.p, tc.placed)
			if tc.none {
				if block != "" || owner != "" || carries {
					t.Fatalf("ToneSessionBlock = %q, %q, %t, want none", block, owner, carries)
				}
				sameCalls(t, f, tc.calls...)
				sameViews(t, f)
				return
			}
			if block != "the block" || owner != "owner-the block" || !carries {
				t.Fatalf("ToneSessionBlock = %q, %q, %t, want ToneBlock's answer", block, owner, carries)
			}
			sameCalls(t, f, tc.calls...)
			sameViews(t, f, tc.want)
		})
	}
}
