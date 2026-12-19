//go:build unix

package hubedge

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
)

const edgeHelperEnv = "HUBEDGE_TEST_EXEC_CONTROL"

func helperVersion() string {
	if info, err := os.Lstat(os.Args[0]); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "v1"
	}
	return "v2"
}

func runEdgeHelper(control string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer cancel()
	version := helperVersion()
	if version == "v1" {
		_ = os.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid()))
	}
	files, _ := osproc.TakeListenerFiles()
	osproc.SealInherited()
	options := Options{
		Binary: os.Args[0], Version: version, Args: []string{"hub", "slot"},
		Control: control, RunDir: filepath.Dir(control), Logf: log.Printf,
		AdmitStart:    func(string) (bool, error) { return false, nil },
		AdmitSwitch:   func(Msg) error { return nil },
		RestoreUpdate: func(int64, error) (string, bool, error) { return "", false, nil },
		ExecEdge: func(path string, sockets []*os.File) error {
			if err := os.WriteFile(path+".paused", nil, 0600); err != nil {
				return err
			}
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for ctx.Err() == nil {
				if _, err := os.Stat(path + ".paused"); os.IsNotExist(err) {
					return osproc.ExecKeepingListeners(path, os.Args, os.Environ(), sockets, "")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-tick.C:
				}
			}
			return ctx.Err()
		},
	}
	for _, file := range files {
		listener, err := osproc.FileListener(file)
		_ = file.Close()
		if err != nil {
			return err
		}
		options.Listeners = append(options.Listeners, listener)
	}
	if version == "v1" {
		local, err := osproc.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		options.Listeners = append(options.Listeners, local)
		if err := os.WriteFile(control+".local", []byte(local.Addr().String()), 0600); err != nil {
			return err
		}
	} else {
		options.ClaimActivationRollback = func(int64, bool) error { return nil }
	}
	if len(options.Listeners) != 2 {
		return fmt.Errorf("%s: got %d listeners", version, len(options.Listeners))
	}
	return Run(ctx, options)
}

func TestEdgeSelfExecAfterConfirmation(t *testing.T) {
	dir := socketDir(t)
	program := filepath.Join(dir, "personad")
	self, err := os.Executable()
	requireNoError(t, err)
	requireNoError(t, os.Symlink(self, program))
	activated, err := net.Listen("tcp", "127.0.0.1:0")
	requireNoError(t, err)
	socket, err := activated.(*net.TCPListener).File()
	requireNoError(t, err)
	address := activated.Addr().String()
	control := filepath.Join(dir, "control.sock")
	cmd := exec.Command(program, "hub", "run")
	cmd.Env = []string{"HOME=" + dir, "LISTEN_FDS=1", edgeHelperEnv + "=" + control, "GORACE=atexit_sleep_ms=0"}
	cmd.ExtraFiles = []*os.File{socket}
	cmd.Stderr = os.Stderr
	requireNoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		kill := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		if err := cmd.Wait(); err != nil {
			t.Errorf("edge exit: %v", err)
		}
	})
	requireNoError(t, activated.Close())
	requireNoError(t, socket.Close())
	waitStatus(t, control, func(status Msg) bool {
		return status.Edge == "v1" && !status.EdgeReplaced && status.CutoverProto == 0
	}, "first edge")
	image, err := os.ReadFile(self)
	requireNoError(t, err)
	requireNoError(t, os.WriteFile(program+".next", image, 0755))
	requireNoError(t, os.Rename(program+".next", program))
	_, err = command(control, Msg{T: MsgSwitch, Kind: KindUpdate, Binary: program, Expect: 2}, 15*time.Second, nil)
	requireNoError(t, err)
	before, err := Status(control)
	requireNoError(t, err)
	if before.Version != "v2" || before.Edge != "v1" || !before.EdgeReplaced {
		t.Fatalf("expected new slot behind old edge: %+v", before)
	}
	getBody(t, "http://"+address+"/refresh?confirm=1")
	deadline := time.NewTimer(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer deadline.Stop()
	defer tick.Stop()
	for {
		if _, err := os.Stat(program + ".paused"); err == nil {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("edge did not reach exec")
		case <-tick.C:
		}
	}
	if _, err := os.Stat(control); !os.IsNotExist(err) {
		t.Fatalf("control socket still present during exec: %v", err)
	}
	local, err := os.ReadFile(control + ".local")
	requireNoError(t, err)
	var queued []net.Conn
	for _, port := range []string{address, string(local)} {
		conn, err := net.DialTimeout("tcp", port, 2*time.Second)
		requireNoError(t, err)
		defer conn.Close()
		requireNoError(t, conn.SetDeadline(time.Now().Add(15*time.Second)))
		_, err = fmt.Fprint(conn, "GET /pid HTTP/1.0\r\n\r\n")
		requireNoError(t, err)
		queued = append(queued, conn)
	}
	requireNoError(t, os.Remove(program+".paused"))
	after := waitStatus(t, control, func(status Msg) bool { return status.Edge == "v2" }, "replacement edge")
	if after.EdgeReplaced || after.CutoverProto != CutoverProto || after.PID == before.PID || after.Build != 2 {
		t.Fatalf("handoff: before=%+v after=%+v", before, after)
	}
	for _, conn := range queued {
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		requireNoError(t, err)
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		requireNoError(t, err)
		if want := fmt.Sprintf("v2 %d %d", cmd.Process.Pid, after.PID); string(body) != want {
			t.Fatalf("queued response = %q, want %q", body, want)
		}
	}
}
