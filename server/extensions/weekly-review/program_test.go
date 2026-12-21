package weeklyreview

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestRunStopsWithStdinOpen(test *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip("no SIGTERM")
	}
	if os.Getenv("PERSONA_WEEKLY_REVIEW_TEST_CHILD") == "1" {
		must(test, Run(test.Context(), "1.0.0"))
		return
	}
	dir, err := os.MkdirTemp("", "weekly-")
	must(test, err)
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "http.sock")
	ctx, cancel := context.WithTimeout(test.Context(), 8*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunStopsWithStdinOpen$")
	child.Env = append(os.Environ(), "PERSONA_WEEKLY_REVIEW_TEST_CHILD=1", "PERSONA_EXTENSION_SOCKET="+socket)
	child.Stderr = os.Stderr
	stdin, err := child.StdinPipe()
	must(test, err)
	defer stdin.Close()
	stdout, err := child.StdoutPipe()
	must(test, err)
	must(test, child.Start())
	_, err = io.WriteString(stdin, `{"id":"init","method":"initialize","params":{"protocol":1,"hub":{"timezone":"Invalid/Zone"}}}`+"\n")
	must(test, err)
	decoder := json.NewDecoder(stdout)
	for {
		var frame struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		must(test, decoder.Decode(&frame))
		if frame.ID == "init" {
			if len(frame.Result) == 0 {
				test.Fatal("initialization failed")
			}
			break
		}
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	must(test, err)
	conn.Close()
	must(test, child.Process.Signal(syscall.SIGTERM))
	must(test, child.Wait())
}

// wsaeaddrinuse is Winsock's WSAEADDRINUSE (10048). On Windows, Go's
// syscall.EADDRINUSE is a synthetic APPLICATION_ERROR constant, whereas
// AF_UNIX bind fails with Winsock's WSAEADDRINUSE.
const wsaeaddrinuse = syscall.Errno(10048)

func isAddrInUse(err error) bool {
	return isAddrInUseForOS(runtime.GOOS, err)
}

func isAddrInUseForOS(goos string, err error) bool {
	if goos == "windows" {
		return errors.Is(err, wsaeaddrinuse)
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

func TestIsAddrInUse(test *testing.T) {
	wrapBind := func(errno error) error {
		return &net.OpError{
			Op:  "listen",
			Net: "unix",
			Err: os.NewSyscallError("bind", errno),
		}
	}
	cases := []struct {
		name string
		goos string
		err  error
		want bool
	}{
		{name: "windows WSAEADDRINUSE", goos: "windows", err: wrapBind(wsaeaddrinuse), want: true},
		{name: "windows synthetic EADDRINUSE", goos: "windows", err: wrapBind(syscall.EADDRINUSE), want: false},
		{name: "windows other winsock errno", goos: "windows", err: wrapBind(syscall.Errno(10049)), want: false},
		{name: "windows permission", goos: "windows", err: wrapBind(os.ErrPermission), want: false},
		{name: "windows plain error", goos: "windows", err: errors.New("other bind error"), want: false},
		{name: "windows nil", goos: "windows", err: nil, want: false},
		{name: "linux EADDRINUSE", goos: "linux", err: wrapBind(syscall.EADDRINUSE), want: true},
		{name: "darwin EADDRINUSE", goos: "darwin", err: wrapBind(syscall.EADDRINUSE), want: true},
		{name: "linux WSAEADDRINUSE", goos: "linux", err: wrapBind(wsaeaddrinuse), want: false},
		{name: "linux EACCES", goos: "linux", err: wrapBind(syscall.EACCES), want: false},
		{name: "linux plain error", goos: "linux", err: errors.New("other bind error"), want: false},
		{name: "linux nil", goos: "linux", err: nil, want: false},
	}
	for _, tc := range cases {
		test.Run(tc.name, func(test *testing.T) {
			if got := isAddrInUseForOS(tc.goos, tc.err); got != tc.want {
				test.Fatalf("isAddrInUseForOS(%q, %v) = %v, want %v", tc.goos, tc.err, got, tc.want)
			}
		})
	}
}

func TestRunRefusesOccupiedSocket(test *testing.T) {
	dir, err := os.MkdirTemp("", "weekly-")
	must(test, err)
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "http.sock")
	listener, err := net.Listen("unix", socket)
	must(test, err)
	defer listener.Close()
	test.Setenv("PERSONA_EXTENSION_SOCKET", socket)
	if err := Run(test.Context(), ""); !isAddrInUse(err) {
		test.Fatalf("bind: %v", err)
	}
}
