package extmgr

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// poolRoleExtStore simulates a saturated PoolForeground by blocking non-PoolBackground
// Setting/PutSetting/UpdateSetting calls while fgHeld is true.
type poolRoleExtStore struct {
	mu      sync.Mutex
	kv      map[string]json.RawMessage
	fgHeld  bool
	release chan struct{}
	roles   map[string][]db.PoolRole
}

func newPoolRoleExtStore(fgHeld bool) *poolRoleExtStore {
	return &poolRoleExtStore{
		kv:      map[string]json.RawMessage{},
		fgHeld:  fgHeld,
		release: make(chan struct{}),
		roles:   map[string][]db.PoolRole{},
	}
}

func (s *poolRoleExtStore) gate(ctx context.Context, op string) error {
	role := db.PoolRoleFromContext(ctx)
	s.mu.Lock()
	s.roles[op] = append(s.roles[op], role)
	fgHeld := s.fgHeld
	s.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *poolRoleExtStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if err := s.gate(ctx, "Setting:"+key); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.kv[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (s *poolRoleExtStore) PutSetting(ctx context.Context, key string, v any) error {
	if err := s.gate(ctx, "PutSetting:"+key); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.kv[key] = b
	s.mu.Unlock()
	return nil
}

func (s *poolRoleExtStore) UpdateSetting(ctx context.Context, key string, edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if err := s.gate(ctx, "UpdateSetting:"+key); err != nil {
		return nil, err
	}
	s.mu.Lock()
	cur := slices.Clone(s.kv[key])
	s.mu.Unlock()
	next, err := edit(cur)
	if err != nil {
		return nil, err
	}
	if next != nil {
		s.mu.Lock()
		s.kv[key] = slices.Clone(next)
		s.mu.Unlock()
		return next, nil
	}
	return cur, nil
}

func (s *poolRoleExtStore) rolesFor(op string) []db.PoolRole {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.roles[op])
}

// poolRoleSubStore wraps subscriptions.MemStore and gates ListSubscriptions on PoolBackground when fgHeld is true.
type poolRoleSubStore struct {
	*subscriptions.MemStore
	mu      sync.Mutex
	fgHeld  bool
	release chan struct{}
	roles   []db.PoolRole
	listed  chan struct{}
	once    sync.Once
}

func newPoolRoleSubStore(fgHeld bool) *poolRoleSubStore {
	return &poolRoleSubStore{
		MemStore: subscriptions.NewMemStore(),
		fgHeld:   fgHeld,
		release:  make(chan struct{}),
		listed:   make(chan struct{}),
	}
}

func (s *poolRoleSubStore) ListSubscriptions(ctx context.Context) ([]subscriptions.Subscription, error) {
	role := db.PoolRoleFromContext(ctx)
	s.mu.Lock()
	s.roles = append(s.roles, role)
	fgHeld := s.fgHeld
	s.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.once.Do(func() { close(s.listed) })
	return s.MemStore.ListSubscriptions(ctx)
}

type poolRoleGitHubConnector struct {
	inboxConnector
	opts json.RawMessage
}

func (*poolRoleGitHubConnector) ID() string   { return "github" }
func (*poolRoleGitHubConnector) Name() string { return "GitHub" }
func (*poolRoleGitHubConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapInbox, connector.CapOptions}}
}
func (g *poolRoleGitHubConnector) Options() json.RawMessage { return g.opts }
func (g *poolRoleGitHubConnector) SetOptions(raw json.RawMessage) error {
	g.opts = slices.Clone(raw)
	return nil
}

type poolRoleWatchConnector struct {
	id         string
	runRole    chan db.PoolRole
	watchRole  chan db.PoolRole
	emitChange chan func(connector.Scope)
}

func (c *poolRoleWatchConnector) ID() string   { return c.id }
func (c *poolRoleWatchConnector) Name() string { return c.id }
func (c *poolRoleWatchConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapEvents}}
}
func (c *poolRoleWatchConnector) Run(ctx context.Context) {
	select {
	case c.runRole <- db.PoolRoleFromContext(ctx):
	default:
	}
	<-ctx.Done()
}
func (c *poolRoleWatchConnector) Watch(ctx context.Context, changed func(connector.Scope)) error {
	select {
	case c.watchRole <- db.PoolRoleFromContext(ctx):
	default:
	}
	select {
	case c.emitChange <- changed:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestInboxLoopAndConnectedUseBackgroundPool(t *testing.T) {
	t.Run("role-checked store and foreground isolation", func(t *testing.T) {
		debounce := inboxDebounce
		inboxDebounce = 10 * time.Millisecond
		t.Cleanup(func() { inboxDebounce = debounce })

		st := newPoolRoleExtStore(true)
		defer close(st.release)
		subStore := newPoolRoleSubStore(true)
		defer close(subStore.release)

		h := newTestManager(t)
		h.store = st
		h.mail = &inboxMail{msgs: []mailwire.MailSummary{{
			UID: 1, Mailbox: "INBOX", Subject: "Hello", Date: time.Now().UTC().Format(time.RFC3339),
		}}}
		h.connectors = connector.NewRegistry(nil)
		if err := h.addConnector(mailFixture{h: h}); err != nil {
			t.Fatal(err)
		}
		gh := &poolRoleGitHubConnector{opts: json.RawMessage(`{"muted_repos":["org/repo"]}`)}
		if err := h.addConnector(gh); err != nil {
			t.Fatal(err)
		}
		h.subs = subscriptions.New(h.subscriptionOptions(subStore))
		h.subsLive.Store(h.subs)
		fm := &fakeManager{items: map[string]json.RawMessage{}, repos: map[string][]string{}}
		h.opts.Assistant = func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			out, err := fm.handle(ctx, method, params)
			if err != nil {
				return nil, err
			}
			return json.Marshal(out)
		}

		// Seed connector settings row so changeConnectorSettings updates it cleanly.
		st.mu.Lock()
		st.kv[connectorSettingsKey] = json.RawMessage(`{"options":{"github":{"muted_repos":["org/repo"]}}}`)
		st.mu.Unlock()

		ctx, cancel := context.WithCancel(db.WithRole(context.Background(), db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.inboxLoop(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		// inboxManagerConnected sets owed+wide+signal and runs githubMutes on PoolBackground.
		h.inboxManagerConnected()

		eventually(t, 5*time.Second, "inboxLoop round delivered", func() bool {
			fm.mu.Lock()
			defer fm.mu.Unlock()
			return len(fm.rounds) >= 1
		})

		if roles := st.rolesFor("UpdateSetting:" + mailSyncHealthKey); len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
			t.Fatalf("saveMailSync roles = %v, want only %v", roles, db.PoolBackground)
		}
		if roles := st.rolesFor("UpdateSetting:" + connectorSettingsKey); len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
			t.Fatalf("githubMutes roles = %v, want only %v", roles, db.PoolBackground)
		}
		subStore.mu.Lock()
		subRoles := slices.Clone(subStore.roles)
		subStore.mu.Unlock()
		if len(subRoles) == 0 || slices.Contains(subRoles, db.PoolForeground) {
			t.Fatalf("subs.Migrated roles = %v, want only %v", subRoles, db.PoolBackground)
		}

		// Foreground inboxAppCall ("inbox.collect") must NOT be switched to PoolBackground.
		st.mu.Lock()
		st.fgHeld = false
		st.roles = map[string][]db.PoolRole{}
		st.mu.Unlock()
		subStore.mu.Lock()
		subStore.fgHeld = false
		subStore.mu.Unlock()
		fgCtx := db.WithRole(context.Background(), db.PoolForeground)
		_, ok, err := h.inboxAppCall(fgCtx, assistantwire.AppCall{
			AppID:  assistantwire.AppInbox,
			Method: assistantwire.InboxCollect,
			Params: json.RawMessage(`{"round":"full"}`),
		})
		if !ok || err != nil {
			t.Fatalf("foreground inboxAppCall ok=%t err=%v", ok, err)
		}
		if roles := st.rolesFor("UpdateSetting:" + mailSyncHealthKey); len(roles) != 1 || roles[0] != db.PoolForeground {
			t.Fatalf("foreground inboxAppCall roles = %v, want [%v]", roles, db.PoolForeground)
		}
	})

	t.Run("postgres pool", func(t *testing.T) {
		base := os.Getenv(dbtest.Env)
		if base == "" {
			t.Skip(dbtest.Env + " not set")
		}
		ctx := t.Context()
		url, cleanup, err := dbtest.Own(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cleanup)
		database, err := db.Open(ctx, url, db.ManagerSet,
			db.WithPoolRole(db.PoolForeground), db.WithMaxConns(1),
			db.WithRolePool(db.PoolBackground, 1), db.WithRolePool(db.PoolControl, 1),
			db.WithLogf(t.Logf))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)

		held, release := make(chan struct{}), make(chan struct{})
		holding := make(chan error, 1)
		go func() {
			holding <- database.Transaction(context.Background(), func(pgx.Tx) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		defer func() {
			close(release)
			if err := <-holding; err != nil {
				t.Errorf("foreground holder tx: %v", err)
			}
		}()

		debounce := inboxDebounce
		inboxDebounce = 10 * time.Millisecond
		t.Cleanup(func() { inboxDebounce = debounce })

		h := newTestManager(t)
		h.store = database
		h.mail = &inboxMail{msgs: []mailwire.MailSummary{{
			UID: 2, Mailbox: "INBOX", Subject: "PG Inbox", Date: time.Now().UTC().Format(time.RFC3339),
		}}}
		h.connectors = connector.NewRegistry(nil)
		h.registerConnectors()
		h.subs = subscriptions.New(h.subscriptionOptions(subscriptions.NewDBStore(database)))
		h.subsLive.Store(h.subs)
		fm := &fakeManager{items: map[string]json.RawMessage{}, repos: map[string][]string{}}
		h.opts.Assistant = func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			out, err := fm.handle(ctx, method, params)
			if err != nil {
				return nil, err
			}
			return json.Marshal(out)
		}

		loopCtx, cancel := context.WithCancel(db.WithRole(ctx, db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.inboxLoop(loopCtx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		start := time.Now()
		h.inboxManagerConnected()
		eventually(t, 5*time.Second, "postgres inboxLoop round", func() bool {
			fm.mu.Lock()
			defer fm.mu.Unlock()
			return len(fm.rounds) >= 1
		})
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("inboxLoop took %s while PoolForeground was saturated", took)
		}
		if err := h.collectInbox(db.Background(ctx), roundFull); err != nil {
			t.Fatalf("collectInbox(db.Background) failed while PoolForeground saturated: %v", err)
		}
	})
}

func TestStartConnectorsAndConnectorChangedUseBackgroundPool(t *testing.T) {
	subStore := newPoolRoleSubStore(true)
	defer close(subStore.release)

	h := newTestManager(t)
	h.connectors = connector.NewRegistry(nil)
	wc := &poolRoleWatchConnector{
		id:         "bgwatch",
		runRole:    make(chan db.PoolRole, 1),
		watchRole:  make(chan db.PoolRole, 1),
		emitChange: make(chan func(connector.Scope), 1),
	}
	if err := h.addConnector(wc); err != nil {
		t.Fatal(err)
	}
	h.subs = subscriptions.New(h.subscriptionOptions(subStore))
	h.subsLive.Store(h.subs)

	ctx, cancel := context.WithCancel(db.WithRole(context.Background(), db.PoolForeground))
	defer func() {
		cancel()
		h.connectors.Stop()
	}()
	h.startConnectors(ctx)

	select {
	case role := <-wc.runRole:
		if role != db.PoolBackground {
			t.Fatalf("connector.Runner.Run role = %v, want %v", role, db.PoolBackground)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for connector.Runner.Run")
	}
	select {
	case role := <-wc.watchRole:
		if role != db.PoolBackground {
			t.Fatalf("connector.Events.Watch role = %v, want %v", role, db.PoolBackground)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for connector.Events.Watch")
	}

	changed := <-wc.emitChange
	changed(connector.ScopeInbox)

	select {
	case <-subStore.listed:
	case <-time.After(3 * time.Second):
		t.Fatal("subs.ConnectorChanged blocked when PoolForeground was saturated")
	}
	subStore.mu.Lock()
	roles := slices.Clone(subStore.roles)
	subStore.mu.Unlock()
	if len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
		t.Fatalf("subs.ConnectorChanged roles = %v, want only %v", roles, db.PoolBackground)
	}
}
