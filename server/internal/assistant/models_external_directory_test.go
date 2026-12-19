//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExternalDirectoryIsMainChatOnlyAndMachineLocal(t *testing.T) {
	s, f, l := externalPickFixture(t)
	other := externalTestLauncher()
	other.External.Name, other.External.Revision = "Other computer connection", "other-recipe"
	other.External.Models = []proto.AgentModel{{ID: "vendor/other-model", Default: true}}
	f.mu.Lock()
	f.devices = []Device{{ID: "server", Name: "First computer", Online: true, ExternalInventory: true}, {ID: "other", Name: "Second computer", Online: true, ExternalInventory: true}}
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude"}, l}, "other": {{Name: "claude"}, other}}
	f.sessions["other"] = nil
	// Hub-configured wrappers cannot overwrite a local adapter's identity or recipe.
	f.hello.Models.Launchers = map[string][]ConfiguredLauncher{
		"server": {{Launcher: proto.Launcher{Name: l.Name, Model: "forged-model", BaseURL: "https://example.invalid"}, AgentType: "codex"}},
	}
	f.mu.Unlock()
	for _, tc := range []struct {
		machine string
		want    proto.Launcher
	}{{"server", l}, {"other", other}} {
		r := request(s, "GET", "/api/v1/machines/"+tc.machine+"/launchers?purpose=assistant", "")
		var out struct {
			Launchers []models.LauncherWithHealth `json:"launchers"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("%s directory: %d %s", tc.machine, r.Code, r.Body.String())
		}
		i := slices.IndexFunc(out.Launchers, func(x models.LauncherWithHealth) bool { return x.Name == l.Name })
		if i < 0 {
			t.Fatalf("external connection missing from %s: %s", tc.machine, r.Body.String())
		}
		got := out.Launchers[i]
		if got.External == nil || got.External.Revision != tc.want.External.Revision || got.DisplayName != tc.want.External.Name ||
			got.AgentType != "claude" || got.Model == "forged-model" || got.BaseURL != "" || got.External.Models[0].ID != tc.want.External.Models[0].ID {
			t.Fatalf("machine-local metadata was overwritten or leaked: %+v", got)
		}
		for _, purpose := range []string{"", "agent.new", "schedule", "kb", "other"} {
			r = request(s, "GET", "/api/v1/machines/"+tc.machine+"/launchers?purpose="+purpose, "")
			if r.Code != 200 || strings.Contains(r.Body.String(), l.Name) {
				t.Fatalf("external connection entered %s's %q directory: %d %s", tc.machine, purpose, r.Code, r.Body.String())
			}
		}
	}
	for _, purpose := range models.ModelPurposes {
		p, err := s.models().ModelPurposeDef(t.Context(), purpose.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s.models().ModelProviderCompatible(p, models.ModelProvider{ID: models.LauncherProvider(l.Name), Kind: "launcher", Agent: "claude"}, nil) {
			t.Fatalf("external connection was offered as a configurable provider for %s", p.ID)
		}
	}
	// The shared provider overview has no machine's external execution metadata to mix.
	for _, v := range s.models().LauncherViews(t.Context()) {
		if v.Name == l.Name {
			t.Fatalf("a machine-local connection entered the global provider view: %+v", v)
		}
	}
}

func TestExternalDirectoryDoesNotWaitForOrReplaceTheOrdinarySource(t *testing.T) {
	for _, shellFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("shellFails=%v", shellFails), func(t *testing.T) {
			s, f, l := externalPickFixture(t)
			ordinary := proto.Launcher{Name: "ordinary-pick", Source: "path"}
			f.mu.Lock()
			f.launcherList = append(f.launcherList, ordinary)
			f.mu.Unlock()
			if err := s.models().PutSetting(t.Context(), models.LaunchersZshrcKey, map[string][]proto.Launcher{"server": {ordinary}}); err != nil {
				t.Fatal(err)
			}
			if r := putPick(t, s, "main", `{"launcher":"ordinary-pick"}`); r.Code != 200 {
				t.Fatal(r.Body.String())
			}
			s.models().ZshrcLaunchersLastSeen(t.Context())
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			s.hub = externalInventoryContextHub(f, func(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
				var params map[string]any
				if err := json.Unmarshal(p.Params, &params); err != nil {
					return nil, err
				}
				if params["source"] == "external" {
					return json.Marshal(models.LauncherListing{Source: "external", Launchers: []proto.Launcher{l}})
				}
				once.Do(func() { close(started) })
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if shellFails {
					return nil, errors.New("example shell inventory failed")
				}
				return json.Marshal(models.LauncherListing{Launchers: []proto.Launcher{ordinary}})
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			// The normal HTTP route must answer before the ordinary shell is released.
			answer := make(chan string, 1)
			go func() {
				r := httptest.NewRequest("GET", "/api/v1/machines/server/launchers?purpose=assistant", nil).WithContext(ctx)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				answer <- fmt.Sprintf("%d %s", w.Code, w.Body.String())
			}()
			select {
			case raw := <-answer:
				if !strings.HasPrefix(raw, "200 ") || !strings.Contains(raw, l.Name) || !strings.Contains(raw, ordinary.Name) {
					close(release)
					t.Fatalf("independent directory lost a source: %s", raw)
				}
			case <-time.After(time.Second):
				close(release)
				t.Fatal("the external directory waited for the ordinary login shell")
			}
			<-started
			close(release)
			waitFor(t, "the ordinary source refresh", func() bool {
				s.models().ModelsConfigState().ZshrcMu.Lock()
				defer s.models().ModelsConfigState().ZshrcMu.Unlock()
				return !s.models().ModelsConfigState().ZshrcRefreshing
			})
			seen, _ := s.models().ZshrcLaunchersLastSeen(t.Context())
			for _, machine := range seen {
				if machine.MachineID != "server" {
					continue
				}
				if !slices.ContainsFunc(machine.Launchers, func(x proto.Launcher) bool { return x.Name == ordinary.Name }) ||
					!slices.ContainsFunc(machine.Launchers, func(x proto.Launcher) bool { return x.Name == l.Name }) || shellFails && machine.Sync.State != "error" {
					t.Fatalf("one source overwrote another or masked its failure: %+v", machine)
				}
			}
			params, err := send(t, s, "main", map[string]any{})
			if err != nil || params["launcher"] != ordinary.Name || params["external"] != nil {
				t.Fatalf("an external update invalidated the ordinary pick: %v %v", params, err)
			}
		})
	}
}

func TestExternalDirectoryRequiresTheEnabledNodeSignal(t *testing.T) {
	s, f, l := externalPickFixture(t)
	pickExternal(t, s, l, "vendor/model-one")
	if err := s.models().SyncExternalDirectory(t.Context(), f.devices[0], false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.devices[0].ExternalInventory = false
	f.mu.Unlock()
	var calls atomic.Int32
	s.hub = externalInventoryContextHub(f, func(_ context.Context, _ DeviceCall) (json.RawMessage, error) {
		calls.Add(1)
		return json.Marshal(models.LauncherListing{})
	})
	requireExternalError(t, s.sendModel(t.Context(), "server", "main", map[string]any{}, i18n.En), "disabled")
	if calls.Load() != 0 {
		t.Fatal("a stale external snapshot caused an inventory RPC on a disabled node")
	}
	if err := s.models().SyncExternalDirectory(t.Context(), Device{ID: "server", Online: true}, true); err != nil || calls.Load() != 0 {
		t.Fatalf("disabled source refresh probed a legacy node: %v calls=%d", err, calls.Load())
	}
}

func TestExternalDirectoryRequiresASourceTaggedAnswer(t *testing.T) {
	s, f, l := externalPickFixture(t)
	pickExternal(t, s, l, "vendor/model-one")
	f.answerNode(DeviceLaunchersList, func(_ string, _ json.RawMessage) (any, error) {
		return models.LauncherListing{Launchers: []proto.Launcher{l}}, nil
	})
	requireExternalError(t, s.sendModel(t.Context(), "server", "main", map[string]any{}, i18n.En), "protocol_unsupported")
}

func TestExternalLaunchersChangedDoesNotWaitForConversationReads(t *testing.T) {
	st := &memStore{}
	s := withKnowledge(&Service{})
	s.setStore(func() Store { return st })
	// Block Store reads as a stalled tombstone read would. A machine-level
	// directory invalidation neither reads nor forwards a conversation's data.
	st.mu.Lock()
	defer st.mu.Unlock()
	defer st.Stall()()
	s.models().ModelsConfigState().ZshrcRefreshing = true // the existing refresher owns the next inventory pass
	done := make(chan bool, 1)
	go func() {
		done <- s.NodeEvent("server", "launchers.changed", json.RawMessage(`{}`))
	}()
	select {
	case forwarded := <-done:
		if forwarded {
			t.Fatal("manager-owned launcher event was forwarded")
		}
	case <-time.After(time.Second):
		t.Fatal("directory invalidation waited for an unrelated conversation read")
	}
	s.models().ModelsConfigState().ZshrcMu.Lock()
	again := s.models().ModelsConfigState().ZshrcRefreshAgain
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	if !again {
		t.Fatal("directory invalidation did not schedule another inventory pass")
	}
}

func TestExternalDirectoryInvalidationKeepsDeletedSessionEventsBlocked(t *testing.T) {
	s, _, _ := externalPickFixture(t)
	if err := s.deleteConversation(t.Context(), "server", "side"); err != nil {
		t.Fatal(err)
	}
	s.models().ModelsConfigState().ZshrcMu.Lock()
	s.models().ModelsConfigState().ZshrcRefreshing = true
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	if s.NodeEvent("server", "launchers.changed", json.RawMessage(`{}`)) {
		t.Fatal("manager-owned launcher event was forwarded")
	}
	for _, event := range []string{"session.items", "session.delta", "session.screen"} {
		if s.NodeEvent("server", event, json.RawMessage(`{"session_id":"side","text":"Synthetic old content"}`)) {
			t.Fatalf("deleted conversation's %s was forwarded after directory invalidation", event)
		}
	}
	if !s.NodeEvent("server", "session.delta", json.RawMessage(`{"session_id":"main","text":"Synthetic current content"}`)) {
		t.Fatal("directory invalidation blocked an unrelated current conversation")
	}
}

func TestExternalLaunchersChangedRefreshesColdDirectoryWithoutBlocking(t *testing.T) {
	s, f, l := externalPickFixture(t)
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	f.mu.Unlock()
	_ = s.models().ZshrcLaunchers(t.Context(), true)
	s.models().ModelsConfigState().CacheMu.Lock()
	s.models().ModelsConfigState().CacheAt = map[string]time.Time{"server\x00" + l.Name: time.Now(), "other\x00" + l.Name: time.Now()}
	s.models().ModelsConfigState().Have = map[string]map[string]bool{"server\x00" + l.Name: {"old": true}, "other\x00" + l.Name: {"keep": true}}
	s.models().ModelsConfigState().CacheMu.Unlock()
	gate := make(chan struct{})
	f.mu.Lock()
	f.launcherGate = gate
	f.launcherList = append(f.launcherList, l)
	f.mu.Unlock()
	start := time.Now()
	if forwarded := s.NodeEvent("server", "launchers.changed", json.RawMessage(`{}`)); forwarded {
		t.Fatal("manager-owned launcher event was forwarded unnecessarily")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("node read loop waited for the directory: %v", elapsed)
	}
	s.models().ModelsConfigState().CacheMu.Lock()
	_, invalidated := s.models().ModelsConfigState().CacheAt["server\x00"+l.Name]
	_, untouched := s.models().ModelsConfigState().CacheAt["other\x00"+l.Name]
	s.models().ModelsConfigState().CacheMu.Unlock()
	if invalidated || !untouched {
		t.Fatal("model-cache invalidation was not machine-scoped")
	}
	// A second event arriving while the first refresh runs must schedule another pass.
	s.NodeEvent("server", "launchers.changed", json.RawMessage(`{}`))
	s.models().ModelsConfigState().ZshrcMu.Lock()
	again := s.models().ModelsConfigState().ZshrcRefreshAgain
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	if !again {
		t.Fatal("a directory change during a refresh was dropped")
	}
	close(gate)
	waitFor(t, "the external directory refresh", func() bool {
		s.models().ModelsConfigState().ZshrcMu.Lock()
		defer s.models().ModelsConfigState().ZshrcMu.Unlock()
		return !s.models().ModelsConfigState().ZshrcRefreshing
	})
	seen, _ := s.models().ZshrcLaunchersLastSeen(context.Background())
	if !slices.ContainsFunc(seen, func(x models.ZshrcLaunchers) bool {
		return x.MachineID == "server" && slices.ContainsFunc(x.Launchers, func(y proto.Launcher) bool { return y.Name == l.Name })
	}) {
		t.Fatalf("cold source never reached the last-seen snapshot: %+v", seen)
	}
	var saved map[string][]proto.Launcher
	if ok, err := s.store().Setting(t.Context(), models.LaunchersZshrcKey, &saved); err != nil || !ok || !slices.ContainsFunc(saved["server"], func(x proto.Launcher) bool { return x.Name == l.Name }) {
		t.Fatalf("updated directory was not persisted: %v %v", saved, err)
	}
}
