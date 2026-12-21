package node

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/testhome"
)

// The relay pipes both ways to whatever listens on the attach socket, and says "not relayed" when nothing does.
func TestRelay(t *testing.T) {
	home := shortHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if ok, _ := Relay(ctx, strings.NewReader(""), io.Discard); ok {
		t.Fatal("relayed with no resident node listening")
	}

	mkdir(t, personaDir(home))
	ln, err := net.Listen("unix", AttachSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { // a resident node that answers each line with "re: <line>"
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			_, _ = c.Write([]byte("re: " + sc.Text() + "\n"))
		}
	}()

	var out strings.Builder
	ok, err := Relay(ctx, strings.NewReader("one\ntwo\n"), &out)
	if !ok {
		t.Fatal("not relayed with a resident node listening")
	}
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if got := out.String(); got != "re: one\nre: two\n" {
		t.Fatalf("got %q", got)
	}
}

// A second resident node refuses to start while one is listening: it would steal relays from the first.
func TestAttachIsSingle(t *testing.T) {
	home := shortHome(t)
	mkdir(t, personaDir(home))
	ln, err := net.Listen("unix", AttachSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = attachTestResident(ctx, func() (*Node, error) { t.Fatal("served a connection"); return nil, nil }, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "already listening") {
		t.Fatalf("want 'already listening', got %v", err)
	}
}

// While another resident node holds the run lock, a second one refuses to start even when nobody answers on the
// socket (the first has not started accepting yet), and leaves the first one's socket in place. Once the lock is
// given back, the socket is stale and a new resident node takes over.
func TestAttachRefusesWhileLocked(t *testing.T) {
	home := shortHome(t)
	mkdir(t, personaDir(home))
	release, err := link.LockFile(AttachSocketPath()+".run", false)
	if err != nil {
		t.Fatal(err)
	}
	// The first node's socket, refusing connections: a listener closed without removing its path.
	ln, err := net.Listen("unix", AttachSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	before, err := os.Stat(AttachSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = attachTestResident(ctx, func() (*Node, error) { t.Error("served a connection"); return nil, io.EOF }, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("want 'already running', got %v", err)
	}
	if after, err := os.Stat(AttachSocketPath()); err != nil || !os.SameFile(before, after) {
		t.Fatalf("the first node's socket was removed or replaced (%v)", err)
	}

	release()
	ctx2, cancel2 := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- attachTestResident(ctx2, func() (*Node, error) { return nil, io.EOF }, nil, nil) }()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("unix", AttachSocketPath()); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			cancel2()
			t.Fatal("no resident node started once the lock was free")
		}
	}
	cancel2()
	if err := <-done; err != nil {
		t.Fatalf("Attach: %v", err)
	}
}

// A stale socket file (the last resident node died without cleaning up) doesn't stop a new one.
func TestAttachReplacesStaleSocket(t *testing.T) {
	home := shortHome(t)
	mkdir(t, personaDir(home))
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: AttachSocketPath(), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	_ = stale.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- attachTestResident(ctx, func() (*Node, error) { return nil, io.EOF }, nil, nil) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if c, err := net.Dial("unix", AttachSocketPath()); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("resident node did not start listening")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Attach: %v", err)
	}
}

// A resident node set up for tailcat serves the hub's connections from there too, alongside relays over ssh.
func TestAttachServesExtraConnections(t *testing.T) {
	home := shortHome(t)
	mkdir(t, personaDir(home))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan struct{}, 4)
	extra := make(chan net.Conn)
	done := make(chan error, 1)
	go func() {
		done <- attachTestResident(ctx, func() (*Node, error) { served <- struct{}{}; return nil, io.EOF }, extra, nil)
	}()
	wait := func(what string) {
		t.Helper()
		select {
		case <-served:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s was not served", what)
		}
	}
	a, b := net.Pipe()
	defer a.Close()
	extra <- b
	go func() { _, _ = a.Write([]byte("{}\n")) }() // a connection is served once its first line came (attach_resume.go)
	wait("a tailcat connection")
	deadline := time.Now().Add(3 * time.Second)
	for {
		if c, err := net.Dial("unix", AttachSocketPath()); err == nil {
			defer c.Close()
			_, _ = c.Write([]byte("{}\n"))
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("resident node did not start listening")
		}
		time.Sleep(50 * time.Millisecond)
	}
	wait("a relayed connection")
	close(extra) // tailcat gone: relays go on
	c, err := net.Dial("unix", AttachSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("{}\n"))
	wait("a relay after tailcat stopped")
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Attach: %v", err)
	}
}

// shortHome sets HOME to a short temp dir: a unix socket path is limited to 104 bytes on macOS, and t.TempDir() under
// /var/folders makes ~/.persona/node-attach.sock longer than that. Windows has no /tmp; its temp directory is short.
func shortHome(t *testing.T) string { return testhome.ShortHome(t) }

func clearPersonaHome(t *testing.T) { testhome.ClearPersonaHome(t) }

func TestAttachSocketPathIsolateFromPersonaHome(t *testing.T) {
	current, legacy := compat.EnvNames("PERSONA_HOME")
	for _, envVar := range []string{current, legacy} {
		t.Run(envVar, func(t *testing.T) {
			t.Setenv(envVar, "/some/real/persona/dir")
			home := shortHome(t)
			sock := AttachSocketPath()
			if !strings.HasPrefix(sock, home) {
				t.Fatalf("%s set: AttachSocketPath() = %q, want path under %q", envVar, sock, home)
			}
		})
	}
}

func attachTestResident(ctx context.Context, newNode func() (*Node, error), extra <-chan net.Conn, rh *RuntimeHost) error {
	config := DefaultLocalConfig()
	if rh == nil {
		rh = NewRuntimeHost("test", config.DataDir, config.RuntimePath)
	} else {
		config.RuntimePath = rh.path
	}
	t, err := OpenResidentTransport(ctx, config)
	if err != nil {
		return err
	}
	defer t.Close()
	return AttachWithTransport(ctx, newNode, extra, rh, t)
}
