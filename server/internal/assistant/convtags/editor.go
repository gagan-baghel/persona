package convtags

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// GroupStore can rename a group in settings and every accepted channel message in the same transaction.
// A settings-only adapter cannot prove that a different manager has not accepted a message.
type GroupStore interface {
	settings.RevisionStore
	CompareSettingsWithPendingAdmissions(context.Context, map[string]int64, map[string]any, func([]byte, []byte) ([]byte, []byte, error)) (map[string]int64, bool, error)
}

func GroupWritesSupported(st platform.Store) bool {
	_, ok := st.(GroupStore)
	return ok
}

// EditHost connects a private proposal to the manager's actual profile type P, routing, cache and notifications.
// TagTarget resolves a live conversation against the supplied profile and returns the deletion-ledger revision.
// Only legacy tag edits omit the store and profile there. InstallGroupProfile is called only after a successful CAS.
type EditHost[P any] interface {
	platform.Base
	ValidConversationID(string) bool
	GroupFields(P) ([]assistantwire.ConversationGroup, []string)
	WithGroupFields(P, []assistantwire.ConversationGroup, []string) P
	LegacyGroups(context.Context) []assistantwire.ConversationGroup
	TagTarget(context.Context, settings.RevisionStore, *P, string, string) (string, int64, error)
	CompareGroupRename(context.Context, GroupStore, map[string]int64, map[string]any, string, string) (map[string]int64, bool, error)
	InstallGroupProfile(context.Context, settings.RevisionStore, *P)
	InvalidateGroupProfile(int64)
	GroupsChanged(context.Context)
}

// Editor shares the manager's profile write lock and local book with all tag writers. It holds no request state.
type Editor[P any] struct {
	host   EditHost[P]
	change sync.Locker
	book   *Book[P]
}

func NewEditor[P any](host EditHost[P], change sync.Locker, book *Book[P]) Editor[P] {
	return Editor[P]{host: host, change: change, book: book}
}

func (e Editor[P]) ValidConversationID(id string) bool { return e.host.ValidConversationID(id) }

type proposal[P any] struct {
	store    settings.RevisionStore
	compare  func(context.Context, map[string]int64, map[string]any) (map[string]int64, bool, error)
	expected map[string]int64
	profile  P
	saved    []assistantwire.ConversationGroup
	filters  []string
	records  Records
}

func (e Editor[P]) read(ctx context.Context, st platform.Store) (*proposal[P], error) {
	rs, ok := st.(settings.RevisionStore)
	if !ok {
		return nil, errors.New("conversation group writes require a revision-capable manager store")
	}
	p := &proposal[P]{store: rs, compare: rs.CompareSettingsRevisions}
	// Neither row comes from the cache. The JSON profile's revision does not cover the separate attention digest.
	profileRev, _, err := rs.SettingWithRevision(ctx, settings.ProfileKey, &p.profile)
	if err != nil {
		return nil, err
	}
	bookRev, _, err := rs.SettingWithRevision(ctx, BookKey, &p.records)
	if err != nil {
		return nil, err
	}
	if p.records == nil {
		p.records = Records{}
	}
	p.expected = map[string]int64{settings.ProfileKey: profileRev, BookKey: bookRev}
	p.saved, p.filters = e.host.GroupFields(p.profile)
	return p, nil
}

func (e Editor[P]) readGroup(ctx context.Context) (*proposal[P], GroupStore, error) {
	st := e.host.Store()
	if st == nil {
		return nil, nil, errors.New("no database")
	}
	rs, ok := st.(GroupStore)
	if !ok {
		return nil, nil, errGroupsUnsupported
	}
	p, err := e.read(ctx, rs)
	return p, rs, err
}

func (p *proposal[P]) groups() []assistantwire.ConversationGroup { return Groups(p.saved, p.filters) }

func (e Editor[P]) target(ctx context.Context, p *proposal[P], machine, id string) (string, error) {
	machine, rev, err := e.host.TagTarget(ctx, p.store, &p.profile, machine, id)
	if err == nil {
		p.expected[db.ConversationDeletionsKey] = rev
	}
	return machine, err
}

// The profile lock always precedes the book lock. After the CAS both caches are installed before either lock is
// released. Only group changes write the profile; a confirmed tag no-op checks revisions without a write.
func (e Editor[P]) commit(ctx context.Context, p *proposal[P], writeProfile bool, records Records) error {
	e.change.Lock()
	defer e.change.Unlock()
	e.book.mu.Lock()
	defer e.book.mu.Unlock()
	return e.applyLocked(ctx, p, writeProfile, records)
}

func (e Editor[P]) applyLocked(ctx context.Context, p *proposal[P], writeProfile bool, records Records) error {
	values := make(map[string]any, 2)
	if writeProfile {
		p.profile = e.host.WithGroupFields(p.profile, p.saved, p.filters)
		values[settings.ProfileKey] = &p.profile
	}
	if records != nil {
		values[BookKey] = records
	}
	_, saved, err := p.compare(ctx, p.expected, values)
	if err != nil {
		if _, rollback := errors.AsType[*db.SettingsRollbackError](err); rollback || len(values) == 0 {
			return err
		}
		// A plain read could still see the pre-COMMIT versions. Remember each affected
		// row's revision, not the proposed values: recovery is read-only.
		if records != nil {
			e.book.invalidateLocked(p.expected[BookKey])
		}
		if writeProfile {
			e.host.InvalidateGroupProfile(p.expected[settings.ProfileKey])
		}
		e.host.Logf("conversation tag write unconfirmed: %v", err)
		return errWriteUnconfirmed
	}
	if !saved {
		return e.book.refuseStale()
	}
	if records != nil {
		e.book.replaceLocked(records)
		e.book.pending = nil
	}
	if writeProfile {
		e.host.InstallGroupProfile(ctx, p.store, &p.profile)
	}
	return nil
}

func (e Editor[P]) saveGroup(ctx context.Context, p *proposal[P]) (bool, error) {
	if err := e.commit(ctx, p, true, p.records); err != nil {
		return false, err
	}
	e.host.GroupsChanged(ctx) // publication may take the locks again
	return true, nil
}

// ReplaceGroups replaces the group list; with moves (Organize chats' apply route) it also moves those chats in the
// same compare-and-save (applyGroups).
func (e Editor[P]) ReplaceGroups(ctx context.Context, expected, next []assistantwire.ConversationGroup, moves []assistantwire.ConversationGroupPlacement) (bool, error) {
	if expected == nil {
		return false, e.book.refuseStale()
	}
	if len(moves) > 0 {
		return e.applyGroups(ctx, expected, next, moves)
	}
	return e.replaceGroups(ctx, expected, next)
}

// Only the pre-conditional Web requests omit the client's snapshot. They still compare
// the revisions read for this proposal and never replay a failed transaction.
func (e Editor[P]) replaceGroups(ctx context.Context, expected, next []assistantwire.ConversationGroup) (bool, error) {
	p, _, err := e.readGroup(ctx)
	if err != nil {
		return false, err
	}
	groups := p.groups()
	if next == nil || (expected == nil && !legacyListEdit(groups, next)) || (expected != nil && !slices.Equal(groups, expected)) {
		return false, e.book.refuseStale()
	}
	// An explicit [] disables projection from filters; it is different from an absent saved list.
	if p.saved != nil && slices.Equal(p.saved, next) {
		return false, nil
	}
	p.saved = slices.Clone(next)
	return e.saveGroup(ctx, p)
}

const byUser = "user"

func (e Editor[P]) MoveConversationToGroup(ctx context.Context, id, group, color string, expected []assistantwire.ConversationGroup) (bool, error) {
	p, _, err := e.readGroup(ctx)
	if err != nil {
		return false, err
	}
	machine, err := e.target(ctx, p, "", id)
	if err != nil {
		return false, err
	}
	groups := p.groups()
	if expected != nil && !slices.Equal(groups, expected) {
		return false, e.book.refuseStale()
	}
	before := p.records[id].tags()
	next, err := Moved(before, groups, group)
	if err != nil {
		return false, err
	}
	if group != "" && indexOf(groups, group) < 0 {
		p.saved, err = NormalizeGroups(append(slices.Clone(groups), assistantwire.ConversationGroup{Tag: group, Color: color}))
		if err != nil {
			return false, err
		}
	} else if slices.Equal(before, next) {
		// Groups and membership came from separate reads. They must have coexisted before we report a no-op.
		return false, e.commit(ctx, p, false, nil)
	}
	p.records.put(machine, id, next, byUser)
	return e.saveGroup(ctx, p)
}

// applyGroups saves a whole group plan in one compare-and-save (Organize chats, #32854): the list becomes next and each
// move's chat goes into its group, "" taking it out of every group expected or next names. Undo sends the list and the
// chats' groups from before, so the chats it moves back also lose the tags of the groups it drops.
func (e Editor[P]) applyGroups(ctx context.Context, expected, next []assistantwire.ConversationGroup, moves []assistantwire.ConversationGroupPlacement) (bool, error) {
	p, _, err := e.readGroup(ctx)
	if err != nil {
		return false, err
	}
	groups := p.groups()
	if !slices.Equal(groups, expected) {
		return false, e.book.refuseStale()
	}
	named := slices.Clone(next)
	for _, g := range groups {
		if indexOf(named, g.Tag) < 0 {
			named = append(named, g)
		}
	}
	changed := p.saved == nil || !slices.Equal(p.saved, next)
	for _, m := range moves {
		if m.Group != "" && indexOf(next, m.Group) < 0 {
			return false, ErrNoGroup
		}
		id := m.ConversationID.String()
		machine, err := e.target(ctx, p, "", id)
		if err != nil {
			return false, err
		}
		before := p.records[id].tags()
		tags, err := Moved(before, named, m.Group)
		if err != nil {
			return false, err
		}
		if !slices.Equal(before, tags) {
			p.records.put(machine, id, tags, byUser)
			changed = true
		}
	}
	if !changed {
		// Groups and membership came from separate reads. They must have coexisted before we report a no-op.
		return false, e.commit(ctx, p, false, nil)
	}
	p.saved = slices.Clone(next)
	return e.saveGroup(ctx, p)
}

func (e Editor[P]) RenameGroup(ctx context.Context, from, to string, expected []assistantwire.ConversationGroup) (bool, error) {
	if _, err := NormalizeGroups([]assistantwire.ConversationGroup{{Tag: to}}); err != nil {
		return false, err
	}
	p, rs, err := e.readGroup(ctx)
	if err != nil {
		return false, err
	}
	groups := p.groups()
	if expected != nil && !slices.Equal(groups, expected) {
		return false, e.book.refuseStale()
	}
	i := indexOf(groups, from)
	if i < 0 {
		return false, ErrNoGroup
	}
	if from == to {
		return false, nil
	}
	if indexOf(groups, to) >= 0 {
		return false, ErrGroupExists
	}
	groups[i].Tag = to
	p.saved = groups
	if filters, changed := Renamed(p.filters, from, to); changed {
		p.filters = filters
	}
	// The host includes any pending sources of membership in the same compare-and-save.
	p.compare = func(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
		return e.host.CompareGroupRename(ctx, rs, expected, values, from, to)
	}
	for id, r := range p.records {
		if tags, changed := Renamed(r.tags(), from, to); changed {
			p.records.put(r.MachineID, id, tags, byUser)
		}
	}
	return e.saveGroup(ctx, p)
}
