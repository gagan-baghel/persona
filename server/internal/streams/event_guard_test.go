package streams

import (
	"bytes"
	"io"
	"testing"
	"testing/synctest"
)

func openTestStream(t *testing.T, send func(string, any) error) (*Mux, *stream) {
	t.Helper()
	m := New(send)
	requireNoError(t, m.Open("s1"))
	return m, m.lookup("s1")
}

func TestEventAckIgnoresNonPositiveCounts(t *testing.T) {
	m, s := openTestStream(t, nil)
	m.Event(EventAck, []byte(`{"id":"s1","n":-1000000}`))
	if s.inflight != 0 {
		t.Fatalf("inflight after a negative ACK: %d", s.inflight)
	}
}

func TestEventDataIgnoresEmptyFrames(t *testing.T) {
	m, s := openTestStream(t, nil)
	m.Event(EventData, []byte(`{"id":"s1"}`))
	m.Event(EventData, []byte(`{"id":"s1","data":""}`))
	if s.queue.count != 0 {
		t.Fatalf("empty frames queued %d chunks", s.queue.count)
	}
}

func TestEventWindowExceededDoesNotBlockCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		sent := make(chan dataMsg, 2)
		m, _ := openTestStream(t, func(e string, p any) error {
			<-gate
			if e == EventClose {
				sent <- p.(dataMsg)
			}
			return nil
		})
		returned := make(chan struct{})
		go func() { inject(m, EventData, dataMsg{ID: "s1", Data: make([]byte, window+1)}); close(returned) }()
		synctest.Wait()
		select {
		case <-returned:
		default:
			close(gate)
			t.Fatal("overflow blocked the event reader")
		}
		inject(m, EventData, dataMsg{ID: "s1", Data: []byte("x")})
		close(gate)
		synctest.Wait()
		close(sent)
		overflow := 0
		for msg := range sent {
			if msg.ID == "s1" && !msg.Abort && msg.Err == "streams: window exceeded" {
				overflow++
			}
		}
		if overflow != 1 || m.Len() != 0 {
			t.Fatalf("overflow closes %d, live streams %d", overflow, m.Len())
		}
	})
}

func TestOpenRejectsEmptyID(t *testing.T) {
	m := New(nil)
	if err := m.Open(""); err == nil || m.Len() != 0 {
		t.Fatalf("Open(empty) = %v, live %d", err, m.Len())
	}
}

// Inspect the endpoint after synctest.Wait or a signal from its pump.
type recordHalfConn struct {
	source       io.Reader
	write        func([]byte) (int, error)
	onClose      func()
	buf          bytes.Buffer
	closed       chan struct{}
	fins, closes int
	readCalled   bool
}

func newRecordHalfConn() *recordHalfConn { return &recordHalfConn{closed: make(chan struct{})} }
func (c *recordHalfConn) Read(p []byte) (int, error) {
	c.readCalled = true
	if c.source != nil {
		return c.source.Read(p)
	}
	<-c.closed
	return 0, io.EOF
}
func (c *recordHalfConn) Write(p []byte) (int, error) {
	if c.write != nil {
		return c.write(p)
	}
	return c.buf.Write(p)
}
func (c *recordHalfConn) CloseWrite() error { c.fins++; return nil }
func (c *recordHalfConn) Close() error {
	c.closes++
	if c.closes == 1 {
		if c.onClose != nil {
			c.onClose()
		}
		close(c.closed)
	}
	return nil
}

func TestImmediateCreditRetiresEarlierTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		credits := make(chan int, 4)
		m, s := openTestStream(t, func(e string, p any) error {
			if e == EventAck {
				credits <- p.(dataMsg).N
			}
			return nil
		})
		defer m.CloseAll()
		c := newRecordHalfConn()
		step := make(chan struct{})
		defer close(step)
		c.write = func(b []byte) (int, error) { <-step; return len(b), nil }
		queuePair := func() {
			for range 2 {
				inject(m, EventData, dataMsg{ID: s.id, Data: []byte("x")})
			}
		}
		deliver := func() { step <- struct{}{}; synctest.Wait() }
		queuePair()
		m.Start(s.id, c)
		deliver()
		elapse(creditDelay / 2)
		deliver()
		s.mu.Lock()
		stopped := s.creditTimer != nil && !s.creditTimer.Stop()
		s.mu.Unlock()
		if len(credits) != 1 || <-credits != 2 || !stopped {
			t.Fatal("draining the queue must send both bytes and stop the pending timer")
		}
		queuePair()
		deliver()
		elapse(creditDelay / 2)
		s.flushCredit() // an already-fired callback acquiring mu at the old deadline
		if len(credits) != 0 {
			t.Fatalf("early credit at the old deadline: %d", <-credits)
		}
		elapse(creditDelay / 2)
		if len(credits) != 1 || <-credits != 1 {
			t.Fatal("expected one byte of credit at the new deadline")
		}
		deliver()
	})
}

func TestPeerEndCreditsOnlyWhileReverseDirectionIsOpen(t *testing.T) {
	for _, end := range []string{EventEOF, EventClose} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				credit := 0
				m, s := openTestStream(t, func(e string, p any) error {
					if e == EventAck {
						credit += p.(dataMsg).N
					}
					return nil
				})
				defer m.CloseAll()
				c := newRecordHalfConn()
				step := make(chan struct{})
				c.write = func(b []byte) (int, error) { <-step; return c.buf.Write(b) }
				for _, b := range []string{"a", "b"} {
					inject(m, EventData, dataMsg{ID: s.id, Data: []byte(b)})
				}
				m.StartHalfClose(s.id, c, false)
				step <- struct{}{}
				synctest.Wait()
				inject(m, end, dataMsg{ID: s.id})
				elapse(creditDelay)
				want := 0
				if end == EventEOF {
					want = 1
				}
				if credit != want {
					t.Errorf("credited %d for the first delivered byte, want %d", credit, want)
				}
				close(step)
				synctest.Wait()
				if credit != 2*want || s.credit != 0 || c.buf.String() != "ab" || m.Len() != want {
					t.Fatalf("drained %q, credited %d, pending %d, live %d", c.buf.Bytes(), credit, s.credit, m.Len())
				}
			})
		})
	}
}

func TestStreamCloseFollowsAdmittedCredit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, shutdown := range []bool{false, true} {
			started, release := make(chan struct{}), make(chan struct{})
			events := make(chan string, 3)
			var m *Mux
			var s *stream
			m, s = openTestStream(t, func(e string, _ any) error {
				if e == EventAck {
					close(started)
					<-release
				} else if e == EventClose && m.Open(s.id) == nil {
					t.Error("reused the ID inside its close callback")
				}
				events <- e
				return nil
			})
			inject(m, EventData, dataMsg{ID: s.id, Data: []byte("x")})
			c := newRecordHalfConn()
			c.onClose = func() {
				if m.Len() != 0 || m.Open("other") != nil || m.Open(s.id) == nil {
					t.Error("closing the socket must free capacity and fence its own ID")
				}
			}
			m.Start(s.id, c)
			<-started
			m.Abort(s.id, nil)
			if err := m.Open(s.id); err == nil {
				t.Error("reused the stream ID while its close was pending")
			}
			if shutdown {
				m.CloseAll()
			}
			close(release)
			synctest.Wait()
			if <-events != EventAck {
				t.Fatal("close preceded its admitted ACK")
			}
			if shutdown {
				if len(events) != 0 {
					t.Fatal("old mux sent a close after shutdown")
				}
			} else {
				if len(events) != 1 || <-events != EventClose {
					t.Fatal("missing close after the ACK")
				}
				requireNoError(t, m.Open(s.id))
			}
			m.CloseAll()
		}
	})
}

func TestEventDataAfterEOFBeforeStartHalfCloseIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _ := openTestStream(t, func(string, any) error { return nil })
		defer m.CloseAll()
		inject(m, EventData, dataMsg{ID: "s1", Data: []byte("before")})
		inject(m, EventEOF, dataMsg{ID: "s1"})
		inject(m, EventData, dataMsg{ID: "s1", Data: []byte("after")})
		c := newRecordHalfConn()
		m.StartHalfClose("s1", c, false)
		synctest.Wait()
		if c.fins != 1 || c.buf.String() != "before" {
			t.Fatalf("%q followed by %d FINs", c.buf.Bytes(), c.fins)
		}
	})
}

func TestEventAbortCloseDropsQueuedBytesAndRejectsStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, s := openTestStream(t, nil)
		inject(m, EventData, dataMsg{ID: "s1", Data: []byte("stale")})
		inject(m, EventClose, dataMsg{ID: "s1", Abort: true})
		s.mu.Lock()
		if !s.aborted || s.queued != 0 || s.queue.count != 0 || s.queue.slots != nil {
			t.Errorf("abort returned with %d queued bytes and %d slots", s.queued, len(s.queue.slots))
		}
		s.mu.Unlock()
		c := newRecordHalfConn()
		m.Start("s1", c)
		synctest.Wait()
		if c.closes != 1 || c.readCalled || c.buf.Len() != 0 {
			t.Fatalf("closes %d, read %v, wrote %q", c.closes, c.readCalled, c.buf.Bytes())
		}
	})
}
