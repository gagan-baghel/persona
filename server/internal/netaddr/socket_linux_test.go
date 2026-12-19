//go:build linux

package netaddr

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRouteSocketCloseUnblocksReceive(t *testing.T) {
	socket, err := openRouteSocket(0)
	requireNoError(t, err)
	defer socket.file.Close()
	done := make(chan error, 1)
	go func() { _, err := socket.receive(make([]byte, 4096)); done <- err }()
	socket.file.Close()
	select {
	case err := <-done:
		requiref(t, err != nil, "receive succeeded after close")
	case <-time.After(time.Second):
		t.Fatal("close did not unblock receive")
	}
}

func TestRouteSocketTruncatedDump(t *testing.T) {
	socket, err := openRouteSocket(0)
	requireNoError(t, err)
	defer socket.file.Close()
	requireNoError(t, socket.file.SetDeadline(time.Now().Add(3*time.Second)))
	request := make([]byte, 24)
	binary.NativeEndian.PutUint32(request[:4], 24)
	binary.NativeEndian.PutUint16(request[4:6], 22) // RTM_GETADDR.
	binary.NativeEndian.PutUint16(request[6:8], 0x301)
	binary.NativeEndian.PutUint32(request[8:12], 1)
	requireNoError(t, socket.send(request))
	if _, err := socket.receive(make([]byte, 1)); err != errDumpInterrupted {
		t.Fatalf("truncated datagram: %v", err)
	}
}

// A one-byte receive buffer forces a fresh dump at the retry size.
func TestListRetriesATruncatedDumpWithALargerBuffer(t *testing.T) {
	if _, err := listLinux(1); !errors.Is(err, errDumpInterrupted) {
		t.Fatalf("a 1-byte buffer: %v, want an interrupted dump", err)
	}
	got, err := retryDump(1, retryReceiveBuffer, nil, listLinux)
	requiref(t, err == nil, "retry after a truncated dump: %v", err)
	want, err := List()
	requireNoError(t, err)
	requiref(t, slices.EqualFunc(got, want, func(a, b Addr) bool { return compareIdentity(a, b) == 0 }), "after a truncated dump: %v, want %v", got, want)
}

func TestNativeWatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events := watchEvents(ctx)
	cancel()
	requiref(t, events != nil, "native subscription unavailable")
	awaitClose(t, events, time.Second)
}
