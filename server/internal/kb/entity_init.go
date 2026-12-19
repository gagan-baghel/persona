package kb

import (
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	ErrFuzzyRefused                  = errors.New("kb_update initialization requires a canonical id")
	ErrPersonIdentityMissing         = errors.New("kb_update people initialization requires valid stable_identity handles")
	ErrPersonIdentityUnavailable     = errors.New("kb_update cannot bind identities without the hub identity key")
	ErrHandleConflictsExistingPerson = errors.New("kb_update stable_identity conflicts with an existing person's binding")
)

var stablePhone = lazyre.New(`^\+?(?:[0-9]+|\([0-9]+\))(?:[ .-]?(?:[0-9]+|\([0-9]+\)))*$`)
var stableGitHub = lazyre.New(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
var stableTelegram = lazyre.New(`^[a-zA-Z][a-zA-Z0-9_]{3,30}[a-zA-Z0-9]$`)
var stableLark = lazyre.New(`^o[un]_[a-zA-Z0-9]+$`)

func (u UserUpdate) createsEntity() bool {
	return u.Create != nil && *u.Create
}

func validateEntityInit(kind, id string, u UserUpdate) error {
	if len(u.StableIdentity) != 0 && (kind != KindPerson || !u.createsEntity()) {
		return errors.New("stable_identity requires create=true for people")
	}
	if !u.createsEntity() {
		return nil
	}
	if kind != KindPerson && kind != KindTopic {
		return errors.New("create=true applies to people and topics only")
	}
	if id == "" || id != Slug(id) || id != SafeID(id) {
		return ErrFuzzyRefused
	}
	return nil
}

func (e *Engine) ensureUserPerson(id string, update UserUpdate) error {
	hashes, err := e.stablePersonHandles(update.StableIdentity)
	if err != nil {
		return err
	}
	store := e.Store
	store.personMu.Lock()
	defer store.personMu.Unlock()
	person, exists, err := store.PersonStrict(id)
	if err != nil {
		return err
	}
	ids, err := store.entityIDs(KindPerson)
	if err != nil {
		return err
	}
	for _, otherID := range ids {
		var bound []string
		if _, err := readRegularJSONStrict(store.path(KindPerson, otherID, "handles.json"), &bound); err != nil {
			return err
		}
		for _, hash := range hashes {
			if slices.Contains(bound, hash) != (otherID == id) {
				return ErrHandleConflictsExistingPerson
			}
		}
	}
	if exists {
		if person.ID != id {
			return ErrHandleConflictsExistingPerson
		}
		return nil
	}
	name := oneLine(update.Name)
	if name == "" {
		name = id
	}
	return store.initializeUserPerson(&Person{ID: id, Name: name, LastSeen: time.Now().UTC()}, hashes)
}

func (e *Engine) stablePersonHandles(handles []Handle) ([]string, error) {
	if len(e.HandleKey) == 0 {
		return nil, ErrPersonIdentityUnavailable
	}
	if len(handles) == 0 || len(handles) > 20 {
		return nil, ErrPersonIdentityMissing
	}
	var hashes []string
	for _, handle := range handles {
		handle.Kind = strings.ToLower(strings.TrimSpace(handle.Kind))
		handle.Value = strings.TrimSpace(handle.Value)
		if !validStableHandle(handle) {
			return nil, fmt.Errorf("%w: invalid identity kind or value", ErrPersonIdentityMissing)
		}
		hashes = addUnique(hashes, HashHandle(e.HandleKey, handle))
	}
	return hashes, nil
}

func validStableHandle(handle Handle) bool {
	value := handle.Value
	if value == "" || len(value) > 512 || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	switch handle.Kind {
	case HandleEmail:
		addr, err := mail.ParseAddress(value)
		return err == nil && addr.Address == value
	case HandlePhone:
		digits := strings.TrimPrefix(normalizeHandle(handle), "+")
		return len(digits) >= 7 && len(digits) <= 15 && stablePhone.MatchString(value) && !strings.Contains(value, ")(")
	case HandleGitHub:
		return stableGitHub.MatchString(value) && !strings.Contains(value, "--")
	case HandleTelegram:
		return stableTelegram.MatchString(value)
	case HandleLark:
		return stableLark.MatchString(value)
	default:
		return false
	}
}

func (s *Store) initializeUserPerson(person *Person, hashes []string) error {
	stage, err := os.MkdirTemp(s.Dir, ".person-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := writeJSON(filepath.Join(stage, "handles.json"), hashes); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(stage, "meta.json"), person); err != nil {
		return err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	target := s.path(KindPerson, person.ID)
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return fmt.Errorf("kb_update: cannot initialize existing people path for %q", person.ID)
	}
	return os.Rename(stage, target)
}
