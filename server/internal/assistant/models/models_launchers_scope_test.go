package models

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A new provider takes the new defaults; one saved before scopes reads as it worked then.
func TestProviderScopeDefaults(t *testing.T) {
	s, _ := scopeService(t)
	v := addProviderM7(t, s, `{"name":"fresh","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-fresh-0000"}`)
	if v.Share != ShareAll || v.Delivery != proto.DeliveryOnDemand || v.OwnService != proto.OwnServiceSkip || v.LegacyScope {
		t.Fatalf("new provider's scope: %+v", v)
	}
	v = addProviderM7(t, s, `{"name":"assigned","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-assigned-00","assign":["agent.new"]}`)
	if v.OwnService != proto.OwnServiceUse {
		t.Fatalf("a provider assigned on adding skips computers with their own service: %+v", v)
	}
	stored := s.StoredLaunchers(context.Background())
	stored = append(stored, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "old", BaseURL: "https://gw.example.com", Model: "m1"}})
	putLaunchers(t, s, stored...)
	r := request(s, "GET", "/api/v1/launchers/old", "")
	var got struct {
		Launcher LauncherView `json:"launcher"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &got)
	if !got.Launcher.LegacyScope || got.Launcher.Share != ShareAll || got.Launcher.Delivery != proto.DeliveryPush || got.Launcher.OwnService != proto.OwnServiceUse {
		t.Fatalf("legacy provider's scope: %+v", got.Launcher)
	}
	// An edit without scope fields keeps it legacy; one with them makes it explicit as it read.
	if r := request(s, "PUT", "/api/v1/launchers/old", `{"base_url":"https://gw.example.com","model":"m2"}`); r.Code != 200 {
		t.Fatalf("edit: %d %s", r.Code, r.Body)
	}
	if l, _ := s.ManagedNamed(context.Background(), "old"); l.Share != "" {
		t.Fatalf("an edit without scope fields changed the scope: %+v", l)
	}
	if r := request(s, "PUT", "/api/v1/launchers/old", `{"base_url":"https://gw.example.com","model":"m2","delivery":"on_demand"}`); r.Code != 200 {
		t.Fatalf("edit: %d %s", r.Code, r.Body)
	}
	if l, _ := s.ManagedNamed(context.Background(), "old"); l.Share != ShareAll || l.Delivery != proto.DeliveryOnDemand || l.OwnService != proto.OwnServiceUse {
		t.Fatalf("explicit scope: %+v", l)
	}
}

func TestProviderScopeValidation(t *testing.T) {
	s, _ := scopeService(t)
	for _, body := range []string{
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","share":"selected"}`,
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","share":"everyone"}`,
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","delivery":"later"}`,
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","own_service":"maybe"}`,
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","share":"selected","scope_machines":["nowhere"]}`,
		`{"name":"a","base_url":"https://gw.example.com","model":"m1","api_key":"k","machine_keys":{"nowhere":"k2"}}`,
	} {
		if r := request(s, "POST", "/api/v1/launchers", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, r.Code, r.Body)
		}
	}
	if len(s.StoredLaunchers(context.Background())) != 0 {
		t.Fatal("a refused provider was saved")
	}
}

// Each computer is named only the providers in its scope, without their secrets; an older node gets the same with
// them; nothing reaches a computer out of scope.
func TestProviderCatalogFollowsScope(t *testing.T) {
	s, f := scopeService(t)
	addProviderM7(t, s, `{"name":"box","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-box-000000","share":"selected","scope_machines":["server"]}`)
	addProviderM7(t, s, `{"name":"shared","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-shared-0000"}`)
	addProviderM7(t, s, `{"name":"hubonly","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-hub-000000","share":"none"}`)
	f.mu.Lock()
	server, mac, work := f.catalog["server"], f.catalog["mac"], f.catalog["work"]
	f.mu.Unlock()
	if !slices.Equal(namesM7(server), []string{"box", "shared"}) || !slices.Equal(namesM7(mac), []string{"shared"}) || !slices.Equal(namesM7(work), []string{"shared"}) {
		t.Fatalf("catalogs: server %v mac %v work %v", namesM7(server), namesM7(mac), namesM7(work))
	}
	for _, l := range append(server, mac...) {
		if l.APIKey != "" || !l.Withheld || l.Rev == "" {
			t.Fatalf("a catalog entry carried its secrets or no rev: %+v", l)
		}
	}
	// A node from before the catalog: launchers.managed, scoped, keys included.
	f.mu.Lock()
	f.catalogNodes = false
	f.managed = map[string][]proto.ManagedLauncher{}
	f.mu.Unlock()
	s.PushManaged(context.Background(), "")
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(namesM7(f.managed["server"]), []string{"box", "shared"}) || !slices.Equal(namesM7(f.managed["mac"]), []string{"shared"}) {
		t.Fatalf("older nodes: server %v mac %v", namesM7(f.managed["server"]), namesM7(f.managed["mac"]))
	}
	if !slices.Equal(namesM7(f.managed["work"]), []string{"shared"}) {
		t.Fatalf("legacy work computer got %v", namesM7(f.managed["work"]))
	}
	if f.managed["server"][0].APIKey != "sk-test-box-000000" {
		t.Fatal("an older node in scope did not get the key")
	}
	// The connection's configuration: the catalog with launchers.managed to fall back to.
	f.mu.Unlock()
	calls := s.ManagedNodeCalls(context.Background(), "mac")
	f.mu.Lock()
	if len(calls) != 1 || calls[0].Method != DeviceLaunchersCatalog || calls[0].Fallback == nil || calls[0].Fallback.Method != assistantwire.DeviceLaunchersManaged {
		t.Fatalf("node calls: %+v", calls)
	}
	if strings.Contains(string(calls[0].Params), "sk-test") || strings.Contains(string(calls[0].Params), "box") {
		t.Fatalf("mac's catalog: %s", calls[0].Params)
	}
}

// Model configuration says why the main chat's provider does not run on its computer.
func TestModelConfigExplainsAnOutOfScopeProvider(t *testing.T) {
	s, _ := scopeService(t)
	addProviderM7(t, s, `{"name":"box","base_url":"https://gw.example.com","model":"m1","api_key":"sk-test-box-000000","share":"selected","scope_machines":["mac"]}`)
	// Not one to pick for the main chat on its computer; one picked before the scope changed stays and is explained.
	if r := modelRequest(s, "PUT", "assistant", `{"revision":0,"provider":"launcher.box","model":"m1"}`); r.Code != http.StatusBadRequest {
		t.Fatalf("binding the main chat to a provider out of its computer's scope: %d %s", r.Code, r.Body)
	}
	if err := s.PutSetting(context.Background(), ModelRecordKey("assistant"), ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.box", Model: "m1"}}); err != nil {
		t.Fatal(err)
	}
	p := purposeOf(t, s, "assistant")
	if p.MachineID != "server" || !strings.Contains(p.Status, "server") || slices.Contains(p.ProviderIDs, "launcher.box") {
		t.Fatalf("assistant purpose: machine %q status %q providers %v", p.MachineID, p.Status, p.ProviderIDs)
	}
}

// ownServiceHangs is a host whose machines never answer launchers.own_service before the call gives up.
type ownServiceHangs struct{ *serviceHost }

func (h ownServiceHangs) Call(ctx context.Context, device, method string, params, out any) error {
	if method == DeviceLaunchersOwnService {
		<-ctx.Done()
		return ctx.Err()
	}
	return h.serviceHost.Call(ctx, device, method, params, out)
}

func TestPickerOwnServiceKeepsTheLastAnswerWhenTimeRunsOut(t *testing.T) {
	s, f := scopeService(t)
	s.host = ownServiceHangs{f}
	previous := proto.OwnServiceState{Agent: "claude", Known: true, Own: true, Via: "login"}
	s.ModelsConfigState().OwnMu.Lock()
	s.ModelsConfigState().Own = map[string]OwnSeen{"mac/claude": {St: previous, At: time.Now().Add(-2 * OwnServiceFresh)}}
	s.ModelsConfigState().OwnMu.Unlock()
	for _, tc := range []struct {
		name   string
		budget time.Duration
	}{
		{name: "deadline already expired", budget: -time.Second},
		{name: "shortened probe times out", budget: 50 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), PickerDiscoveryDeadline{}, time.Now().Add(tc.budget))
			if got := s.OwnService(ctx, "mac", "claude"); got != previous {
				t.Fatalf("own service = %+v, want last answer %+v", got, previous)
			}
			if got, fresh := s.OwnServiceCached("mac", "claude"); got != previous || fresh {
				t.Fatalf("cached own service = %+v, fresh=%v, want the original stale answer", got, fresh)
			}
		})
	}
	current := proto.OwnServiceState{Agent: "claude", Known: true}
	f.mu.Lock()
	f.ownServices = map[string]proto.OwnServiceState{"mac/claude": current}
	f.mu.Unlock()
	s.host = f
	if got := s.OwnService(t.Context(), "mac", "claude"); got != current {
		t.Fatalf("own service after a successful probe = %+v, want %+v", got, current)
	}
	if got, fresh := s.OwnServiceCached("mac", "claude"); got != current || !fresh {
		t.Fatalf("updated own service = %+v, fresh=%v, want the new answer", got, fresh)
	}
}
