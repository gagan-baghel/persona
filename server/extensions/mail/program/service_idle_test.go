package program

import (
	"context"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

// fakeClock is a settable s.now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// countLogins makes s dial addr itself and counts the logins.
func countLogins(s *Service, addr string) *atomic.Int32 {
	var n atomic.Int32
	s.imapDial = func(*MailAccount) (*imapclient.Client, error) {
		c, err := imapclient.DialInsecure(addr, nil)
		if err != nil {
			return nil, err
		}
		if err := c.Login("me@example.com", "secret").Wait(); err != nil {
			c.Close()
			return nil, err
		}
		n.Add(1)
		return c, nil
	}
	return &n
}

// Two inbox mail rounds inboxMailPoll (3 minutes) apart, the idle sweeper running in between, log in once: the
// second round reuses the first one's connection after it answered a NOOP.
func TestCachedLoginOutlivesMailRounds(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	logins := countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))
	srv.appendMessage(t, "INBOX", rawMessage("Hello", "a@example.com", "x"))
	ctx := context.Background()

	for round := 0; round < 2; round++ {
		if round > 0 {
			clock.advance(3 * time.Minute)
			s.sweepOnce()
		}
		res, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"})
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if len(res.Messages) != 1 {
			t.Fatalf("round %d: %d messages, want 1", round, len(res.Messages))
		}
	}
	t.Logf("logins across two rounds 3 minutes apart: %d", logins.Load())
	if n := logins.Load(); n != 1 {
		t.Fatalf("%d logins across two rounds, want 1", n)
	}

	// Past idleTimeout the sweeper still closes it, and the next round logs in again.
	clock.advance(idleTimeout + time.Minute)
	s.sweepOnce()
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("after idle timeout: %v", err)
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("%d logins after the idle timeout, want 2", n)
	}
}

// blackhole is a TCP proxy in front of an IMAP server that can stop delivering the bytes of the connections it
// already has, without closing them, the way a NAT that forgot an idle flow does. New connections go through.
type blackhole struct {
	ln    net.Listener
	mu    sync.Mutex
	gates []*atomic.Bool
}

func newBlackhole(t *testing.T, target string) *blackhole {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackhole{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				client.Close()
				continue
			}
			dropped := &atomic.Bool{}
			b.mu.Lock()
			b.gates = append(b.gates, dropped)
			b.mu.Unlock()
			t.Cleanup(func() { client.Close(); server.Close() })
			go pipeUnless(server, client, dropped)
			go pipeUnless(client, server, dropped)
		}
	}()
	return b
}

// pipeUnless copies src to dst, discarding what comes once dropped is set.
func pipeUnless(dst io.Writer, src io.Reader, dropped *atomic.Bool) {
	buf := make([]byte, 4096)
	for {
		n, err := src.Read(buf)
		if n > 0 && !dropped.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// drop silently stops every connection open so far.
func (b *blackhole) drop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.gates {
		g.Store(true)
	}
}

// A cached connection the network silently dropped while idle is found by the NOOP within the probe's wait and
// replaced, instead of the round hanging for networkTimeout.
func TestSilentlyDroppedConnIsRedialed(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.probe = connProbe{after: time.Minute, wait: 200 * time.Millisecond}
	proxy := newBlackhole(t, fmt.Sprintf("%s:%d", srv.host, srv.port))
	logins := countLogins(s, proxy.ln.Addr().String())
	srv.appendMessage(t, "INBOX", rawMessage("Hello", "a@example.com", "x"))
	ctx := context.Background()

	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("first round: %v", err)
	}
	proxy.drop()
	clock.advance(3 * time.Minute)

	start := time.Now()
	res, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"})
	took := time.Since(start)
	t.Logf("round on a silently dropped connection: %v, %d logins", took.Round(time.Millisecond), logins.Load())
	if err != nil {
		t.Fatalf("round after the drop: %v", err)
	}
	if len(res.Messages) != 1 {
		t.Fatalf("%d messages, want 1", len(res.Messages))
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("%d logins, want 2 (the dropped connection replaced)", n)
	}
	if took > 5*time.Second {
		t.Fatalf("the round took %v: the dead connection was used instead of probed", took)
	}
}

// Actively polled IMAP accounts stay well under idleTimeout (10m) on every poll, so without maxConnAge
// they keep one connection open until the server drops it mid-command. Both getConn and sweepOnce must
// proactively rotate connections older than maxConnAge (#22224).
func TestMaxConnAgeRotatesActiveConnectionsInGetConnAndSweep(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.maxConnAge = 15 * time.Minute
	logins := countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))
	srv.appendMessage(t, "INBOX", rawMessage("Hello", "a@example.com", "x"))
	ctx := context.Background()

	// Poll every 4 minutes (< idleTimeout=10m): rounds at 0m, 4m, 8m, 12m reuse connection #1.
	for i := 0; i < 4; i++ {
		if i > 0 {
			clock.advance(4 * time.Minute)
			s.sweepOnce()
		}
		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("expected 1 login while under maxConnAge, got %d", n)
	}

	// Advance 4 more minutes (total age 16m >= 15m, idle only 4m <= 10m): getConn proactively rotates without sweep.
	clock.advance(4 * time.Minute)
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("round at 16m: %v", err)
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("expected getConn to rotate connection past maxConnAge, got %d logins", n)
	}

	// Keep connection #2 active (polled every 4m) up to 12m, then advance 4m (age 16m, idle 4m) and run sweepOnce:
	// sweepOnce must retire it proactively even though idle < idleTimeout.
	for i := 0; i < 3; i++ {
		clock.advance(4 * time.Minute)
		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("active round %d on conn 2: %v", i, err)
		}
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("expected conn 2 still reused at 12m, got %d logins", n)
	}
	clock.advance(4 * time.Minute) // conn 2 age = 16m >= 15m, idle = 4m < 10m
	s.sweepOnce()
	s.mu.Lock()
	remaining := len(s.conns)
	s.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("sweepOnce did not retire aged connection: %d cached", remaining)
	}
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("round after sweep rotation: %v", err)
	}
	if n := logins.Load(); n != 3 {
		t.Fatalf("expected 3rd login after sweepOnce retired aged conn, got %d", n)
	}
}

// A failed NOOP probe must not advance cached.lastUsed before alive() succeeds (#22224).
func TestFailedAliveProbeDoesNotAdvanceLastUsed(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.probe = connProbe{after: time.Minute, wait: 100 * time.Millisecond}
	proxy := newBlackhole(t, fmt.Sprintf("%s:%d", srv.host, srv.port))
	_ = countLogins(s, proxy.ln.Addr().String())
	ctx := context.Background()

	acct := s.accts["acc_test"]
	if _, err := s.getConn(ctx, acct); err != nil {
		t.Fatalf("initial getConn: %v", err)
	}
	s.mu.Lock()
	first := s.conns["acc_test"]
	initialLastUsed := first.lastUsed
	s.mu.Unlock()

	proxy.drop()
	clock.advance(3 * time.Minute)
	// Cancel caller ctx shortly after NOOP starts so getConn exits on ctx error instead of dialing a new conn.
	probeCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if _, err := s.getConn(probeCtx, acct); err == nil {
		t.Fatal("expected getConn to fail on dropped connection with cancelled ctx")
	}
	if !first.lastUsed.Equal(initialLastUsed) {
		t.Fatalf("failed alive() probe mutated lastUsed from %v to %v", initialLastUsed, first.lastUsed)
	}
}

func waitConnClosed(t *testing.T, c *imapclient.Client, label string) {
	t.Helper()
	select {
	case <-c.Closed():
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: connection was not closed", label)
	}
}

// An active IMAP connection that crosses maxConnAge while in use must not be closed by sweepOnce;
// once the operation finishes, releaseAccount retires and closes it immediately so it cannot leak.
func TestSweepSkipsActiveConnPastMaxAgeAndRetiresOnRelease(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.maxConnAge = 15 * time.Minute
	logins := countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))
	ctx := context.Background()

	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("warm up: %v", err)
	}
	s.mu.Lock()
	acct, first := s.accts["acc_test"], s.conns["acc_test"]
	s.mu.Unlock()
	if first == nil {
		t.Fatal("expected cached connection after warm up")
	}

	entered, release := make(chan struct{}), make(chan struct{})
	opErr := make(chan error, 1)
	go func() {
		opErr <- s.withConnAtRetry(ctx, acct, "active-max-age", func(c *imapclient.Client, _ time.Time) error {
			close(entered)
			<-release
			return c.Noop().Wait()
		}, func() bool { return false })
	}()
	<-entered

	// Cross both maxConnAge and idleTimeout while the operation holds the account lock.
	clock.advance(16 * time.Minute)
	s.sweepOnce()
	s.sweepOnce()

	s.mu.Lock()
	still := s.conns["acc_test"]
	s.mu.Unlock()
	if still != first {
		close(release)
		<-opErr
		t.Fatal("sweepOnce evicted an active connection past maxConnAge")
	}
	if ended(first.c) {
		close(release)
		<-opErr
		t.Fatal("sweepOnce closed an active connection mid-operation")
	}

	close(release)
	if err := <-opErr; err != nil {
		t.Fatalf("in-flight operation failed: %v", err)
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("logins during active op = %d, want 1", n)
	}

	// On release, the aged connection is immediately retired from the cache and closed.
	s.mu.Lock()
	after := s.conns["acc_test"]
	s.mu.Unlock()
	if after != nil {
		t.Fatal("aged connection remained cached after active operation finished")
	}
	waitConnClosed(t, first.c, "aged active connection after release")

	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("list after aged retirement: %v", err)
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("logins after aged retirement = %d, want 2", n)
	}
}

// An active connection whose lastUsed crosses idleTimeout while a command runs (still under maxConnAge)
// is skipped by sweepOnce, refreshes lastUsed upon completion, and is later swept once truly idle.
func TestSweepSkipsActiveConnPastIdleTimeoutAndRefreshesLastUsed(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.maxConnAge = 45 * time.Minute
	logins := countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))
	ctx := context.Background()

	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
		t.Fatalf("warm up: %v", err)
	}
	s.mu.Lock()
	acct, first := s.accts["acc_test"], s.conns["acc_test"]
	s.mu.Unlock()

	entered, release := make(chan struct{}), make(chan struct{})
	opErr := make(chan error, 1)
	go func() {
		opErr <- s.withConnAtRetry(ctx, acct, "active-idle-ttl", func(c *imapclient.Client, _ time.Time) error {
			close(entered)
			<-release
			return c.Noop().Wait()
		}, func() bool { return false })
	}()
	<-entered

	clock.advance(idleTimeout + time.Minute)
	s.sweepOnce()

	s.mu.Lock()
	still := s.conns["acc_test"]
	s.mu.Unlock()
	if still != first {
		close(release)
		<-opErr
		t.Fatal("sweepOnce evicted an active connection past idleTimeout")
	}

	close(release)
	if err := <-opErr; err != nil {
		t.Fatalf("active operation past idleTimeout failed: %v", err)
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("logins = %d, want 1", n)
	}

	// Completion refreshed lastUsed, so an immediate sweep keeps the connection.
	s.sweepOnce()
	s.mu.Lock()
	kept := s.conns["acc_test"]
	s.mu.Unlock()
	if kept != first {
		t.Fatal("sweepOnce evicted connection right after active use refreshed lastUsed")
	}

	// Once actually idle past idleTimeout, sweepOnce closes and removes it.
	clock.advance(idleTimeout + time.Minute)
	s.sweepOnce()
	s.mu.Lock()
	afterIdle := s.conns["acc_test"]
	s.mu.Unlock()
	if afterIdle != nil {
		t.Fatal("idle connection was not swept after idleTimeout")
	}
	waitConnClosed(t, first.c, "idle connection after idleTimeout")
}

// Non-idempotent moveMessage and multi-chunk moveMessagesChecked must not be severed mid-flight
// when sweepOnce fires across maxConnAge, and must retire the aged connection upon completion.
func TestSweepDoesNotInterruptInFlightMoveAndBatchMove(t *testing.T) {
	t.Run("single_move", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapUIDPlus)
		uid, req := testMoveRequest(t, srv, "INBOX")

		inFlight, resume := make(chan struct{}), make(chan struct{})
		var gateOnce sync.Once
		proxy := newScriptedIMAPProxy(t, fmt.Sprintf("%s:%d", srv.host, srv.port), nil, imapProxyScript{
			before: func(line string) string {
				if moveCommand(line) == "UID MOVE" {
					gateOnce.Do(func() { close(inFlight) })
					<-resume
				}
				return ""
			},
		})
		t.Cleanup(func() {
			select {
			case <-resume:
			default:
				close(resume)
			}
		})

		clock := &fakeClock{t: time.Now()}
		s.now = clock.now
		s.maxConnAge = 15 * time.Minute
		logins := countLogins(s, proxy.ln.Addr().String())
		ctx := context.Background()

		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("warm up: %v", err)
		}
		s.mu.Lock()
		first := s.conns["acc_test"]
		s.mu.Unlock()

		moveErr := make(chan error, 1)
		go func() {
			_, err := s.moveMessage(ctx, "acc_test", uid, req)
			moveErr <- err
		}()

		select {
		case <-inFlight:
		case <-time.After(5 * time.Second):
			t.Fatal("UID MOVE did not reach proxy")
		}

		// Trigger sweepOnce while UID MOVE is in flight past maxConnAge.
		clock.advance(16 * time.Minute)
		s.sweepOnce()

		s.mu.Lock()
		still := s.conns["acc_test"]
		s.mu.Unlock()
		if still != first {
			close(resume)
			<-moveErr
			t.Fatal("sweepOnce evicted connection during in-flight UID MOVE")
		}

		close(resume)
		if err := <-moveErr; err != nil {
			t.Fatalf("moveMessage failed across sweepOnce: %v", err)
		}
		if got := moveBoxCount(t, srv, "INBOX"); got != 0 {
			t.Fatalf("INBOX count = %d, want 0", got)
		}
		if got := moveBoxCount(t, srv, "Archive"); got != 1 {
			t.Fatalf("Archive count = %d, want 1", got)
		}
		if n := logins.Load(); n != 1 {
			t.Fatalf("logins during moveMessage = %d, want 1", n)
		}

		s.mu.Lock()
		after := s.conns["acc_test"]
		s.mu.Unlock()
		if after != nil {
			t.Fatal("aged connection was not retired after moveMessage finished")
		}
		waitConnClosed(t, first.c, "aged connection after moveMessage")

		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("list after moveMessage: %v", err)
		}
		if n := logins.Load(); n != 2 {
			t.Fatalf("logins after aged retirement = %d, want 2", n)
		}
	})

	t.Run("batch_move", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapUIDPlus)
		uids, validity := appendBatchMessages(t, srv, "INBOX", portable.BatchMoveChunkSize+1)

		clock := &fakeClock{t: time.Now()}
		s.now = clock.now
		s.maxConnAge = 15 * time.Minute
		logins := countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))
		ctx := context.Background()

		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("warm up: %v", err)
		}
		s.mu.Lock()
		first := s.conns["acc_test"]
		s.mu.Unlock()

		var swept atomic.Bool
		s.beforeBatchChunk = func(chunk int, _ *imapclient.Client) {
			if chunk == 1 {
				clock.advance(16 * time.Minute)
				s.sweepOnce()
				swept.Store(true)
			}
		}

		res, err := s.moveMessages(ctx, "acc_test", BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		})
		if err != nil {
			t.Fatalf("moveMessages failed across sweepOnce: %v", err)
		}
		if !swept.Load() {
			t.Fatal("beforeBatchChunk did not trigger sweepOnce before chunk 1")
		}
		if res.Moved != len(uids) || res.Unknown != 0 || res.Partial != 0 || res.Failed != 0 || res.Skipped != 0 {
			t.Fatalf("batch move result = %+v, want all %d moved", res, len(uids))
		}
		if n := logins.Load(); n != 1 {
			t.Fatalf("logins during batch move = %d, want 1", n)
		}

		s.mu.Lock()
		after := s.conns["acc_test"]
		s.mu.Unlock()
		if after != nil {
			t.Fatal("aged connection was not retired after batch move finished")
		}
		waitConnClosed(t, first.c, "aged connection after batch move")

		if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_test"}); err != nil {
			t.Fatalf("list after batch move: %v", err)
		}
		if n := logins.Load(); n != 2 {
			t.Fatalf("logins after aged retirement = %d, want 2", n)
		}
	})
}

// One sweepOnce pass skips active aged accounts while still sweeping idle aged and idle-expired
// accounts and keeping idle fresh accounts.
func TestSweepMixedActiveAndIdleAccounts(t *testing.T) {
	srv := newTestIMAP(t)
	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.maxConnAge = 15 * time.Minute
	_ = countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))

	ids := []string{"acc_active_aged", "acc_idle_aged", "acc_idle_expired", "acc_idle_fresh"}
	s.mu.Lock()
	for _, id := range ids {
		a := srv.testAccount()
		a.ID = MailAccountID(id)
		s.accts[id] = a
	}
	s.mu.Unlock()

	ctx := context.Background()
	for _, id := range []string{"acc_active_aged", "acc_idle_aged"} {
		if _, err := s.ListMessages(ctx, ListOptions{AccountID: MailAccountID(id)}); err != nil {
			t.Fatalf("warm %s: %v", id, err)
		}
	}
	clock.advance(3 * time.Minute) // t = 3m
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_idle_expired"}); err != nil {
		t.Fatalf("warm acc_idle_expired: %v", err)
	}
	clock.advance(5 * time.Minute) // t = 8m
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_idle_fresh"}); err != nil {
		t.Fatalf("warm acc_idle_fresh: %v", err)
	}
	clock.advance(2 * time.Minute) // t = 10m: refresh acc_idle_aged so only maxConnAge triggers at t = 16m
	if _, err := s.ListMessages(ctx, ListOptions{AccountID: "acc_idle_aged"}); err != nil {
		t.Fatalf("refresh acc_idle_aged: %v", err)
	}

	s.mu.Lock()
	activeAcct := s.accts["acc_active_aged"]
	activeConn := s.conns["acc_active_aged"]
	idleAgedConn := s.conns["acc_idle_aged"]
	idleExpiredConn := s.conns["acc_idle_expired"]
	freshConn := s.conns["acc_idle_fresh"]
	s.mu.Unlock()

	entered, release := make(chan struct{}), make(chan struct{})
	opErr := make(chan error, 1)
	go func() {
		opErr <- s.withConnAtRetry(ctx, activeAcct, "active-mixed", func(c *imapclient.Client, _ time.Time) error {
			close(entered)
			<-release
			return c.Noop().Wait()
		}, func() bool { return false })
	}()
	<-entered

	// At t = 16m:
	// - acc_active_aged: age 16m >= 15m, ACTIVE -> must survive sweepOnce
	// - acc_idle_aged: age 16m >= 15m, idle 6m <= 10m -> swept by maxConnAge
	// - acc_idle_expired: age 13m < 15m, idle 13m > 10m -> swept by idleTimeout
	// - acc_idle_fresh: age 8m < 15m, idle 8m <= 10m -> kept
	clock.advance(6 * time.Minute)
	s.sweepOnce()

	s.mu.Lock()
	gotActive := s.conns["acc_active_aged"]
	gotIdleAged := s.conns["acc_idle_aged"]
	gotIdleExpired := s.conns["acc_idle_expired"]
	gotFresh := s.conns["acc_idle_fresh"]
	s.mu.Unlock()

	if gotActive != activeConn {
		close(release)
		<-opErr
		t.Fatal("sweepOnce removed active aged connection")
	}
	if gotIdleAged != nil {
		close(release)
		<-opErr
		t.Fatal("sweepOnce did not remove idle aged connection")
	}
	if gotIdleExpired != nil {
		close(release)
		<-opErr
		t.Fatal("sweepOnce did not remove idle-expired connection")
	}
	if gotFresh != freshConn {
		close(release)
		<-opErr
		t.Fatal("sweepOnce removed fresh connection")
	}
	waitConnClosed(t, idleAgedConn.c, "idle aged connection")
	waitConnClosed(t, idleExpiredConn.c, "idle expired connection")

	close(release)
	if err := <-opErr; err != nil {
		t.Fatalf("active operation failed: %v", err)
	}
	waitConnClosed(t, activeConn.c, "active aged connection after release")

	s.mu.Lock()
	afterActive := s.conns["acc_active_aged"]
	afterFresh := s.conns["acc_idle_fresh"]
	s.mu.Unlock()
	if afterActive != nil {
		t.Fatal("active aged connection remained cached after release")
	}
	if afterFresh != freshConn {
		t.Fatal("fresh connection was unexpectedly evicted")
	}
}

// Concurrent sweepOnce calls racing with active IMAP borrow/return across maxConnAge and
// idleTimeout boundaries must stay race-free, deadlock-free, and never abort an in-flight command.
func TestConcurrentSweepAndActiveConnStress(t *testing.T) {
	srv := newTestIMAP(t)
	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	clock := &fakeClock{t: time.Now()}
	s.now = clock.now
	s.maxConnAge = 15 * time.Minute
	_ = countLogins(s, fmt.Sprintf("%s:%d", srv.host, srv.port))

	const (
		numAccounts   = 4
		workersPerAcc = 2
		itersPerWork  = 25
		numSweepers   = 4
	)
	accts := make([]*MailAccount, numAccounts)
	s.mu.Lock()
	for i := 0; i < numAccounts; i++ {
		a := srv.testAccount()
		a.ID = MailAccountID(fmt.Sprintf("acc_stress_%d", i))
		s.accts[a.ID.String()] = a
		accts[i] = a
	}
	s.mu.Unlock()

	ctx := context.Background()
	stopSweep := make(chan struct{})
	var sweepWG sync.WaitGroup
	for i := 0; i < numSweepers; i++ {
		sweepWG.Add(1)
		go func() {
			defer sweepWG.Done()
			for {
				select {
				case <-stopSweep:
					return
				default:
					s.sweepOnce()
					runtime.Gosched()
				}
			}
		}()
	}

	var (
		workerWG sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}

	for _, acct := range accts {
		for w := 0; w < workersPerAcc; w++ {
			workerWG.Add(1)
			go func(a *MailAccount) {
				defer workerWG.Done()
				for iter := 0; iter < itersPerWork; iter++ {
					// Advance across probe, idleTimeout, and maxConnAge boundaries while ops and sweeps race.
					clock.advance(2 * time.Minute)
					err := s.withConnAtRetry(ctx, a, "stress", func(c *imapclient.Client, _ time.Time) error {
						return c.Noop().Wait()
					}, func() bool { return false })
					recordErr(err)
				}
			}(acct)
		}
	}

	workerWG.Wait()
	close(stopSweep)
	sweepWG.Wait()

	if firstErr != nil {
		t.Fatalf("concurrent sweep interrupted an active command: %v", firstErr)
	}

	clock.advance(s.maxConnAge + time.Minute)
	s.sweepOnce()
	s.mu.Lock()
	remaining := len(s.conns)
	s.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 cached connections after final sweep, got %d", remaining)
	}
}
