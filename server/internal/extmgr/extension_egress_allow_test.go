package extmgr

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type failSettingStore struct {
	*extensionStore
	mu      sync.Mutex
	failKey string
	failErr error
}

func (s *failSettingStore) setFail(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failKey = key
	s.failErr = err
}

func (s *failSettingStore) PutSetting(ctx context.Context, key string, v any) error {
	s.mu.Lock()
	failKey, failErr := s.failKey, s.failErr
	s.mu.Unlock()
	if failErr != nil && (failKey == "" || failKey == key) {
		return failErr
	}
	return s.extensionStore.PutSetting(ctx, key, v)
}

func extensionTestHubWithFailStore(t *testing.T) (*Manager, *failSettingStore) {
	h := newTestManager(t)
	store := &failSettingStore{extensionStore: newExtensionStore()}
	h.store = store
	startTestExtensions(t, h)
	return h, store
}

// The owner allows a sandboxed extension specific hosts in the admin UI only (#5697): saved, audited, shown with the
// extension, given to the egress proxy at once, revoked the same way, and forgotten with the extension. A device's
// credential has no route to them.
func TestOwnerAllowsHosts(t *testing.T) {
	h, store := extensionTestHub(t)
	ps := h.extensions
	mux := h.routes()
	master := h.cfg.Token
	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	admin := adminRoutes(h)
	allow := func(host string) (int, map[string]any) {
		return adminCall(t, admin, "POST", "/api/v1/admin/extensions/boxed/egress/allow", fmt.Sprintf(`{"host": %q}`, host))
	}
	allowed := func(out map[string]any) []string {
		sb, _ := out["sandbox"].(map[string]any)
		list, _ := sb["owner_allowed"].([]any)
		var hosts []string
		for _, x := range list {
			m := x.(map[string]any)
			hosts = append(hosts, fmt.Sprint(m["host"])+":"+fmt.Sprint(m["port"]))
		}
		return hosts
	}

	code, out := allow("https://rss.example.org/feed")
	if code != 200 || strings.Join(allowed(out), ",") != "rss.example.org:<nil>" {
		t.Fatalf("allow: %d %v", code, out)
	}
	if code, out = allow("feeds.example.net:8443"); code != 200 || len(allowed(out)) != 2 {
		t.Fatalf("allow with a port: %d %v", code, out)
	}
	// Allowing it again changes nothing and writes no audit row.
	before := len(store.audits())
	if code, out = allow("rss.example.org"); code != 200 || len(allowed(out)) != 2 || len(store.audits()) != before {
		t.Fatalf("allow again: %d %v", code, out)
	}
	for _, bad := range []string{"*.example.org", "127.0.0.1:1200", "localhost", ""} {
		if code, out := allow(bad); code != 400 || out["code"] != "invalid_host" {
			t.Errorf("%q: %d %v", bad, code, out)
		}
	}
	// A device's credential (the phone) cannot reach them.
	if code, _ := call(t, mux, "POST", "/api/v1/admin/extensions/boxed/egress/allow", deviceToken("dev_phone", roleFull), `{"host": "evil.example.org"}`); code == 200 {
		t.Fatal("a device allowed a host")
	}

	// Saved, audited, and in the proxy's rule for the extension's next connection.
	var saved egressAllowSettings
	if _, err := store.Setting(context.Background(), extensionEgressAllowKey, &saved); err != nil || len(saved.Hosts["boxed"]) != 2 {
		t.Fatalf("saved %+v %v", saved, err)
	}
	var actions []string
	for _, a := range store.audits() {
		if a.plugin == "boxed" && strings.HasPrefix(a.action, "egress_") {
			actions = append(actions, a.action+" "+string(a.detail)+" "+a.actor)
		}
	}
	if len(actions) != 2 || !strings.Contains(actions[0], `"host":"rss.example.org"`) || !strings.Contains(actions[0], "admin") {
		t.Fatalf("audit %v", actions)
	}
	if targets := ps.ownerTargets("boxed"); len(targets) != 2 || targets[0].Host != "rss.example.org" || targets[0].Port != "" || !targets[0].HTTP {
		t.Fatalf("targets %+v", targets)
	}

	// Revoked: gone from the list, the setting and the rule, and audited.
	code, out = adminCall(t, admin, "DELETE", "/api/v1/admin/extensions/boxed/egress/allow?host="+url.QueryEscape("rss.example.org"), "")
	if code != 200 || strings.Join(allowed(out), ",") != "feeds.example.net:8443" {
		t.Fatalf("revoke: %d %v", code, out)
	}
	if last := store.audits()[len(store.audits())-1]; last.action != "egress_revoke" {
		t.Fatalf("revoke audit %+v", last)
	}

	// Uninstalled: forgotten, so an install later starts with none.
	if code, out := adminCall(t, admin, "DELETE", "/api/v1/admin/extensions/boxed", `{}`); code != 200 {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	saved = egressAllowSettings{}
	_, _ = store.Setting(context.Background(), extensionEgressAllowKey, &saved)
	if len(saved.Hosts["boxed"]) != 0 || len(ps.ownerHosts("boxed")) != 0 {
		t.Fatalf("after uninstall %+v %v", saved, ps.ownerHosts("boxed"))
	}
}

func TestOwnerAllowsHostsPersistFailureRollsBackAndAllowsRetry(t *testing.T) {
	h, store := extensionTestHubWithFailStore(t)
	base := store.extensionStore
	ps := h.extensions
	mux := h.routes()
	master := h.cfg.Token

	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	admin := adminRoutes(h)
	ctx := context.Background()

	// Failing PutSetting during allow must not mutate in-memory allowlist.
	store.setFail(extensionEgressAllowKey, errors.New("disk full"))
	if code, _ := adminCall(t, admin, "POST", "/api/v1/admin/extensions/boxed/egress/allow", `{"host": "rss.example.org"}`); code == 200 {
		t.Fatal("allow succeeded despite PutSetting failure")
	}
	if got := ps.ownerHosts("boxed"); len(got) != 0 {
		t.Fatalf("failed allow mutated in-memory ownerHosts: %+v", got)
	}
	var saved egressAllowSettings
	_, _ = base.Setting(ctx, extensionEgressAllowKey, &saved)
	if len(saved.Hosts["boxed"]) != 0 {
		t.Fatalf("failed allow wrote setting: %+v", saved)
	}

	// Retrying after the store recovers must actually persist and audit.
	store.setFail("", nil)
	beforeAudits := len(base.audits())
	if code, out := adminCall(t, admin, "POST", "/api/v1/admin/extensions/boxed/egress/allow", `{"host": "rss.example.org"}`); code != 200 {
		t.Fatalf("retry allow: %d %v", code, out)
	}
	if got := ps.ownerHosts("boxed"); len(got) != 1 || got[0].Host != "rss.example.org" {
		t.Fatalf("after retry ownerHosts: %+v", got)
	}
	saved = egressAllowSettings{}
	if _, err := base.Setting(ctx, extensionEgressAllowKey, &saved); err != nil || len(saved.Hosts["boxed"]) != 1 {
		t.Fatalf("retry allow did not persist setting: %+v err=%v", saved, err)
	}
	if len(base.audits()) != beforeAudits+1 {
		t.Fatalf("retry allow did not audit: before=%d after=%d", beforeAudits, len(base.audits()))
	}

	// Failing PutSetting during revoke must keep the host in memory so retry revokes cleanly.
	store.setFail(extensionEgressAllowKey, errors.New("db busy"))
	if code, _ := adminCall(t, admin, "DELETE", "/api/v1/admin/extensions/boxed/egress/allow?host="+url.QueryEscape("rss.example.org"), ""); code == 200 {
		t.Fatal("revoke succeeded despite PutSetting failure")
	}
	if got := ps.ownerHosts("boxed"); len(got) != 1 || got[0].Host != "rss.example.org" {
		t.Fatalf("failed revoke mutated in-memory ownerHosts: %+v", got)
	}

	// Retrying revoke after store recovery must persist removal and audit.
	store.setFail("", nil)
	beforeAudits = len(base.audits())
	if code, out := adminCall(t, admin, "DELETE", "/api/v1/admin/extensions/boxed/egress/allow?host="+url.QueryEscape("rss.example.org"), ""); code != 200 {
		t.Fatalf("retry revoke: %d %v", code, out)
	}
	if got := ps.ownerHosts("boxed"); len(got) != 0 {
		t.Fatalf("after retry revoke ownerHosts: %+v", got)
	}
	saved = egressAllowSettings{}
	if _, err := base.Setting(ctx, extensionEgressAllowKey, &saved); err != nil || len(saved.Hosts["boxed"]) != 0 {
		t.Fatalf("retry revoke did not persist removal: %+v err=%v", saved, err)
	}
	if len(base.audits()) != beforeAudits+1 {
		t.Fatalf("retry revoke did not audit: before=%d after=%d", beforeAudits, len(base.audits()))
	}
}

func TestOwnerAllowsHostsConcurrentMutations(t *testing.T) {
	h, store := extensionTestHub(t)
	ps := h.extensions
	mux := h.routes()
	master := h.cfg.Token

	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	p := ps.reg.Get("boxed")
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			for j := range 10 {
				host := fmt.Sprintf("h%d-%d.example.org", i, j)
				if err := ps.allowHost(ctx, p, host, "admin"); err != nil {
					t.Error(err)
				}
				if err := ps.revokeHost(ctx, p, host, "admin"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	var saved egressAllowSettings
	if _, err := store.Setting(ctx, extensionEgressAllowKey, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Hosts["boxed"]) != 0 || len(ps.ownerHosts("boxed")) != 0 {
		t.Fatalf("mismatch after concurrent mutations: saved=%+v mem=%+v", saved.Hosts["boxed"], ps.ownerHosts("boxed"))
	}
}
