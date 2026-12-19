package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/quota"
)

// quotaTestService builds an assistant Service on the fake hub with machine "server" advertising the given raw
// launchers.list snapshot. The list includes runtime-bridge sources (e.g. "orca") that launcherViews omits, exactly
// as the node reports them for the Orca bridge.
func quotaTestService(t *testing.T, launchers ...proto.Launcher) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.zshrc = map[string][]proto.Launcher{"server": launchers}
	f.nodes = map[string]nodeAnswer{}
	s := newTestService(t, f)
	return s, f
}

func quotaRecorderBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON %q: %v", rec.Body.String(), err)
	}
	return body
}

// TestLauncherQuotaKnownGatewaylessLaunchersReturnUnsupported covers the production 502 chain: the Orca bridge
// launchers (source "orca", no BaseURL) and the plain built-in `claude` are known machine launchers but absent from
// launcherViews. The quota route must answer 200 {unsupported:true, error:<localized>} from the manager itself,
// without calling the node's launchers.http, and launcherQuota must remember the no-gateway cause.
func TestLauncherQuotaKnownGatewaylessLaunchersReturnUnsupported(t *testing.T) {
	var httpCalls atomic.Int32
	s, f := quotaTestService(t,
		proto.Launcher{Name: "claude", Source: "zshrc"}, // the machine's plain claude entry (the views skip the name)
		proto.Launcher{Name: "orca-claude", Source: "orca"},
		proto.Launcher{Name: "orca-codex", Source: "orca", Agent: "codex"},
		proto.Launcher{Name: "orca-antigravity", Source: "orca", Agent: "antigravity"},
	)
	f.mu.Lock()
	f.nodes[assistantwire.DeviceLaunchersHTTP] = func(string, json.RawMessage) (any, error) {
		httpCalls.Add(1)
		return nil, errors.New("launchers.http must not be called for a locally-known gatewayless launcher")
	}
	f.mu.Unlock()

	ctx := context.Background()
	for _, name := range []string{"claude", "orca-claude", "orca-codex", "orca-antigravity"} {
		t.Run(name, func(t *testing.T) {
			e, err := s.LauncherQuota(ctx, name, "server", false)
			if err != nil {
				t.Fatalf("launcherQuota: %v", err)
			}
			if !errors.Is(e.Cause, ErrNoGateway) {
				t.Fatalf("cause = %v, want errNoGateway", e.Cause)
			}

			rec := request(s, http.MethodGet, "/api/v1/launchers/"+name+"/quota?machine=server", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
			}
			body := quotaRecorderBody(t, rec)
			if body["unsupported"] != true {
				t.Fatalf("body = %s, want unsupported:true", rec.Body.String())
			}
			msg, _ := body["error"].(string)
			if msg == "" {
				t.Fatalf("body = %s, want a localized error message", rec.Body.String())
			}
			if _, hasQuota := body["quota"]; hasQuota {
				t.Fatalf("unsupported answer must not carry quota: %s", rec.Body.String())
			}
		})
	}
	if n := httpCalls.Load(); n != 0 {
		t.Fatalf("node launchers.http called %d times for gatewayless known launchers", n)
	}
}

// TestLauncherQuotaNodeEmptyMetadataMapsToUnsupportedAndCaches covers a zshrc/path launcher that IS in the quota
// views: the fixed node answers the req==nil metadata with an empty base_url instead of the hard Chinese error; the
// manager maps it to CodeNoGateway → 200 unsupported, caches the entry for a minute (no repeat node call), and
// refresh=1 re-reads.
func TestLauncherQuotaNodeEmptyMetadataMapsToUnsupportedAndCaches(t *testing.T) {
	var httpCalls atomic.Int32
	var gotParams atomic.Value // map[string]any
	s, f := quotaTestService(t, proto.Launcher{Name: "wrap-script", Source: "path"})
	f.mu.Lock()
	f.nodes[assistantwire.DeviceLaunchersHTTP] = func(_ string, params json.RawMessage) (any, error) {
		httpCalls.Add(1)
		var p map[string]any
		_ = json.Unmarshal(params, &p)
		gotParams.Store(p)
		return map[string]any{"base_url": "", "has_key": false}, nil
	}
	f.mu.Unlock()

	path := "/api/v1/launchers/wrap-script/quota?machine=server"
	rec := request(s, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", rec.Code, rec.Body.String())
	}
	body := quotaRecorderBody(t, rec)
	if body["unsupported"] != true {
		t.Fatalf("first body = %s, want unsupported:true", rec.Body.String())
	}
	if n := httpCalls.Load(); n != 1 {
		t.Fatalf("node calls after first request = %d, want 1", n)
	}
	if p, _ := gotParams.Load().(map[string]any); p["name"] != "wrap-script" {
		t.Fatalf("node params = %v, want name wrap-script", p)
	}

	// Within the one-minute cache the same machine's request is answered from the entry.
	rec = request(s, http.MethodGet, path, "")
	if rec.Code != http.StatusOK || quotaRecorderBody(t, rec)["unsupported"] != true {
		t.Fatalf("cached request: %d %s", rec.Code, rec.Body.String())
	}
	if n := httpCalls.Load(); n != 1 {
		t.Fatalf("node calls after cached request = %d, want still 1", n)
	}

	// refresh=1 bypasses the cache and asks the node again.
	rec = request(s, http.MethodGet, "/api/v1/launchers/wrap-script/quota?machine=server&refresh=1", "")
	if rec.Code != http.StatusOK || quotaRecorderBody(t, rec)["unsupported"] != true {
		t.Fatalf("refresh request: %d %s", rec.Code, rec.Body.String())
	}
	if n := httpCalls.Load(); n != 2 {
		t.Fatalf("node calls after refresh = %d, want 2", n)
	}

	// A request without a machine matches the cached entry (empty machine is the wildcard the Settings card uses).
	rec = request(s, http.MethodGet, "/api/v1/launchers/wrap-script/quota", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("no-machine request: %d %s", rec.Code, rec.Body.String())
	}
}

// TestLauncherQuotaManagedEmptyGatewayUnsupported keeps the Persona-managed empty-BaseURL path on the structured
// unsupported answer (it already returned CodeNoGateway from models_hub.go).
func TestLauncherQuotaManagedEmptyGatewayUnsupported(t *testing.T) {
	s, _ := quotaTestService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "managed-official"}})

	rec := request(s, http.MethodGet, "/api/v1/launchers/managed-official/quota", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	body := quotaRecorderBody(t, rec)
	if body["unsupported"] != true {
		t.Fatalf("body = %s, want unsupported:true", rec.Body.String())
	}
}

// TestLauncherQuotaUnknownNameStillNoLauncher preserves the documented contract for a name no machine advertises:
// launcherQuota returns the plain errNoLauncher and the handler maps it to 502 (the hub relay passes it through).
// The gatewayless degradation must not swallow genuinely unknown names.
func TestLauncherQuotaUnknownNameStillNoLauncher(t *testing.T) {
	s, _ := quotaTestService(t, proto.Launcher{Name: "orca-claude", Source: "orca"})
	ctx := context.Background()
	if _, err := s.LauncherQuota(ctx, "ghost-launcher", "server", false); !errors.Is(err, ErrNoLauncher) {
		t.Fatalf("launcherQuota err = %v, want errNoLauncher", err)
	}
	rec := request(s, http.MethodGet, "/api/v1/launchers/ghost-launcher/quota?machine=server", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("HTTP %d %s, want 502", rec.Code, rec.Body.String())
	}
	body := quotaRecorderBody(t, rec)
	if body["code"] != "internal" || body["error"] != "no such launcher" {
		t.Fatalf("502 body = %s, want code internal error no such launcher", rec.Body.String())
	}
}

// GET /api/v1/launchers/quotas (#29464): every launcher with a gateway read as its own quota route reads it, the ones
// sharing a gateway and a key name as one entry naming them all, sorted by gateway and key; a launcher no extension
// knows is left out, one whose gateway said no is an entry with why, after the gateways.
func TestLauncherQuotasListsEveryGatewayOnce(t *testing.T) {
	s, f := quotaTestService(t,
		proto.Launcher{Name: "gw-team", Source: "zshrc", BaseURL: "https://gw.example.com"},
		proto.Launcher{Name: "gw-team-codex", Source: "zshrc", BaseURL: "https://gw.example.com"},
		proto.Launcher{Name: "gw-solo", Source: "zshrc", BaseURL: "https://gw.example.com"},
		proto.Launcher{Name: "other", Source: "zshrc", BaseURL: "https://other.example.com"},
		proto.Launcher{Name: "refused", Source: "zshrc", BaseURL: "https://refused.example.com"},
		proto.Launcher{Name: "official", Source: "zshrc"},
	)
	f.mu.Lock()
	f.nodes[assistantwire.DeviceLaunchersHTTP] = func(string, json.RawMessage) (any, error) {
		return map[string]any{"base_url": "https://gw.example.com", "machine": "server", "has_key": true}, nil
	}
	used := 0.4
	team := quota.Report{Gateway: "pool", GatewayName: "Pool", KeyName: "team", Budget: []quota.Window{{Label: "day", UsedRatio: &used}}}
	f.quotas = map[string]any{
		"gw-team":       team,
		"gw-team-codex": team,
		"gw-solo":       quota.Report{Gateway: "pool", GatewayName: "Pool", KeyName: "solo"},
		"refused":       errors.New("the gateway refused the key"),
		// "other": no extension knows it (unsupported); "official": no gateway, not read at all
	}
	f.mu.Unlock()

	rec := request(s, http.MethodGet, "/api/v1/launchers/quotas", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Gateways []struct {
			Launchers []struct {
				Name string `json:"name"`
			} `json:"launchers"`
			Quota *quota.Report `json:"quota"`
			Error string        `json:"error"`
		} `json:"gateways"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	type row struct{ key, launchers, err string }
	var got []row
	for _, g := range body.Gateways {
		var names []string
		for _, l := range g.Launchers {
			names = append(names, l.Name)
		}
		r := row{launchers: strings.Join(names, ",")}
		if g.Quota != nil {
			r.key = g.Quota.GatewayName + "/" + g.Quota.KeyName
		}
		r.err = g.Error
		got = append(got, r)
	}
	want := []row{
		{key: "Pool/solo", launchers: "gw-solo"},
		{key: "Pool/team", launchers: "gw-team,gw-team-codex"},
		{launchers: "refused", err: "the gateway refused the key"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("gateways = %+v, want %+v", got, want)
	}

	// none to read: an empty list, not null
	s2, _ := quotaTestService(t, proto.Launcher{Name: "official", Source: "zshrc"})
	rec = request(s2, http.MethodGet, "/api/v1/launchers/quotas", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"gateways":[]}` {
		t.Fatalf("no gateway: %d %s", rec.Code, rec.Body.String())
	}
}

// TestLauncherQuotaReadOutlivesItsRequest pins #35400: a gateway slower than the person waiting is still read once,
// and the answer is remembered for the next request instead of being dropped (or remembered as the cancellation).
func TestLauncherQuotaReadOutlivesItsRequest(t *testing.T) {
	s, f := quotaTestService(t, proto.Launcher{Name: "gw-slow", Source: "zshrc", BaseURL: "https://gw.example.com"})
	var httpCalls atomic.Int32
	asked, release := make(chan struct{}, 1), make(chan struct{})
	f.mu.Lock()
	f.nodes[assistantwire.DeviceLaunchersHTTP] = func(string, json.RawMessage) (any, error) {
		httpCalls.Add(1)
		asked <- struct{}{}
		<-release // the gateway takes longer than the request waits
		return map[string]any{"base_url": "https://gw.example.com", "machine": "server", "has_key": true}, nil
	}
	f.quotas = map[string]any{"gw-slow": quota.Report{Gateway: "pool", GatewayName: "Pool", KeyName: "slow"}}
	f.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.LauncherQuota(ctx, "gw-slow", "server", false)
		done <- err
	}()
	<-asked
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the request that gave up got %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the request that gave up still waited for the gateway")
	}
	close(release)

	e, err := s.LauncherQuota(context.Background(), "gw-slow", "server", false)
	if err != nil || e.Cause != nil || e.report.KeyName != "slow" {
		t.Fatalf("next request = %+v, %v; want the report the first read found", e, err)
	}
	if n := httpCalls.Load(); n != 1 {
		t.Fatalf("gateway reads = %d, want 1 (the second request joins or reuses the first read)", n)
	}
}

// TestLauncherQuotaAnswersStaleWhileReading pins #35400: an answer past its minute is given at once while a read
// refreshes it; one older than quotaStale, or refresh=1, waits for a read.
func TestLauncherQuotaAnswersStaleWhileReading(t *testing.T) {
	s, f := quotaTestService(t, proto.Launcher{Name: "gw-stale", Source: "zshrc", BaseURL: "https://gw.example.com"})
	var httpCalls atomic.Int32
	release := make(chan struct{})
	f.mu.Lock()
	f.nodes[assistantwire.DeviceLaunchersHTTP] = func(string, json.RawMessage) (any, error) {
		httpCalls.Add(1)
		<-release
		return map[string]any{"base_url": "https://gw.example.com", "machine": "server", "has_key": true}, nil
	}
	f.quotas = map[string]any{"gw-stale": quota.Report{Gateway: "pool", GatewayName: "Pool", KeyName: "new"}}
	f.mu.Unlock()

	old := quotaEntry{report: quota.Report{Gateway: "pool", GatewayName: "Pool", KeyName: "old"}, machine: "server",
		at: time.Now().Add(-2 * quotaFresh)}
	s.models.quotas.PutAt("gw-stale", old, old.at)
	type answer struct {
		e   quotaEntry
		err error
	}
	first := make(chan answer, 1)
	go func() {
		e, err := s.LauncherQuota(context.Background(), "gw-stale", "server", false)
		first <- answer{e, err}
	}()
	select {
	case a := <-first:
		if a.err != nil || a.e.report.KeyName != "old" {
			t.Fatalf("stale answer = %+v, %v; want the remembered one at once", a.e, a.err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("a stale answer waited for the gateway instead of being given at once")
	}
	close(release)
	tick, deadline := time.NewTicker(10*time.Millisecond), time.After(5*time.Second)
	defer tick.Stop()
	for {
		if got, age, ok := s.models.quotas.Recall("gw-stale"); ok && age < quotaFresh && got.report.KeyName == "new" {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("the background read did not replace the stale answer")
		}
	}
	if n := httpCalls.Load(); n != 1 {
		t.Fatalf("gateway reads = %d, want 1", n)
	}

	s.models.quotas.PutAt("gw-stale", old, time.Now().Add(-quotaStale))
	if e, err := s.LauncherQuota(context.Background(), "gw-stale", "server", false); err != nil || e.report.KeyName != "new" {
		t.Fatalf("too old an answer = %+v, %v; want a fresh read", e, err)
	}
	if e, err := s.LauncherQuota(context.Background(), "gw-stale", "server", true); err != nil || e.report.KeyName != "new" || httpCalls.Load() != 3 {
		t.Fatalf("refresh = %+v, %v after %d reads; want a third read", e, err, httpCalls.Load())
	}
}
