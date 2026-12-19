package sidebar

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Where a placed session stands when its own state cannot be shown (DirectionLookup.Standing). A session's own states
// are the session rows' (proto.StateWorking …, "offline" among them: a stopped session on a connected computer).
const (
	// ComputerOffline: its computer is not connected now; the session is shown as filed, its state unknown.
	ComputerOffline = "computer_offline"
	// NotListed: its computer is connected and does not list the session: archived, quiet enough to have left
	// the list, or no longer on that computer.
	NotListed = "not_listed"
	// ComputerRemoved: its computer is no longer one of this manager's computers.
	ComputerRemoved = "computer_removed"
	// ListUnknown: its computer is connected and has not given its list on this connection (yet, or giving it
	// failed): whether it lists the session is not known.
	ListUnknown = "list_unknown"
)

// DirectionLookup shares one view of the session list and its aliases within a direction read or write.
type DirectionLookup struct {
	sessions    func(context.Context, string) ([]proto.Session, error)
	sessionInfo func(context.Context, string, string) (proto.Session, string, bool)
	archived    func(context.Context, string, string) bool
	noDevice    error
	rows        map[[2]string]proto.Session
	aliases     map[[2]string][2]string
	aliasBuilt  map[string]bool
	listed      map[string]bool
	failed      map[string]error
	// probeInfo allows an on-demand single-direction read to verify unlisted sessions on a connected computer through
	// session.info (never while frozen, and never during background tree broadcasts).
	probeInfo bool
	info      map[[2]string]proto.Session
	infoTried map[[2]string]bool
	// frozen: asks no computer (a write holds the book's lock); one not asked yet is noted in missing instead.
	frozen  bool
	missing map[string]bool
}

// NewDirectionLookup seeds the lookup with the rows already listed for the current tree build, if any.
func NewDirectionLookup(rows map[[2]string]proto.Session, listed map[string]bool,
	sessions func(context.Context, string) ([]proto.Session, error),
	info func(context.Context, string, string) (proto.Session, string, bool),
	archived func(context.Context, string, string) bool, noDevice error) *DirectionLookup {
	if rows == nil {
		rows = make(map[[2]string]proto.Session)
	}
	if listed == nil {
		listed = make(map[string]bool)
	}
	return &DirectionLookup{rows: rows, listed: listed, failed: make(map[string]error),
		sessions: sessions, sessionInfo: info, archived: archived, noDevice: noDevice}
}

// Freeze defers new list reads until the filing write can release its lock.
func (l *DirectionLookup) Freeze() { l.frozen, l.missing = true, nil }

// Thaw allows list reads again.
func (l *DirectionLookup) Thaw() { l.frozen = false }

// MissingMachines lists the deferred reads in a predictable order.
func (l *DirectionLookup) MissingMachines() []string { return slices.Sorted(maps.Keys(l.missing)) }

// ListedMachines returns the machines whose rows are already available.
func (l *DirectionLookup) ListedMachines() []string { return slices.Sorted(maps.Keys(l.listed)) }

// EnableDetailReads allows the on-demand direction page to look up unlisted session details.
func (l *DirectionLookup) EnableDetailReads() { l.probeInfo = true }

// Partial reports whether any list failed for a reason other than removal of its computer.
func (l *DirectionLookup) Partial() bool {
	for _, err := range l.failed {
		if !errors.Is(err, l.noDevice) {
			return true
		}
	}
	return false
}

// List reads machine's sessions, once.
func (l *DirectionLookup) List(ctx context.Context, machine string) {
	if l.listed[machine] || l.failed[machine] != nil {
		return
	}
	if l.frozen {
		if l.missing == nil {
			l.missing = map[string]bool{}
		}
		l.missing[machine] = true
		return
	}
	rows, err := l.sessions(ctx, machine)
	if err != nil {
		l.failed[machine] = err
		return
	}
	l.listed[machine] = true
	for _, row := range rows {
		l.rows[[2]string{machine, row.SessionID}] = row
	}
	delete(l.aliasBuilt, machine)
}

func (l *DirectionLookup) ensureAliases(machine string) {
	if l.aliasBuilt[machine] {
		return
	}
	if l.aliasBuilt == nil {
		l.aliasBuilt = map[string]bool{}
	}
	if l.aliases == nil {
		l.aliases = map[[2]string][2]string{}
	}
	for k, row := range l.rows {
		if k[0] != machine {
			continue
		}
		for _, alias := range row.Aliases() {
			if alias == "" {
				continue
			}
			ak := [2]string{machine, alias}
			if _, exists := l.aliases[ak]; !exists {
				l.aliases[ak] = k
			}
		}
	}
	l.aliasBuilt[machine] = true
}

// Row looks up a listed session on machine by exact SessionID first, then by alias (proto.Session.Aliases).
func (l *DirectionLookup) Row(machine, sid string) (proto.Session, bool) {
	if row, ok := l.rows[[2]string{machine, sid}]; ok {
		return row, true
	}
	l.ensureAliases(machine)
	if canonical, ok := l.aliases[[2]string{machine, sid}]; ok {
		row, ok := l.rows[canonical]
		return row, ok
	}
	return proto.Session{}, false
}

func (l *DirectionLookup) readInfo(ctx context.Context, machine, sid string) (proto.Session, bool) {
	k := [2]string{machine, sid}
	if l.infoTried[k] {
		row, ok := l.info[k]
		return row, ok
	}
	if l.infoTried == nil {
		l.infoTried = map[[2]string]bool{}
	}
	l.infoTried[k] = true
	row, _, ok := l.sessionInfo(ctx, machine, sid)
	if !ok {
		return proto.Session{}, false
	}
	if l.info == nil {
		l.info = map[[2]string]proto.Session{}
	}
	l.info[k] = row
	return row, true
}

// Live uses either the session list or a previously fetched detail row.
func (l *DirectionLookup) Live(machine, sid string) (proto.Session, bool) {
	if row, ok := l.Row(machine, sid); ok {
		return row, true
	}
	row, ok := l.info[[2]string{machine, sid}]
	return row, ok
}

// Parent returns the parent from the live row or the filing recorded for the candidate.
func (l *DirectionLookup) Parent(machine, session, parent string) func(string) string {
	return func(id string) string {
		if row, ok := l.Row(machine, id); ok {
			return row.ParentSessionID
		}
		if id == session {
			return parent
		}
		return ""
	}
}

// Standing resolves the liveness of a placed session. An empty state on a visible row leaves its own state to the caller.
func (l *DirectionLookup) Standing(ctx context.Context, machine, session string, computer func(string) (string, bool)) (state string, row proto.Session, found, deleted bool) {
	l.List(ctx, machine)
	row, found = l.Row(machine, session)
	if found && row.IsDeleted() {
		return "", row, found, true
	}
	computerState, listed := computer(machine)
	if computerState != "" {
		return computerState, row, found, false
	}
	switch err := l.failed[machine]; {
	case errors.Is(err, l.noDevice):
		return ComputerRemoved, row, found, false
	case err != nil:
		return ComputerOffline, row, found, false
	case !found && !listed:
		return ListUnknown, row, found, false
	}
	if !found && l.probeInfo && !l.frozen {
		if l.archived(ctx, machine, session) {
			return NotListed, row, false, false
		}
		if infoRow, ok := l.readInfo(ctx, machine, session); ok {
			row, found = infoRow, true
		}
	}
	if !found || row.Archived {
		return NotListed, row, found, false
	}
	return "", row, found, false
}

// ConversationNames finds active assistant conversations from the listed sessions of known machines.
func (l *DirectionLookup) ConversationNames(ctx context.Context, wanted map[string]bool, machines []string,
	canonical func(string) string, rememberComputer func(string), title func(string) string) map[string]string {
	names, seen := make(map[string]string, len(wanted)), make(map[string]bool, len(machines))
	for _, id := range machines {
		if len(wanted) == 0 {
			break
		}
		machine := canonical(id)
		if machine == "" || seen[machine] {
			continue
		}
		seen[machine] = true
		l.List(ctx, machine)
		rememberComputer(machine)
		for id := range wanted {
			row := l.rows[[2]string{machine, id}]
			if row.Assistant && !row.Archived && !row.IsDeleted() {
				names[id] = cmp.Or(title(id), row.Title)
				delete(wanted, id)
			}
		}
	}
	return names
}

// A task's activity can change the legacy secretary's order without changing its individual conversation group.
// Compare both wire layouts so either change wakes clients.
func DirectionTreeDigest(current, legacy []byte) [sha256.Size]byte {
	if bytes.Equal(current, legacy) {
		return sha256.Sum256(current)
	}
	hash := sha256.New()
	hash.Write(current)
	hash.Write([]byte{'\n'})
	hash.Write(legacy)
	return [sha256.Size]byte(hash.Sum(nil))
}
