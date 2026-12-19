package collab

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/collabwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func createMembers() []collabwire.AddMemberRequest {
	return []collabwire.AddMemberRequest{
		{ParticipantID: "owner", DisplayName: "Owner", Kind: collabwire.ParticipantKindHuman, Role: collabwire.GroupMemberRoleOwner,
			Binding: collabwire.ParticipantBinding{EndpointKind: collabwire.BindingEndpointKindHumanDevice}},
		{ParticipantID: "codex", DisplayName: "Codex", Kind: collabwire.ParticipantKindCodingAgent, Role: collabwire.GroupMemberRoleMember,
			Binding: collabwire.ParticipantBinding{EndpointKind: collabwire.BindingEndpointKindCodingA2a,
				AgentRef: &wireids.AgentRef{Machine: "mac-1", Session: "s-1"}}},
	}
}

// A save that fails while a group and its members are created leaves nothing behind: not in memory, not in the
// store, not after a restart, and no event goes out. The next attempt saves all of it in one write.
func TestCreateGroupWithMembersIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	cell := &kvCell{}
	store, err := NewKVStore(cell.load, cell.save)
	if err != nil {
		t.Fatal(err)
	}
	var events []collabwire.CollabEvent
	eng := NewEngine(store, WithEventListener(func(ev collabwire.CollabEvent) { events = append(events, ev) }))

	cell.mu.Lock()
	cell.fail = errors.New("database is away")
	cell.mu.Unlock()
	if _, _, err := eng.CreateGroupWithMembers(ctx, collabwire.CreateGroupRequest{Name: "Half made"}, createMembers()); err == nil {
		t.Fatal("expected the failed save to surface")
	}
	if groups, _ := eng.ListGroups(ctx); len(groups) != 0 {
		t.Fatalf("a failed create left groups in memory: %+v", groups)
	}
	if len(events) != 0 {
		t.Fatalf("a failed create sent events: %+v", events)
	}
	if raw, _ := cell.load(); len(raw) != 0 {
		t.Fatalf("a failed create reached the store: %s", raw)
	}

	cell.mu.Lock()
	cell.fail = nil
	saves := 0
	cell.mu.Unlock()
	counting := func(raw []byte) error { saves++; return cell.save(raw) }
	store2, _ := NewKVStore(cell.load, counting)
	eng2 := NewEngine(store2)
	g, members, err := eng2.CreateGroupWithMembers(ctx, collabwire.CreateGroupRequest{Name: "Whole"}, createMembers())
	if err != nil {
		t.Fatal(err)
	}
	if saves != 1 {
		t.Fatalf("a group with two members took %d saves, want 1", saves)
	}
	if len(members) != 2 {
		t.Fatalf("members = %+v", members)
	}
	reopened, _ := NewKVStore(cell.load, cell.save)
	eng3 := NewEngine(reopened)
	got, err := eng3.ListMembers(ctx, g.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("after a restart: %+v, %v", got, err)
	}
}

// A member that fails its checks part-way through makes the whole create fail, with nothing kept.
func TestCreateGroupWithMembersRollsBackOnALaterStep(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine(NewMemoryStore())
	members := createMembers()
	members = append(members, collabwire.AddMemberRequest{ParticipantID: "x", DisplayName: "X", Kind: "robot"})
	if _, _, err := eng.CreateGroupWithMembers(ctx, collabwire.CreateGroupRequest{Name: "g"}, members); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
	if groups, _ := eng.ListGroups(ctx); len(groups) != 0 {
		t.Fatalf("groups left behind: %+v", groups)
	}
	// A failure inside the change (a duplicate id) also rolls the group back.
	if _, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{ID: "grp_taken", Name: "taken"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.CreateGroupWithMembers(ctx, collabwire.CreateGroupRequest{ID: "grp_taken", Name: "again"}, createMembers()); !errors.Is(err, ErrDuplicateEntity) {
		t.Fatalf("err = %v, want ErrDuplicateEntity", err)
	}
	if m, _ := eng.ListMembers(ctx, "grp_taken"); len(m) != 0 {
		t.Fatalf("members added to the existing group: %+v", m)
	}
}

// Values outside schema/wire/collab.schema.json's bounds are refused before anything is stored.
func TestEngineRefusesValuesOutsideTheWireBounds(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine(NewMemoryStore())
	long := func(n int) string { return strings.Repeat("名", n) }
	for _, req := range []collabwire.CreateGroupRequest{
		{Name: long(201)},
		{Name: "ok", Topic: long(2001)},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{MaxRounds: 33}},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{MaxAutoHandoffs: 65}},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{MaxPingPongPerPair: -1}},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{MaxWallClockMs: -1}},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{ChairID: collabwire.ParticipantID(long(129))}},
		{Name: "ok", DefaultPolicy: collabwire.RunPolicy{Mode: "chaos"}},
		{Name: "ok", ID: collabwire.GroupID(long(129))},
	} {
		if _, err := eng.CreateGroup(ctx, req); !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrInvalidPolicy) {
			t.Errorf("CreateGroup(%+v) = %v, want a refusal", req.DefaultPolicy, err)
		}
	}
	g, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{Name: long(200), Topic: long(2000),
		DefaultPolicy: collabwire.RunPolicy{MaxRounds: 32, MaxAutoHandoffs: 64}})
	if err != nil {
		t.Fatalf("values at the bounds were refused: %v", err)
	}
	base := collabwire.AddMemberRequest{GroupID: g.ID, ParticipantID: "m", DisplayName: "M", Kind: collabwire.ParticipantKindPersonaAgent,
		Binding: collabwire.ParticipantBinding{EndpointKind: collabwire.BindingEndpointKindPersonaConversation}}
	for name, edit := range map[string]func(*collabwire.AddMemberRequest){
		"long id":     func(r *collabwire.AddMemberRequest) { r.ParticipantID = collabwire.ParticipantID(long(129)) },
		"long name":   func(r *collabwire.AddMemberRequest) { r.DisplayName = long(201) },
		"long avatar": func(r *collabwire.AddMemberRequest) { r.Avatar = long(2001) },
		"bad capability": func(r *collabwire.AddMemberRequest) {
			r.Binding.Capabilities = []collabwire.BindingCapability{"telepathy"}
		},
		"17 capabilities": func(r *collabwire.AddMemberRequest) {
			for range 17 {
				r.Binding.Capabilities = append(r.Binding.Capabilities, collabwire.BindingCapabilityStructuredReply)
			}
		},
		"half agent_ref": func(r *collabwire.AddMemberRequest) { r.Binding.AgentRef = &wireids.AgentRef{Machine: "mac-1"} },
		"bad endpoint":   func(r *collabwire.AddMemberRequest) { r.Binding.EndpointKind = "carrier_pigeon" },
	} {
		req := base
		edit(&req)
		if _, err := eng.AddMember(ctx, req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: AddMember = %v, want ErrInvalidInput", name, err)
		}
	}
	if m, _ := eng.ListMembers(ctx, g.ID); len(m) != 0 {
		t.Fatalf("refused members were stored: %+v", m)
	}
}
