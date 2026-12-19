package node

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/nwverse/persona/server/internal/modules/all/node" // the screen-share module, as the node runs it
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/screenport"
	"github.com/nwverse/persona/server/internal/streams"
)

// fakeLinkMedia is the root-side stand-in for the screen-share module's Media seam. The module's own RFB observer and
// screen.dial behavior are tested in internal/modules/screen-share/nodescreen; here it pins the core wiring:
// portDial hands the paired 5900 connection to the seam and asks the permission gate, and a switched-off or absent
// seam leaves the plain relay.
type fakeLinkMedia struct {
	mu       sync.Mutex
	observed []string
	asked    []string
}

var _ screenport.Media = (*fakeLinkMedia)(nil)

func (m *fakeLinkMedia) Dial(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{}, nil
}
func (m *fakeLinkMedia) Phone(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{}, nil
}
func (m *fakeLinkMedia) Observe(pair string, c net.Conn) net.Conn {
	m.mu.Lock()
	m.observed = append(m.observed, pair)
	m.mu.Unlock()
	return c
}
func (m *fakeLinkMedia) SignedIn(_ string) bool { return false }
func (m *fakeLinkMedia) AskPermission(pair string, _ func()) {
	m.mu.Lock()
	m.asked = append(m.asked, pair)
	m.mu.Unlock()
}
func (m *fakeLinkMedia) sawObserve(pair string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.observed {
		if p == pair {
			return true
		}
	}
	return false
}

// linkRig is a node with a stand-in for Screen Sharing and a hub-side stream Mux wired to its own, so a test holds
// the phone's end of each stream as the hub relays it.
type linkRig struct {
	t      *testing.T
	n      *Node
	media  *fakeLinkMedia
	hub    *streams.Mux
	vnc    net.Listener
	served chan net.Conn // Screen Sharing's end of each connection the node dialed
}

// The screen session's wire as the phone speaks it (spec/fixtures/screen-link, the module's screenlink/wire.go): the
// message types and the RFB channel this test reads and writes.
const (
	linkTypeData     byte = 1
	linkTypePaths    byte = 3
	linkTypeAttach   byte = 4
	linkTypeAttached byte = 5
	linkRFB          byte = 1
)

func newLinkRig(t *testing.T) *linkRig {
	t.Helper()
	var links screenport.Links
	if factory := screenport.New(); factory != nil {
		links = factory(t.Logf)
	}
	vnc, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vnc.Close() })
	r := &linkRig{t: t, vnc: vnc, served: make(chan net.Conn, 8), media: &fakeLinkMedia{}}
	go func() {
		for {
			c, err := vnc.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
			r.served <- c
		}
	}()
	swap(t, &portDialer, func(ctx context.Context, port int, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", vnc.Addr().String())
	})
	var nodeMux *streams.Mux
	r.hub = streams.New(func(e string, p any) error {
		b, _ := json.Marshal(p)
		nodeMux.Event(e, b)
		return nil
	})
	nodeMux = streams.New(func(e string, p any) error {
		b, _ := json.Marshal(p)
		r.hub.Event(e, b)
		return nil
	})
	r.n = &Node{streams: nodeMux, links: links, media: r.media}
	return r
}

func needsScreenLinkModule(t *testing.T) {
	t.Helper()
	if screenport.New() == nil {
		t.Skip("built without the screen-share module (persona_without_screen_share, persona_core_only)")
	}
}

// dial is port.dial as the hub sends it; the phone's end of the stream comes back with the node's answer.
func (r *linkRig) dial(id string, params map[string]any) (net.Conn, map[string]any, error) {
	r.t.Helper()
	params["id"] = id
	if err := r.hub.Open(id); err != nil {
		r.t.Fatal(err)
	}
	body, _ := json.Marshal(params)
	res, err := r.n.portDial(context.Background(), body)
	if err != nil {
		r.hub.Abort(id, err)
		return nil, nil, err
	}
	phone, hubEnd := net.Pipe()
	r.t.Cleanup(func() { phone.Close() })
	r.hub.Start(id, hubEnd)
	out, _ := res.(map[string]any)
	return phone, out, nil
}

func (r *linkRig) screenSharing() net.Conn {
	r.t.Helper()
	select {
	case c := <-r.served:
		return c
	case <-time.After(2 * time.Second):
		r.t.Fatal("the node never dialed Screen Sharing")
	}
	return nil
}

func readExactly(t *testing.T, c net.Conn, n int) []byte {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	defer c.SetReadDeadline(time.Time{})
	b := make([]byte, n)
	if _, err := io.ReadFull(c, b); err != nil {
		t.Fatalf("read %d bytes: %v", n, err)
	}
	return b
}

// linkMessage reads one screen-session message off the phone's end.
func linkMessage(t *testing.T, c net.Conn) (byte, []byte) {
	t.Helper()
	head := readExactly(t, c, 4)
	b := readExactly(t, c, int(binary.BigEndian.Uint32(head)))
	return b[0], b[1:]
}

func linkFrame(typ byte, body []byte) []byte {
	b := make([]byte, 5, 5+len(body))
	binary.BigEndian.PutUint32(b, uint32(1+len(body)))
	b[4] = typ
	return append(b, body...)
}

// What every client without a screen session gets (the web's noVNC, today's apps, a hub that never asks): Screen
// Sharing's bytes on the stream exactly as they come, both ways, and an answer without link. The same for a link
// asked for on another port or without a pair.
func TestPortDialWithoutASessionIsTheRawStream(t *testing.T) {
	t.Cleanup(func() { hubModules.Store(nil) })
	for _, tc := range []struct {
		why    string
		params map[string]any
		off    bool
	}{
		{"no link asked (old hub, web, old app)", map[string]any{"port": screenPort, "pair": "K"}, false},
		{"no pair", map[string]any{"port": screenPort, "link": true}, false},
		{"another port", map[string]any{"port": 8080, "pair": "K", "link": true}, false},
		{"the module is switched off at run time", map[string]any{"port": screenPort, "pair": "K", "link": true}, true},
	} {
		t.Run(tc.why, func(t *testing.T) {
			hubModules.Store(nil)
			if tc.off {
				if screenport.New() == nil {
					t.Skip("the run-time switch case needs the screen-share module in this build")
				}
				setHubModules([]string{moduleswitch.Marker})
			}
			r := newLinkRig(t)
			phone, res, err := r.dial("p1", tc.params)
			if err != nil {
				t.Fatal(err)
			}
			links := r.n.screenLinks()
			if _, ok := res["link"]; ok || links != nil && links.Len() != 0 {
				t.Fatalf("answer %v: no session for this stream", res)
			}
			ss := r.screenSharing()
			down := bytes.Repeat([]byte("RFB 003.889\n"), 4000)
			go ss.Write(down)
			if got := readExactly(t, phone, len(down)); !bytes.Equal(got, down) {
				t.Fatal("the phone got other bytes than Screen Sharing sent")
			}
			up := bytes.Repeat([]byte{0x03, 0x01, 0, 0}, 3000)
			go phone.Write(up)
			if got := readExactly(t, ss, len(up)); !bytes.Equal(got, up) {
				t.Fatal("Screen Sharing got other bytes than the phone sent")
			}
		})
	}
}

// A phone that asked for a session: the answer says link, the stream starts with the session's paths, and Screen
// Sharing's bytes come as the RFB channel's data. A relay rejoining needs the live session and its token.
func TestPortDialWithLinkCarriesTheSession(t *testing.T) {
	needsScreenLinkModule(t)
	hubModules.Store(nil)
	t.Cleanup(func() { hubModules.Store(nil) })
	r := newLinkRig(t)
	phone, res, err := r.dial("p1", map[string]any{"port": screenPort, "pair": "K", "link": true})
	if err != nil {
		t.Fatal(err)
	}
	if res["link"] != 1 {
		t.Fatalf("answer %v", res)
	}
	typ, body := linkMessage(t, phone)
	var paths struct {
		Token string `json:"token"`
	}
	if typ != linkTypePaths || json.Unmarshal(body, &paths) != nil || paths.Token == "" {
		t.Fatalf("first message %d %q", typ, body)
	}
	ss := r.screenSharing()
	go ss.Write([]byte("RFB 003.889\n"))
	typ, body = linkMessage(t, phone)
	if typ != linkTypeData || body[0] != linkRFB || binary.BigEndian.Uint64(body[1:9]) != 0 || string(body[9:]) != "RFB 003.889\n" {
		t.Fatalf("data %d %q", typ, body)
	}
	// The media seam still observes the pair's RFB connection: video binds to the pair as before. The observer's own
	// handshake following is covered in the nodescreen package.
	if !r.media.sawObserve("K") {
		t.Fatal("the pair's RFB connection was not handed to the media observer")
	}
	if len(r.media.asked) != 1 || r.media.asked[0] != "K" {
		t.Fatalf("permission ask for K = %v", r.media.asked)
	}

	if _, _, err := r.dial("p2", map[string]any{"port": screenPort, "pair": "other", "link": true, "attach": true}); rpcCode(err) != "session_gone" {
		t.Fatal("a relay rejoined a session that isn't there")
	}
	again, res, err := r.dial("p3", map[string]any{"port": screenPort, "pair": "K", "link": true, "attach": true})
	if err != nil || res["link"] != 1 {
		t.Fatalf("rejoining: %v %v", res, err)
	}
	tok, _ := json.Marshal(map[string]string{"token": paths.Token})
	go again.Write(linkFrame(linkTypeAttach, tok))
	if typ, _ := linkMessage(t, again); typ != linkTypeAttached {
		t.Fatalf("after the token: %d", typ)
	}
	select {
	case c := <-r.served:
		c.Close()
		t.Fatal("rejoining dialed Screen Sharing again")
	default:
	}
}

// With the screen-share module switched off at run time, a live session the module opened is ended, its relay
// channels close, and neither an RFB nor a video rejoin survives. The screen.dial dispatch then answers the core
// video_unavailable code rather than reaching the module. The module's own link-join/raw-start branching is tested
// in internal/modules/screen-share/nodescreen.
func TestScreenDialSwitchedOffEndsSessionsAndAnswersUnavailable(t *testing.T) {
	if screenport.New() == nil {
		t.Skip("the run-time switch case needs the screen-share module in this build")
	}
	t.Cleanup(func() { hubModules.Store(nil) })
	hubModules.Store(nil)
	r := newLinkRig(t)
	// Start a real live session while the module is on, then switch it off: the fallback cannot pass merely because
	// the registry was empty.
	if _, res, err := r.dial("p1", map[string]any{"port": screenPort, "pair": "K", "link": true}); err != nil || res["link"] != 1 {
		t.Fatalf("setup screen session: %v %v", res, err)
	}
	ss := r.screenSharing()
	video, helper := net.Pipe()
	defer helper.Close()
	relay, ok := r.n.links.Get("K").Video(video)
	if !ok {
		t.Fatal("video did not join the session")
	}
	defer relay.Close()
	r.n.applyHubModules([]string{moduleswitch.Marker})
	if r.n.links.Len() != 0 {
		t.Fatal("disabled module kept a live session")
	}
	for _, c := range []net.Conn{ss, helper} {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := c.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("channel still open: %v", err)
		}
	}
	if _, err := r.n.reattachScreen("retry", "K", false); err == nil {
		t.Fatal("disabled session reattached")
	}
	body, _ := json.Marshal(map[string]any{"id": "v", "pair": "K", "link": true})
	if _, err := r.n.screenDial(context.Background(), body); rpcCode(err) != "video_unavailable" {
		t.Fatalf("screenDial switched off = %q, want video_unavailable", rpcCode(err))
	}
}

// A build cut without the screen-share module (or a Node that never got a media service) keeps the core dispatch
// route: screen.dial and screen.phone answer the same unavailable codes and messages the node returned before the
// move. The RFB 5900 relay and screenprobe are unaffected and covered elsewhere.
func TestScreenDispatchWithoutMediaPort(t *testing.T) {
	n := &Node{}
	body := []byte(`{"id":"v","pair":"K"}`)
	err := func() error { _, e := n.screenDial(context.Background(), body); return e }()
	if code, msg := rpcCode(err), err.Error(); code != "video_unavailable" || !strings.Contains(msg, "no live-screen video helper") {
		t.Fatalf("screenDial without media: code=%q err=%v", code, err)
	}
	err = func() error { _, e := n.screenPhone(context.Background(), body); return e }()
	if code, msg := rpcCode(err), err.Error(); code != "unavailable" || !strings.Contains(msg, "phone screen needs a Mac") {
		t.Fatalf("screenPhone without media: code=%q err=%v", code, err)
	}
}

func TestPortDialSwitchOffDuringConnect(t *testing.T) {
	needsScreenLinkModule(t)
	old := hubModules.Swap(nil)
	t.Cleanup(func() { hubModules.Store(old) })
	r := newLinkRig(t)
	dial := portDialer
	swap(t, &portDialer, func(ctx context.Context, port int, addr string) (net.Conn, error) {
		c, err := dial(ctx, port, addr)
		r.n.applyHubModules([]string{moduleswitch.Marker})
		return c, err
	})
	phone, res, err := r.dial("p1", map[string]any{"port": screenPort, "pair": "K", "link": true})
	if err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	if res["link"] != nil || r.n.links.Len() != 0 {
		t.Fatal("dial opened a disabled session")
	}
	ss := r.screenSharing()
	go ss.Write([]byte("RFB"))
	if got := string(readExactly(t, phone, 3)); got != "RFB" {
		t.Fatal(got)
	}
}
