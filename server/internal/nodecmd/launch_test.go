package nodecmd

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// silentNode listens on the node socket under home like a node that is stuck: it takes connections and reads the
// request but never answers. Each request line read is sent on the returned channel. The socket is where this
// platform's node listens and `personad launch` dials first, nodeclient.SocketPath(): <data dir>/node.sock, but
// <data dir>\run\sock\node.sock on Windows, where the top-level one is only an older node's fallback (#33176).
func silentNode(t *testing.T, home string) (sock string, requests <-chan string) {
	t.Helper()
	sock = nodeclient.SocketPath()
	if rel, err := filepath.Rel(home, sock); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("the node socket %s is not under the test home %s", sock, home)
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 4)
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
			go func() {
				if line, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					got <- line
				}
			}()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
		for _, c := range conns {
			c.Close()
		}
	})
	return sock, got
}

// shortHome is a temp home short enough for a unix socket path (macOS caps it near 104 bytes; t.TempDir is long).
func shortHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "pl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	current, legacy := compat.EnvNames("PERSONA_HOME")
	t.Setenv(current, "")
	t.Setenv(legacy, "")
	return home
}

// A node that takes the connection and never answers: launch gives up after LaunchNodeWait and says which socket
// did not answer and what to do, instead of waiting forever (#4548).
func TestLaunchGivesUpOnANodeThatDoesNotAnswer(t *testing.T) {
	home := shortHome(t)
	t.Setenv("HOME", home)
	t.Setenv("PERSONA_HOME", "")
	sock, requests := silentNode(t, home)
	defer func(w time.Duration) { LaunchNodeWait = w }(LaunchNodeWait)
	LaunchNodeWait = 200 * time.Millisecond

	stopped := false
	start := time.Now()
	err := runLaunch(func() { stopped = true }, "", "foo", nil)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("launch took %s with a %s limit", took, LaunchNodeWait)
	}
	if !stopped {
		t.Error("launch kept main's signal handling")
	}
	if err == nil {
		t.Fatal("launch succeeded against a node that never answered")
	}
	for _, want := range []string{"did not answer within 200ms", sock, "node doctor"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	select {
	case line := <-requests:
		if !strings.Contains(line, `"launcher.env"`) || !strings.Contains(line, `"foo"`) {
			t.Errorf("node got %q", line)
		}
	default:
		t.Error("the node never got the request")
	}
}

// No node at all is not a timeout: the error stays the node's own (nothing listens), not the "did not answer" one.
func TestLaunchWithoutANodeIsNotATimeout(t *testing.T) {
	home := shortHome(t)
	t.Setenv("HOME", home)
	t.Setenv("PERSONA_HOME", "")
	err := runLaunch(func() {}, "", "foo", nil)
	if err == nil || strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("err = %v", err)
	}
}

// `launch --ticket <t> <launcher>`, `launch --ticket <t> -- <claude or a script> …` and `launch --ticket <t> --shell --
// <function or alias> …` (node/secretenv.go); without the flag, as before.
func TestLaunchTicket(t *testing.T) {
	for _, c := range []struct {
		args         []string
		ticket, rest string
		bad          bool
	}{
		{args: []string{"gw", "--model", "m"}, rest: "gw --model m"},
		{args: []string{"--ticket", "t1", "gw", "-p"}, ticket: "t1", rest: "gw -p"},
		{args: []string{"--ticket", "t1", "--", "claude", "--session-id", "x"}, ticket: "t1", rest: "-- claude --session-id x"},
		{args: []string{"--ticket", "t1"}, bad: true},
		{args: []string{"--ticket", "", "gw"}, bad: true},
		{args: []string{"--ticket", "t1", "--"}, bad: true},
		{args: []string{"--", "claude"}, bad: true},
		// a function or alias of the login shell (#20563)
		{args: []string{"--ticket", "t1", "--shell", "--", "ca", "-p"}, ticket: "t1", rest: "--shell -- ca -p"},
		{args: []string{"--ticket", "t1", "--shell", "ca"}, bad: true},
		{args: []string{"--ticket", "t1", "--shell", "--"}, bad: true},
		{args: []string{"--shell", "--", "ca"}, bad: true},
	} {
		ticket, rest, err := launchTicket(c.args)
		if c.bad != (err != nil) || ticket != c.ticket || strings.Join(rest, " ") != c.rest {
			t.Errorf("%q: %q %q %v", c.args, ticket, rest, err)
		}
	}
}
