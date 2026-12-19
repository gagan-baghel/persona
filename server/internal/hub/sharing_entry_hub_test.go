package hub

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func writeSyntheticShareSite(t *testing.T, dir string) {
	t.Helper()
	shareDir := filepath.Join(dir, "web", "public-share")
	assetsDir := filepath.Join(shareDir, "share-assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	html := `<!doctype html><html><head><title>Persona</title></head><body><main id="viewer"></main></body></html>`
	if err := os.WriteFile(filepath.Join(shareDir, "index.html"), []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "viewer.js"), []byte(`console.log("share");`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte(`<!doctype html><title>Persona App</title>`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A hub behind a private network paired with a public entry hub defaults to the entry hub's public address for
// conversation sharing: anonymous visitors open /share/<token>, /share-assets/*, and /api/public/agent-shares/<token>
// through that entry hub with strict CSP/noindex/no-credentials while the Persona app stays served at "/".
// Setting an optional separate sharing domain switches the entry hub to dedicated isolation on that domain.
func TestSharingDefaultOriginAndPublicViewerThroughEntryHub(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	centerStore := setupTestDB(t)
	memberStore := newMeshStore()

	startHub := func(id, name, publicURL, masterToken string, st Store) *artifactMeshNode {
		t.Helper()
		dir := t.TempDir()
		writeSyntheticShareSite(t, dir)
		cfg := defaultConfig()
		cfg.dir = dir
		cfg.Name = name
		cfg.PublicURL = publicURL
		cfg.Token = masterToken
		off := false
		cfg.Mesh.Discovery = &off
		cfg.Mesh.PathSwitchSeconds = 1

		h := &Hub{
			cfg:     cfg,
			version: "test",
			logger:  log.New(io.Discard, "", 0),
			byID:    map[string]*Machine{},
			clients: map[*client]struct{}{},
			calls:   map[string]chan proto.ToolResult{},
			push:    newPusher(dir, nil, func(string, ...any) {}),
			store:   st,
		}
		h.live = newLiveActivities(h)
		h.push.hubID = h.hubID
		h.public.id = id
		setAdmin(h, AdminConfig{Access: accessAny})

		srv := httptest.NewTLSServer(h.routes())
		port := srv.Listener.Addr().(*net.TCPAddr).Port
		h.public.mu.Lock()
		h.public.port, h.public.fp = port, link.Pin(srv.Certificate())
		h.public.endpoints = []Endpoint{{URL: srv.URL, Kind: "lan", Port: port, Scheme: "https"}}
		h.public.mu.Unlock()

		nodeCtx, nodeCancel := context.WithCancel(context.Background())
		h.linkPing = [2]time.Duration{300 * time.Millisecond, 2 * time.Second}
		h.initMesh(nodeCtx)
		h.mesh.mu.Lock()
		h.mesh.ping = [2]time.Duration{300 * time.Millisecond, 2 * time.Second}
		h.mesh.mu.Unlock()
		h.startMesh(nodeCtx)

		n := &artifactMeshNode{h: h, srv: srv, cancel: nodeCancel}
		t.Cleanup(n.stop)
		return n
	}

	centerID := "center-" + randomHex(6)
	memberID := "entry-" + randomHex(6)
	const entryOrigin = "https://entry.example.test"
	const entryHost = "entry.example.test"

	// Primary hub sits on a private LAN address; entry hub holds the public address the owner uses.
	lanURL := "http://" + netip.AddrFrom4([4]byte{192, 168, 1, 10}).String() + ":18660"
	center := startHub(centerID, "PrivatePrimary", lanURL, "center-master-"+randomHex(4), centerStore)
	entry := startHub(memberID, "PublicEntry", entryOrigin, "entry-master-"+randomHex(4), memberStore)

	// Enroll one device token on the primary hub for authenticated API checks through the entry hub.
	ownerTok := "tok-entry-owner-" + rand.Text()
	if err := centerStore.CreateDeviceToken(ctx, db.DeviceToken{ID: "dev-entry-owner", Name: "Owner Laptop", Kind: "web", Role: roleFull}, hashToken(ownerTok)); err != nil {
		t.Fatal(err)
	}
	if err := centerStore.SaveBusIdentity(ctx, db.BusIdentity{ID: devicesOwner, Role: "manager", Name: "Synthetic manager"}, "synthetic-manager-hash"); err != nil {
		t.Fatal(err)
	}
	const machine = "synthetic-entry-machine"
	center.h.cfg.Machines = []MachineConfig{{ID: machine, Kind: "local"}}
	center.h.byID[machine] = &Machine{cfg: MachineConfig{ID: machine}}
	route, err := centerStore.ShareRouting(ctx, centerID, machine, devicesOwner)
	if err != nil {
		t.Fatal(err)
	}
	rawToken := make([]byte, 48)
	copy(rawToken, route.Handle)
	if _, err := rand.Read(rawToken[16:]); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(rawToken)

	// Wire a sharing-capable manager on the primary hub's bus.
	hubIn, managerOut := io.Pipe()
	managerIn, hubOut := io.Pipe()
	hp, mp := rpc.New("synthetic-hub", hubOut), rpc.New("synthetic-manager", managerOut)
	var mu sync.Mutex
	var captured []assistantwire.HTTPRequest
	mp.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		var req assistantwire.HTTPRequest
		if method != assistantwire.MethodHTTP || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("unexpected request")
		}
		mu.Lock()
		captured = append(captured, req)
		mu.Unlock()
		res := assistantwire.HTTPResponse{
			Status:         http.StatusOK,
			ShareAuthority: &route.Authority,
			Header:         map[string][]string{"Set-Cookie": {"manager_secret=1"}},
			Body:           []byte(`{"revision":1,"content_version":1,"title":"Kyoto Trip","messages":[{"message_id":"m1","role":"user","text":"Hello"}],"next_cursor":null}`),
		}
		if strings.Contains(req.Query, "meta=1") {
			res.Body = []byte(`{"title":"Kyoto Trip"}`)
		}
		return res, nil
	}
	go hp.Serve(ctx, hubIn)
	go mp.Serve(ctx, managerIn)
	t.Cleanup(func() {
		hp.Close(io.EOF)
		mp.Close(io.EOF)
		hubIn.Close()
		managerIn.Close()
		hubOut.Close()
		managerOut.Close()
	})
	center.h.bus.mu.Lock()
	center.h.bus.current = map[string]*busConn{devicesOwner: {peer: hp, presence: busPresence{Capabilities: []string{devicewire.SharingCapability}}}}
	center.h.bus.mu.Unlock()

	// Pair the entry hub to the private primary hub and wait for sharing origin discovery + propagation.
	joinCtx, joinCancel := context.WithTimeout(ctx, 10*time.Second)
	defer joinCancel()
	code, err := center.h.newPeerCode(joinCtx)
	meshNoError(t, err)
	if _, err := entry.h.joinPeer(joinCtx, code.Code); err != nil {
		t.Fatalf("joinPeer: %v", err)
	}
	eventually(t, 15*time.Second, "entry hub discovers default sharing origin", func() bool {
		if entry.h.centerID() != centerID || !entry.h.isMember() || !center.h.isCenter() {
			return false
		}
		if center.h.sharingOrigin() != entryOrigin {
			return false
		}
		origin, dedicated := entry.h.sharingDispatchTarget()
		return origin == entryOrigin && !dedicated
	})

	if got := center.h.devicesConfigFor(devicesOwner).SharePublicOrigin; got != entryOrigin {
		t.Fatalf("manager SharePublicOrigin = %q, want %q", got, entryOrigin)
	}

	// Owner's browser hitting GET /api/v1/sharing/site through the entry hub sees the entry hub's address as default.
	resp, body := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/api/v1/sharing/site", ownerTok, "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/sharing/site via entry hub = %d %s", resp.StatusCode, string(body))
	}
	var site map[string]any
	if err := json.Unmarshal(body, &site); err != nil {
		t.Fatal(err)
	}
	if site["origin"] != entryOrigin || site["default_origin"] != entryOrigin || site["source"] != "default" || site["ready"] != true || site["can_edit"] != true {
		t.Fatalf("entry hub sharing site = %v", site)
	}

	// Anonymous visitor opens /share/<token> through the entry hub; caller cookies/tokens are neither needed nor exposed.
	shareResp, shareBody := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/share/"+token, "", "", nil, map[string]string{
		"Accept":        "text/html",
		"Cookie":        "persona_admin=do-not-forward",
		"Authorization": "Bearer do-not-forward",
	})
	if shareResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /share/<token> via entry hub = %d %s", shareResp.StatusCode, string(shareBody))
	}
	if !strings.Contains(string(shareBody), "<title>Kyoto Trip — Persona</title>") {
		t.Fatalf("share HTML missing injected title: %s", string(shareBody))
	}
	if !strings.Contains(shareResp.Header.Get("Content-Security-Policy"), "script-src 'self'") ||
		!strings.Contains(shareResp.Header.Get("X-Robots-Tag"), "noindex") ||
		shareResp.Header.Get("Referrer-Policy") != "no-referrer" ||
		shareResp.Header.Get("Cache-Control") != "no-store" ||
		shareResp.Header.Get("X-Frame-Options") != "DENY" ||
		shareResp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("missing zero-cost headers on entry-hub share page: %v", shareResp.Header)
	}

	// Viewer assets and anonymous JSON API work through the entry hub, stripping cookies/auth before relay.
	assetResp, _ := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/share-assets/viewer.js", "", "", nil, nil)
	if assetResp.StatusCode != http.StatusOK || !strings.Contains(assetResp.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("GET /share-assets/viewer.js via entry hub = %d %v", assetResp.StatusCode, assetResp.Header)
	}
	apiResp, apiBody := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, publicSharePrefix+token, "", "", nil, map[string]string{
		"Cookie":        "persona_admin=do-not-forward",
		"Authorization": "Bearer do-not-forward",
	})
	if apiResp.StatusCode != http.StatusOK || !strings.Contains(string(apiBody), `"Kyoto Trip"`) {
		t.Fatalf("GET public share API via entry hub = %d %s", apiResp.StatusCode, string(apiBody))
	}
	if apiResp.Header.Get("Set-Cookie") != "" || !strings.Contains(apiResp.Header.Get("X-Robots-Tag"), "noindex") {
		t.Fatalf("public share API headers leaked/missing: %v", apiResp.Header)
	}
	mu.Lock()
	if len(captured) < 2 {
		mu.Unlock()
		t.Fatalf("expected metadata + content relays, got %d", len(captured))
	}
	for _, req := range captured {
		if req.Caller == nil || req.Caller.Kind != devicewire.CallerKindAnonymous {
			mu.Unlock()
			t.Fatalf("expected anonymous caller on relayed public share, got %+v", req.Caller)
		}
		if req.Header["Cookie"] != nil || req.Header["Authorization"] != nil {
			mu.Unlock()
			t.Fatalf("credentials leaked into public share relay: %+v", req.Header)
		}
	}
	mu.Unlock()

	// The Persona app root "/" on the entry hub still serves the app, while invalid share paths return 404 (not app SPA).
	appResp, appBody := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/", "", "", nil, nil)
	if appResp.StatusCode != http.StatusOK || !strings.Contains(string(appBody), "Persona App") {
		t.Fatalf("entry hub app root broken: %d %s", appResp.StatusCode, string(appBody))
	}
	badResp, _ := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/share/not-a-valid-token", "", "", nil, nil)
	if badResp.StatusCode != http.StatusNotFound || !strings.Contains(badResp.Header.Get("X-Robots-Tag"), "noindex") {
		t.Fatalf("invalid share path on entry hub = %d %v", badResp.StatusCode, badResp.Header)
	}

	// Optional explicit separate sharing domain propagates to the entry hub in dedicated mode.
	const separateOrigin = "https://share.example.test"
	const separateHost = "share.example.test"
	putResp, putBody := doArtifactNodeReq(t, entry, entryHost, http.MethodPut, "/api/v1/sharing/site", ownerTok, "application/json", []byte(`{"origin":"`+separateOrigin+`"}`), map[string]string{
		"Origin": entryOrigin,
	})
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT separate sharing origin via entry hub = %d %s", putResp.StatusCode, string(putBody))
	}
	eventually(t, 15*time.Second, "entry hub receives dedicated separate sharing origin", func() bool {
		origin, dedicated := entry.h.sharingDispatchTarget()
		return origin == separateOrigin && dedicated
	})
	sepShareResp, _ := doArtifactNodeReq(t, entry, separateHost, http.MethodGet, "/share/"+token, "", "", nil, nil)
	if sepShareResp.StatusCode != http.StatusOK {
		t.Fatalf("dedicated share domain /share/<token> via entry hub = %d", sepShareResp.StatusCode)
	}
	sepRootResp, _ := doArtifactNodeReq(t, entry, separateHost, http.MethodGet, "/", "", "", nil, nil)
	if sepRootResp.StatusCode != http.StatusNotFound {
		t.Fatalf("dedicated share domain root fell through = %d, want 404", sepRootResp.StatusCode)
	}
	oldHostShareResp, _ := doArtifactNodeReq(t, entry, entryHost, http.MethodGet, "/share/"+token, "", "", nil, nil)
	if oldHostShareResp.StatusCode != http.StatusNotFound {
		t.Fatalf("app host served /share/<token> while dedicated domain was active = %d, want 404", oldHostShareResp.StatusCode)
	}
}
