//go:build unix

package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/osproc"
)

type socketExecProcess struct {
	t      *testing.T
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
	stderr *syncLogBuffer
}

func startSocketExec(t *testing.T, version string) *socketExecProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestSocketExecChild$")
	cmd.Env = append(os.Environ(), "PERSONA_TEST_SOCKET_EXEC="+version)
	stderr := &syncLogBuffer{}
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	p := &socketExecProcess{t: t, cmd: cmd, input: input, output: bufio.NewScanner(output), stderr: stderr}
	t.Cleanup(func() {
		cancel()
		if p.cmd != nil {
			_ = cmd.Wait()
		}
	})
	p.ready(version)
	return p
}

func (p *socketExecProcess) ready(version string) {
	p.t.Helper()
	p.expect(fmt.Sprintf("ready %s %d", version, p.cmd.Process.Pid))
	release, err := link.LockFile(AttachSocketPath()+".run", false)
	if err == nil {
		release()
	}
	if !errors.Is(err, link.ErrLocked) {
		p.t.Fatalf("the resident did not retain its run lock: %v", err)
	}
}

func (p *socketExecProcess) send(command string) {
	p.t.Helper()
	if _, err := fmt.Fprintln(p.input, command); err != nil {
		p.t.Fatal(err)
	}
}

func (p *socketExecProcess) expect(want string) {
	p.t.Helper()
	if !p.output.Scan() || p.output.Text() != want {
		p.t.Fatalf("child output %q (%v), want %q", p.output.Text(), p.output.Err(), want)
	}
}

func (p *socketExecProcess) finish() {
	p.t.Helper()
	p.send("quit")
	// Drain the test harness's final output before Wait closes the pipe.
	for p.output.Scan() {
	}
	if err := p.cmd.Wait(); err != nil {
		p.t.Fatal(err)
	}
	p.cmd = nil
}

func queueSocketClient(t *testing.T, path string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	return c
}

const (
	queuedAttach = "attach client"
	queuedPing   = `{"kind":"ping"}`
	queuedMCP    = `{"kind":"mcp.tools","session_id":"77656272-6576-0000-0000-000000000000"}`
	queuedHello  = `{"id":"pending","method":"runtime.hello","params":{"runtime":"antigravity","instance":"queued"}}`
)

func socketExecReply(t *testing.T, c net.Conn, request string) map[string]any {
	t.Helper()
	defer c.Close()
	if _, err := fmt.Fprintln(c, request); err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := json.NewDecoder(c).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func (p *socketExecProcess) serveAttach(c net.Conn, version string) {
	p.t.Helper()
	defer c.Close()
	if _, err := fmt.Fprintln(c, queuedAttach); err != nil {
		p.t.Fatal(err)
	}
	p.send("serve attach 1")
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != version+"\n" {
		p.t.Fatalf("attach replied %q, %v", line, err)
	}
	p.expect("served")
}

func (p *socketExecProcess) serveRuntime(c net.Conn, version string) {
	p.t.Helper()
	p.send("serve runtime 1")
	reply := socketExecReply(p.t, c, queuedHello)
	result, _ := reply["result"].(map[string]any)
	if reply["id"] != "pending" || result["node_version"] != version {
		p.t.Fatalf("runtime received %v from the wrong image", reply)
	}
	p.expect("served")
}

func (p *socketExecProcess) serveHook(hook, mcp net.Conn, version string) {
	p.t.Helper()
	p.send("serve hook 2")
	if reply := socketExecReply(p.t, hook, queuedPing); reply["version"] != version || reply["ok"] != true {
		p.t.Fatalf("hook received %v from the wrong image", reply)
	}
	if reply := socketExecReply(p.t, mcp, queuedMCP); reply["tools"] == nil {
		p.t.Fatalf("MCP connection did not get a tools reply: %v", reply)
	}
	p.expect("served")
}

func replaceExecSlot(t *testing.T, path string) os.FileInfo {
	t.Helper()
	if err := os.Rename(path, path+".detached"); err != nil {
		t.Fatal(err)
	}
	_ = fixtureSocket(t, path).Close()
	holdSocketEntry(t, path)
	return socketFile(t, path)
}

func TestSocketExecKeepsHealthyBacklogs(t *testing.T) {
	shortHome(t)
	p := startSocketExec(t, "first")
	hookPath, runtimePath := nodeclient.SocketPath(), RuntimeSocketPath()
	attachInode, runtimeInode := socketFile(t, AttachSocketPath()), socketFile(t, runtimePath)

	staleHook := replaceExecSlot(t, hookPath)
	p.send("prepare identity")
	p.expect("prepared false true") // changed before PrepareExec
	runtimeClient := queueSocketClient(t, runtimePath)
	attachClient := queueSocketClient(t, AttachSocketPath())
	p.send("exec second")
	p.ready("second")
	if !os.SameFile(runtimeInode, socketFile(t, runtimePath)) || os.SameFile(staleHook, socketFile(t, hookPath)) {
		t.Fatal("first exec failed to keep runtime and recover hook")
	}
	p.serveRuntime(runtimeClient, "second")
	p.serveAttach(attachClient, "second")

	hookInode := socketFile(t, hookPath)
	p.send("prepare identity")
	p.expect("prepared true true")
	staleRuntime := replaceExecSlot(t, runtimePath) // changed after PrepareExec
	hookClient, mcpClient := queueSocketClient(t, hookPath), queueSocketClient(t, hookPath)
	attachClient = queueSocketClient(t, AttachSocketPath())
	p.send("exec third")
	p.ready("third")
	if !os.SameFile(hookInode, socketFile(t, hookPath)) || os.SameFile(staleRuntime, socketFile(t, runtimePath)) ||
		!os.SameFile(attachInode, socketFile(t, AttachSocketPath())) {
		t.Fatal("second exec failed to keep hook and attach and recover runtime")
	}
	p.serveHook(hookClient, mcpClient, "third")
	p.serveAttach(attachClient, "third")
	p.finish()
}

func TestSocketExecMixedVersions(t *testing.T) {
	shortHome(t)
	p := startSocketExec(t, "legacy")
	hookPath, runtimePath := nodeclient.SocketPath(), RuntimeSocketPath()
	oldHook, oldRuntime := socketFile(t, hookPath), socketFile(t, runtimePath)
	holdSocketEntry(t, hookPath)
	holdSocketEntry(t, runtimePath)
	p.send("prepare legacy")
	p.expect("prepared true true")
	oldQueue := queueSocketClient(t, runtimePath)
	p.send("exec current")
	p.ready("current")
	if os.SameFile(oldHook, socketFile(t, hookPath)) || os.SameFile(oldRuntime, socketFile(t, runtimePath)) {
		t.Fatal("new image adopted bare descriptors instead of rebuilding")
	}
	if _, err := oldQueue.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Fatalf("client queued on the unverifiable slot did not get disconnected: %v", err)
	}

	// Roll back to the legacy-format image. The new sender must check the
	// paths but encode bare descriptors that the older receiver accepts.
	hookInode, runtimeInode := socketFile(t, hookPath), socketFile(t, runtimePath)
	p.send("prepare legacy")
	p.expect("prepared true true")
	hookClient, mcpClient := queueSocketClient(t, hookPath), queueSocketClient(t, hookPath)
	runtimeClient := queueSocketClient(t, runtimePath)
	p.send("exec legacy")
	p.ready("legacy")
	if !os.SameFile(hookInode, socketFile(t, hookPath)) || !os.SameFile(runtimeInode, socketFile(t, runtimePath)) {
		t.Fatal("legacy receiver lost its queued listeners on rollback")
	}
	p.serveHook(hookClient, mcpClient, "legacy")
	p.serveRuntime(runtimeClient, "legacy")
	p.finish()
}

// TestSocketExecRepairsReplacedAttachSocket verifies that replacing node-attach.sock with a dead
// socket either before PrepareExec or between PrepareExec and Exec does not hand a detached
// descriptor into the replacement image: PrepareExec and Exec rebind node-attach.sock so the new
// image accepts clients on the live path.
func TestSocketExecRepairsReplacedAttachSocket(t *testing.T) {
	shortHome(t)
	p := startSocketExec(t, "first")
	attachPath := AttachSocketPath()

	// Replaced before PrepareExec: PrepareExec repairs node-attach.sock before duping it.
	repairLine := fmt.Sprintf("socket %s replaced by one nothing answers on, re-creating", attachPath)
	staleBefore := replaceWithDeadSocket(t, attachPath)
	p.send("prepare identity")
	p.expect("prepared true true")
	if os.SameFile(staleBefore, socketFile(t, attachPath)) {
		t.Fatal("PrepareExec did not repair dead node-attach.sock")
	}
	waitFor(t, "PrepareExec attach repair log", func() bool { return p.stderr.count(repairLine) >= 1 })
	attachClient := queueSocketClient(t, attachPath)
	p.send("exec second")
	p.ready("second")
	p.serveAttach(attachClient, "second")

	// Replaced between PrepareExec and Exec: Exec repairs node-attach.sock and hands over the
	// refreshed binding instead of the stale duped descriptor.
	p.send("prepare identity")
	p.expect("prepared true true")
	staleBetween := replaceWithDeadSocket(t, attachPath)
	p.send("exec third")
	p.ready("third")
	if os.SameFile(staleBetween, socketFile(t, attachPath)) {
		t.Fatal("Exec did not repair dead node-attach.sock replaced after PrepareExec")
	}
	afterClient := queueSocketClient(t, attachPath)
	p.serveAttach(afterClient, "third")
	p.finish()
	if got := p.stderr.count(repairLine); got != 2 {
		t.Fatalf("attach repair log count = %d, want 2 (once in PrepareExec, once in Exec)\nstderr:\n%s", got, p.stderr.String())
	}
}

// TestSocketExecChild is re-entered via syscall.Exec. It uses the production
// transport and request handlers while leaving acceptance under test control.
func TestSocketExecChild(t *testing.T) {
	version := os.Getenv("PERSONA_TEST_SOCKET_EXEC")
	if version == "" {
		return
	}
	osproc.SealInherited()
	var legacyTicket string
	if version == "legacy" {
		legacyTicket = os.Getenv(residentSocketsEnv)
		if err := os.Unsetenv(residentSocketsEnv); err != nil {
			t.Fatal(err)
		}
	}
	tr := openTestResident(t)
	if legacyTicket != "" {
		adoptLegacySocketFixture(t, tr, legacyTicket)
	}
	if os.Getenv(residentHandoverEnv) != "" || os.Getenv(residentSocketsEnv) != "" {
		t.Fatal("handover ticket would reach another child")
	}
	hook := takeSocket(t, tr.sockets, nodeclient.SocketPath())
	rt := takeSocket(t, tr.sockets, RuntimeSocketPath())
	rh := testRuntimeHost(t, version, "")
	rh.logger = log.New(io.Discard, "", 0)
	n := &Node{Version: version, logger: rh.logger, runtimes: rh.reg}
	fmt.Printf("ready %s %d\n", version, os.Getpid())

	var files *ResidentFiles
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		fields := strings.Fields(input.Text())
		switch fields[0] {
		case "prepare":
			check := nodeupdate.Check{SocketHandover: true, SocketHandoverIdentity: fields[1] == "identity"}
			var err error
			files, err = tr.PrepareExec(check)
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			fmt.Printf("prepared %t %t\n", files.sockets[0].file != nil, files.sockets[1].file != nil)
		case "exec":
			if err := os.Setenv("PERSONA_TEST_SOCKET_EXEC", fields[1]); err != nil {
				t.Fatal(err)
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			t.Fatalf("exec returned: %v", files.Exec(self, os.Args, os.Environ()))
		case "serve":
			count, err := strconv.Atoi(fields[2])
			if err != nil {
				t.Fatal(err)
			}
			switch fields[1] {
			case "hook":
				serveQueued(t, hook.ln, count, nil, func(c net.Conn) { n.serveHookConn(t.Context(), c, hook) })
			case "runtime":
				serveQueued(t, rt.ln, count, nil, func(c net.Conn) { rh.serve(t.Context(), c) })
			case "attach":
				serveQueued(t, tr.sockets.binding(tr.config.AttachPath).ln, count, isQueuedAttachClient, func(c net.Conn) {
					_, _ = fmt.Fprintln(c, version)
				})
			default:
				t.Fatalf("unexpected listener %s", fields[1])
			}
			fmt.Println("served")
		case "quit":
			return
		default:
			t.Fatalf("unexpected child command %v", fields)
		}
	}
	t.Fatalf("input ended before quit: %v", input.Err())
}

// The predecessor's optional ticket accepts only decimal descriptors. This
// fixture models that receiver while using the same attach ticket and real fds.
func adoptLegacySocketFixture(t *testing.T, tr *ResidentTransport, ticket string) {
	t.Helper()
	parts := strings.Split(ticket, ":")
	paths := tr.config.handedPaths()
	if len(parts) != 3 || parts[0] != strconv.Itoa(os.Getpid()) {
		t.Fatalf("invalid legacy ticket %q", ticket)
	}
	for i, field := range parts[1:] {
		fd, err := strconv.Atoi(field)
		if err != nil || fd <= 2 {
			t.Fatalf("legacy image expected a bare descriptor, received %q", field)
		}
		f := os.NewFile(uintptr(fd), "legacy-socket")
		ln, err := osproc.FileListener(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		ul := ln.(*osproc.UnixListener)
		ul.SetUnlinkOnClose(false)
		path := paths[i]
		tr.sockets.installLocked(&socketBinding{path: path, ln: ul, boundFileInfo: socketFile(t, path)})
	}
}

func isQueuedAttachClient(t *testing.T, c net.Conn) bool {
	t.Helper()
	line, err := bufio.NewReader(c).ReadString('\n')
	if line == "" && errors.Is(err, io.EOF) {
		return false // the receiver's attach probe closes without sending a line
	}
	if err != nil || line != queuedAttach+"\n" {
		_ = c.Close()
		t.Fatalf("attach client sent %q, %v", line, err)
	}
	return true
}

// Exactly these queued clients must be accepted, including those that had sent
// nothing before exec. Only the attach listener filters out a dial-only probe.
func serveQueued(t *testing.T, ln *osproc.UnixListener, count int, isClient func(*testing.T, net.Conn) bool, handle func(net.Conn)) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	_ = ln.SetDeadline(deadline)
	for {
		c, err := ln.Accept()
		if count == 0 && errors.Is(err, os.ErrDeadlineExceeded) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(deadline)
		if isClient != nil && !isClient(t, c) {
			_ = c.Close()
			continue
		}
		if count == 0 {
			_ = c.Close()
			t.Fatalf("unexpected extra accept on %s", ln.Addr())
		}
		handle(c)
		_ = c.Close()
		count--
		if count == 0 {
			_ = ln.SetDeadline(time.Now().Add(30 * time.Millisecond))
		}
	}
}
