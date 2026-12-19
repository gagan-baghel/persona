package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func silentHub(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	meshNoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			context.AfterFunc(t.Context(), func() { _ = conn.Close() })
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	peerCLIHubAt(t, port)
	return port
}

func servePeerCLI(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	meshNoError(t, err)
	peerCLIHubAt(t, port)
	return port
}

func peerCLIHubAt(t *testing.T, port string) {
	t.Helper()
	home := peerCLIHome(t)
	meshNoError(t, os.MkdirAll(filepath.Join(home, ".persona"), 0o700))
	meshNoError(t, os.WriteFile(filepath.Join(home, ".persona", "hub.json"), []byte(`{"listen":"127.0.0.1:`+port+`","token":"t"}`), 0o600))
}

func peerCLIHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", "")
	t.Setenv("PERSONA_LISTEN", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func within(t *testing.T, limit time.Duration, name string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("%s still waits on a hub that never answers after %s", name, limit)
		return nil
	}
}

// `hub pair --peer` and `hub peer …` on a hub that takes the connection and never answers: Ctrl-C (the command's
// context) ends them at once, and without it they end after adminCallLimit instead of waiting forever.
func TestPeerCommandsOnAHubThatNeverAnswers(t *testing.T) {
	port := silentHub(t)
	setLimit := func(t *testing.T, d time.Duration) {
		saved := adminCallLimit
		adminCallLimit = d
		t.Cleanup(func() { adminCallLimit = saved })
	}
	peer := func(input string, args ...string) func(context.Context) error {
		return func(ctx context.Context) error { return PeerCommand(ctx, args, strings.NewReader(input), io.Discard) }
	}
	for name, run := range map[string]func(context.Context) error{
		"pair --peer": PairPeer, "peer list": peer("", "list"), "peer center": peer("", "center", "--confirm"),
		"peer add -": peer("persona://peer?code=x\n", "add", "-"),
	} {
		t.Run(name+" stopped", func(t *testing.T) {
			setLimit(t, time.Minute)
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(200*time.Millisecond, cancel)
			if err := within(t, 2*time.Second, name, func() error { return run(ctx) }); !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v, want context.Canceled", name, err)
			}
		})
		t.Run(name+" out of time", func(t *testing.T) {
			setLimit(t, 300*time.Millisecond)
			if err := within(t, 3*time.Second, name, func() error { return run(context.Background()) }); err == nil || !strings.Contains(err.Error(), "did not answer within") || !strings.Contains(err.Error(), port) {
				t.Errorf("%s: %v, want the hub on port %s not answering", name, err, port)
			}
		})
	}
}

// `peer list` prints other hubs' names, ids and addresses: a discovered hub's come from an mDNS advert any host on the
// LAN can send, a paired one's from that hub. Every control character is shown, not sent to the terminal, and each
// hub stays on one line, so a hostile name cannot run terminal sequences or print a fake line.
func TestPeerListPrintsOtherHubsTextInert(t *testing.T) {
	const hostile = `Office\u001b]0;pwned\u0007\r\nfake line`
	var mu sync.Mutex
	var accept string
	servePeerCLI(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		accept = r.Header.Get("Accept-Language")
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/admin/cli/peers":
			io.WriteString(w, `{"peers":[{"hub_id":"h1\u009b2J","name":"`+hostile+`","state":"offline","error":"dial\u001b[31m\nfailed","machines":1,"role":"member"}],`+
				`"discovered":[{"hub_id":"h2","name":"`+hostile+`","addresses":["https://192.0.2.6:18662\u0007"],"fp":""}]}`)
		case "/api/v1/admin/cli/mesh":
			io.WriteString(w, `{"role":"member","term":3,"center":{"hub_id":"h1","name":"`+hostile+`","online":true}}`)
		default:
			http.NotFound(w, r)
		}
	})
	const name = "Office<ESC>]0;pwned<U+0007><U+000D><U+000A>fake line"
	for _, tt := range []struct {
		lang string
		want []string
	}{
		{"zh-Hans", []string{"中心是「" + name + "」（h1，", "h1<U+009B>2J  " + name + "  成员  连不上：dial<ESC>[31m<U+000A>failed  1 台电脑\n", "局域网里发现：h2  " + name + "  https://192.0.2.6:18662<U+0007>\n"}},
		{"en", []string{"The primary hub is “" + name + "” (h1, online, term 3).", "h1<U+009B>2J  " + name + "  member  unreachable: dial<ESC>[31m<U+000A>failed  1 computer\n", "Found on the local network: h2  " + name + "  https://192.0.2.6:18662<U+0007>\n"}},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			t.Setenv("PERSONA_LANG", tt.lang)
			var out strings.Builder
			meshNoError(t, PeerCommand(context.Background(), []string{"list"}, strings.NewReader(""), &out))
			got := out.String()
			if strings.ContainsFunc(got, func(r rune) bool { return r != '\n' && unicode.Is(unicode.Cc, r) }) {
				t.Errorf("raw control characters in %q", got)
			}
			if n := strings.Count(got, "\n"); n != 3 || strings.Contains(got, "\nfake line") {
				t.Errorf("%d lines, want 3 and no injected line: %q", n, got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in %q", want, got)
				}
			}
			mu.Lock()
			gotAccept := accept
			mu.Unlock()
			if gotAccept != tt.lang {
				t.Errorf("asked the hub for %q, want %q", gotAccept, tt.lang)
			}
		})
	}
}

// `peer center` adds the --confirm hint by the hub's code, not by its text, so it still does in any language (#5520).
func TestPeerCenterAsksForConfirmByCode(t *testing.T) {
	servePeerCLI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		body := `{"error":"Can’t reach that hub","code":"unreachable"}`
		if strings.HasSuffix(r.URL.Path, "/h-confirm/center") {
			body = `{"error":"The current primary hub can’t be reached","code":"confirm_required"}`
		}
		io.WriteString(w, body)
	})
	t.Setenv("PERSONA_LANG", "en")
	err := PeerCommand(context.Background(), []string{"center", "h-confirm"}, strings.NewReader(""), io.Discard)
	var refused *adminCallError
	if err == nil || err.Error() != "The hub answered 409: The current primary hub can’t be reached (add --confirm to go ahead)" || !errors.As(err, &refused) || refused.status != http.StatusConflict {
		t.Fatalf("confirm_required: %v (%#v)", err, refused)
	}
	if err = PeerCommand(context.Background(), []string{"center", "h-other"}, strings.NewReader(""), io.Discard); err == nil || strings.Contains(err.Error(), "--confirm") {
		t.Fatalf("unreachable: %v", err)
	}
}
func TestPeerAddStopsWaitingForStdin(t *testing.T) {
	silentHub(t)
	stdin, w := io.Pipe()
	t.Cleanup(func() { w.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	if err := within(t, 2*time.Second, "peer add -", func() error { return PeerCommand(ctx, []string{"add", "-"}, stdin, io.Discard) }); !errors.Is(err, context.Canceled) {
		t.Errorf("peer add -: %v, want context.Canceled", err)
	}
}

// The peer commands refuse words they would otherwise drop or misread, as a usage mistake (exit 2), before reading
// or creating hub.json.
func TestPeerArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{nil, false}, {[]string{"bogus"}, false}, {[]string{"list"}, true}, {[]string{"list", "x"}, false}, {[]string{"list", "--all"}, false},
		{[]string{"add"}, false}, {[]string{"add", "persona://peer?code=x"}, true}, {[]string{"add", "-"}, true}, {[]string{"add", "a", "b"}, false}, {[]string{"add", "--code"}, false},
		{[]string{"remove"}, false}, {[]string{"remove", "hub-abc123"}, true}, {[]string{"remove", "hub-abc123", "hub-def456"}, false}, {[]string{"remove", "--force"}, false},
		{[]string{"center"}, true}, {[]string{"center", "--confirm"}, true}, {[]string{"center", "hub-abc123"}, true}, {[]string{"center", "--confirm", "hub-abc123"}, true},
		{[]string{"center", "hub-abc123", "--confirm"}, true}, {[]string{"center", "a", "b"}, false}, {[]string{"center", "--bogus"}, false}, {[]string{"center", "-confirm"}, false}, {[]string{"center", "hub-abc123", "--yes"}, false},
	} {
		err := checkPeerArgs(tc.args)
		var ue clitext.UsageError
		switch {
		case tc.ok && err != nil:
			t.Errorf("peer %q: %v, want it accepted", tc.args, err)
		case !tc.ok && !errors.As(err, &ue):
			t.Errorf("peer %q: %v, want a usage mistake", tc.args, err)
		}
	}
	home := peerCLIHome(t)
	var ue clitext.UsageError
	if err := PeerCommand(context.Background(), []string{"center", "a", "b"}, strings.NewReader(""), io.Discard); !errors.As(err, &ue) {
		t.Fatalf("peer center a b: %v, want a usage mistake", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".persona", "hub.json")); !os.IsNotExist(err) {
		t.Errorf("a usage mistake touched hub.json: %v", err)
	}
}

func TestPeerHelp(t *testing.T) {
	home := peerCLIHome(t)
	for _, args := range [][]string{{"-h"}, {"--help"}, {"help"}, {"list", "-h"}, {"add", "--help"}, {"center", "hub-abc123", "-h"}} {
		var out strings.Builder
		if err := PeerCommand(context.Background(), args, strings.NewReader(""), &out); err != nil || out.String() != clitext.Named(peerUsage)+"\n" {
			t.Errorf("peer %q: err=%v out=%q", args, err, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".persona", "hub.json")); !os.IsNotExist(err) {
		t.Errorf("peer help touched hub.json: %v", err)
	}
}

func TestPeerListAndAdminSplitFoldedAndDerived(t *testing.T) {
	h := newTestHub(t)
	h.mesh.peers = map[string]db.Peer{"hub-m": {HubID: "hub-m", Name: "Member"}, "hub-f": {HubID: "hub-f", Name: "Folded"}}
	h.mesh.records = map[string]*hubRecord{
		"hub-m": {HubID: "hub-m", Name: "Member", Machines: []recMachine{{ID: "shared"}, {ID: "relayed"}}},
		"hub-f": {HubID: "hub-f", Name: "Folded", Machines: []recMachine{{ID: "only-direct"}}},
	}
	direct := newMachine(h, MachineConfig{ID: "shared", Kind: "link"})
	direct.paths = []devicewire.PathInfo{{Via: "link", HubID: "center", ID: "shared", OK: true, Active: true}, {Via: viaHub, HubID: "hub-m", ID: "shared", OK: true}, {Via: viaHub, HubID: "hub-f", ID: "only-direct", OK: true}}
	derived := newMachine(h, MachineConfig{ID: "relayed", Kind: viaHub})
	derived.derived, derived.paths = true, []devicewire.PathInfo{{Via: viaHub, HubID: "hub-m", ID: "relayed", OK: true, Active: true}}
	h.machines, h.byID = []*Machine{direct, derived}, map[string]*Machine{"shared": direct, "relayed": derived}

	mux := http.NewServeMux()
	h.registerPeerAdmin(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/peers", nil))
	var resp struct {
		Peers []peerItem `json:"peers"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Peers) != 2 ||
		resp.Peers[0].Machines != 1 || resp.Peers[0].MachinesDirect != 1 || resp.Peers[0].MachinesRelayed != 0 ||
		resp.Peers[1].Machines != 2 || resp.Peers[1].MachinesDirect != 1 || resp.Peers[1].MachinesRelayed != 1 {
		t.Fatalf("GET /api/v1/admin/peers (%d): %s", rec.Code, rec.Body.String())
	}
	servePeerCLI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/admin/cli/peers" {
			_, _ = w.Write(rec.Body.Bytes())
		} else if r.URL.Path == "/api/v1/admin/cli/mesh" {
			io.WriteString(w, `{"role":"center","term":2,"center":{"hub_id":"center","name":"Center","online":true}}`)
		} else {
			http.NotFound(w, r)
		}
	})
	t.Setenv("PERSONA_LANG", "en")
	var out strings.Builder
	meshNoError(t, PeerCommand(context.Background(), []string{"list"}, strings.NewReader(""), &out))
	for _, want := range []string{"1 computer, reached directly here\n", "2 computers (1 relayed, 1 reached directly here)\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}
