package assistant

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole/supervisionroleadapt"
	"github.com/nwverse/persona/server/internal/prompts"
)

// assistant.supervision_roles supplements direction.RoleInEffect for main, background and side conversations that
// have no direction record. In particular, a manager upgraded while an old full-policy process works must not invent
// a role-filtered fingerprint for it. An idle send records its proposed role with the send's notesCarry: a refusal
// restores the previous role, while acceptance keeps it durably for later working sends and manager restarts.
const supervisionRolesKey = "assistant.supervision_roles"

type supervisionRoleBook struct {
	mu       sync.Mutex
	loaded   bool
	m        map[string]string
	dirty    bool // an accepted or rolled-back in-memory role still needs its durable write retried
	inflight map[string]*supervisionRoleFlight
}

type supervisionRoleFlight struct {
	moved []*supervisionRoleMove
}

// supervisionRoleMove is one in-flight role change. The book's map holds the newest proposed role, just as a direction
// holds its newest notes move; prev restores the last confirmed role when every carrier of this move was refused.
type supervisionRoleMove struct {
	key      string
	prev     string
	hadPrev  bool
	role     string
	carriers int
}

// supervisionRoleKey is unambiguous without NUL, which PostgreSQL jsonb rejects even in an escaped object key.
func supervisionRoleKey(machine, id string) string {
	return strconv.Itoa(len(machine)) + ":" + machine + id
}

// validSupervisionRole is the role a stored word names; an empty or unknown word names none, which its readers fail
// closed on.
func validSupervisionRole(word string) (role supervisionrole.Role, ok bool) {
	supervisionroleadapt.Restore(supervisionroleadapt.Record{Role: word}).Match(
		func(r supervisionrole.Role) { role, ok = r, true }, func() {})
	return role, ok
}

// supervisionRoleWord is role as a direction's RoleInEffect and the supplement store it.
func supervisionRoleWord(role supervisionrole.Role) string {
	return supervisionroleadapt.Store(role).Role
}

// supervisionPolicy is the guided supervision policy for role: the common policy with only that role's own paragraphs.
func supervisionPolicy(role supervisionrole.Role) string {
	return (Settings{}).supervisionPolicyFor(role)
}

// supervisionPolicyFor returns the supervision policy for role under guided or autonomous orchestration.
func (v Settings) supervisionPolicyFor(role supervisionrole.Role) string {
	return prompts.RenderSupervisionInstructionsFor(v.supervisionParts(role))
}

// supervisionParts is role's policy as v selects it; the direct prompt profile's main conversation gets the pointer to
// its complete policy (prompts.RenderSupervisionPointer), every other role its complete policy.
func (v Settings) supervisionParts(role supervisionrole.Role) prompts.SupervisionParts {
	return prompts.SupervisionParts{
		Direct:           role.IsMain() && v.directPromptOn(),
		Main:             role.IsMain(),
		Leader:           role.IsLeader(),
		Background:       role.IsBackground(),
		StartRemedies:    !role.IsBackground(),
		ModelLed:         v.modelLedOn(),
		Autonomous:       v.autonomousOn(),
		TasksKernel:      true,
		LeaderAcceptance: v.LeaderAcceptancePrompt,
	}
}

// supRolesLocked loads the supplement once; b.mu is held. Unknown roles are ignored by its readers and fail closed to
// the complete legacy policy, never to a broader role-filtered one.
func (s *Service) supRolesLocked(ctx context.Context) bool {
	b := &s.supRoles
	if b.loaded {
		return true
	}
	m := map[string]string{}
	if st := s.store(); st != nil {
		if _, err := st.Setting(ctx, supervisionRolesKey, &m); err != nil {
			s.logf("load assistant supervision roles: %v", err)
			return false
		}
	}
	if m == nil {
		m = map[string]string{}
	}
	b.m, b.loaded = m, true
	return true
}

// saveSupervisionRolesLocked persists the newest proposed roles; b.mu is held.
func (s *Service) saveSupervisionRolesLocked(ctx context.Context) error {
	st := s.store()
	if st == nil {
		return nil
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return st.PutSetting(writeCtx, supervisionRolesKey, s.supRoles.m)
}

// workingSupervisionRole returns the role already in effect. A direction record is authoritative once one exists;
// conversations without one use the supplement. A read failure or absent legacy baseline retains the complete policy.
func (s *Service) workingSupervisionRole(ctx context.Context, machine, id string) (role supervisionrole.Role, ok bool) {
	s.directions.mu.Lock()
	loaded := s.directionsLocked(ctx)
	if !loaded {
		s.directions.mu.Unlock()
		return role, false
	}
	if d := s.directions.m[id]; d != nil {
		role, ok = validSupervisionRole(d.RoleInEffect)
		s.directions.mu.Unlock()
		return role, ok
	}
	s.directions.mu.Unlock()
	b := &s.supRoles
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.supRolesLocked(ctx) {
		return role, false
	}
	return validSupervisionRole(b.m[supervisionRoleKey(machine, id)])
}

// recordSupervisionRole proposes an idle role on a send whose outcome its caller reports. Direction records use their
// own notes/role move instead. A policy-only lookup has no carry and therefore cannot create a baseline that a later
// send might present without the node ever accepting it.
func (s *Service) recordSupervisionRole(ctx context.Context, machine, id string, role supervisionrole.Role) error {
	return s.recordSupervisionRoleAccepted(ctx, machine, id, role, false)
}

// recordAcceptedSupervisionRole records a compact startup policy after the node returned its new conversation id.
// If the durable write fails, the accepted in-memory role still prevents this manager from changing a working process
// back to the full fingerprint; the error is logged by the caller and the write is retried by a later idle selection.
func (s *Service) recordAcceptedSupervisionRole(ctx context.Context, machine, id string, role supervisionrole.Role) error {
	return s.recordSupervisionRoleAccepted(ctx, machine, id, role, true)
}

func (s *Service) recordSupervisionRoleAccepted(ctx context.Context, machine, id string, role supervisionrole.Role, accepted bool) error {
	s.directions.mu.Lock()
	loaded := s.directionsLocked(ctx)
	if loaded && s.directions.m[id] != nil {
		s.directions.mu.Unlock()
		return nil
	}
	s.directions.mu.Unlock()
	if !loaded {
		return &supervisionRoleStoreError{}
	}
	carry, _ := ctx.Value(notesCarryKey{}).(*notesCarry)
	b := &s.supRoles
	b.mu.Lock()
	defer b.mu.Unlock()
	if carry != nil && carry.roleDone {
		return nil // a hub retry's policy step already ran, or this send already settled
	}
	if !s.supRolesLocked(ctx) {
		return &supervisionRoleStoreError{}
	}
	key, word := supervisionRoleKey(machine, id), supervisionRoleWord(role)
	if b.m[key] == word {
		if b.dirty {
			if err := s.saveSupervisionRolesLocked(ctx); err != nil {
				return err
			}
			b.dirty = false
		}
		if carry != nil {
			carry.roleDone = true
			if f := b.inflight[key]; f != nil {
				for i := len(f.moved) - 1; i >= 0; i-- {
					if m := f.moved[i]; m.role == word {
						m.carriers++
						carry.role = m
						break
					}
				}
			}
		}
		return nil
	}
	if carry == nil && !accepted {
		return &supervisionRoleStoreError{}
	}
	previous, existed := b.m[key]
	m := &supervisionRoleMove{key: key, prev: previous, hadPrev: existed, role: word, carriers: 1}
	b.m[key] = word
	if err := s.saveSupervisionRolesLocked(ctx); err != nil {
		if accepted {
			b.dirty = true
		} else if existed {
			b.m[key] = previous
		} else {
			delete(b.m, key)
		}
		return err
	}
	b.dirty = false
	if carry != nil {
		if b.inflight == nil {
			b.inflight = map[string]*supervisionRoleFlight{}
		}
		f := b.inflight[key]
		if f == nil {
			f = &supervisionRoleFlight{}
			b.inflight[key] = f
		}
		if f.moved = append(f.moved, m); len(f.moved) > notesInFlightMost {
			f.moved = f.moved[1:]
		}
		carry.role, carry.roleDone = m, true
	}
	return nil
}

func (s *Service) carryHasRole(carry *notesCarry) bool {
	s.supRoles.mu.Lock()
	has := carry.role != nil
	s.supRoles.mu.Unlock()
	return has
}

// supervisionRoleSettle settles the supplement's part of a send. It mirrors notesSettleLocked: acceptance confirms
// this and every earlier move; refusal restores the previous role once no other in-flight send carries this one.
func (s *Service) supervisionRoleSettle(ctx context.Context, carry *notesCarry, taken bool) {
	b := &s.supRoles
	b.mu.Lock()
	defer b.mu.Unlock()
	carry.roleDone = true
	m := carry.role
	carry.role = nil
	if m == nil {
		return
	}
	f := b.inflight[m.key]
	i := -1
	if f != nil {
		i = slices.Index(f.moved, m)
	}
	switch {
	case i < 0:
		return
	case taken:
		f.moved = f.moved[i+1:]
	case m.carriers > 1:
		m.carriers--
		return
	default:
		f.moved = slices.Delete(f.moved, i, i+1)
		if i < len(f.moved) {
			f.moved[i].prev, f.moved[i].hadPrev = m.prev, m.hadPrev
		} else if b.m[m.key] == m.role {
			if m.hadPrev {
				b.m[m.key] = m.prev
			} else {
				delete(b.m, m.key)
			}
			err := s.saveSupervisionRolesLocked(ctx)
			b.dirty = err != nil
			if err != nil {
				s.logf("roll back assistant supervision role: %v", err)
			}
		}
	}
	if len(f.moved) == 0 {
		delete(b.inflight, m.key)
	}
}

type supervisionRoleStoreError struct{}

func (*supervisionRoleStoreError) Error() string {
	return "the assistant's supervision roles could not be read or no send can settle a new role"
}
