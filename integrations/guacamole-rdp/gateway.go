package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	grantLifetime  = 30 * time.Second
	maxGrants      = 256
	guacamoleProto = "guacamole"
)

type launchGrant struct {
	machine string
	device  string
	expires time.Time
}

type gateway struct {
	cfg          config
	lookupOnline func(context.Context, string) (bool, error)
	guacamole    guacamoleClient

	mu     sync.Mutex
	grants map[string]launchGrant
	now    func() time.Time
}

func newGateway(cfg config, lookupOnline func(context.Context, string) (bool, error)) *gateway {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 10 * time.Second
	// Guacamole's tunnel is an RFC 6455 Upgrade over HTTP/1.1.
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	return &gateway{
		cfg: cfg, lookupOnline: lookupOnline, grants: make(map[string]launchGrant), now: time.Now,
		guacamole: guacamoleClient{
			base: cfg.GuacamoleURL, secret: cfg.Secret,
			http: &http.Client{
				Transport:     transport,
				Timeout:       10 * time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
		},
	}
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	device := r.Header.Get("X-Persona-Device")
	// These headers are set by the manager on the extension's private socket.
	// A full master token, pairing token or extension credential cannot launch RDP.
	if r.Header.Get("X-Persona-Role") != "full" || !strings.HasPrefix(device, "dev_") || device == "dev_" ||
		!sameOrigin(g.cfg.ViewerURL, r.Header.Get("Origin")) {
		writeFailure(w, http.StatusForbidden, "sign_in_required")
		return
	}
	switch r.URL.EscapedPath() {
	case "/launch":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeFailure(w, http.StatusMethodNotAllowed, "invalid_request")
			return
		}
		g.launch(w, r, device)
	case "/tunnel":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeFailure(w, http.StatusMethodNotAllowed, "invalid_request")
			return
		}
		g.tunnel(w, r, device)
	default:
		writeFailure(w, http.StatusNotFound, "invalid_request")
	}
}

func sameOrigin(viewer *url.URL, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path != "" ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
		return false
	}
	port := func(u *url.URL) string {
		if u.Port() == "" {
			return "443"
		}
		return u.Port()
	}
	return strings.EqualFold(u.Hostname(), viewer.Hostname()) && port(u) == port(viewer)
}

func (g *gateway) launch(w http.ResponseWriter, r *http.Request, device string) {
	var req struct {
		Machine string `json:"machine"`
	}
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	body.DisallowUnknownFields()
	if body.Decode(&req) != nil || !machineID.MatchString(req.Machine) || body.Decode(new(any)) != io.EOF {
		writeFailure(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if _, ok := g.cfg.Targets[req.Machine]; !ok {
		writeFailure(w, http.StatusNotFound, "machine_unavailable")
		return
	}
	if !g.requireOnline(w, r, req.Machine) {
		return
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		writeFailure(w, http.StatusServiceUnavailable, "temporarily_unavailable")
		return
	}
	key := base64.RawURLEncoding.EncodeToString(entropy[:])
	if !g.remember(key, device, req.Machine) {
		writeFailure(w, http.StatusServiceUnavailable, "temporarily_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"grant": key})
}

func (g *gateway) requireOnline(w http.ResponseWriter, r *http.Request, machine string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	online, err := g.lookupOnline(ctx, machine)
	switch {
	case err != nil:
		writeFailure(w, http.StatusServiceUnavailable, "temporarily_unavailable")
	case !online:
		writeFailure(w, http.StatusConflict, "machine_unavailable")
	default:
		return true
	}
	return false
}

func (g *gateway) remember(key, device, machine string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for oldKey, grant := range g.grants {
		if !now.Before(grant.expires) {
			delete(g.grants, oldKey)
		}
	}
	if len(g.grants) >= maxGrants {
		return false
	}
	g.grants[key] = launchGrant{machine: machine, device: device, expires: now.Add(grantLifetime)}
	return true
}

func (g *gateway) consume(key, device string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.grants[key]
	if !ok || grant.device != device {
		return "", false
	}
	delete(g.grants, key)
	return grant.machine, g.now().Before(grant.expires)
}

func (g *gateway) tunnel(w http.ResponseWriter, r *http.Request, device string) {
	wsKey := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if !headerHasToken(r.Header, "Upgrade", "websocket", true) ||
		!headerHasToken(r.Header, "Connection", "upgrade", true) ||
		!headerHasToken(r.Header, "Sec-WebSocket-Protocol", guacamoleProto, false) ||
		len(r.Header.Values("Sec-WebSocket-Version")) != 1 ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" ||
		len(r.Header.Values("Sec-WebSocket-Key")) != 1 ||
		wsKey == "" {
		writeFailure(w, http.StatusBadRequest, "invalid_request")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["grant"]) != 1 {
		writeFailure(w, http.StatusBadRequest, "invalid_request")
		return
	}
	params, ok := displayParameters(query)
	if !ok {
		writeFailure(w, http.StatusBadRequest, "invalid_request")
		return
	}
	key := query.Get("grant")
	machine, ok := g.consume(key, device)
	if !ok {
		writeFailure(w, http.StatusForbidden, "invalid_request")
		return
	}
	if !g.requireOnline(w, r, machine) {
		return
	}
	session, err := g.guacamole.open(r.Context(), device, g.cfg.Targets[machine])
	if err != nil {
		writeFailure(w, http.StatusBadGateway, "temporarily_unavailable")
		return
	}
	defer g.guacamole.close(session.token)

	address := g.cfg.GuacamoleURL.JoinPath("websocket-tunnel")
	params.Set("token", session.token)
	params.Set("GUAC_ID", session.connection)
	params.Set("GUAC_TYPE", "c")
	params.Set("GUAC_DATA_SOURCE", "json")
	address.RawQuery = params.Encode()

	proxy := httputil.ReverseProxy{
		Transport: g.guacamole.http.Transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = address
			p.Out.Host = address.Host
			p.Out.Header = http.Header{}
			p.Out.Header.Set("Upgrade", "websocket")
			p.Out.Header.Set("Connection", "Upgrade")
			p.Out.Header.Set("Sec-WebSocket-Protocol", guacamoleProto)
			p.Out.Header.Set("Sec-WebSocket-Version", "13")
			p.Out.Header.Set("Sec-WebSocket-Key", wsKey)
		},
		ModifyResponse: func(r *http.Response) error {
			if r.StatusCode != http.StatusSwitchingProtocols || r.Header.Get("Sec-WebSocket-Protocol") != guacamoleProto {
				return errors.New("Guacamole tunnel unavailable")
			}
			r.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeFailure(w, http.StatusBadGateway, "temporarily_unavailable")
		},
	}
	proxy.ServeHTTP(w, r)
}

func headerHasToken(header http.Header, name, target string, fold bool) bool {
	for _, value := range header.Values(name) {
		for _, part := range strings.Split(value, ",") {
			token := strings.TrimSpace(part)
			if fold {
				if strings.EqualFold(token, target) {
					return true
				}
			} else if token == target {
				return true
			}
		}
	}
	return false
}

func displayParameters(in url.Values) (url.Values, bool) {
	out := url.Values{}
	for _, p := range []struct {
		name string
		min  int
		max  int
	}{
		{"GUAC_WIDTH", 1, 4096},
		{"GUAC_HEIGHT", 1, 4096},
		{"GUAC_DPI", 48, 384},
	} {
		n, err := strconv.Atoi(in.Get(p.name))
		if len(in[p.name]) != 1 || err != nil || n < p.min || n > p.max {
			return nil, false
		}
		out.Set(p.name, strconv.Itoa(n))
	}
	return out, true
}

func writeFailure(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"code": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
