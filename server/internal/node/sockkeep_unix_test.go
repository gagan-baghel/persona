//go:build unix

package node

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/nodeupdate"
)

func takeSocket(t *testing.T, owner *socketOwner, path string) *socketBinding {
	t.Helper()
	if err := owner.check(t.Context(), path, path == nodeclient.SocketPath(), 0); err != nil {
		t.Fatal(err)
	}
	return owner.binding(path)
}

func openTestResident(t *testing.T) *ResidentTransport {
	t.Helper()
	tr, err := OpenResidentTransport(t.Context(), DefaultLocalConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

func sendLine(t *testing.T, path, line string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v (refused while no owner accepts)", path, err)
	}
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	return c
}

func acceptLine(t *testing.T, ln net.Listener) string {
	t.Helper()
	type res struct {
		line string
		err  error
	}
	got := make(chan res, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- res{err: err}
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		l, err := bufio.NewReader(c).ReadString('\n')
		got <- res{l, err}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("accept: %v", r.err)
		}
		return r.line
	case <-time.After(5 * time.Second):
		t.Fatal("nothing accepted")
		return ""
	}
}

func waitAccepting(t *testing.T, binding *socketBinding) {
	t.Helper()
	waitFor(t, "the owner accepting", func() bool {
		if binding.accept.TryLock() {
			binding.accept.Unlock()
			return false
		}
		return true
	})
}

// dupForExec duplicates f's descriptor as exec would hand it on (the old os.File must not own the new number).
func dupForExec(t *testing.T, f *os.File) int {
	t.Helper()
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

// An image that cannot take the sockets (socket_handover not reported) is handed none: its ticket is the old one.
func TestSocketsAreNotHandedToAnImageWithoutSupport(t *testing.T) {
	shortHome(t)
	transport, err := OpenResidentTransport(t.Context(), DefaultLocalConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	ln := takeSocket(t, transport.sockets, nodeclient.SocketPath())
	defer ln.Close()
	files, err := transport.PrepareExec(nodeupdate.Check{})
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	if files.sockets[0].file != nil || files.sockets[1].file != nil {
		t.Fatal("sockets prepared for an image that cannot take them")
	}
	for _, e := range files.handoverEnv(nil, [4]int{int(files.listener.Fd()), int(files.lock.Fd())}) {
		if _, ok := strings.CutPrefix(e, residentSocketsEnv+"="); ok {
			t.Fatalf("socket ticket for an older image: %s", e)
		}
	}
}

// An older image's ticket (listener and lock only) still starts a new image, which binds its sockets anew; a socket
// ticket that does not check out (another process's, malformed) is dropped without stopping the start.
func TestHandoverWithoutOrWithABadSocketTicketStillStarts(t *testing.T) {
	for name, sockets := range map[string]string{
		"older image": "",
		"other pid":   fmt.Sprintf("%d:7:8", os.Getpid()+1),
		"malformed":   "x:y",
		"low fds":     fmt.Sprintf("%d:1:2", os.Getpid()),
	} {
		t.Run(name, func(t *testing.T) {
			shortHome(t)
			transport, err := OpenResidentTransport(t.Context(), DefaultLocalConfig())
			if err != nil {
				t.Fatal(err)
			}
			files, err := transport.PrepareExec(nodeupdate.Check{SocketHandover: true, SocketHandoverIdentity: true})
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			defer transport.Close()
			transport.sockets.binding(transport.config.AttachPath).Close()
			t.Setenv(residentHandoverEnv, fmt.Sprintf("%d:%d:%d", os.Getpid(), dupForExec(t, files.listener), dupForExec(t, files.lock)))
			if sockets != "" {
				t.Setenv(residentSocketsEnv, sockets)
			}
			next, err := OpenResidentTransport(t.Context(), DefaultLocalConfig())
			if err != nil {
				t.Fatalf("start refused: %v", err)
			}
			defer next.Close()
			if next.sockets.binding(next.config.HookPath) != nil || next.sockets.binding(next.config.RuntimePath) != nil {
				t.Fatal("a socket was adopted from a bad ticket")
			}
			if os.Getenv(residentSocketsEnv) != "" {
				t.Fatal("the socket ticket would reach later children")
			}
		})
	}
}

// A failed exec restores the existing accept loop and reseals the descriptors.
func TestFailedExecResumesTheOwnedAcceptLoop(t *testing.T) {
	shortHome(t)
	tr := openTestResident(t)
	path := tr.config.HookPath
	binding := takeSocket(t, tr.sockets, path)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr.sockets.serve(ctx, path, t.Logf, nil, func(c net.Conn, _ *socketBinding) {
			defer c.Close()
			_, _ = fmt.Fprintln(c, "accepted")
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	waitAccepting(t, binding)

	files, err := tr.PrepareExec(nodeupdate.Check{SocketHandover: true, SocketHandoverIdentity: true})
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	if err := files.Exec(filepath.Join(t.TempDir(), "missing"), []string{"missing"}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exec of a missing file: %v", err)
	}
	rc, err := files.sockets[0].file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	var flagErr error
	if err := rc.Control(func(fd uintptr) {
		flags, flagErr = unix.FcntlInt(fd, unix.F_GETFD, 0)
	}); err != nil || flagErr != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("exec failure did not reseal listener: flags=%x %v %v", flags, err, flagErr)
	}
	client := queueSocketClient(t, path)
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	if got, err := bufio.NewReader(client).ReadString('\n'); err != nil || got != "accepted\n" {
		t.Fatalf("original accept loop after failed exec: %q, %v", got, err)
	}
	if !binding.matchesPath() {
		t.Fatal("the failed exec replaced the socket")
	}
}

func TestReceiverRejectsOnlyTheChangedSocketBinding(t *testing.T) {
	shortHome(t)
	tr := openTestResident(t)
	hook := takeSocket(t, tr.sockets, nodeclient.SocketPath())
	runtime := takeSocket(t, tr.sockets, RuntimeSocketPath())
	files, err := tr.PrepareExec(nodeupdate.Check{SocketHandover: true, SocketHandoverIdentity: true})
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	if err := os.Rename(hook.path, hook.path+".detached"); err != nil {
		t.Fatal(err)
	}
	live := fixtureSocket(t, hook.path)
	current := socketFile(t, hook.path)
	runtimeClient := queueSocketClient(t, runtime.path)

	// Model a path change after the sender's final check. Only the receiver
	// can observe it. Feed the original socket identities through real fds.
	fds := [4]int{dupForExec(t, files.listener), dupForExec(t, files.lock),
		dupForExec(t, files.sockets[0].file), dupForExec(t, files.sockets[1].file)}
	for _, env := range files.handoverEnv(nil, fds) {
		name, value, _ := strings.Cut(env, "=")
		t.Setenv(name, value)
	}
	tr.Close()
	next := openTestResident(t)
	if next.sockets.binding(hook.path) != nil || next.sockets.binding(runtime.path) == nil {
		t.Fatal("the receiver did not isolate the changed slot")
	}
	if !os.SameFile(current, socketFile(t, hook.path)) {
		t.Fatal("the receiver changed the replacement path")
	}
	_ = live.SetDeadline(time.Now().Add(30 * time.Millisecond))
	if c, err := live.Accept(); !errors.Is(err, os.ErrDeadlineExceeded) {
		if c != nil {
			_ = c.Close()
		}
		t.Fatalf("receiver probed the live replacement: %v", err)
	}
	if _, err := io.WriteString(runtimeClient, "untouched\n"); err != nil {
		t.Fatal(err)
	}
	if got := acceptLine(t, takeSocket(t, next.sockets, runtime.path)); got != "untouched\n" {
		t.Fatalf("receiver altered the healthy slot's backlog: %q", got)
	}
}

func TestHandoverEnvStripsConfiguredExtraPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	resetExtraPathForTest(t)
	n, err := New("test")
	if err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("PATH")
	if _, err := request(t, n, "node.configure", map[string]any{"extra_path": []string{"/opt/tools/bin"}}); err != nil {
		t.Fatal(err)
	}
	env := (&ResidentFiles{}).handoverEnv(os.Environ(), [4]int{3, 4})
	if !slices.Contains(env, "PATH="+base) {
		t.Fatalf("handoverEnv kept extra_path in PATH: %q", env)
	}
	if custom := (&ResidentFiles{}).handoverEnv([]string{"PATH=/custom/bin:/usr/bin"}, [4]int{3, 4}); !slices.Contains(custom, "PATH=/custom/bin:/usr/bin") {
		t.Fatalf("handoverEnv altered external PATH: %q", custom)
	}
}
