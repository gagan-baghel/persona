package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
)

// Exercise switch recovery from both retained state and durable audit rows.

// switchSteps is operation op's steps in computer mid's audit, oldest first.
func switchSteps(t *testing.T, database *db.DB, mid, op string) []string {
	t.Helper()
	rows, err := database.LinkSwitchHistory(context.Background(), mid, op)
	requireNoError(t, err)
	var steps []string
	for _, r := range rows {
		steps = append(steps, r.Step)
	}
	return steps
}

func linkInUse(t *testing.T, h *Hub, mid string) bool {
	t.Helper()
	used, err := h.store.MachineLinkInUse(context.Background(), mid)
	requireNoError(t, err)
	return used
}

// gatedStore holds a begin in its checks (MachineLinkInUse) until released.
type gatedStore struct {
	*db.DB
	once             sync.Once
	entered, release chan struct{}
}

func (s *gatedStore) MachineLinkInUse(ctx context.Context, machine string) (bool, error) {
	s.once.Do(func() {
		close(s.entered)
		<-s.release
	})
	return s.DB.MachineLinkInUse(ctx, machine)
}

// An end that comes while its begin is under way waits for it, then reads what the begin did: the rollback undoes it.
func TestLinkSwitchEndWaitsForItsBegin(t *testing.T) {
	h, database, _ := switchHub(t)
	g := &gatedStore{DB: database, entered: make(chan struct{}), release: make(chan struct{})}
	h.store = g
	op := newSwitchOp()
	begun := make(chan error, 1)
	go func() {
		_, err := beginFixtureSwitch(h, "lsw-box", op)
		begun <- err
	}()
	receiveWithin(t, g.entered, 5*time.Second, "the begin never got to its checks")
	ended := make(chan error, 1)
	go func() {
		ended <- busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, Outcome: devicewire.LinkSwitchRolledBack})
	}()
	select {
	case err := <-ended:
		t.Fatalf("the end answered (%v) while its begin was under way", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(g.release)
	requireNoError(t, <-begun)
	requireNoError(t, <-ended)
	requireThat(t, diskKind(t, h, "lsw-box") == "ssh" && h.cfgEntry("lsw-box").Kind == "ssh" && !linkInUse(t, h, "lsw-box"), "the begin the rollback waited for is still in effect")
	wantSwitchSteps(t, database, "lsw-box", op, "begin", "begun", "rolled_back")
}

// countingStore counts a begin's checks (MachineLinkInUse).
type countingStore struct {
	*db.DB
	checks int
}

func (s *countingStore) MachineLinkInUse(ctx context.Context, machine string) (bool, error) {
	s.checks++
	return s.DB.MachineLinkInUse(ctx, machine)
}

// A begin whose manager stopped waiting while it waited for its turn changes nothing, and asks nothing more.
func TestLinkSwitchBeginAbandonedByItsManager(t *testing.T) {
	h, database, _ := switchHub(t)
	counted := &countingStore{DB: database}
	h.store = counted
	op := newSwitchOp()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	raw, _ := json.Marshal(devicewire.LinkSwitchBegin{MachineID: "lsw-box", Operation: op, SSHHost: "me@box.example"})
	requireErrorIs(t, resultError(busMethods[devicewire.MethodLinkSwitchBegin](h, ctx, nil, raw)), context.Canceled)
	checks := counted.checks
	if checks != 0 || diskKind(t, h, "lsw-box") != "ssh" || linkInUse(t, h, "lsw-box") || len(switchSteps(t, database, "lsw-box", op)) != 0 ||
		h.linkSwitch.live("lsw-box", time.Now()) {
		t.Fatalf("an abandoned begin went on (%d checks)", checks)
	}
}

// Recover a changed entry even if the hub stopped before recording its pair hash.
func TestLinkSwitchHubStoppedMidBegin(t *testing.T) {
	h, database, _ := switchHub(t)
	ctx := context.Background()
	op := newSwitchOp()
	h.machineAdd.Lock()
	requireNoError(t, h.linkSwitchRecord(ctx, nil, "lsw-bare", op, "device", switchBegin, nil))
	err := h.swapMachineKind(ctx, "lsw-bare", kindLink, func(MachineConfig) error { return nil })
	h.machineAdd.Unlock()
	requireNoError(t, err)
	h.linkSwitch = linkSwitches{} // the hub restarted
	cred, _ := linkToken(t, h, "lsw-bare")

	requireErrorIs(t, resultError(h.moveMachine(ctx, "lsw-bare", "m-0e0e0e")), errLinkSwitchInProgress)
	requireEqual(t, adminMachinesRequest(h, "DELETE", "/api/v1/admin/machines/lsw-bare", "").Code, http.StatusConflict, "machine removal status")
	h.nameAfterSystem(ctx, "lsw-bare", "bare-host")
	requireThat(t, listedName(h, "lsw-bare") == "lsw-bare", "renamed after its system")
	refusedWith(t, "a hash it never recorded", busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-bare", Operation: op,
		PairHash: hashToken("jp_x"), Outcome: devicewire.LinkSwitchRolledBack}), bus.CodeInvalidParams)
	refusedWith(t, "a success with no code", busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-bare", Operation: op,
		Outcome: devicewire.LinkSwitchSucceeded}), bus.CodeInvalidParams)
	if _, ok := h.authenticate(ctx, cred); !ok || diskKind(t, h, "lsw-bare") != "link" {
		t.Fatal("a refused end changed something")
	}
	requireNoError(t, busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-bare", Operation: op, Outcome: devicewire.LinkSwitchRolledBack}))
	requireThat(t, !switchCredentialWorks(h, ctx, cred), "its Persona Link credential still works")
	requireThat(t, diskKind(t, h, "lsw-bare") == "ssh" && h.cfgEntry("lsw-bare").Kind == "ssh", "not back to ssh")
	wantSwitchSteps(t, database, "lsw-bare", op, "begin", "rolled_back")
	if _, err := h.moveMachine(ctx, "lsw-bare", "m-0e0e0e"); errors.Is(err, errLinkSwitchInProgress) {
		t.Fatal("still held after its rollback")
	}
}

// noBegunRow is the database refusing the row that records a begin's code.
type noBegunRow struct{ *db.DB }

func (s noBegunRow) AddMachineAudit(ctx context.Context, machine, action, actor string, detail json.RawMessage) error {
	if strings.Contains(string(detail), `"step":"begun"`) {
		return errors.New("the audit refused")
	}
	return s.DB.AddMachineAudit(ctx, machine, action, actor, detail)
}

// A code whose row cannot be written is taken back: revoked, the kind put back, the begin ended as failed.
func TestLinkSwitchBeginUndoneWithoutItsRow(t *testing.T) {
	h, database, _ := switchHub(t)
	h.store = noBegunRow{database}
	op := newSwitchOp()
	requireThat(t, resultError(beginFixtureSwitch(h, "lsw-box", op)) != nil, "begun without its row")
	if linkInUse(t, h, "lsw-box") || diskKind(t, h, "lsw-box") != "ssh" || h.cfgEntry("lsw-box").Kind != "ssh" || h.linkSwitch.live("lsw-box", time.Now()) {
		t.Fatal("not undone")
	}
	wantSwitchSteps(t, database, "lsw-box", op, "begin", "begin_failed")
}

// A terminal outcome is idempotent only for the matching operation and outcome.
func TestLinkSwitchEndsAreFinal(t *testing.T) {
	h, _, _ := switchHub(t)
	ctx := context.Background()
	first, second := newSwitchOp(), newSwitchOp()
	end := func(op, hash, outcome string) error {
		return busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, PairHash: hash, Outcome: outcome})
	}
	got1, err := beginFixtureSwitch(h, "lsw-box", first)
	requireNoError(t, err)
	for range 2 {
		requireNoError(t, end(first, got1.PairHash, devicewire.LinkSwitchRolledBack))
	}
	refusedWith(t, "a success after its rollback", end(first, got1.PairHash, devicewire.LinkSwitchSucceeded), bus.CodeInvalidParams)
	_, err = beginFixtureSwitch(h, "lsw-box", first)
	refusedWith(t, "its id again", err, bus.CodeInvalidParams)

	got2, err := beginFixtureSwitch(h, "lsw-box", second)
	requireNoError(t, err)
	code, out := redeem(t, h, pairTokenOf(t, got2.Link), `{}`)
	requireThat(t, code == 200, "redeem %d", code)
	cred := out["token"].(string)
	for _, hash := range []string{"", got1.PairHash} {
		requireNoError(t, end(first, hash, devicewire.LinkSwitchRolledBack))
	}
	refusedWith(t, "the first's hash, rolling back the second", end(second, got1.PairHash, devicewire.LinkSwitchRolledBack), bus.CodeInvalidParams)
	refusedWith(t, "the first's hash, the second succeeding", end(second, got1.PairHash, devicewire.LinkSwitchSucceeded), bus.CodeInvalidParams)
	if _, ok := h.authenticate(ctx, cred); !ok || diskKind(t, h, "lsw-box") != "link" {
		t.Fatal("an old or foreign end undid the switch under way")
	}
	requireNoError(t, end(second, got2.PairHash, devicewire.LinkSwitchSucceeded))
}

// The former owner may revoke only the pair belonging to its latest operation.
func TestLinkSwitchEndFromAnotherManager(t *testing.T) {
	h, database, _ := switchHub(t)
	ctx := context.Background()
	op := newSwitchOp()
	got, err := beginFixtureSwitch(h, "lsw-box", op)
	requireNoError(t, err)
	code, out := redeem(t, h, pairTokenOf(t, got.Link), `{}`)
	requireThat(t, code == 200, "redeem %d", code)
	cred := out["token"].(string)
	h.devices.mu.Lock()
	h.devices.assign = map[string]string{"lsw-box": "m-0e0e0e"} // moved meanwhile (a race; a move waits for the switch)
	h.devices.mu.Unlock()
	third := &busConn{ident: db.BusIdentity{ID: "m-0d0d0d"}}
	for _, c := range []struct {
		name string
		conn *busConn
		hash string
	}{{"a manager that did not begin it", third, got.PairHash}, {"without its hash", nil, ""}, {"another hash", nil, hashToken("jp_x")}} {
		refusedWith(t, c.name, busEnd(h, c.conn, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, PairHash: c.hash,
			Outcome: devicewire.LinkSwitchRolledBack}), devicewire.LinkSwitchCodeNoMachine)
		if _, ok := h.authenticate(ctx, cred); !ok || !h.linkSwitch.live("lsw-box", time.Now()) {
			t.Fatalf("%s: changed something", c.name)
		}
	}
	refusedWith(t, "its own, with its hash", busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, PairHash: got.PairHash,
		Outcome: devicewire.LinkSwitchRolledBack}), devicewire.LinkSwitchCodeRolledBackGone)
	if _, ok := h.authenticate(ctx, cred); ok || h.linkSwitch.live("lsw-box", time.Now()) || diskKind(t, h, "lsw-box") != "link" {
		t.Fatal("its credential, its switch or its kind")
	}
	wantSwitchSteps(t, database, "lsw-box", op, "begin", "begun", "rolled_back")
}

// Moves and switches reserve the same machine across in-flight changes.
func TestLinkSwitchAndMovesWaitForEachOther(t *testing.T) {
	h, _, _ := switchHub(t)
	ctx := context.Background()
	release, err := h.holdLinkSwitch(ctx, "lsw-box")
	requireNoError(t, err)
	op := newSwitchOp()
	_, err = beginFixtureSwitch(h, "lsw-box", op)
	refusedWith(t, "while a move holds it", err, devicewire.LinkSwitchCodeChanged)
	requireThat(t, diskKind(t, h, "lsw-box") == "ssh" && !linkInUse(t, h, "lsw-box"), "a held computer began a switch")
	release()
	requireNoError(t, resultError(beginFixtureSwitch(h, "lsw-box", op)))
	h.linkSwitch = linkSwitches{} // the hub restarted
	requireErrorIs(t, resultError(h.moveMachine(ctx, "lsw-box", "m-0e0e0e")), errLinkSwitchInProgress)
	requireEqual(t, adminMachinesRequest(h, "DELETE", "/api/v1/admin/machines/lsw-box", "").Code, http.StatusConflict, "machine removal status")
	requireErrorIs(t, resultError(h.holdManagerLinkSwitch(ctx, devicesOwner)), errLinkSwitchInProgress)
}

// A switch its manager never ends holds its computer for linkSwitchFor only; a success after that is still taken.
func TestLinkSwitchTimeRunsOut(t *testing.T) {
	h, database, _ := switchHub(t)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	h.linkSwitch.now = func() time.Time { return time.Unix(0, clock.Load()) }
	ctx := context.Background()
	op := newSwitchOp()
	got, err := beginFixtureSwitch(h, "lsw-box", op)
	requireNoError(t, err)
	requireErrorIs(t, resultError(h.moveMachine(ctx, "lsw-box", "m-0e0e0e")), errLinkSwitchInProgress)
	// Check both the in-memory hold and its durable counterpart across expiry.
	rows, err := database.LinkSwitchHistory(ctx, "lsw-box", op)
	requireThat(t, err == nil && len(rows) != 0 && rows[0].Step == switchBegin, "missing persisted begin: %v", err)
	expires := max(clock.Load(), rows[0].At.UnixNano()) + int64(linkSwitchFor)
	clock.Store(expires - 1)
	requireErrorIs(t, resultError(h.moveMachine(ctx, "lsw-box", "m-0e0e0e")), errLinkSwitchInProgress)
	clock.Store(expires)
	if busy, err := h.linkSwitchAudited(ctx, "lsw-box"); err != nil || busy {
		t.Fatalf("persisted hold after expiry: busy %v, error %v", busy, err)
	}
	requireThat(t, !h.linkSwitch.live("lsw-box", h.linkSwitch.clock()), "still under way after its time ran out")
	if _, err := h.moveMachine(ctx, "lsw-box", "m-0e0e0e"); errors.Is(err, errLinkSwitchInProgress) {
		t.Fatal("still held after its time ran out")
	}
	requireNoError(t, busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, PairHash: got.PairHash,
		Outcome: devicewire.LinkSwitchSucceeded}))
	refusedWith(t, "a rollback after it", busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op,
		Outcome: devicewire.LinkSwitchRolledBack}), devicewire.LinkSwitchCodeSucceeded)
}

// Rollback after machine removal still revokes its credentials.
func TestLinkSwitchRollbackOfAComputerThatLeft(t *testing.T) {
	was := linkSwitchFor
	linkSwitchFor = 200 * time.Millisecond
	t.Cleanup(func() { linkSwitchFor = was })
	for _, how := range []string{"moved", "removed"} {
		t.Run(how, func(t *testing.T) {
			h, database, _ := switchHub(t)
			ctx := context.Background()
			h.bus.idents = &keptIdents{ids: &memIdents{}, kept: map[string]json.RawMessage{}} // a roster with the other manager
			busToken(t, h, "m-0e0e0e", "other")
			op := newSwitchOp()
			got, err := beginFixtureSwitch(h, "lsw-box", op)
			requireNoError(t, err)
			code, out := redeem(t, h, pairTokenOf(t, got.Link), `{}`)
			requireThat(t, code == 200, "redeem %d", code)
			cred := out["token"].(string)
			eventually(t, 5*time.Second, "the switch no longer holding it", func() bool {
				busy, err := h.linkSwitchAudited(ctx, "lsw-box")
				return err == nil && !busy && !h.linkSwitch.live("lsw-box", time.Now())
			})
			switch how {
			case "moved":
				requireNoError(t, resultError(h.moveMachine(ctx, "lsw-box", "m-0e0e0e")))
			case "removed":
				requireEqual(t, adminMachinesRequest(h, "DELETE", "/api/v1/admin/machines/lsw-box", "").Code, http.StatusOK, "machine removal status")
			}
			for _, hash := range []string{got.PairHash, got.PairHash, ""} {
				refusedWith(t, "the rollback", busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: op, PairHash: hash,
					Outcome: devicewire.LinkSwitchRolledBack}), devicewire.LinkSwitchCodeRolledBackGone)
			}
			requireThat(t, !switchCredentialWorks(h, ctx, cred), "its credential still works")
			wantSwitchSteps(t, database, "lsw-box", op, "begin", "begun", "rolled_back")
			// A rollback of a switch that never began there: nothing was undone, so not rolled_back_gone.
			never := busEnd(h, nil, devicewire.LinkSwitchEnd{MachineID: "lsw-box", Operation: newSwitchOp(), Outcome: devicewire.LinkSwitchRolledBack})
			if how == "moved" {
				refusedWith(t, "a switch it never began", never, devicewire.LinkSwitchCodeNoMachine)
			} else {
				requireThat(t, never == nil, "a switch it never began: %v", never)
			}
		})
	}
}

func wantSwitchSteps(t *testing.T, database *db.DB, mid, op string, want ...string) {
	t.Helper()
	got := switchSteps(t, database, mid, op)
	requireThat(t, slices.Equal(got, want), "%s switch steps %v, want %v", mid, got, want)
}

type failedSwitchAudit struct {
	*db.DB
	entered, release chan struct{}
}

func (s *failedSwitchAudit) AddMachineAudit(ctx context.Context, mid, kind, actor string, raw json.RawMessage) error {
	var detail struct{ Step string }
	if json.Unmarshal(raw, &detail) == nil && detail.Step == switchBegun {
		close(s.entered)
		<-s.release
		return errors.New("unavailable audit")
	}
	return s.DB.AddMachineAudit(ctx, mid, kind, actor, raw)
}

func TestLinkSwitchFailedBeginHidesProvisionalPairing(t *testing.T) {
	h, database, _ := switchHub(t)
	s := &failedSwitchAudit{database, make(chan struct{}), make(chan struct{})}
	h.store = s
	done := make(chan error, 1)
	go func() { _, err := beginFixtureSwitch(h, "lsw-box", newSwitchOp()); done <- err }()
	receiveWithin(t, s.entered, 3*time.Second, "provisional Link entry")
	release := sync.OnceFunc(func() { close(s.release) })
	defer release()
	rec := httptest.NewRecorder()
	pair := make(chan struct{})
	id := make(chan string, 1)
	go func() {
		defer close(pair)
		id <- goroutineID()
		h.serveComputerCode(rec, httptest.NewRequest("POST", "/", nil), principal{}, false, "lsw-box", nil)
	}()
	caller := <-id
	waitFor(t, "ordinary pairing to reach the entry", func() bool {
		select {
		case <-pair:
			return true
		default:
			return goroutineWaitsOnLockIn(caller, "serveComputerCode")
		}
	})
	release()
	requireThat(t, <-done != nil, "switch unexpectedly succeeded")
	receiveWithin(t, pair, time.Second, "ordinary pairing")
	requireThat(t, rec.Code == http.StatusBadRequest && !linkInUse(t, h, "lsw-box"), "pairing observed the provisional entry; HTTP %d", rec.Code)
}

func TestLinkSwitchMoveReservationPreservesOwnerRefusal(t *testing.T) {
	h := newTestHub(t)
	h.cfg.Machines = []MachineConfig{{ID: "machine", Kind: "ssh", SSHHost: "example"}}
	foreign := &busConn{ident: db.BusIdentity{ID: "m-foreign"}}
	p := devicewire.LinkSwitchBegin{MachineID: "machine", Operation: "operation", SSHHost: "example"}
	_, before := h.beginLinkSwitch(t.Context(), foreign, p)
	release, err := h.linkSwitch.hold([]string{"machine"}, time.Now())
	requireNoError(t, err)
	defer release()
	_, held := h.beginLinkSwitch(t.Context(), foreign, p)
	requireEqual(t, rpcCodeOf(before), devicewire.LinkSwitchCodeNoMachine, "ordinary refusal")
	requireEqual(t, rpcCodeOf(held), rpcCodeOf(before), "reserved refusal")
}
