package meetingsessionapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// guestKeep is how long a non-room guest conversation is remembered after it started. Meeting rooms are kept until
// deleted and are exempt from the age sweep.
const guestKeep = 30 * 24 * time.Hour

// IsRoom reports whether session is a meeting room on any machine. The guest map is keyed by session id alone, so the
// machine is not part of this question. A read failure answers false: what cannot be told is no room.
func (s *Service) IsRoom(session string) bool {
	if session == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isRoomLocked(context.Background(), session)
}

// isRoomLocked answers the room question with the mutex held. The turn paths call the public IsRoom before taking the
// lock; this locked variant exists so a caller that already holds s.mu can test the room shortcut without re-entering
// the non-reentrant mutex.
func (s *Service) isRoomLocked(ctx context.Context, session string) bool {
	if err := s.loadGuestsLocked(ctx); err != nil {
		return false
	}
	guest := s.guests[session]
	return guest != nil && guest.Kind == meetingsessionwire.GuestKindMeeting
}

// RoomOf returns the domain reference (the historical recording id) of session's meeting room on machine. It reports
// found=false for a missing or non-meeting guest, a different machine under the host same-machine rule, or an empty
// session. A read failure returns the error so callers can refuse.
func (s *Service) RoomOf(ctx context.Context, machine, session string) (string, bool, error) {
	if session == "" {
		return "", false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return "", false, err
	}
	guest := s.guests[session]
	if guest == nil || guest.Kind != meetingsessionwire.GuestKindMeeting {
		return "", false, nil
	}
	if !s.sameMachine(string(guest.MachineID), machine) {
		return "", false, nil
	}
	return string(guest.DomainID), true, nil
}

// GuestOf reports whether session is a guest on machine and returns its tools. Unlike RoomOf, the machine match is an
// exact id comparison, matching the previous guestOf. A read failure returns the error.
func (s *Service) GuestOf(ctx context.Context, machine, session string) ([]string, bool, error) {
	if session == "" {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return nil, false, err
	}
	guest := s.guests[session]
	if guest == nil || string(guest.MachineID) != machine {
		return nil, false, nil
	}
	return slices.Clone(guest.Tools), true, nil
}

// GuestTools reports session's tools with no machine filter. It serves the empty-machine web-publish lookup, which
// resolves a session id the host already names globally. A read failure returns the error.
func (s *Service) GuestTools(ctx context.Context, session string) ([]string, bool, error) {
	if session == "" {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return nil, false, err
	}
	guest := s.guests[session]
	if guest == nil {
		return nil, false, nil
	}
	return slices.Clone(guest.Tools), true, nil
}

// GuestExists reports whether any guest record is keyed by session, on any machine. A read failure returns the error so
// callers can fail closed.
func (s *Service) GuestExists(ctx context.Context, session string) (bool, error) {
	if session == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return false, err
	}
	return s.guests[session] != nil, nil
}

// GuestRecord returns a value copy of session's guest record with no machine filter, for host adapters that need the
// kind and kind-specific target fields (the private-DM session matcher). A missing record reports found=false; a read
// failure returns the error.
func (s *Service) GuestRecord(ctx context.Context, session string) (meetingsessionwire.GuestRecord, bool, error) {
	if session == "" {
		return meetingsessionwire.GuestRecord{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return meetingsessionwire.GuestRecord{}, false, err
	}
	guest := s.guests[session]
	if guest == nil {
		return meetingsessionwire.GuestRecord{}, false, nil
	}
	return *guest, true, nil
}

// GuestKindOf returns the guest record's closed kind ("" for a plain extension-opened guest) for machine's session.
// The machine match is exact, as the previous guestKindOf. A missing session, a different machine or an unreadable
// book answers ("", false): the call authorization applies the connector-only rule to plain guests and leaves the
// specialized dispatchers to their own queries.
func (s *Service) GuestKindOf(ctx context.Context, machine, session string) (meetingsessionwire.GuestKind, bool) {
	if session == "" {
		return meetingsessionwire.GuestKindPlain, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return meetingsessionwire.GuestKindPlain, false
	}
	guest := s.guests[session]
	if guest == nil || string(guest.MachineID) != machine {
		return meetingsessionwire.GuestKindPlain, false
	}
	return guest.Kind, true
}

// GuestTargetOf returns the kind-specific target of machine's session guest: the handoff proxy key for
// GuestKindBotHandoff, the chat/thread group key for GuestKindBotGroup or the private-DM visitor key for
// GuestKindLarkXDM. The machine match uses the host same-machine rule, matching the previous handoffOf/groupGuestOf/
// larkxDMGuestOf. A read failure returns the error so callers refuse.
func (s *Service) GuestTargetOf(ctx context.Context, machine, session string, kind meetingsessionwire.GuestKind) (string, bool, error) {
	if session == "" {
		return "", false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return "", false, err
	}
	guest := s.guests[session]
	if guest == nil || guest.Kind != kind || !s.sameMachine(string(guest.MachineID), machine) {
		return "", false, nil
	}
	return guestTarget(guest, kind), true, nil
}

// guestTarget selects the persisted target field for a specialized guest kind.
func guestTarget(guest *meetingsessionwire.GuestRecord, kind meetingsessionwire.GuestKind) string {
	switch kind {
	case meetingsessionwire.GuestKindBotHandoff:
		return guest.Handoff
	case meetingsessionwire.GuestKindBotGroup:
		return guest.Group
	case meetingsessionwire.GuestKindLarkXDM:
		return guest.LarkxDM
	default:
		return ""
	}
}

// PutGuest stores a guest conversation and applies the 30-day retention sweep to non-room guests before inserting. The
// stored time is stamped with the injected clock, as the previous guestPut did. It returns the save error; the in-memory
// record stays present on a failed write, matching the previous best-effort put semantics (the caller reports the error).
func (s *Service) PutGuest(ctx context.Context, session string, guest meetingsessionwire.GuestRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return err
	}
	now := s.clock.Now().UTC()
	for key, existing := range s.guests {
		if existing.Kind != meetingsessionwire.GuestKindMeeting && now.Sub(existing.At) > guestKeep {
			delete(s.guests, key)
		}
	}
	guest.At = now
	row := guest
	s.guests[session] = &row
	return s.saveGuestsLocked(ctx)
}

// DropGuest forgets guest id (a room deleted or a failed guest start), along with any linked placeholder or adopted
// runtime mirror so neither half is left orphaned: it removes id, the runtime session id it points at, and every
// placeholder whose RuntimeSession points back at id. If persisting the updated book fails, the in-memory map is rolled
// back so guest restrictions stay enforced.
func (s *Service) DropGuest(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return err
	}
	removed := map[string]*meetingsessionwire.GuestRecord{}
	remove := func(key string) {
		if guest, ok := s.guests[key]; ok {
			removed[key] = guest
			delete(s.guests, key)
		}
	}
	if guest := s.guests[id]; guest != nil {
		if guest.RuntimeSession != "" {
			remove(guest.RuntimeSession)
		}
		remove(id)
	}
	for key, guest := range s.guests {
		if guest != nil && guest.RuntimeSession == id {
			remove(key)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if err := s.saveGuestsLocked(ctx); err != nil {
		for key, guest := range removed {
			s.guests[key] = guest
		}
		return err
	}
	return nil
}

// AdoptGuestRuntime mirrors the pre-registered placeholder guest record onto the live runtime session id returned by a
// verified guest-isolated runtime, and records RuntimeSession on the placeholder so MCP callbacks carrying the
// placeholder id resolve to the live runtime session. It refuses to overwrite an already-registered runtime id or
// rebind a placeholder that already adopted a different runtime session, preventing cross-guest hijacking and orphaned
// runtime records. A failed save rolls back the in-memory mutation.
func (s *Service) AdoptGuestRuntime(ctx context.Context, machine, placeholderID, runtimeID string) error {
	if placeholderID == "" || runtimeID == "" {
		return errors.New("guest runtime session id is empty")
	}
	if placeholderID == runtimeID {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return err
	}
	orig := s.guests[placeholderID]
	if orig == nil || !s.sameMachine(string(orig.MachineID), machine) {
		return fmt.Errorf("guest placeholder %s not registered on %s", textfmt.Short(placeholderID), machine)
	}
	for key, guest := range s.guests {
		if key == placeholderID || guest == nil {
			continue
		}
		if guest.RuntimeSession == runtimeID {
			return fmt.Errorf("guest runtime session %s is already claimed by %s", textfmt.Short(runtimeID), textfmt.Short(key))
		}
		if guest.RuntimeSession == placeholderID {
			return fmt.Errorf("guest session %s is already an adopted runtime session", textfmt.Short(placeholderID))
		}
	}
	if orig.RuntimeSession != "" {
		if orig.RuntimeSession != runtimeID {
			return fmt.Errorf("guest placeholder %s already adopted runtime session %s",
				textfmt.Short(placeholderID), textfmt.Short(orig.RuntimeSession))
		}
		if existing := s.guests[runtimeID]; existing != nil {
			if !s.sameGuestMirror(orig, existing) {
				return fmt.Errorf("guest runtime session %s conflicts with existing guest record", textfmt.Short(runtimeID))
			}
			return nil
		}
	} else if _, exists := s.guests[runtimeID]; exists {
		return fmt.Errorf("guest runtime session %s is already registered", textfmt.Short(runtimeID))
	}
	now := s.clock.Now().UTC()
	mirrored := *orig
	mirrored.Tools = slices.Clone(orig.Tools)
	mirrored.At = now
	mirrored.RuntimeSession = ""
	prevRuntime := orig.RuntimeSession
	prevOrigAt := orig.At
	orig.At = now
	orig.RuntimeSession = runtimeID
	s.guests[runtimeID] = &mirrored
	if err := s.saveGuestsLocked(ctx); err != nil {
		orig.RuntimeSession = prevRuntime
		orig.At = prevOrigAt
		delete(s.guests, runtimeID)
		return err
	}
	return nil
}

// sameGuestMirror reports whether an adopted placeholder and an existing runtime record describe the same guest. The
// runtime mirror must itself carry no adoption pointer.
func (s *Service) sameGuestMirror(orig, existing *meetingsessionwire.GuestRecord) bool {
	return s.sameMachine(string(orig.MachineID), string(existing.MachineID)) &&
		orig.Kind == existing.Kind &&
		orig.DomainID == existing.DomainID &&
		orig.Handoff == existing.Handoff &&
		orig.Group == existing.Group &&
		orig.LarkxDM == existing.LarkxDM &&
		existing.RuntimeSession == "" &&
		slices.Equal(orig.Tools, existing.Tools)
}

// EffectiveGuestSession resolves a pre-registered placeholder guest session id to its adopted runtime session id on
// machine, returning session unchanged when it is already active, has no runtime adoption, belongs to another machine,
// or the book cannot be read.
func (s *Service) EffectiveGuestSession(ctx context.Context, machine, session string) string {
	if session == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadGuestsLocked(ctx); err != nil {
		return session
	}
	guest := s.guests[session]
	if guest == nil || guest.RuntimeSession == "" || !s.sameMachine(string(guest.MachineID), machine) {
		return session
	}
	return guest.RuntimeSession
}
