package nodescreen

// The live-screen video helper outside macOS: an executable the node starts for one stream with a loopback address and
// a one-time token, and whose connection it joins to screen.dial's stream, exactly as the Mac's Persona Screen.app is
// joined (screenhelper.go). On Windows it is Persona Screen.exe (native/persona-screen): DXGI desktop duplication
// (Windows.Graphics.Capture, then GDI, where a desktop has no DXGI output) and a Media Foundation hardware encoder,
// speaking the video wire of spec/fixtures/screen-video.
//
// The node looks for it next to its own executable and in the helper copy directory (~/.persona/bin);
// PERSONA_SCREEN_HELPER names one explicitly. Without a helper screen.dial answers video_unavailable and the client
// keeps the VNC picture, so a Windows computer needs no helper to be viewed and taken over.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/node/screenport"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// screenStreamHelperEnv names the helper explicitly, for a build that keeps it elsewhere.
const screenStreamHelperEnv = "PERSONA_SCREEN_HELPER"

// screenStreamHelper resolves the helper executable, "" when none is installed. A variable for tests.
var screenStreamHelper = func() string {
	if p := strings.TrimSpace(os.Getenv(screenStreamHelperEnv)); p != "" {
		if streamHelperFile(p) {
			return p
		}
		return ""
	}
	name := "persona-screen"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	dirs = append(dirs, screenport.HelperCopyDir())
	for _, dir := range dirs {
		if p := filepath.Join(dir, name); streamHelperFile(p) {
			return p
		}
	}
	return ""
}

func streamHelperFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// streamHelperSupported reports whether this system starts the stream helper: Windows today. A variable so the tests
// drive this path on any host.
var streamHelperSupported = func() bool { return runtime.GOOS == "windows" }

// streamHelperWait bounds a helper's start: started, connected and token said. A variable for tests.
var streamHelperWait = 10 * time.Second

// streamPreflightWait bounds the helper's --preflight. A variable for tests.
var streamPreflightWait = 5 * time.Second

// streamHelperCommand builds the process that runs the helper. Not tied to a context: a stream's helper lives until
// its connection closes, not until the RPC that started it returns. A variable so tests can substitute their own.
var streamHelperCommand = func(helper string, args ...string) *exec.Cmd {
	cmd := exec.Command(helper, args...)
	streamHelperSysProcAttr(cmd)
	return cmd
}

// streamHelperConn is the helper's connection: closing it (whoever does) ends the helper process too.
type streamHelperConn struct {
	net.Conn
	stop func()
	once sync.Once
}

func (c *streamHelperConn) Close() error {
	c.once.Do(c.stop)
	return c.Conn.Close()
}

// dialStreamHelper starts the helper on a loopback address, waits for it to connect and say the token, and returns
// the connection the video wire flows on.
func dialStreamHelper(ctx context.Context, helper string) (net.Conn, error) {
	listener, err := osproc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	defer listener.Close()
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw)
	cmd := streamHelperCommand(helper, "--connect", listener.Addr().String(), "--token", token)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	stop := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}
	deadline := time.Now().Add(streamHelperWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if tcp, ok := listener.(*osproc.TCPListener); ok {
		_ = tcp.SetDeadline(deadline)
	}
	conn, err := listener.Accept()
	if err != nil {
		stop()
		return nil, fmt.Errorf("the helper did not connect: %w", err)
	}
	// The first line is the token. The helper writes nothing else before it, so reading it leaves the stream intact.
	_ = conn.SetReadDeadline(deadline)
	got, err := screenport.ReadTokenLine(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		_ = conn.Close()
		stop()
		return nil, errors.New("the helper did not say the token")
	}
	return &streamHelperConn{Conn: conn, stop: stop}, nil
}

// startStreamHelper is the video helper starter off a Mac: the helper started for this stream and joined to it. The
// stream ends when the helper does, when the phone or hub closes it, or when the paired screen-sharing stream closes.
func (s *Service) startStreamHelper(ctx context.Context, id, pair string, keepAwake, link, _ bool, done func()) (bool, error) {
	helper := screenStreamHelper()
	if helper == "" {
		return false, &rpc.Error{Code: "video_unavailable", Message: "Persona Screen isn't installed on this computer"}
	}
	conn, err := dialStreamHelper(ctx, helper)
	if err != nil {
		s.logf("screen helper: %v", err)
		return false, &rpc.Error{Code: "video_unavailable", Message: "Persona Screen did not start: " + err.Error()}
	}
	st := s.streamHost()
	if err := st.Open(id); err != nil {
		_ = conn.Close()
		return false, err // screenDial releases the slot
	}
	// From here closing c releases the slot (done), so no error is returned.
	var c net.Conn = &helperConn{Conn: conn, done: done}
	if keepAwake {
		c = &watchedConn{Conn: c, done: s.awakeWatch()}
	}
	if !s.screens.attach(pair, c) { // the screen-sharing stream closed while the helper started
		_ = c.Close()
		st.Abort(id, errors.New("the screen-sharing stream closed"))
		return false, nil
	}
	if link {
		// The video joins the pair's screen session as a channel (#6398); the session closes c when it ends.
		if sess := s.session(pair); sess != nil {
			if relay, ok := sess.Video(c); ok {
				st.Start(id, relay)
				return true, nil
			}
		}
	}
	st.Start(id, c)
	return false, nil
}

// streamPreflightAnswer is what the helper's --preflight said: whether the desktop can be captured, and the codecs its
// hardware encoder offers, best first.
type streamPreflightAnswer struct {
	permission string
	codecs     []string
}

// streamPreflightCache keeps the helper's answer for a minute: the statuses are asked often, and a preflight starts a
// process.
type streamPreflightCache struct {
	mu     sync.Mutex
	ttl    time.Duration
	helper string
	at     time.Time
	value  streamPreflightAnswer
}

func (c *streamPreflightCache) get(ctx context.Context, helper string) streamPreflightAnswer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.helper == helper && c.value.permission != "" && time.Since(c.at) < c.ttl {
		return c.value
	}
	c.helper, c.at, c.value = helper, time.Now(), runStreamPreflight(ctx, helper)
	return c.value
}

// streamPreflights caches the installed helper's preflight.
var streamPreflights = &streamPreflightCache{ttl: time.Minute}

// runStreamPreflight runs the helper's --preflight and reads its lines: "screen_recording: granted|missing" and
// "codecs: hevc,h264". An answer it cannot read is "unknown", never a guess.
func runStreamPreflight(ctx context.Context, helper string) streamPreflightAnswer {
	answer := streamPreflightAnswer{permission: "unknown", codecs: []string{"h264"}}
	cmd := streamHelperCommand(helper, "--preflight")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		return answer
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	kill := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	}
	timer := time.NewTimer(streamPreflightWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		kill()
	case <-ctx.Done():
		kill()
	}
	sawPermission := false
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "screen_recording:"); ok {
			if v = strings.TrimSpace(v); v != "" {
				answer.permission, sawPermission = v, true
			}
		}
		if v, ok := strings.CutPrefix(line, "codecs:"); ok {
			var codecs []string
			for _, codec := range strings.Split(v, ",") {
				if codec = strings.TrimSpace(codec); codec != "" {
					codecs = append(codecs, codec)
				}
			}
			if len(codecs) > 0 {
				answer.codecs = codecs
			}
		}
	}
	if !sawPermission {
		answer.permission = "unknown"
	}
	return answer
}

// streamScreenVideoReport is screen_video for a computer that runs the stream helper: nil without one.
func streamScreenVideoReport(ctx context.Context) *proto.ScreenVideo {
	helper := screenStreamHelper()
	if helper == "" {
		return nil
	}
	answer := streamPreflights.get(ctx, helper)
	return &proto.ScreenVideo{Version: screenVideoVersion, Codecs: answer.codecs, Permission: answer.permission}
}
