package nodescreen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/screenport"
	"github.com/nwverse/persona/server/internal/rpc"
)

func dialErrCode(t *testing.T, err error) string {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("want *rpc.Error, got %T: %v", err, err)
	}
	return re.Code
}

func dial(t *testing.T, n *Service, pair string) (any, error) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"id": "v1", "pair": pair})
	return n.Dial(context.Background(), body)
}

func TestScreenDialErrorTaxonomy(t *testing.T) {
	t.Run("no helper is video_unavailable", func(t *testing.T) {
		n := &Service{screens: newScreenLogins()} // screenStart nil
		n.screens.byID["K"] = &screenPair{result: rfbLoginSignedIn, open: true}
		_, err := dial(t, n, "K")
		if code := dialErrCode(t, err); code != "video_unavailable" {
			t.Fatalf("code = %q", code)
		}
	})

	t.Run("unsigned pair is not_signed_in", func(t *testing.T) {
		n := &Service{screens: newScreenLogins()}
		n.screenStart = func(context.Context, string, string, bool, bool, bool, func()) (bool, error) { return false, nil }
		// pair K present but login not accepted
		n.screens.byID["K"] = &screenPair{result: rfbLoginFailed, open: true}
		_, err := dial(t, n, "K")
		if code := dialErrCode(t, err); code != "not_signed_in" {
			t.Fatalf("code = %q", code)
		}
		// a pair with no RFB stream at all is also not_signed_in
		if _, err := dial(t, n, "absent"); dialErrCode(t, err) != "not_signed_in" {
			t.Fatalf("absent pair should be not_signed_in")
		}
	})

	t.Run("at the cap it is busy", func(t *testing.T) {
		n := &Service{screens: newScreenLogins()}
		n.screenStart = func(context.Context, string, string, bool, bool, bool, func()) (bool, error) { return false, nil }
		n.screens.byID["K"] = &screenPair{result: rfbLoginSignedIn, open: true}
		n.screens.count = maxScreenStreams
		_, err := dial(t, n, "K")
		if code := dialErrCode(t, err); code != "busy" {
			t.Fatalf("code = %q", code)
		}
	})

	t.Run("signed in and free starts the helper", func(t *testing.T) {
		n := &Service{screens: newScreenLogins()}
		var gotID, gotPair string
		n.screenStart = func(_ context.Context, id, pair string, _, _, _ bool, _ func()) (bool, error) {
			gotID, gotPair = id, pair
			return false, nil
		}
		n.screens.byID["K"] = &screenPair{result: rfbLoginSignedIn, open: true}
		if _, err := dial(t, n, "K"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != "v1" || gotPair != "K" {
			t.Fatalf("screenStart got id=%q pair=%q", gotID, gotPair)
		}
		if n.screens.count != 1 {
			t.Fatalf("busy count = %d, want 1", n.screens.count)
		}
	})

	t.Run("a failed start releases the slot", func(t *testing.T) {
		n := &Service{screens: newScreenLogins()}
		n.screenStart = func(context.Context, string, string, bool, bool, bool, func()) (bool, error) {
			return false, &rpc.Error{Code: "video_unavailable", Message: "no permission"}
		}
		n.screens.byID["K"] = &screenPair{result: rfbLoginSignedIn, open: true}
		if _, err := dial(t, n, "K"); dialErrCode(t, err) != "video_unavailable" {
			t.Fatalf("want video_unavailable")
		}
		if n.screens.count != 0 {
			t.Fatalf("slot not released: count = %d", n.screens.count)
		}
	})
}

// scriptConn is a net.Conn whose reads replay a transcript (Screen Sharing → phone) and whose writes are captured
// (phone → Screen Sharing). Only Read/Write/Close are used by the tee.
type scriptConn struct {
	net.Conn
	r      *bytes.Reader
	w      bytes.Buffer
	closed bool
}

func (s *scriptConn) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *scriptConn) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *scriptConn) Close() error                { s.closed = true; return nil }

func TestScreenLoginObserveTee(t *testing.T) {
	logins := newScreenLogins()
	serverBytes := bytesJoin(rfbVersion, []byte{1}, []byte{rfbSecNone}, u32(0))
	clientBytes := bytesJoin(rfbVersion, []byte{rfbSecNone})
	sc := &scriptConn{r: bytes.NewReader(serverBytes)}
	wrapped := logins.observe("K", sc)

	// Drain the server direction (tees into the observer), then feed the client direction.
	_, _ = io.Copy(io.Discard, wrapped)
	if _, err := wrapped.Write(clientBytes); err != nil {
		t.Fatalf("write: %v", err)
	}

	waitWithin(t, 2*time.Second, "pair to become signed-in", func() bool { return logins.signedIn("K") })

	wrapped.Close()
	if !sc.closed {
		t.Fatalf("underlying conn not closed")
	}
	if logins.signedIn("K") {
		t.Fatalf("pair should not be signed-in after the RFB stream closed")
	}
}

// fakeSession stands in for the node core's screenport.Session.
type fakeSession struct {
	hasVideo      bool
	reattachOK    bool
	relay         io.ReadWriteCloser
	reattachVideo []bool
}

func (s *fakeSession) Video(_ io.ReadWriteCloser) (io.ReadWriteCloser, bool) { return nil, false }
func (s *fakeSession) HasVideo() bool                                        { return s.hasVideo }
func (s *fakeSession) Reattach(video bool) (io.ReadWriteCloser, bool) {
	s.reattachVideo = append(s.reattachVideo, video)
	return s.relay, s.reattachOK
}

// fakeStreamHost records the mux operations Reattach drives.
type fakeStreamHost struct {
	opens  []string
	starts []string
	aborts []string
}

func (h *fakeStreamHost) Open(id string) error { h.opens = append(h.opens, id); return nil }
func (h *fakeStreamHost) Start(id string, _ io.ReadWriteCloser) {
	h.starts = append(h.starts, id)
}
func (h *fakeStreamHost) Abort(id string, _ error) { h.aborts = append(h.aborts, id) }

// screen.dial joins the pair's session only when the phone asked for it and the core registry has the session;
// otherwise the helper starts raw. A relay rejoining video needs a live video channel. This is the white-box half of
// the root screenlink test, moved with the service.
func TestDialJoinsTheSession(t *testing.T) {
	sess := &fakeSession{}
	n := &Service{
		screens: newScreenLogins(),
		session: func(pair string) screenport.Session {
			if pair == "K" {
				return sess
			}
			return nil
		},
	}
	var gotLink []bool
	n.screenStart = func(_ context.Context, _, _ string, _, link, _ bool, _ func()) (bool, error) {
		gotLink = append(gotLink, link)
		return link, nil
	}
	for _, tc := range []struct {
		pair string
		link bool
		want bool
	}{{"K", true, true}, {"K", false, false}, {"absent", true, false}} {
		n.screens.mu.Lock()
		if n.screens.byID[tc.pair] == nil {
			n.screens.byID[tc.pair] = &screenPair{result: rfbLoginSignedIn, open: true}
		}
		n.screens.count = 0
		n.screens.mu.Unlock()
		body, _ := json.Marshal(map[string]any{"id": "v", "pair": tc.pair, "link": tc.link})
		res, err := n.Dial(context.Background(), body)
		if err != nil {
			t.Fatal(err)
		}
		if got := res.(map[string]any)["link"] == 1; got != tc.want {
			t.Fatalf("pair %s link %v: answer %v", tc.pair, tc.link, res)
		}
	}
	if len(gotLink) != 3 || !gotLink[0] || gotLink[1] || gotLink[2] {
		t.Fatalf("screenStart was asked for link %v", gotLink)
	}

	// A video relay rejoined a session with no live video channel: session_gone, nothing opened.
	body, _ := json.Marshal(map[string]any{"id": "v2", "pair": "K", "link": true, "attach": true})
	if _, err := n.Dial(context.Background(), body); dialErrCode(t, err) != "session_gone" {
		t.Fatal("a video relay rejoined a session with no live video")
	}
}

// Reattach with a live video channel opens the stream id, resumes the session's video relay and starts it.
func TestReattachVideo(t *testing.T) {
	relay := &scriptConn{r: bytes.NewReader(nil)}
	host := &fakeStreamHost{}
	sess := &fakeSession{hasVideo: true, reattachOK: true, relay: relay}
	n := &Service{streams: host, session: func(string) screenport.Session { return sess }}
	res, err := n.Reattach("v9", "K", true)
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["link"] != 1 {
		t.Fatalf("answer %v", res)
	}
	if len(host.opens) != 1 || host.opens[0] != "v9" || len(host.starts) != 1 || host.starts[0] != "v9" {
		t.Fatalf("mux calls opens=%v starts=%v", host.opens, host.starts)
	}
	if len(sess.reattachVideo) != 1 || !sess.reattachVideo[0] {
		t.Fatalf("Reattach(video) calls %v", sess.reattachVideo)
	}
}

// A session whose relay is gone aborts the stream and answers session_gone.
func TestReattachGoneRelayAborts(t *testing.T) {
	host := &fakeStreamHost{}
	sess := &fakeSession{hasVideo: true, reattachOK: false}
	n := &Service{streams: host, session: func(string) screenport.Session { return sess }}
	if _, err := n.Reattach("v9", "K", true); dialErrCode(t, err) != "session_gone" {
		t.Fatalf("err = %v, want session_gone", err)
	}
	if len(host.aborts) != 1 || host.aborts[0] != "v9" {
		t.Fatalf("aborts = %v", host.aborts)
	}
}
