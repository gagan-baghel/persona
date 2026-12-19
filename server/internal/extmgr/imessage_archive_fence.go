package extmgr

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/kb"
)

var errIMessageArchiveRetired = errors.New("iMessage archive generation is no longer active")

const imessageArchiveReservationsKey = "imessage.archive_reservations"

type imessageArchiveReservations struct {
	Version int      `json:"version"`
	Tokens  []string `json:"tokens"`
}

// A settings request or a reservation call can stop waiting when its context
// ends, including while another reservation is blocked on the database.
type imessageContextLock struct {
	once  sync.Once
	token chan struct{}
}

func (l *imessageContextLock) lock(ctx context.Context) error {
	l.once.Do(func() {
		l.token = make(chan struct{}, 1)
		l.token <- struct{}{}
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.token:
		if err := ctx.Err(); err != nil {
			l.unlock()
			return err
		}
		return nil
	}
}

func (l *imessageContextLock) unlock() { l.token <- struct{}{} }

// The source manager owns the generation and commit reservations. A node read
// holds no lock; disable retires its generation and waits only for commits that
// already obtained a reservation. The reservation survives a disconnected
// caller until it is explicitly ended: an uncertain commit cannot be treated as done.
type imessageArchiveFence struct {
	once             sync.Once
	mu               imessageContextLock
	generation       atomic.Pointer[string]
	store            Store
	legacyMac        string // first selection until the persisted binding is known
	legacyBound      bool
	loaded           bool
	active           map[string]struct{}
	writerGeneration string // empty for reservations recovered after a manager restart
	drained          chan struct{}
}

// A legacy settings value may still be the Mac's display name during migration.
func (h *Manager) imessageArchiveMachine(machine string) string {
	if h.cfg.IMessage.Configured() && h.cfg.IMessage.Machine == machine {
		if id := h.machineIDFor(machine); id != "" {
			return id
		}
	}
	return machine
}

func (h *Manager) rememberIMessageMac(machine string) {
	if err := h.imessageArchive.bindLegacyMac(context.Background(), h.store, h.imessageArchiveMachine(machine)); err != nil {
		h.logf("imessage: binding saved cursor: %v", err)
	}
}

// Remember the first saved selection even if it is disabled or changes before
// the first sync. An unqualified checkpoint can only belong to that Mac.
func (f *imessageArchiveFence) bindLegacyMac(ctx context.Context, store Store, machine string) error {
	if machine == "" || store == nil {
		return nil
	}
	if err := f.mu.lock(ctx); err != nil {
		return err
	}
	defer f.mu.unlock()
	if f.legacyMac == "" {
		f.legacyMac = machine
	}
	return f.loadLegacyMacLocked(ctx, store)
}

// Retry a failed settings read/write with the original candidate, even if
// another Mac has been selected in the meantime.
func (f *imessageArchiveFence) loadLegacyMacLocked(ctx context.Context, store Store) error {
	if f.legacyBound {
		return nil
	}
	const key = "imessage.archive_mac"
	var original string
	ok, err := store.Setting(ctx, key, &original)
	if err != nil {
		return err
	}
	if !ok {
		original = f.legacyMac
		if err := store.PutSetting(ctx, key, original); err != nil {
			return err
		}
	}
	f.legacyMac, f.legacyBound = original, true
	return nil
}

func (h *Manager) imessageChanges(ctx context.Context, archive connector.Archive, saved string, limit int, page *assistantwire.ChangesResult) error {
	_, reader := h.imessageRegimeOf(h.connectorByID(imessagewire.ID))
	if reader == nil {
		return errIMessageArchiveRetired
	}
	machine := h.imessageArchiveMachine(reader.Machine())
	cursor, positions, err := h.imessageArchive.cursor(ctx, page.Generation, machine, saved)
	if err != nil {
		return err
	}
	page.Batches, page.Next, page.More, err = archive.Changes(ctx, cursor, limit)
	if !h.imessageArchive.current(page.Generation) || !h.imessageSharingAllowed(h.connectorByID(imessagewire.ID)) {
		return errIMessageArchiveRetired
	}
	if err == nil && positions != nil {
		positions[machine] = page.Next
		raw, _ := json.Marshal(positions)
		page.Next = string(raw)
	}
	return err
}

// A ROWID is local to one Messages database. Keep the numeric format on the
// original Mac. After a switch, the KB commits all positions together with
// the page, so a failed write cannot advance any Mac's checkpoint.
func (f *imessageArchiveFence) cursor(ctx context.Context, generation, machine, saved string) (string, map[string]string, error) {
	if err := f.mu.lock(ctx); err != nil {
		return "", nil, err
	}
	defer f.mu.unlock()
	if !f.admitsLocked(generation) || f.legacyMac == "" {
		return "", nil, errIMessageArchiveRetired
	}
	if err := f.loadLegacyMacLocked(ctx, f.store); err != nil {
		return "", nil, err
	}
	var positions map[string]string
	if strings.HasPrefix(saved, "{") {
		if err := json.Unmarshal([]byte(saved), &positions); err != nil {
			return "", nil, err
		}
	} else if machine == f.legacyMac {
		return saved, nil, nil
	} else {
		positions = map[string]string{f.legacyMac: saved}
	}
	return positions[machine], positions, nil
}

func (f *imessageArchiveFence) bind(store Store) {
	f.once.Do(func() {
		f.store = store
	})
}

func newIMessageGeneration() *string {
	generation := randomHex(16)
	return &generation
}

func (f *imessageArchiveFence) init(enabled bool, store Store) {
	f.bind(store)
	if !enabled {
		f.revoke()
	} else if f.generation.Load() == nil {
		f.generation.CompareAndSwap(nil, newIMessageGeneration())
	}
}

func (f *imessageArchiveFence) revoke() {
	f.generation.Store(nil)
}

// A reconnect or expired lease invalidates replies, not the Mac's committed
// position. Never reopen a generation that was switched off concurrently.
func (f *imessageArchiveFence) rotate() {
	if active := f.generation.Load(); active != nil {
		f.generation.CompareAndSwap(active, newIMessageGeneration())
	}
}

func (f *imessageArchiveFence) current(generation string) bool {
	active := f.generation.Load()
	return active != nil && *active == generation
}

// loadLocked recovers reservations before accepting reads or acknowledging a
// disable. An unreadable record is not evidence that no writer is active.
func (f *imessageArchiveFence) loadLocked(ctx context.Context) error {
	if f.loaded {
		return nil
	}
	if f.store == nil {
		return errors.New("archive reservation store unavailable")
	}
	var saved imessageArchiveReservations
	ok, err := f.store.Setting(ctx, imessageArchiveReservationsKey, &saved)
	if err != nil {
		return err
	}
	if !ok && len(f.active) > 0 {
		return errors.New("archive reservation record disappeared")
	}
	active := make(map[string]struct{})
	if ok {
		if saved.Version != 1 || len(saved.Tokens) > 10000 {
			return errors.New("invalid archive reservation record")
		}
		active = make(map[string]struct{}, len(saved.Tokens))
		for _, token := range saved.Tokens {
			if len(token) != 32 {
				return errors.New("invalid archive reservation record")
			}
			if _, err := hex.DecodeString(token); err != nil {
				return errors.New("invalid archive reservation record")
			}
			if _, exists := active[token]; exists {
				return errors.New("invalid archive reservation record")
			}
			active[token] = struct{}{}
		}
	}
	f.active = active
	if len(f.active) > 0 {
		if f.drained == nil {
			f.drained = make(chan struct{})
		}
	} else if f.drained != nil {
		close(f.drained)
		f.drained = nil
	}
	f.loaded = true
	return nil
}

func (f *imessageArchiveFence) saveLocked(ctx context.Context, add, remove string) error {
	tokens := make([]string, 0, len(f.active)+1)
	for token := range f.active {
		if token != remove {
			tokens = append(tokens, token)
		}
	}
	if add != "" {
		tokens = append(tokens, add)
	}
	sort.Strings(tokens)
	return f.store.PutSetting(ctx, imessageArchiveReservationsKey, imessageArchiveReservations{Version: 1, Tokens: tokens})
}

func (f *imessageArchiveFence) snapshot(ctx context.Context) (string, error) {
	if f.generation.Load() == nil {
		return "", errIMessageArchiveRetired
	}
	if err := f.mu.lock(ctx); err != nil {
		return "", err
	}
	defer f.mu.unlock()
	if err := f.loadLocked(ctx); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	generation := f.generation.Load()
	if generation == nil {
		return "", errIMessageArchiveRetired
	}
	return *generation, nil
}

// Independent commits in the same generation can proceed together. A new
// generation must wait for the last earlier reservation, including after restart.
func (f *imessageArchiveFence) admitsLocked(generation string) bool {
	return f.current(generation) && (len(f.active) == 0 || f.writerGeneration == generation)
}

func (f *imessageArchiveFence) begin(ctx context.Context, generation, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.mu.lock(ctx); err != nil {
		return err
	}
	defer f.mu.unlock()
	if err := f.loadLocked(ctx); err != nil {
		return err
	}
	if !f.admitsLocked(generation) || token == "" {
		return errIMessageArchiveRetired
	}
	if _, exists := f.active[token]; exists {
		return errors.New("archive reservation already exists")
	}
	if len(f.active) >= 10000 {
		return errors.New("too many archive reservations")
	}
	if err := f.saveLocked(ctx, token, ""); err != nil {
		f.loaded = false // the write may have committed despite the error
		return err
	}
	if len(f.active) == 0 {
		f.writerGeneration = generation
		f.drained = make(chan struct{})
	}
	f.active[token] = struct{}{}
	if !f.current(generation) {
		return errIMessageArchiveRetired
	}
	return ctx.Err()
}

func (f *imessageArchiveFence) end(ctx context.Context, token string) error {
	return f.release(ctx, "", token)
}

func (f *imessageArchiveFence) release(ctx context.Context, abortGeneration, token string) error {
	if err := f.mu.lock(ctx); err != nil {
		return err
	}
	defer f.mu.unlock()
	if err := f.loadLocked(ctx); err != nil {
		return err
	}
	if active := f.generation.Load(); active != nil && *active == abortGeneration {
		f.generation.CompareAndSwap(active, newIMessageGeneration())
	}
	if _, ok := f.active[token]; !ok {
		return nil
	}
	if err := f.saveLocked(ctx, "", token); err != nil {
		f.loaded = false
		return err
	}
	delete(f.active, token)
	if len(f.active) == 0 {
		close(f.drained)
		f.drained = nil
	}
	return nil
}

// abort handles an unanswered begin: retiring the generation also rejects a
// begin that arrives after the abort on a reordered or interrupted connection.
func (f *imessageArchiveFence) abort(ctx context.Context, generation, token string) error {
	return f.release(ctx, generation, token)
}

func (f *imessageArchiveFence) retire(ctx context.Context) (<-chan struct{}, error) {
	// Invalidate admissions before waiting for a database write holding mu.
	// A cancelled request cannot leave its previous generation usable.
	f.revoke()
	if err := f.mu.lock(ctx); err != nil {
		return nil, err
	}
	if err := f.loadLocked(ctx); err != nil {
		f.mu.unlock()
		return nil, err
	}
	drained := f.drained
	f.mu.unlock()
	return drained, nil
}

func waitIMessageArchive(ctx context.Context, drained <-chan struct{}) error {
	if drained == nil {
		return ctx.Err()
	}
	select {
	case <-drained:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *imessageArchiveFence) disable(ctx context.Context) error {
	drained, err := f.retire(ctx)
	if err != nil {
		return err
	}
	return waitIMessageArchive(ctx, drained)
}

func (f *imessageArchiveFence) enable(ctx context.Context) error {
	if err := f.mu.lock(ctx); err != nil {
		return err
	}
	defer f.mu.unlock()
	f.generation.CompareAndSwap(nil, newIMessageGeneration())
	return nil
}

func (h *Manager) kbArchiveFenceCall(ctx context.Context, p assistantwire.AppCall) (json.RawMessage, bool, error) {
	var req assistantwire.ArchiveFence
	if err := json.Unmarshal(p.Params, &req); err != nil {
		return nil, true, err
	}
	if req.ID != imessagewire.ID || len(req.Generation) != 32 || len(req.Token) != 32 {
		return nil, true, errors.New("invalid archive reservation")
	}
	if _, err := hex.DecodeString(req.Generation); err != nil {
		return nil, true, errors.New("invalid archive generation")
	}
	if _, err := hex.DecodeString(req.Token); err != nil {
		return nil, true, errors.New("invalid archive reservation")
	}
	h.imessageArchive.bind(h.store)
	switch p.Method {
	case assistantwire.ConnectorsArchiveBegin:
		if h.kbOff() {
			return nil, true, errKBOff
		}
		if h.kbReadOnly() {
			return nil, true, kb.ErrReadOnly
		}
		if _, err := h.kbArchive(ctx, req.ID); err != nil {
			return nil, true, err
		}
		if err := h.imessageArchive.begin(ctx, req.Generation, req.Token); err != nil {
			return nil, true, err
		}
	case assistantwire.ConnectorsArchiveEnd:
		if err := h.imessageArchive.end(ctx, req.Token); err != nil {
			return nil, true, err
		}
	case assistantwire.ConnectorsArchiveAbort:
		if err := h.imessageArchive.abort(ctx, req.Generation, req.Token); err != nil {
			return nil, true, err
		}
	}
	raw, err := json.Marshal(assistantwire.ArchiveFenceResult{Acquired: true})
	return raw, true, err
}
