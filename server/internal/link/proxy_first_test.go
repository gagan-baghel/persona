package link

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestProxyFirstOrder(t *testing.T) {
	cfg := Config{ProxyFirst: true, SSH: &SSH{}}
	for _, last := range []string{"", KindSSH, KindProxy} {
		requireThat(t, slices.Equal(routeOrder(&cfg, true, last), []string{KindProxy, "", KindSSH}), "previous route %q", last)
	}
	cfg.ProxyAlways = true
	requireThat(t, slices.Equal(routeOrder(&cfg, true, ""), []string{KindProxy}), "exclusive proxy")
	cfg.SSH.Always = true
	requireThat(t, slices.Equal(routeOrder(&cfg, true, ""), []string{KindSSH}), "exclusive SSH")
}

func TestProxyFirstPolicy(t *testing.T) {
	path := newConfigPath(t)
	for _, raw := range []string{"", ProxyOff, "ftp://example.com"} {
		requireNoError(t, Update(path, func(c *Config) error { c.Proxy = raw; return nil }))
		requireThat(t, SetProxyFirst(path, true) != nil, "accepted %q", raw)
	}
	ssh := &SSH{Server: "relay.example", Target: "localhost:443", Always: true}
	for _, raw := range []string{"", ProxyOff} {
		requireNoError(t, SetProxy(path, "http://proxy.example"))
		requireNoError(t, SetProxyAlways(path, true))
		requireNoError(t, SetProxyFirst(path, true))
		cfg, err := Read(path)
		requireNoError(t, err)
		requireThat(t, cfg.ProxyFirst && !cfg.ProxyAlways, "enable first")
		_, err = SetSSH(path, ssh)
		requireThat(t, errors.Is(err, ErrProxyFirstSSHAlways), "exclusive SSH accepted")
		requireNoError(t, SetProxyAlways(path, true))
		cfg, err = Read(path)
		requireNoError(t, err)
		requireThat(t, cfg.ProxyAlways && !cfg.ProxyFirst, "enable always")
		requireNoError(t, SetProxyFirst(path, true))
		requireNoError(t, SetProxy(path, raw))
		cfg, err = Read(path)
		requireNoError(t, err)
		requireThat(t, !cfg.ProxyAlways && !cfg.ProxyFirst, "clearing the URL retained a policy")
	}
	_, err := SetSSH(path, ssh)
	requireNoError(t, err)
	requireNoError(t, SetProxy(path, "http://proxy.example"))
	requireThat(t, errors.Is(SetProxyFirst(path, true), ErrProxyFirstSSHAlways), "exclusive SSH overwritten")
}

func TestProxyFirstFallbackRecoveryAndReload(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	hub := newSSHTestHub(t, "")
	proxy := newConnectProxy(t, hub.target, nil)
	path := newConfigPath(t)
	cfg := Config{Hub: "h1", Machine: "laptop", FP: hub.pin, Token: "jd_ssh",
		Proxy: proxy.url, ProxyFirst: true, Endpoints: []Endpoint{
			{URL: hub.srv.URL, Kind: "lan"}, {URL: "https://hub.invalid", Kind: "name"},
		}}
	requireNoError(t, Update(path, func(c *Config) error { *c = cfg; return nil }))
	status, _ := runLink(t, Options{Path: path, PairCheck: 20 * time.Millisecond, DirectRetryEvery: 40 * time.Millisecond})
	var generation uint64
	connected := func(kind string) sshHubConn {
		t.Helper()
		got := waitFor(t, status, func(s Status) bool { return s.State == "connected" && s.Conn > generation })
		generation = got.Conn
		requireThat(t, got.Kind == kind, "connection %d: got %s, want %s", generation, got.Kind, kind)
		return receiveWithin(t, hub.links, time.Second, "missing hello")
	}
	primary := connected(KindProxy)
	proxy.refuse.Store(http.StatusServiceUnavailable)
	primary.conn.CloseNow()
	direct := connected("lan")
	attempts := len(proxy.asked())
	eventually(t, func() bool { return len(proxy.asked()) >= attempts+2 })
	requireOpen(t, direct.ended, "failed proxy probe displaced a working direct link")
	proxy.refuse.Store(0)
	connected(KindProxy)
	code := receiveWithin(t, direct.closeCode, time.Second, "old control socket stayed open")
	requireThat(t, code == websocket.StatusNormalClosure, "old control socket close = %d", code)
	requireThat(t, proxy.connects.Load() == 2, "recovery opened an extra proxy connection")
	requireNoError(t, SetProxyFirst(path, false))
	connected("lan")
	requireNoError(t, SetProxyFirst(path, true))
	connected(KindProxy)
}

func TestProxyFirstRecoversFromSSH(t *testing.T) {
	hub, direct, proxy, _, path := proxyOnlySetup(t, false)
	direct.allowed.Store(false)
	proxy.refuse.Store(http.StatusServiceUnavailable)
	ssh := newSSHHarness(t)
	_, err := SetSSH(path, &SSH{Server: "user@example.com", Target: hub.target})
	requireNoError(t, err)
	requireNoError(t, SetProxyFirst(path, true))
	status, cancel, done := startHandoffRun(path, ssh.bin, nil)
	t.Cleanup(func() { stopDirectHandoffRun(t, cancel, done) })
	waitFor(t, status, connectedVia(KindSSH))
	old := receiveWithin(t, hub.links, time.Second, "missing SSH hello")
	direct.allowed.Store(true)
	attempts := len(proxy.asked())
	eventually(t, func() bool { return len(proxy.asked()) >= attempts+2 })
	requireOpen(t, old.ended, "a failed proxy probe displaced SSH")
	proxy.refuse.Store(0)
	waitFor(t, status, connectedVia(KindProxy))
	requireEqual(t, receiveWithin(t, old.closeCode, time.Second, "SSH socket stayed open"), websocket.StatusNormalClosure)
}

func TestProxyFirstServeReturnsAfterHeartbeatTimeout(t *testing.T) {
	pair := openStreams(t, websocket.CompressionDisabled, websocket.CompressionDisabled, 1)[0]
	active := &link{conn: pair.link, streams: &http.Client{}, ep: Endpoint{Kind: "lan"}}
	path := newConfigPath(t)
	cfg := Config{Hub: "hub", Token: "jd_x", ProxyFirst: true}
	requireNoError(t, Update(path, func(c *Config) error { *c = cfg; return nil }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := active.serve(ctx, &cfg, Options{Path: path, PingEvery: 20 * time.Millisecond,
			PingTimeout: 30 * time.Millisecond, Logf: t.Logf}, &reporter{}, nil)
		done <- err
	}()
	err := receiveWithin(t, done, 2*time.Second, "serve did not return after missing pong")
	requireThat(t, errors.Is(err, context.DeadlineExceeded), "unexpected heartbeat error: %v", err)
}

func TestProxyFirstRePairAndHandoffPolicy(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	hub := newSSHTestHub(t, "")
	proxy := newConnectProxy(t, hub.target, nil)
	path := newConfigPath(t)
	requireNoError(t, SetProxy(path, proxy.url))
	requireNoError(t, SetProxyFirst(path, true))
	raw := "persona://link?" + url.Values{
		"url": {"http://hub.invalid:1"}, "tls": {hub.port}, "fp": {hub.pin}, "hub": {"h1"}, "token": {"jp_pair"}, "machine": {"laptop"},
	}.Encode()
	for range 2 {
		_, err := Pair(context.Background(), raw, "", "", path)
		requireNoError(t, err)
	}
	cfg, err := Load(path)
	requireNoError(t, err)
	requireThat(t, cfg.ProxyFirst, "re-pair lost proxy_first")
	_, candidates, err := proxyRoute(cfg)
	requireNoError(t, err)
	requireThat(t, len(candidates) > 0 && directHandoffConfig(path, cfg, candidates[0]) != nil, "valid proxy candidate rejected")
	t.Setenv("NO_PROXY", "*")
	requireThat(t, directHandoffConfig(path, cfg, candidates[0]) == nil, "exempt proxy candidate accepted")
	t.Setenv("NO_PROXY", "")
	requireNoError(t, SetProxyFirst(path, false))
	requireThat(t, directHandoffConfig(path, cfg, candidates[0]) == nil, "disabled proxy-first handoff accepted")
	requireNoError(t, SetProxyFirst(path, true))
	requireNoError(t, SetProxy(path, "http://changed.invalid"))
	requireThat(t, directHandoffConfig(path, cfg, candidates[0]) == nil, "stale proxy candidate accepted")
	first := pairingFingerprint(cfg)
	cfg.ProxyFirst = false
	requireThat(t, pairingFingerprint(cfg) != first, "proxy_first reused the old route fingerprint")
}
