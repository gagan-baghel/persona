package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testOrigin = "https://hub.example"

func testConfig(t *testing.T, guacamoleURL string) config {
	t.Helper()
	keys := map[string]any{
		"viewer_url":      testOrigin + viewerSuffix,
		"guacamole_url":   guacamoleURL,
		"json_secret_key": strings.Repeat("ab", 16),
		"targets": map[string]rdpTarget{
			"desktop-one": {"desktop.example", 3389, "rdp-user", "example-password", "", strings.Repeat("cd", 32)},
			"desktop-two": {"other.example", 3390, "rdp-user", "other-password", "", strings.Repeat("EF:", 31) + "EF"},
		},
	}
	body, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Targets["desktop-two"].CertFingerprint; got != strings.Repeat("ef:", 31)+"ef" {
		t.Fatalf("colon-delimited pin was not normalized: %q", got)
	}
	return cfg
}

func launchRequest(machine, role, device, origin string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/launch", strings.NewReader(machine))
	r.Header.Set("X-Persona-Role", role)
	r.Header.Set("X-Persona-Device", device)
	r.Header.Set("Origin", origin)
	return r
}

func issueGrant(t *testing.T, g *gateway, machine string) string {
	t.Helper()
	w := httptest.NewRecorder()
	g.ServeHTTP(w, launchRequest(fmt.Sprintf(`{"machine":%q}`, machine), "full", "dev_browser", testOrigin))
	var response map[string]string
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
		len(response) != 1 || len(response["grant"]) != 43 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("launch response status %d: %s", w.Code, w.Body)
	}
	return response["grant"]
}

func TestLaunchAuthorization(t *testing.T) {
	var checked atomic.Int32
	g := newGateway(testConfig(t, "https://guacamole.example/guacamole"), func(_ context.Context, id string) (bool, error) {
		checked.Add(1)
		return id == "desktop-one", nil
	})
	for _, tc := range []struct {
		name, body, role, device, origin string
		want                             int
	}{
		{"unauthenticated", `{"machine":"desktop-one"}`, "", "", testOrigin, 403},
		{"restricted", `{"machine":"desktop-one"}`, "answer", "dev_watch", testOrigin, 403},
		{"pairing code", `{"machine":"desktop-one"}`, "full", "pair_setup", testOrigin, 403},
		{"master", `{"machine":"desktop-one"}`, "full", "", testOrigin, 403},
		{"extension", `{"machine":"desktop-one"}`, "extension", "extension:peer", testOrigin, 403},
		{"cross origin", `{"machine":"desktop-one"}`, "full", "dev_browser", "https://elsewhere.example", 403},
		{"missing origin", `{"machine":"desktop-one"}`, "full", "dev_browser", "", 403},
		{"unmapped", `{"machine":"new-desktop"}`, "full", "dev_browser", testOrigin, 404},
		{"target override", `{"machine":"desktop-one","hostname":"unmapped.example"}`, "full", "dev_browser", testOrigin, 400},
		{"trailing body", `{"machine":"desktop-one"}{}`, "full", "dev_browser", testOrigin, 400},
		{"offline", `{"machine":"desktop-two"}`, "full", "dev_browser", testOrigin, 409},
		{"available", `{"machine":"desktop-one"}`, "full", "dev_browser", testOrigin, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			g.ServeHTTP(w, launchRequest(tc.body, tc.role, tc.device, tc.origin))
			if w.Code != tc.want {
				t.Fatalf("launch got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
	if checked.Load() != 2 {
		t.Fatalf("machine lookup count %d, want 2", checked.Load())
	}
}

func TestGrantExpiryAndConcurrentUse(t *testing.T) {
	g := newGateway(testConfig(t, "https://guacamole.example/guacamole"), func(context.Context, string) (bool, error) {
		return true, nil
	})
	now := time.Now()
	g.now = func() time.Time { return now }
	expired := issueGrant(t, g, "desktop-one")
	now = now.Add(grantLifetime)
	if _, ok := g.consume(expired, "dev_browser"); ok {
		t.Fatal("expired grant was accepted")
	}
	key := issueGrant(t, g, "desktop-two")
	if _, ok := g.consume(key, "dev_another"); ok {
		t.Fatal("another device redeemed the grant")
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, ok := g.consume(key, "dev_browser"); ok {
				if id != "desktop-two" {
					t.Errorf("grant changed machine to %q", id)
				}
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("grant redeemed %d times, want 1", successes.Load())
	}
}

func tunnelRequest(t *testing.T, base, grant string) *http.Request {
	t.Helper()
	q := url.Values{
		"grant": {grant}, "GUAC_WIDTH": {"1024"}, "GUAC_HEIGHT": {"768"}, "GUAC_DPI": {"96"},
		"GUAC_ID": {"other-desktop"}, "GUAC_TYPE": {"g"}, "GUAC_DATA_SOURCE": {"other"},
		"machine": {"desktop-two"}, "token": {"browser-token"},
	}
	r, err := http.NewRequest(http.MethodGet, base+"/tunnel?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Persona-Role", "full")
	r.Header.Set("X-Persona-Device", "dev_browser")
	r.Header.Set("Origin", testOrigin)
	r.Header.Set("Cookie", "browser-cookie=value")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Sec-WebSocket-Protocol", guacamoleProto)
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	return r
}

func TestGatewayPinsGuacamoleSession(t *testing.T) {
	const token = "guacamole-session-token"
	closed := make(chan struct{}, 1)
	secret := [16]byte(bytes.Repeat([]byte{0xab}, 16))
	guac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /guacamole/api/tokens":
			verifyGuacamoleClaim(t, secret, r.FormValue("data"))
			writeJSON(w, http.StatusOK, map[string]string{"authToken": token, "dataSource": "json"})
		case "GET /guacamole/api/session/data/json/connections":
			if r.URL.Query().Get("token") != token {
				t.Error("connections requested with the wrong token")
			}
			writeJSON(w, http.StatusOK, map[string]map[string]string{
				"allowed-desktop": {"name": connectionName, "protocol": "rdp"},
			})
		case "GET /guacamole/websocket-tunnel":
			q := r.URL.Query()
			if len(q) != 7 || q.Get("token") != token || q.Get("GUAC_ID") != "allowed-desktop" ||
				q.Get("GUAC_DATA_SOURCE") != "json" || q.Get("GUAC_TYPE") != "c" || q.Get("GUAC_WIDTH") != "1024" ||
				r.Header.Get("Cookie") != "" || r.Header.Get("X-Persona-Device") != "" ||
				r.Header.Get("Sec-WebSocket-Protocol") != guacamoleProto {
				t.Errorf("unexpected tunnel query or browser header: %v", q)
			}
			sendTestFrame(t, w, r)
		case "DELETE /guacamole/api/tokens/" + token:
			w.WriteHeader(http.StatusNoContent)
			closed <- struct{}{}
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer guac.Close()
	var online atomic.Bool
	online.Store(true)
	g := newGateway(testConfig(t, guac.URL+"/guacamole"), func(_ context.Context, machine string) (bool, error) {
		return online.Load() && machine == "desktop-one", nil
	})
	viewer := httptest.NewServer(g)
	defer viewer.Close()

	key := issueGrant(t, g, "desktop-one")
	online.Store(false)
	r := tunnelRequest(t, viewer.URL, key)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("machine that went offline got %d, want 409", w.Code)
	}

	online.Store(true)
	key = issueGrant(t, g, "desktop-one")
	response, err := viewer.Client().Do(tunnelRequest(t, viewer.URL, key))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusSwitchingProtocols ||
		response.Header.Get("Sec-WebSocket-Protocol") != guacamoleProto || response.Header.Get("Set-Cookie") != "" {
		t.Fatalf("invalid upgrade: %d %v", response.StatusCode, response.Header)
	}
	frame := make([]byte, 4)
	if _, err := io.ReadFull(response.Body, frame); err != nil || !bytes.Equal(frame, []byte{0x81, 0x02, 'o', 'k'}) {
		t.Fatalf("proxied WebSocket frame %q, %v", frame, err)
	}
	_ = response.Body.Close()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Guacamole session was not invalidated on disconnect")
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, tunnelRequest(t, viewer.URL, key))
	if w.Code != http.StatusForbidden {
		t.Fatalf("replay got %d, want 403", w.Code)
	}
}

func verifyGuacamoleClaim(t *testing.T, secret [16]byte, payload string) {
	t.Helper()
	signed, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(signed) <= sha256.Size || len(signed)%aes.BlockSize != 0 {
		t.Errorf("invalid encrypted Guacamole claim: %v", err)
		return
	}
	block, err := aes.NewCipher(secret[:])
	if err != nil {
		t.Error(err)
		return
	}
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(signed, signed)
	pad := int(signed[len(signed)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(signed[len(signed)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		t.Error("invalid Guacamole claim padding")
		return
	}
	plain := signed[sha256.Size : len(signed)-pad]
	mac := hmac.New(sha256.New, secret[:])
	mac.Write(plain)
	var claim struct {
		Username    string `json:"username"`
		Expires     int64  `json:"expires"`
		Connections map[string]struct {
			Protocol   string            `json:"protocol"`
			Parameters map[string]string `json:"parameters"`
		} `json:"connections"`
	}
	if !hmac.Equal(mac.Sum(nil), signed[:sha256.Size]) || json.Unmarshal(plain, &claim) != nil {
		t.Error("invalid Guacamole claim signature or JSON")
		return
	}
	conn := claim.Connections[connectionName]
	if claim.Username != "dev_browser" || claim.Expires <= time.Now().UnixMilli() || len(claim.Connections) != 1 ||
		conn.Protocol != "rdp" || conn.Parameters["hostname"] != "desktop.example" ||
		conn.Parameters["port"] != "3389" || conn.Parameters["security"] != "nla" ||
		conn.Parameters["cert-fingerprints"] != "sha256:"+strings.Repeat("cd:", 31)+"cd" ||
		conn.Parameters["ignore-cert"] != "" || conn.Parameters["disable-copy"] != "true" ||
		conn.Parameters["disable-paste"] != "true" {
		t.Error("the claim did not bind the requested machine and its certificate")
	}
}

func sendTestFrame(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	defer conn.Close()
	// RFC 6455's upgrade handshake uses SHA-1 independently of RDP TLS.
	accept := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Protocol: guacamole\r\nSec-WebSocket-Accept: %s\r\nSet-Cookie: gateway=private\r\n\r\n",
		base64.StdEncoding.EncodeToString(accept[:]))
	_, _ = rw.Write([]byte{0x81, 0x02, 'o', 'k'})
	_ = rw.Flush()
}

func TestTunnelRejectsMissingConnectionUpgradeWithoutConsumingGrant(t *testing.T) {
	var lookups atomic.Int32
	g := newGateway(testConfig(t, "https://guacamole.example/guacamole"), func(context.Context, string) (bool, error) {
		lookups.Add(1)
		return true, nil
	})
	key := issueGrant(t, g, "desktop-one")
	lookups.Store(0)

	for _, tc := range []struct {
		name       string
		connection string
	}{
		{"missing connection header", ""},
		{"connection close", "close"},
		{"connection keep-alive only", "keep-alive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tunnelRequest(t, "http://gateway.local", key)
			if tc.connection == "" {
				r.Header.Del("Connection")
			} else {
				r.Header.Set("Connection", tc.connection)
			}
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("got status %d, want 400: %s", w.Code, w.Body)
			}
		})
	}
	if lookups.Load() != 0 {
		t.Fatalf("invalid upgrade triggered %d online lookups, want 0", lookups.Load())
	}
	if machine, ok := g.consume(key, "dev_browser"); !ok || machine != "desktop-one" {
		t.Fatalf("invalid upgrade consumed valid grant: machine=%q ok=%v", machine, ok)
	}
}

func TestTunnelAcceptsCaseInsensitiveAndMultiHeaderUpgrade(t *testing.T) {
	const token = "guacamole-upgrade-token"
	closed := make(chan struct{}, 2)
	guac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /guacamole/api/tokens":
			writeJSON(w, http.StatusOK, map[string]string{"authToken": token, "dataSource": "json"})
		case "GET /guacamole/api/session/data/json/connections":
			writeJSON(w, http.StatusOK, map[string]map[string]string{
				"allowed-desktop": {"name": connectionName, "protocol": "rdp"},
			})
		case "GET /guacamole/websocket-tunnel":
			if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Connection") != "Upgrade" ||
				r.Header.Get("Sec-WebSocket-Protocol") != guacamoleProto {
				t.Errorf("non-canonical upstream upgrade headers: Upgrade=%q Connection=%q Protocol=%q",
					r.Header.Get("Upgrade"), r.Header.Get("Connection"), r.Header.Get("Sec-WebSocket-Protocol"))
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sendTestFrame(t, w, r)
		case "DELETE /guacamole/api/tokens/" + token:
			w.WriteHeader(http.StatusNoContent)
			closed <- struct{}{}
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer guac.Close()

	g := newGateway(testConfig(t, guac.URL+"/guacamole"), func(context.Context, string) (bool, error) {
		return true, nil
	})
	viewer := httptest.NewServer(g)
	defer viewer.Close()

	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
	}{
		{
			name: "case-insensitive upgrade, compound connection, and protocol list",
			mutate: func(r *http.Request) {
				r.Header.Set("Upgrade", "WebSocket")
				r.Header.Set("Connection", "keep-alive, Upgrade")
				r.Header.Set("Sec-WebSocket-Protocol", "other, guacamole")
			},
		},
		{
			name: "multiple connection headers with upgrade second",
			mutate: func(r *http.Request) {
				r.Header.Del("Connection")
				r.Header.Add("Connection", "keep-alive")
				r.Header.Add("Connection", "Upgrade")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := issueGrant(t, g, "desktop-one")
			req := tunnelRequest(t, viewer.URL, key)
			tc.mutate(req)
			resp, err := viewer.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Protocol") != guacamoleProto {
				t.Fatalf("upgrade got status %d, protocol %q", resp.StatusCode, resp.Header.Get("Sec-WebSocket-Protocol"))
			}
			frame := make([]byte, 4)
			if _, err := io.ReadFull(resp.Body, frame); err != nil || !bytes.Equal(frame, []byte{0x81, 0x02, 'o', 'k'}) {
				t.Fatalf("proxied WebSocket frame %q, %v", frame, err)
			}
			_ = resp.Body.Close()
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("Guacamole session was not invalidated on disconnect")
			}
		})
	}
}
