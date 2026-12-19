package main

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

func serveMockRFB(t *testing.T, encCount int, earlyUpdate []byte, handle func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				if err := handshakeMockRFB(c, encCount, earlyUpdate); err != nil {
					return
				}
				handle(c)
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func handshakeMockRFB(c net.Conn, encCount int, earlyUpdate []byte) error {
	if _, err := c.Write([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	var ver [12]byte
	if _, err := io.ReadFull(c, ver[:]); err != nil {
		return err
	}
	if _, err := c.Write([]byte{1, 1}); err != nil { // 1 security type: None (1)
		return err
	}
	var sec [1]byte
	if _, err := io.ReadFull(c, sec[:]); err != nil {
		return err
	}
	if _, err := c.Write([]byte{0, 0, 0, 0}); err != nil { // SecurityResult OK
		return err
	}
	var initMsg [1]byte
	if _, err := io.ReadFull(c, initMsg[:]); err != nil {
		return err
	}
	var srvInit []byte
	srvInit = binary.BigEndian.AppendUint16(srvInit, 8)
	srvInit = binary.BigEndian.AppendUint16(srvInit, 8)
	srvInit = append(srvInit, pf32.wire()...)
	srvInit = binary.BigEndian.AppendUint32(srvInit, 0)
	srvInit = append(srvInit, earlyUpdate...)
	if _, err := c.Write(srvInit); err != nil {
		return err
	}
	// Read SetPixelFormat (20 bytes) and SetEncodings (4 + 4*encCount bytes).
	setup := make([]byte, 20+4+4*encCount)
	_, err := io.ReadFull(c, setup)
	return err
}

func raw1x1Update() []byte {
	var msg []byte
	msg = append(msg, 0, 0, 0, 1) // FramebufferUpdate, 1 rectangle
	msg = append(msg, rectHeader(0, 0, 1, 1, encRaw)...)
	msg = append(msg, 10, 20, 30, 0)
	return msg
}

func TestOpenCallbackRaceLayoutRaceAndConnLeak(t *testing.T) {
	t.Run("open closes connection on first-update failure", func(t *testing.T) {
		peerReadErr := make(chan error, 1)
		addr := serveMockRFB(t, 1, nil, func(c net.Conn) {
			// Read the initial FramebufferUpdateRequest (10 bytes), then send an invalid message type
			// so client.Run exits immediately while the server keeps the TCP connection open.
			var req [10]byte
			if _, err := io.ReadFull(c, req[:]); err != nil {
				peerReadErr <- err
				return
			}
			if _, err := c.Write([]byte{99}); err != nil {
				peerReadErr <- err
				return
			}
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			var b [1]byte
			_, err := c.Read(b[:])
			peerReadErr <- err
		})

		p, err := open(context.Background(), target{Addr: addr}, credentials{}, pf32, []int32{encRaw}, "stopwait", nil)
		if err == nil {
			_ = p.Close()
			t.Fatal("open succeeded on unknown server message, want error")
		}
		err = <-peerReadErr
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("peer connection stayed open after open() error (leaked socket): %v", err)
		}
	})

	t.Run("open does not race on OnUpdate with early server updates", func(t *testing.T) {
		// Append an unsolicited update right after ServerInit so it is already buffered in
		// client.r when start(c, mode) launches c.Run(), racing directly with open()'s OnUpdate swap.
		addr := serveMockRFB(t, 1, raw1x1Update(), func(c net.Conn) {
			var buf [64]byte
			for {
				if _, err := c.Read(buf[:]); err != nil {
					return
				}
			}
		})

		for range 32 {
			p, err := open(context.Background(), target{Addr: addr}, credentials{}, pf32, []int32{encRaw}, "stopwait", nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			_ = p.Close()
		}
	})

	t.Run("probeConn markerNow does not race with setLayout", func(t *testing.T) {
		p := &probeConn{
			session: &session{
				client: &client{
					fb: image.NewRGBA(image.Rect(0, 0, 32, 32)),
				},
			},
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				p.setLayout(layout{View: image.Rect(0, 0, 16+i%16, 16+i%16), Scale: 1})
			}
		}()
		for range 200 {
			_ = p.markerNow()
		}
		wg.Wait()
	})
}
