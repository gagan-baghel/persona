package convtags

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Confirmation receives exactly the proposal that will be revision-checked after the phone answers.
type Confirmation func(tags []string, groups []assistantwire.ConversationGroup) error

func (e Editor[P]) SetConversationTags(ctx context.Context, id string, tags []string) (bool, error) {
	return e.ReplaceTags(ctx, "", id, tags, byUser, nil)
}

// ReplaceTags serves both HTTP and MCP. A phone confirmation holds neither write lock and is never rebased.
func (e Editor[P]) ReplaceTags(ctx context.Context, machine, id string, tags []string, by string, confirm Confirmation) (bool, error) {
	if !e.ValidConversationID(id) {
		return false, errConversationID
	}
	normalized, err := NormalizeTags(tags)
	if err != nil {
		return false, err
	}
	st := e.host.Store()
	if st == nil {
		return false, errors.New("no database")
	}
	if !settings.Conditional(st) {
		return e.replaceLegacy(ctx, st, machine, id, normalized, by, confirm)
	}
	p, err := e.read(ctx, st)
	if err != nil {
		return false, err
	}
	machine, err = e.target(ctx, p, machine, id)
	if err != nil {
		return false, err
	}
	groups, before := p.groups(), p.records[id].tags()
	next := OneGroup(before, normalized, groups)
	if confirm != nil {
		if err := confirm(next, groups); err != nil {
			return false, err
		}
	}
	changed := !slices.Equal(before, next)
	var records Records
	if changed {
		records = p.records
		records.put(machine, id, next, by)
	}
	// With no writes, the compare still checks that these tags and the groups used to normalize them coexisted.
	if err := e.commit(ctx, p, false, records); err != nil {
		return false, err
	}
	if changed {
		e.host.Publish(ctx)
	}
	return changed, nil
}

// Legacy stores keep ordinary, one-row tag writes. Group routes never fall back to this path.
func (e Editor[P]) replaceLegacy(ctx context.Context, st platform.Store, machine, id string, tags []string, by string, confirm Confirmation) (bool, error) {
	machine, _, err := e.host.TagTarget(ctx, nil, nil, machine, id)
	if err != nil {
		return false, err
	}
	var approved []string
	if confirm != nil {
		records, ok := e.book.Records(ctx, e.host)
		if !ok {
			return false, errors.New("conversation tags could not be read")
		}
		groups := e.host.LegacyGroups(ctx)
		approved = OneGroup(records[id].tags(), tags, groups)
		if err := confirm(approved, groups); err != nil {
			return false, err
		}
	}
	changed, err := func() (bool, error) {
		e.change.Lock()
		defer e.change.Unlock()
		if _, _, err := e.host.TagTarget(ctx, nil, nil, machine, id); err != nil {
			return false, err
		}
		groups := e.host.LegacyGroups(ctx)
		b := e.book
		b.mu.Lock()
		defer b.mu.Unlock()
		if err := b.loadLocked(ctx, st); err != nil {
			e.host.Logf("load conversation tags: %v", err)
			return false, errors.New("conversation tags could not be read")
		}
		before := b.records[id].tags()
		next := OneGroup(before, tags, groups)
		if confirm != nil && !slices.Equal(next, approved) {
			return false, ErrGroupsChanged
		}
		if slices.Equal(before, next) {
			return false, nil
		}
		records := maps.Clone(b.records)
		records.put(machine, id, next, by)
		if err := st.PutSetting(ctx, BookKey, records); err != nil {
			return false, err
		}
		b.replaceLocked(records)
		return true, nil
	}()
	if changed {
		e.host.Publish(ctx)
	}
	return changed, err
}

// CommitDefaultsLocked adds defaults only to an untagged, newly started conversation. The caller
// holds the profile write lock and settles its receipt against the profile, tag book and deletion ledger.
// An ambiguous commit invalidates the cache rather than publishing an unconfirmed proposal.
func (e Editor[P]) CommitDefaultsLocked(ctx context.Context, st platform.Store, machine, id string, tags []string, by string, save func(map[string]int64, Records) (bool, error)) error {
	normalized, err := NormalizeTags(tags)
	if err != nil {
		return err
	}
	e.book.mu.Lock()
	defer e.book.mu.Unlock()
	var expected map[string]int64
	var records Records
	var groups []assistantwire.ConversationGroup
	if settings.Conditional(st) {
		p, err := e.read(ctx, st)
		if err != nil {
			return err
		}
		machine, err = e.target(ctx, p, machine, id)
		if err != nil {
			return err
		}
		expected, records, groups = p.expected, p.records, p.groups()
	} else { // A legacy store cannot rename a group. Still refuse a known deletion.
		if _, _, err := e.host.TagTarget(ctx, nil, nil, machine, id); err != nil {
			return err
		}
		var profile P
		if _, err := st.Setting(ctx, settings.ProfileKey, &profile); err != nil {
			return err
		}
		saved, filters := e.host.GroupFields(profile)
		groups = Groups(saved, filters)
		records, err = readBook(ctx, st)
		if err != nil {
			return err
		}
	}
	var write Records
	if records[id] == nil && len(normalized) > 0 {
		records.put(machine, id, OneGroup(nil, normalized, groups), by)
		write = records
	}
	ack, err := save(expected, write)
	switch {
	case ack && err == nil:
		e.book.replaceLocked(records)
	case !ack && err != nil && write != nil && expected != nil:
		// The transaction may still hold its write lock. A plain read could cache the pre-commit book.
		e.book.invalidateLocked(expected[BookKey])
	default:
		// A confirmed receipt isn't a fresh read of membership; another manager may have renamed it.
		e.book.replaceLocked(nil)
	}
	return err
}

// Drop cleans up after the tombstone is durable. DELETE may retry a conflict, and publishes when all cleanup is done.
func (e Editor[P]) Drop(ctx context.Context, id string) error {
	st := e.host.Store()
	if st == nil {
		return errors.New("no database")
	}
	e.change.Lock()
	defer e.change.Unlock()
	e.book.mu.Lock()
	defer e.book.mu.Unlock()
	if settings.Conditional(st) {
		p, err := e.read(ctx, st)
		if err != nil {
			return err
		}
		if _, found := p.records[id]; found {
			delete(p.records, id)
			return e.applyLocked(ctx, p, false, p.records)
		}
		e.book.replaceLocked(p.records)
		return nil
	}
	records, err := readBook(ctx, st)
	if err != nil {
		return err
	}
	if _, found := records[id]; found {
		delete(records, id)
		if err := st.PutSetting(ctx, BookKey, records); err != nil {
			return err
		}
	}
	e.book.replaceLocked(records)
	return nil
}
