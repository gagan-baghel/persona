package screenlink

import (
	"bytes"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// When nextUDPLocked drops a full video backlog because ch.sent is off a message boundary,
// dropBacklogLocked must broadcast s.cond so readLocal wakes immediately to read the
// replacement keyframe from the helper instead of staying parked on the old full window.
func TestNextUDPDropBacklogWakesReadLocalWhenWindowFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, helper := net.Pipe()
		flowTr := &transport{flow: &udpFlow{}, acks: map[byte]uint64{}}
		ch := &channel{
			id:     FirstVideo,
			local:  local,
			active: flowTr,
			window: 1024,
		}
		s := &Session{
			video: FirstVideo,
			chans: map[byte]*channel{FirstVideo: ch},
			now:   time.Now,
			logf:  func(string, ...any) {},
		}
		s.cond = sync.NewCond(&s.mu)

		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			s.readLocal(ch)
		}()
		defer func() {
			s.mu.Lock()
			ch.finished = true
			s.cond.Broadcast()
			s.mu.Unlock()
			_ = local.Close()
			_ = helper.Close()
			<-readDone
		}()

		// Fill the buffer past ch.window so readLocal parks on s.cond.Wait().
		first := videoFrameMsg(1, true, 2000)
		if _, err := helper.Write(first); err != nil {
			t.Fatalf("write initial frame: %v", err)
		}
		synctest.Wait()

		// A mid-message udpAck shifts ch.base and ch.sent off a message boundary while
		// leaving len(ch.buf) >= ch.window so readLocal stays parked.
		s.udpMessage(flowTr, flowTr.flow, udpAck, chanOffset(FirstVideo, 500))
		synctest.Wait()

		// Read the injected keyframe request asynchronously so inject does not block on net.Pipe.
		reqRead := make(chan []byte, 1)
		go func() {
			buf := make([]byte, len(keyframeRequest))
			if _, err := io.ReadFull(helper, buf); err == nil {
				reqRead <- buf
			}
		}()

		s.mu.Lock()
		job, ok := s.nextUDPLocked(flowTr)
		s.mu.Unlock()
		if !ok || len(job.ctl) == 0 || job.ctl[0] != udpReset {
			t.Fatalf("nextUDPLocked = (%+v, %v), want udpReset job", job, ok)
		}

		synctest.Wait()
		select {
		case got := <-reqRead:
			if !bytes.Equal(got, keyframeRequest) {
				t.Fatalf("injected request = %x, want %x", got, keyframeRequest)
			}
		default:
			t.Fatal("dropBacklogLocked did not inject a keyframe request")
		}

		// Helper answers with a replacement keyframe; readLocal must be awake to read it.
		key := videoFrameMsg(2, true, 512)
		keyWritten := make(chan error, 1)
		keyWriteDone := make(chan struct{})
		go func() {
			defer close(keyWriteDone)
			_, err := helper.Write(key)
			keyWritten <- err
		}()
		defer func() {
			_ = helper.Close()
			<-keyWriteDone
		}()

		synctest.Wait()
		select {
		case err := <-keyWritten:
			if err != nil {
				t.Fatalf("write replacement keyframe: %v", err)
			}
		default:
			t.Fatal("readLocal stayed blocked on s.cond.Wait() after dropBacklogLocked emptied ch.buf")
		}

		s.mu.Lock()
		gotBuf := append([]byte(nil), ch.buf...)
		keyWait := ch.keyWait
		s.mu.Unlock()
		if keyWait || !bytes.Equal(gotBuf, key) {
			t.Fatalf("after replacement keyframe: keyWait=%v bufLen=%d wantLen=%d", keyWait, len(gotBuf), len(key))
		}
	})
}
