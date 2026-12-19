package models

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launcherlist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// launcherListTestRead, readLauncherListForTest and stubConnectedAtDevices are the root's (launcher_list_cache_test,
// kept there for the root's own tests).

type launcherListTestRead struct {
	list LauncherListing
	err  error
}

func readLauncherListForTest(ctx context.Context, s *Component) launcherListTestRead {
	var read launcherListTestRead
	read.err = s.CachedLauncherList(ctx, "server", launcherlist.ReadIn(""), &read.list)
	return read
}

func (r launcherListTestRead) want(t *testing.T, name string) {
	t.Helper()
	if r.err != nil || len(r.list.Launchers) != 1 || r.list.Launchers[0].Name != name {
		t.Fatalf("read = %v, %v; want %q", r.list.Launchers, r.err, name)
	}
}

type stubConnectedAtDevices struct {
	*fleetDevsT5 // newFleetDevsT5(), never nil, as the root's
	mu           sync.Mutex
	conn         map[string]time.Time
}

func (d *stubConnectedAtDevices) ConnectedAt(id string) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.conn[id]
}

// CallNode: no node answers.
func (d *stubConnectedAtDevices) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("stub devices: no node answers")
}
func (d *stubConnectedAtDevices) Canonical(id string) string { return id }
func (d *stubConnectedAtDevices) Has(string) bool            { return false }
func (d *stubConnectedAtDevices) Summary(string) (devices.Summary, bool) {
	return devices.Summary{}, false
}

func TestLauncherListCachePerMachineAndHostIsolation(t *testing.T) {
	f := newFakeHub().withMachine()
	f.devices = []assistantwire.Device{
		{ID: "m1", Name: "M1", Online: true, Reachable: true},
		{ID: "m2", Name: "M2", Online: true, Reachable: true},
	}
	f.zshrc = map[string][]proto.Launcher{
		"m1": {{Name: "m1-shell", Source: "zshrc"}},
		"m2": {{Name: "m2-shell", Source: "zshrc"}},
	}
	hostLaunchers := map[string][]proto.Launcher{
		"m1": {{Name: "m1-paseo", Source: "paseo", Agent: "paseo"}},
	}
	f.sessions["m1"], f.sessions["m2"] = nil, nil
	s := newTestService(t, f)
	useHostL2(s, f).hostLaunchers = hostLaunchers
	ctx := context.Background()

	l1, hostRT, _, err := s.MachineLaunchersOn(ctx, "m1", "")
	if err != nil || hostRT || !slices.ContainsFunc(l1, func(l proto.Launcher) bool { return l.Name == "m1-shell" }) {
		t.Fatalf("m1 default = %v hostRT=%v err=%v", l1, hostRT, err)
	}
	l1Paseo, hostRT, _, err := s.MachineLaunchersOn(ctx, "m1", "paseo")
	if err != nil || !hostRT || !slices.ContainsFunc(l1Paseo, func(l proto.Launcher) bool { return l.Name == "m1-paseo" }) {
		t.Fatalf("m1 paseo = %v hostRT=%v err=%v", l1Paseo, hostRT, err)
	}
	l2, hostRT, _, err := s.MachineLaunchersOn(ctx, "m2", "")
	if err != nil || hostRT || !slices.ContainsFunc(l2, func(l proto.Launcher) bool { return l.Name == "m2-shell" }) {
		t.Fatalf("m2 default = %v hostRT=%v err=%v", l2, hostRT, err)
	}

	// Repeat all three reads; each distinct (machine, host) key must hit its own cached entry.
	for i := 0; i < 3; i++ {
		if got, rt, _, err := s.MachineLaunchersOn(ctx, "m1", ""); err != nil || rt || len(got) != len(l1) {
			t.Fatalf("repeat m1 default: %v rt=%v err=%v", got, rt, err)
		}
		if got, rt, _, err := s.MachineLaunchersOn(ctx, "m1", "paseo"); err != nil || !rt || len(got) != len(l1Paseo) {
			t.Fatalf("repeat m1 paseo: %v rt=%v err=%v", got, rt, err)
		}
		if got, rt, _, err := s.MachineLaunchersOn(ctx, "m2", ""); err != nil || rt || len(got) != len(l2) {
			t.Fatalf("repeat m2 default: %v rt=%v err=%v", got, rt, err)
		}
	}
	if got := countLauncherListRPCsL2(f, "m1"); got != 2 {
		t.Fatalf("m1 RPCs = %d, want 2 (default + paseo)", got)
	}
	if got := countLauncherListRPCsL2(f, "m2"); got != 1 {
		t.Fatalf("m2 RPCs = %d, want 1", got)
	}
}

func TestLauncherListCacheStaleBoundaries(t *testing.T) {
	for _, boundary := range []string{"age limit", "reconnect", "machine invalidation", "all invalidation"} {
		t.Run(boundary, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeHub().withMachine()
				f.launcherList = []proto.Launcher{{Name: "before"}}
				s := newComponentOn(t, f, nil)
				h := useHostL2(s, f)
				devs := &stubConnectedAtDevices{fleetDevsT5: newFleetDevsT5(), conn: map[string]time.Time{"server": time.Now()}}
				withRootHostL2(f)
				f.setDevsT5(devs)
				advance := launcherListTestClockL2(s)
				ctx := context.Background()
				readLauncherListForTest(ctx, s).want(t, "before")

				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				defer release()
				h.gate = gate
				f.launcherList = []proto.Launcher{{Name: "after"}}
				advance(launcherlist.CacheTTL)
				first := make(chan launcherListTestRead, 1)
				go func() { first <- readLauncherListForTest(ctx, s) }()
				synctest.Wait()
				select {
				case got := <-first:
					got.want(t, "before")
				default:
					t.Fatal("stale read waited for refresh")
				}

				switch boundary {
				case "age limit":
					advance(10*time.Minute - launcherlist.CacheTTL)
				case "reconnect":
					devs.conn["server"] = devs.conn["server"].Add(time.Second)
				case "machine invalidation":
					s.InvalidateLauncherListCache("server")
				case "all invalidation":
					s.InvalidateLauncherListCache("")
				}
				wantRPCs := 2
				if boundary != "age limit" {
					// Let the obsolete refresh finish first so a bad write would turn the next read into a hit.
					release()
					synctest.Wait()
					newGate := make(chan struct{})
					h.gate = newGate
					release = sync.OnceFunc(func() { close(newGate) })
					defer release()
					wantRPCs++
				}
				next := make(chan launcherListTestRead, 1)
				go func() { next <- readLauncherListForTest(ctx, s) }()
				synctest.Wait()
				select {
				case got := <-next:
					t.Fatalf("read before node answered = %v", got)
				default:
				}
				if got := countLauncherListRPCsL2(f, "server"); got != wantRPCs {
					t.Fatalf("RPCs while waiting = %d, want %d", got, wantRPCs)
				}
				release()
				(<-next).want(t, "after")
			})
		})
	}
}

func TestLauncherListCacheSingleflightDeduplicatesConcurrentRequests(t *testing.T) {
	f := newFakeHub().withMachine()
	gate := make(chan struct{})
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "shared-launcher", Source: "zshrc"}},
	}
	s := newTestService(t, f)
	useHostL2(s, f).gate = gate

	const callers = 10
	var entered atomic.Int32
	allEntered := make(chan struct{})
	s.models.LauncherLists.OnFlightEnter(func(launcherlist.Key) {
		if entered.Add(1) == callers {
			close(allEntered)
		}
	})

	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				list, err := s.MachineLaunchers(context.Background(), "server")
				if err != nil {
					errs <- err
					return
				}
				if !slices.ContainsFunc(list, func(l proto.Launcher) bool { return l.Name == "shared-launcher" }) {
					errs <- errors.New("missing shared-launcher")
				}
				return
			}
			res, err := s.ListLaunchers(context.Background(), assistantwire.Device{ID: "server", Online: true})
			if err != nil {
				errs <- err
				return
			}
			if !slices.ContainsFunc(res.Launchers, func(l proto.Launcher) bool { return l.Name == "shared-launcher" }) {
				errs <- errors.New("missing shared-launcher in listLaunchers")
			}
		}(i)
	}

	select {
	case <-allEntered:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatalf("only %d/%d callers entered singleflight", entered.Load(), callers)
	}
	close(gate)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent caller failed: %v", err)
	}
	if got := countLauncherListRPCsL2(f, "server"); got != 1 {
		t.Fatalf("concurrent callers triggered %d launchers.list RPCs, want 1", got)
	}
}

func TestLauncherListCacheSingleflightCancelIsolation(t *testing.T) {
	t.Run("canceling one waiter does not abort sibling waiters", func(t *testing.T) {
		f := newFakeHub().withMachine()
		gate := make(chan struct{})
		f.zshrc = map[string][]proto.Launcher{
			"server": {{Name: "alive", Source: "zshrc"}},
		}
		s := newTestService(t, f)
		useHostL2(s, f).gate = gate

		var entered atomic.Int32
		bothEntered := make(chan struct{})
		s.models.LauncherLists.OnFlightEnter(func(launcherlist.Key) {
			if entered.Add(1) == 2 {
				close(bothEntered)
			}
		})

		ctxA, cancelA := context.WithCancel(context.Background())
		errA := make(chan error, 1)
		errB := make(chan error, 1)
		go func() {
			_, err := s.MachineLaunchers(ctxA, "server")
			errA <- err
		}()
		go func() {
			list, err := s.MachineLaunchers(context.Background(), "server")
			if err == nil && !slices.ContainsFunc(list, func(l proto.Launcher) bool { return l.Name == "alive" }) {
				err = errors.New("missing alive launcher")
			}
			errB <- err
		}()

		select {
		case <-bothEntered:
		case <-time.After(5 * time.Second):
			close(gate)
			t.Fatal("waiters did not enter singleflight")
		}
		cancelA()
		select {
		case err := <-errA:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter err = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			close(gate)
			t.Fatal("canceled waiter did not return promptly")
		}
		close(gate)
		select {
		case err := <-errB:
			if err != nil {
				t.Fatalf("sibling waiter failed: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("sibling waiter did not complete")
		}
		if got := countLauncherListRPCsL2(f, "server"); got != 1 {
			t.Fatalf("RPCs = %d, want 1", got)
		}
	})

	t.Run("canceling last waiter cancels rpc and allows immediate fresh retry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.launcherList = []proto.Launcher{{Name: "recovered"}}
			failed := make(chan struct{})
			s := newComponentOn(t, f, nil)
			useHostL2(s, f).onLaunchersList = func(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
				select {
				case <-failed:
					return f.deviceCall(ctx, p)
				default:
				}
				<-ctx.Done()
				close(failed)
				return nil, errors.New("node did not answer")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan launcherListTestRead, 1)
			go func() { done <- readLauncherListForTest(ctx, s) }()
			synctest.Wait()
			cancel()
			synctest.Wait()
			if got := <-done; !errors.Is(got.err, context.Canceled) {
				t.Fatalf("canceled read = %v, want Canceled", got.err)
			}
			select {
			case <-failed:
			default:
				t.Fatal("node call was still running after its last waiter canceled")
			}

			// The transport error from the abandoned call must not delay this retry (#22229).
			readLauncherListForTest(context.Background(), s).want(t, "recovered")
		})
	})
}

func TestLauncherListCacheFailureWindow(t *testing.T) {
	for _, reset := range []string{"expiry", "machine invalidation", "all invalidation", "reconnect", "refresh", "bypass read", "start read"} {
		t.Run(reset, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.launcherList = nil
			s := newComponentOn(t, f, nil)
			devs := &stubConnectedAtDevices{fleetDevsT5: newFleetDevsT5(), conn: map[string]time.Time{"server": time.Now()}}
			withRootHostL2(f)
			f.setDevsT5(devs)
			advance := launcherListTestClockL2(s)
			ctx := context.Background()

			first := readLauncherListForTest(ctx, s)
			if first.err == nil {
				t.Fatal("first call unexpectedly succeeded")
			}
			f.mu.Lock()
			f.launcherList = []proto.Launcher{{Name: "recovered"}}
			f.mu.Unlock()
			advance(29 * time.Second)
			for range 3 {
				if got := readLauncherListForTest(ctx, s); !errors.Is(got.err, first.err) {
					t.Fatalf("read in failure window = %v, want %v", got, first.err)
				}
			}
			if calls := countLauncherListRPCsL2(f, "server"); calls != 1 {
				t.Fatalf("RPCs in failure window = %d, want 1", calls)
			}

			switch reset {
			case "expiry":
				advance(time.Second)
			case "machine invalidation":
				s.InvalidateLauncherListCache("server")
			case "all invalidation":
				s.InvalidateLauncherListCache("")
			case "reconnect":
				devs.mu.Lock()
				devs.conn["server"] = devs.conn["server"].Add(time.Second)
				devs.mu.Unlock()
			case "refresh", "bypass read":
				opts := launcherlist.ReadIn("").WithRefresh(reset == "refresh").WithBypass(reset == "bypass read")
				if err := s.CachedLauncherList(ctx, "server", opts, nil); err != nil {
					t.Fatalf("%s during failure window: %v", reset, err)
				}
			case "start read": // a start's fit asks again rather than act on the remembered failure (#22385)
				if _, _, _, err := s.MachineLaunchersOn(WithLauncherStartRead(ctx), "server", ""); err != nil {
					t.Fatalf("start read during failure window: %v", err)
				}
			}
			readLauncherListForTest(ctx, s).want(t, "recovered")
			if calls := countLauncherListRPCsL2(f, "server"); calls != 2 {
				t.Fatalf("RPCs after %s = %d, want 2", reset, calls)
			}
		})
	}
}

func TestLauncherListCacheOutOfOrderRefreshDoesNotOverwriteNewerEntry(t *testing.T) {
	t.Run("older concurrent refresh does not overwrite newer refresh backfill", func(t *testing.T) {
		f := newFakeHub().withMachine()
		r1Started := make(chan struct{})
		releaseR1 := make(chan struct{})
		var calls atomic.Int32
		s := newTestService(t, f)
		useHostL2(s, f).onLaunchersList = func(_ context.Context, _ assistantwire.DeviceCall) (json.RawMessage, error) {
			n := calls.Add(1)
			if n == 1 {
				close(r1Started)
				<-releaseR1
				return json.Marshal(map[string]any{"launchers": []proto.Launcher{{Name: "stale-r1", Source: "zshrc"}}})
			}
			return json.Marshal(map[string]any{"launchers": []proto.Launcher{{Name: "fresh-r2", Source: "zshrc"}}})
		}

		ctx := context.Background()
		type res struct {
			list []proto.Launcher
			err  error
		}
		r1Done := make(chan res, 1)
		go func() {
			list, err := s.MachineLaunchers(WithLauncherRefresh(ctx), "server")
			r1Done <- res{list: list, err: err}
		}()

		select {
		case <-r1Started:
		case <-time.After(5 * time.Second):
			close(releaseR1)
			t.Fatal("first refresh did not start")
		}

		// Second refresh starts after R1 and completes before R1 finishes.
		r2List, err := s.MachineLaunchers(WithLauncherRefresh(ctx), "server")
		if err != nil || !slices.ContainsFunc(r2List, func(l proto.Launcher) bool { return l.Name == "fresh-r2" }) {
			close(releaseR1)
			t.Fatalf("second refresh = %v, %v; want fresh-r2", r2List, err)
		}

		// Release the older refresh; it must return its own answer without overwriting fresh-r2 in cache.
		close(releaseR1)
		r1 := <-r1Done
		if r1.err != nil || !slices.ContainsFunc(r1.list, func(l proto.Launcher) bool { return l.Name == "stale-r1" }) {
			t.Fatalf("first refresh = %v, %v; want stale-r1", r1.list, r1.err)
		}

		cached, err := s.MachineLaunchers(ctx, "server")
		if err != nil || !slices.ContainsFunc(cached, func(l proto.Launcher) bool { return l.Name == "fresh-r2" }) ||
			slices.ContainsFunc(cached, func(l proto.Launcher) bool { return l.Name == "stale-r1" }) {
			t.Fatalf("cached entry after out-of-order refresh = %v, %v; want fresh-r2", cached, err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("total RPCs = %d, want 2 (third read must hit cache)", got)
		}
	})

	t.Run("bypassRead finishing during in-flight explicit refresh does not outrank explicit refresh", func(t *testing.T) {
		f := newFakeHub().withMachine()
		refreshStarted := make(chan struct{})
		releaseRefresh := make(chan struct{})
		var calls atomic.Int32
		s := newTestService(t, f)
		useHostL2(s, f).onLaunchersList = func(_ context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
			calls.Add(1)
			var a map[string]any
			_ = json.Unmarshal(p.Params, &a)
			if a["refresh"] == true {
				close(refreshStarted)
				<-releaseRefresh
				return json.Marshal(map[string]any{"launchers": []proto.Launcher{{Name: "fresh-refresh", Source: "zshrc"}}})
			}
			return json.Marshal(map[string]any{"launchers": []proto.Launcher{{Name: "stale-bypass", Source: "zshrc"}}})
		}

		ctx := context.Background()
		refreshDone := make(chan error, 1)
		go func() {
			_, err := s.MachineLaunchers(WithLauncherRefresh(ctx), "server")
			refreshDone <- err
		}()

		select {
		case <-refreshStarted:
		case <-time.After(5 * time.Second):
			close(releaseRefresh)
			t.Fatal("explicit refresh did not start")
		}

		// Concurrent bypassRead (e.g. zshrcLaunchers snapshot refresh) returns fast from node cache.
		if _, err := s.ListLaunchersWith(ctx, assistantwire.Device{ID: "server", Online: true}, launcherlist.ReadIn("").WithBypass(true)); err != nil {
			close(releaseRefresh)
			t.Fatalf("bypassRead err = %v", err)
		}

		close(releaseRefresh)
		if err := <-refreshDone; err != nil {
			t.Fatalf("explicit refresh err = %v", err)
		}

		cached, err := s.MachineLaunchers(ctx, "server")
		if err != nil || !slices.ContainsFunc(cached, func(l proto.Launcher) bool { return l.Name == "fresh-refresh" }) ||
			slices.ContainsFunc(cached, func(l proto.Launcher) bool { return l.Name == "stale-bypass" }) {
			t.Fatalf("cached entry = %v, %v; want fresh-refresh", cached, err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("total RPCs = %d, want 2 (third read must hit cache)", got)
		}
	})
}
