//go:build unix

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/errreport"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/netshape"
	"github.com/nwverse/persona/server/internal/osproc"
)

const machine, session = "slowbox", "13677000-5eed-4000-8000-000000000001"

var copyBufs = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

type (
	options struct {
		bin, nodeBin, pg, work, label string
		portBase, rate, queue, shots  int
		rtt, watch                    time.Duration
		sessionMB                     float64
	}
	soakAPI struct{ hub, token string }
	report  struct {
		Label              string   `json:"label"`
		Link               string   `json:"link"`
		Computer           string   `json:"computer_binaries"`
		SessionBytes       int64    `json:"session_bytes"`
		OfflineTransitions int      `json:"offline_transitions"`
		OfflineReasons     []string `json:"offline_reasons,omitempty"`
		PongTimeouts       int      `json:"pong_timeouts"`
		WatchTimeouts      int      `json:"watch_timeouts"`
		ConnectionsEnded   int      `json:"connections_ended"`
		StreamDrops        int      `json:"stream_drops"`
		CatchUp            string   `json:"catch_up"`
		CatchUpItems       int      `json:"catch_up_items"`
		ImageBytesPushed   int64    `json:"image_bytes_pushed"`
		ReadsOK            int      `json:"reads_ok"`
		ReadsFailed        int      `json:"reads_failed"`
		SlowestRead        string   `json:"slowest_read"`
		ProxyConnections   int64    `json:"proxy_connections"`
		UploadBytes        int64    `json:"upload_bytes"`
		HubLog             []string `json:"hub_log_lines,omitempty"`
	}
	shapedProxy struct {
		ln        net.Listener
		conns, up atomic.Int64
	}
	wsMsg struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
		Items     []struct {
			ID    string `json:"id"`
			Image *struct {
				Data string `json:"data"`
			} `json:"image"`
		} `json:"items"`
	}
	readerFunc func([]byte) (int, error)
)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
func main()                                     { os.Exit(runMain()) }
func sayAt(at time.Time, f string, a ...any) string {
	return fmt.Sprintf("%sZ slowlinksoak: %s\n", at.UTC().Format("15:04:05"), fmt.Sprintf(f, a...))
}
func assistantLine(i int, text string) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":"a%d","timestamp":"2026-11-23T09:%02d:30Z","cwd":"/work","sessionId":%q,"message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`, i, i%60, session, text)
}
func copyBuf(w io.Writer, r io.Reader) error {
	p := copyBufs.Get().(*[]byte)
	_, err := io.CopyBuffer(w, r, *p)
	copyBufs.Put(p)
	return err
}
func verdictOf(rep *report) string {
	if rep.OfflineTransitions == 0 && rep.StreamDrops == 0 {
		return "stayed online"
	}
	return fmt.Sprintf("went offline %d time(s), its connection dropped %d time(s)", rep.OfflineTransitions, rep.StreamDrops)
}
func say(format string, args ...any) { fmt.Print(sayAt(time.Now(), format, args...)) }

func runMain() int {
	var o options
	flag.StringVar(&o.bin, "bin", "", "directory with the personad and persona-link under test")
	flag.StringVar(&o.nodeBin, "node-bin", "", "directory with the computer's personad and persona-link (default: -bin), e.g. a release")
	flag.StringVar(&o.pg, "pg", "", "directory with initdb, pg_ctl and postgres")
	flag.StringVar(&o.work, "work", "", "working directory (default: a new temporary one)")
	flag.StringVar(&o.label, "label", "run", "name of this run in the report")
	flag.IntVar(&o.portBase, "port-base", 18871, "first of four free ports")
	flag.IntVar(&o.rate, "rate", 100_000, "bytes a second each way through the shaping proxy")
	flag.DurationVar(&o.rtt, "rtt", 300*time.Millisecond, "round trip through the shaping proxy")
	flag.IntVar(&o.queue, "queue", 256<<10, "bytes the path buffers each way before a writer waits (socket buffers)")
	flag.Float64Var(&o.sessionMB, "session-mb", 5, "size of the session's transcript, mostly screenshots")
	flag.IntVar(&o.shots, "shots", 20, "screenshots in the transcript")
	flag.DurationVar(&o.watch, "watch", 3*time.Minute, "how long to watch after the session is opened")
	flag.Parse()
	if o.bin == "" || o.pg == "" {
		fmt.Fprintln(os.Stderr, "usage: slowlinksoak -bin <dir> -pg <dir> [-label <name>]")
		return 2
	}
	if o.portBase < 1 || o.portBase > 65532 {
		fmt.Printf("RESULT %s: error: port-base must be 1..65532\n", o.label)
		return 2
	}
	if o.shots < 0 || o.shots > math.MaxInt/2 || o.sessionMB < 0 || math.IsNaN(o.sessionMB) || math.IsInf(o.sessionMB, 0) ||
		o.shots > 0 && o.sessionMB*(1<<20)/float64(o.shots) >= float64(math.MaxInt) {
		fmt.Printf("RESULT %s: error: invalid screenshot count or session size\n", o.label)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rep, err := run(ctx, &o)
	return o.finish(os.Stdout, rep, err)
}

func (o *options) finish(out io.Writer, rep *report, err error) int {
	if rep != nil {
		b, e := json.MarshalIndent(rep, "", "  ")
		if e == nil {
			fmt.Fprintln(out, string(b))
			e = managerconf.WriteFileAtomic(filepath.Join(o.work, "report.json"), b, 0o600)
		}
		err = errors.Join(err, e)
	}
	if err != nil {
		fmt.Fprintf(out, "RESULT %s: error: %s\n", o.label, strings.Join(strings.Fields(err.Error()), " "))
		return 1
	}
	fmt.Fprintf(out, "RESULT %s: %s; catch-up %s; items reads %d ok / %d failed, slowest %s\n", o.label, verdictOf(rep), rep.CatchUp, rep.ReadsOK, rep.ReadsFailed, rep.SlowestRead)
	return 0
}

func commandError(stage string, err error, output []byte) error {
	return fmt.Errorf("%s: %w: %s", stage, err, errreport.NewScrubber().Text(strings.TrimSpace(string(output))))
}

func combined(stage string, c *exec.Cmd) error {
	if out, err := c.CombinedOutput(); err != nil {
		return commandError(stage, err, out)
	}
	return nil
}

func run(ctx context.Context, o *options) (*report, error) {
	o.nodeBin = cmp.Or(o.nodeBin, o.bin)
	for _, path := range []*string{&o.bin, &o.nodeBin, &o.pg, &o.work} {
		if *path != "" {
			abs, err := filepath.Abs(*path)
			if err != nil {
				return nil, err
			}
			*path = abs
		}
	}
	if o.work == "" {
		work, err := os.MkdirTemp("", "slowlinksoak-")
		if err != nil {
			return nil, err
		}
		o.work = work
	}
	defer say("logs and report in %s", o.work)
	hubHome, nodeHome := filepath.Join(o.work, "hub-home"), filepath.Join(o.work, "node-home")
	tmpDir, logDir, pgData := filepath.Join(o.work, "tmp"), filepath.Join(o.work, "logs"), filepath.Join(o.work, "pgdata")
	for _, dir := range []string{tmpDir, logDir, hubHome, nodeHome} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	pgPort, hubPort, tlsPort, proxyPort := o.portBase+3, o.portBase, o.portBase+1, o.portBase+2
	pgCtl := filepath.Join(o.pg, "pg_ctl")
	say("starting Postgres on %d", pgPort)
	if err := combined("initdb", exec.CommandContext(ctx, filepath.Join(o.pg, "initdb"), "-D", pgData, "-U", "persona", "--auth=trust", "-E", "UTF8", "--no-locale")); err != nil {
		return nil, err
	}
	pgOpts := fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1 -k %s", pgPort, tmpDir)
	if err := combined("pg_ctl start", exec.CommandContext(ctx, pgCtl, "-D", pgData, "-l", filepath.Join(logDir, "pg.log"), "-w", "start", "-o", pgOpts)); err != nil {
		return nil, err
	}
	defer func() { _ = exec.Command(pgCtl, "-D", pgData, "-m", "fast", "stop").Run() }()

	var procs []*exec.Cmd
	defer func() {
		for i := len(procs) - 1; i >= 0; i-- {
			c := procs[i]
			pid := -c.Process.Pid
			_ = syscall.Kill(pid, syscall.SIGTERM)
			timer := time.AfterFunc(10*time.Second, func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			_ = c.Wait()
			timer.Stop()
		}
	}()
	isolate := func(c *exec.Cmd, home string) *exec.Cmd {
		c.Dir = home
		c.Env = []string{"HOME=" + home, "PERSONA_HOME=" + filepath.Join(home, ".persona"), "TMPDIR=" + tmpDir,
			"PATH=" + o.bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "LANG=en_US.UTF-8", "USER=" + os.Getenv("USER"),
			"PERSONA_HUB_EDGE=0", "PERSONA_SPLIT_PROGRAMS=0", "PERSONA_LOCAL_NODE=0"}
		return c
	}
	start := func(name, home, program string, args ...string) error {
		f, err := os.Create(filepath.Join(logDir, name+".log"))
		if err != nil {
			return err
		}
		c := isolate(exec.Command(program, args...), home)
		c.Stdout, c.Stderr, c.SysProcAttr = f, f, &syscall.SysProcAttr{Setpgid: true}
		if err = c.Start(); err == nil {
			procs = append(procs, c)
		}
		closeErr := f.Close()
		return cmp.Or(err, closeErr)
	}

	addr := func(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }
	api := soakAPI{hub: "http://" + addr(hubPort), token: rand.Text()}
	proxyURL := "https://" + addr(proxyPort)
	cfg := map[string]any{"listen": addr(hubPort), "token": api.token, "public_url": api.hub, "mesh": map[string]any{"discovery": false},
		"database_url": "postgres://persona@" + addr(pgPort) + "/postgres?sslmode=disable", "public": map[string]any{"tls_listen": addr(tlsPort), "advertise": []string{proxyURL}, "advertise_ipv6": false, "advertise_lan": false}}
	if err := writeJSON(filepath.Join(hubHome, ".persona", "hub.json"), cfg); err != nil {
		return nil, err
	}
	personad := filepath.Join(o.bin, "personad")
	say("starting the hub on %s (TLS %d)", api.hub, tlsPort)
	if err := start("hub", hubHome, personad, "hub"); err != nil {
		return nil, err
	}
	const poll = 250 * time.Millisecond
	if err := waitFor(ctx, 90*time.Second, poll, "the hub's health", func() bool { return api.get(ctx, "/api/v1/health", 20*time.Second, nil) == nil }); err != nil {
		return nil, err
	}
	shape := netshape.Config{Rate: float64(o.rate), Delay: o.rtt / 2, Queue: o.queue}
	proxyCtx, stopProxy := context.WithCancel(ctx)
	defer stopProxy()
	px, err := startProxy(proxyCtx, addr(proxyPort), addr(tlsPort), shape, shape)
	if err != nil {
		return nil, err
	}
	defer px.ln.Close()
	transcript := filepath.Join(nodeHome, ".claude", "projects", "-work", session+".jsonl")
	userLine := fmt.Sprintf(`{"type":"user","uuid":"u0","timestamp":"2026-11-23T09:00:00Z","cwd":"/work","sessionId":%q,"message":{"role":"user","content":"Take screenshots of the page as you go"}}`, session)
	if _, err := appendTranscript(transcript, 0, 0, userLine, assistantLine(0, "Starting.")); err != nil {
		return nil, err
	}
	pair := isolate(exec.CommandContext(ctx, personad, "hub", "pair", "--machine", machine, "--add", "--name", "Slow box"), hubHome)
	var pairStderr bytes.Buffer
	pair.Stderr = &pairStderr
	pairLink, err := pair.Output()
	if err != nil {
		return nil, commandError("hub pair", err, pairStderr.Bytes())
	}
	say("starting the resident node")
	if err := start("node", nodeHome, filepath.Join(o.nodeBin, "personad"), "node", "--attach"); err != nil {
		return nil, err
	}
	if err := waitFor(ctx, 30*time.Second, poll, "node-attach.sock", func() bool {
		_, err := os.Stat(filepath.Join(nodeHome, ".persona", "node-attach.sock"))
		return err == nil
	}); err != nil {
		return nil, err
	}
	linkBin := filepath.Join(o.nodeBin, "persona-link")
	linkPair := isolate(exec.CommandContext(ctx, linkBin, "pair", "-"), nodeHome)
	linkPair.Stdin = bytes.NewReader(bytes.TrimSpace(pairLink))
	if err := combined("persona-link pair", linkPair); err != nil {
		return nil, err
	}
	if err := onlyThrough(filepath.Join(nodeHome, ".persona", "link.json"), proxyURL); err != nil {
		return nil, fmt.Errorf("configure link.json: %w", err)
	}
	say("starting Persona Link")
	if err := start("link", nodeHome, linkBin, "run", "--log", filepath.Join(logDir, "link-run.log")); err != nil {
		return nil, err
	}
	if err := waitFor(ctx, 3*time.Minute, poll, "the computer online", func() bool { return api.online(ctx) == "" }); err != nil {
		return nil, err
	}
	rep := &report{Label: o.label, Computer: o.nodeBin, Link: fmt.Sprintf("%d B/s each way, RTT %s, %d KiB buffered", o.rate, o.rtt, o.queue>>10)}
	say("online through the shaping proxy (%s)", rep.Link)
	return soakSession(ctx, api, transcript, filepath.Join(logDir, "hub.log"), o.shots, o.sessionMB, o.watch, time.Second, px, rep)
}

func onlyThrough(path, address string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg == nil {
		return errors.New("expected a link configuration object")
	}
	// Preserve unknown values, including numbers beyond float64 range.
	cfg["endpoints"], err = json.Marshal([]link.Endpoint{{URL: address, Kind: "ipv4", Manual: true}})
	if err != nil {
		return err
	}
	return writeJSON(path, cfg)
}

func soakSession(ctx context.Context, api soakAPI, transcript, hubLog string, shots int, sessionMB float64, watch, step time.Duration, px *shapedProxy, rep *report) (*report, error) {
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(api.hub, "http")+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: hubclient.Headers(api.token)})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(-1)
	defer ws.CloseNow()
	var (
		seenMu     sync.Mutex
		seen       = map[string]struct{}{}
		seenCount  atomic.Int64
		imageBytes atomic.Int64
	)
	go func() {
		for _, data, e := ws.Read(ctx); e == nil; _, data, e = ws.Read(ctx) {
			var m wsMsg
			if json.Unmarshal(data, &m) == nil && m.Type == "items" && m.SessionID == session {
				seenMu.Lock()
				for _, it := range m.Items {
					seen[it.ID] = struct{}{}
					if it.Image != nil {
						imageBytes.Add(int64(len(it.Image.Data)))
					}
				}
				seenCount.Store(int64(len(seen)))
				seenMu.Unlock()
			}
		}
	}()
	const subMsg = `{"type":"subscribe","machine_id":"` + machine + `","session_id":"` + session + `","lazy_images":true,"fold_work":false}`
	if err := ws.Write(ctx, websocket.MessageText, []byte(subMsg)); err != nil {
		return nil, err
	}
	if err := pause(ctx, 3*step); err != nil {
		return nil, err
	}
	if _, err := appendTranscript(transcript, 0, 0, assistantLine(99, "Looking at the page now.")); err != nil {
		return nil, err
	}
	if err := waitFor(ctx, max(120*step, 2*time.Second), max(step/4, time.Millisecond), "the pushed line", func() bool { return seenCount.Load() >= 1 }); err != nil {
		return nil, err
	}
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"type":"unsubscribe","machine_id":"`+machine+`","session_id":"`+session+`"}`)); err != nil {
		return nil, err
	}
	if err := pause(ctx, 2*step); err != nil {
		return nil, err
	}
	rawBytes := 0
	if shots > 0 {
		rawBytes = int(sessionMB * (1 << 20) / float64(shots) * 3 / 4)
	}
	if rep.SessionBytes, err = appendTranscript(transcript, shots, rawBytes); err != nil {
		return nil, err
	}
	say("the transcript is now %.1f MB; opening the session again", float64(rep.SessionBytes)/(1<<20))
	var logOffset int64
	if st, err := os.Stat(hubLog); err == nil {
		logOffset = st.Size()
	}
	opened, connsAt, upAt, want := time.Now(), px.conns.Load(), px.up.Load(), 2*shots
	seenMu.Lock()
	clear(seen)
	seenCount.Store(0)
	imageBytes.Store(0)
	seenMu.Unlock()
	if err := ws.Write(ctx, websocket.MessageText, []byte(subMsg)); err != nil {
		return nil, err
	}
	var slowest time.Duration
	if want == 0 {
		rep.CatchUp = "0s"
		say("the app has every item after %s", rep.CatchUp)
	}
	readCtx, stopReads := context.WithCancel(ctx)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for readCtx.Err() == nil {
			slowest = max(slowest, api.readItems(readCtx, rep))
			if pause(readCtx, 3*step) != nil {
				return
			}
		}
	}()
	wasOnline := true
	for end := opened.Add(watch); time.Now().Before(end) && pause(ctx, step) == nil; {
		reason := api.online(ctx)
		if reason != "" && wasOnline {
			rep.OfflineTransitions++
			rep.OfflineReasons = append(rep.OfflineReasons, fmt.Sprintf("+%s %s", time.Since(opened).Round(time.Second), reason))
			say("offline: %s", reason)
		}
		wasOnline = reason == ""
		if rep.CatchUp == "" && int(seenCount.Load()) >= want {
			rep.CatchUp = time.Since(opened).Round(100 * time.Millisecond).String()
			say("the app has every item after %s", rep.CatchUp)
		}
	}
	stopReads()
	<-readDone
	got := int(seenCount.Load())
	rep.CatchUp = cmp.Or(rep.CatchUp, fmt.Sprintf("incomplete (%d of %d items)", got, want))
	rep.SlowestRead = slowest.Round(100 * time.Millisecond).String()
	rep.CatchUpItems, rep.ImageBytesPushed, rep.ProxyConnections, rep.UploadBytes = got, imageBytes.Load(), px.conns.Load()-connsAt, px.up.Load()-upAt
	if f, err := os.Open(hubLog); err == nil {
		defer f.Close()
		if _, err := f.Seek(logOffset, io.SeekStart); err == nil {
			rep.scanHubLog(f)
		}
	}
	return rep, ctx.Err()
}

func startProxy(ctx context.Context, listen, target string, upCfg, downCfg netshape.Config) (*shapedProxy, error) {
	ln, err := osproc.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	px := &shapedProxy{ln: ln}
	go func() {
		stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
		defer stop()
		for c, err := ln.Accept(); err == nil; c, err = ln.Accept() {
			px.conns.Add(1)
			go func(c net.Conn) {
				up, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
				if err != nil {
					c.Close()
					return
				}
				px.forward(ctx, c, up, upCfg, downCfg)
			}(c)
		}
	}()
	return px, nil
}

func (px *shapedProxy) forward(ctx context.Context, c, up net.Conn, upCfg, downCfg netshape.Config) {
	near, far := netshape.Pipe(upCfg, downCfg)
	var pumps sync.WaitGroup
	done := make(chan struct{}, 4)
	forward := func(src io.Reader, send, recv, dst net.Conn) {
		pumps.Go(func() {
			if err := copyBuf(send, src); err != nil {
				done <- struct{}{}
				return
			}
			// Drain bytes accepted before FIN, even if the opposite direction is idle.
			deadline := time.Now().Add(time.Second)
			recv.SetReadDeadline(deadline)
			dst.SetWriteDeadline(deadline)
			send.(interface{ CloseWrite() error }).CloseWrite()
		})
		pumps.Go(func() { _ = copyBuf(dst, recv); done <- struct{}{} })
	}
	forward(readerFunc(func(p []byte) (int, error) {
		n, err := c.Read(p)
		px.up.Add(int64(n))
		return n, err
	}), near, far, up)
	forward(up, far, near, c)
	select {
	case <-done:
	case <-ctx.Done():
	}
	c.Close()
	up.Close()
	near.Close()
	far.Close()
	pumps.Wait()
}

// The soak measures complete transfers. Only the machines endpoint needs JSON decoding.
func (api soakAPI) get(ctx context.Context, path string, within time.Duration, out any) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api.hub+path, nil)
	if err != nil {
		return err
	}
	req.Header = hubclient.Headers(api.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 && out == nil {
		n, err := io.Copy(io.Discard, res.Body)
		if err == nil && res.ContentLength >= 0 && n != res.ContentLength {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("GET %s: %s: %.200s", path, res.Status, errreport.NewScrubber().Text(string(body)))
	}
	return json.Unmarshal(body, out)
}

// readItems records a completed observation and its duration. Cancellation ends sampling.
func (api soakAPI) readItems(ctx context.Context, rep *report) time.Duration {
	start := time.Now()
	err := api.get(ctx, "/api/v1/sessions/"+machine+"/"+session+"/items?after_seq=2&lazy_images=1", 45*time.Second, nil)
	if errors.Is(err, context.Canceled) {
		return 0
	}
	if err != nil {
		rep.ReadsFailed++
	} else {
		rep.ReadsOK++
	}
	return time.Since(start)
}

func (api soakAPI) online(ctx context.Context) string {
	var res struct {
		Machines []struct {
			ID     string `json:"id"`
			Online bool   `json:"online"`
			Error  string `json:"error"`
		} `json:"machines"`
	}
	if err := api.get(ctx, "/api/v1/machines", 20*time.Second, &res); err != nil {
		return "machines: " + err.Error()
	}
	for _, m := range res.Machines {
		if m.ID == machine {
			if m.Online {
				return ""
			}
			return cmp.Or(m.Error, "offline")
		}
	}
	return "not listed"
}

func appendTranscript(path string, shots, rawBytes int, lines ...string) (size int64, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	if err := writeTranscript(f, shots, rawBytes, lines); err != nil {
		return 0, err
	}
	return f.Seek(0, io.SeekEnd)
}

func writeTranscript(w io.Writer, shots, rawBytes int, lines []string) error {
	for _, line := range lines {
		n, err := io.WriteString(w, line+"\n")
		if err != nil {
			return err
		}
		if n != len(line)+1 {
			return io.ErrShortWrite
		}
	}
	if shots == 0 {
		return nil
	}
	var buf bytes.Buffer
	raw, enc := make([]byte, rawBytes), make([]byte, base64.StdEncoding.EncodedLen(rawBytes))
	for i := 1; i <= shots; i++ {
		_, _ = rand.Read(raw)
		base64.StdEncoding.Encode(enc, raw)
		buf.Reset()
		fmt.Fprintf(&buf, `{"type":"user","uuid":"s%d","timestamp":"2026-11-23T09:%02d:10Z","cwd":"/work","sessionId":%q,"message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`, i, i%60, session)
		buf.Write(enc)
		buf.WriteString(`"}}]}}` + "\n" + assistantLine(i, fmt.Sprintf("Step %d done.", i)) + "\n")
		if _, err := buf.WriteTo(w); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return managerconf.WriteFileAtomic(path, b, 0o600)
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func waitFor(ctx context.Context, within, tick time.Duration, what string, ok func() bool) error {
	end := time.Now().Add(within)
	for ctx.Err() == nil {
		if ok() {
			return nil
		}
		left := time.Until(end)
		if left <= 0 {
			return fmt.Errorf("timed out after %s waiting for %s", within, what)
		}
		if err := pause(ctx, min(tick, left)); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (rep *report) scanHubLog(r io.Reader) {
	bp := copyBufs.Get().(*[]byte)
	defer copyBufs.Put(bp)
	sc := bufio.NewScanner(r)
	sc.Buffer((*bp)[:0], 16<<20)
	for sc.Scan() {
		b := sc.Bytes()
		switch {
		case bytes.Contains(b, []byte("no pong within")):
			rep.PongTimeouts++
		case bytes.Contains(b, []byte("session.watch")) && bytes.Contains(b, []byte("deadline exceeded")):
			rep.WatchTimeouts++
		case bytes.Contains(b, []byte("connection ended")):
			rep.ConnectionsEnded++
		case bytes.Contains(b, []byte("connection over link lost")) || bytes.Contains(b, []byte("node exited")):
			rep.StreamDrops++
		default:
			continue
		}
		if len(rep.HubLog) < 20 {
			rep.HubLog = append(rep.HubLog, string(b))
		}
	}
}
