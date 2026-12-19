package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/execpoolhost"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestModuleSettingsSurviveUnloadingAndReset(t *testing.T) {
	ctx, store := t.Context(), moduleSettingsStore(t)
	hub := newBatchTestHub("en", false, assistant.Device{ID: "server", Online: true})
	var modules []modapi.Module
	for _, module := range kernel.Builtin() {
		if id := module.Info().ID; id == "task-workspace" {
			modules = append(modules, module)
		}
	}
	if len(modules) != 1 {
		t.Skip("requires task workspace")
	}
	start := func() *assistant.Service {
		return assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: modules, Logf: safeBatchLogf(t)})
	}
	service := start()
	read := func(key string) string {
		t.Helper()
		result := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "get", "key": key})
		if result.IsError || len(result.Content) != 1 {
			t.Fatalf("read %s: %+v", key, result)
		}
		return result.Content[0].Text
	}
	set := func(key, value string) {
		t.Helper()
		done := make(chan proto.ToolResult, 1)
		go func() {
			done <- callSettingsTool(ctx, service, "conversation", map[string]any{"action": "set", "key": key, "value": json.RawMessage(value)})
		}()
		card := awaitBatchCard(t, hub)
		if !strings.Contains(string(card.ToolInput), key) {
			t.Fatalf("unexpected approval for %s: %+v", key, card)
		}
		answerCard(t, ctx, service, card.ID, true)
		if result := <-done; result.IsError {
			t.Fatalf("set %s: %+v", key, result)
		}
	}
	values := map[string]string{
		modapi.OwnerWordsProgressAwayKey:  "3.5",
		modapi.OwnerWordsTriageEnabledKey: "true",
		modapi.OwnerWordsTriageEveryKey:   "30",
	}
	defaults := make(map[string]string)
	for key, value := range values {
		defaults[key] = read(key)
		set(key, value)
	}
	service = newBatchService(t, hub, store)
	for key := range values {
		list := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "list", "query": key})
		if list.IsError || len(list.Content) != 1 || strings.Contains(list.Content[0].Text, key) {
			t.Fatalf("hidden %s listed: %+v", key, list)
		}
		for _, action := range []string{"get", "set"} {
			result := callSettingsTool(ctx, service, "conversation", map[string]any{"action": action, "key": key, "value": nil})
			if !result.IsError || !strings.Contains(result.Content[0].Text, "module is off") {
				t.Fatalf("hidden %s %s: %+v", action, key, result)
			}
		}
	}
	service = start()
	for key, value := range values {
		if got := read(key); got != value {
			t.Fatalf("reloaded %s = %s, want %s", key, got, value)
		}
		set(key, "null")
		if got := read(key); got != defaults[key] {
			t.Fatalf("reset %s = %s, want %s", key, got, defaults[key])
		}
	}
}

func TestConcurrentModulePUTsStayOnTheExplicitManager(t *testing.T) {
	st, otherStore := &platformtest.MemStore{}, &platformtest.MemStore{}
	server := func(id string, store assistant.Store) *assistant.Service {
		return assistant.New(assistant.Options{ID: id, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	}
	const manager = "modules-test"
	s, other := server(manager, st), server(assistantwire.AssistantID, otherStore)
	put := func(s *assistant.Service, target, id string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPut, assistantwire.ModulesPath,
			strings.NewReader(`{"module":"`+id+`","state":"enabled"}`))
		r.Header.Set(assistant.RoleHeader, "full")
		r.Header.Set(assistantwire.ManagerHeader, target)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := put(other, manager, modapi.PersonalTodosModule); w.Code != http.StatusForbidden {
		t.Fatalf("another manager accepted the write: %d %s", w.Code, w.Body)
	}

	start := make(chan struct{})
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, id := range []string{modapi.PersonalTodosModule, execpoolhost.ModuleID} {
		go func() {
			<-start
			done <- put(s, manager, id)
		}()
	}
	close(start)
	for range 2 {
		if w := <-done; w.Code != http.StatusOK {
			t.Fatalf("concurrent PUT: %d %s", w.Code, w.Body)
		}
	}
	if sw, err := settings.ReadModuleSwitch(t.Context(), st); err != nil ||
		!slices.Equal(sw.Enabled, []string{execpoolhost.ModuleID, modapi.PersonalTodosModule}) {
		t.Fatalf("target choices = %+v, %v", sw, err)
	}
	if sw, err := settings.ReadModuleSwitch(t.Context(), otherStore); err != nil || len(sw.Enabled) != 0 {
		t.Fatalf("other manager's choices = %+v, %v", sw, err)
	}
	if w := put(s, manager, execpoolhost.ModuleID); w.Code != http.StatusOK || st.Puts() != 2 {
		t.Fatalf("repeated PUT = %d %s, writes = %d", w.Code, w.Body, st.Puts())
	}
}

type aliasHost struct {
	assistant.ExtensionTools
	enabled bool
	change  assistantwire.ModuleSwitchUpdate
	actor   string
}

func (host *aliasHost) ProjectModuleAliases(_ context.Context, view *assistantwire.ModuleSwitchView) error {
	view.HotReload = append(view.HotReload, "weekly-review")
	if !host.enabled {
		view.Disabled = append(view.Disabled, "weekly-review")
	}
	return nil
}

func (host *aliasHost) SwitchModuleAlias(_ context.Context, change assistantwire.ModuleSwitchUpdate, actor string) error {
	host.change, host.actor = change, actor
	host.enabled = change.State == assistantwire.ModuleSwitchStateEnabled
	return nil
}

func TestExtensionModuleAliasBinding(test *testing.T) {
	store := new(platformtest.MemStore)
	service := assistant.New(assistant.Options{ID: assistantwire.AssistantID, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	host := &aliasHost{enabled: true}
	service.SetExtensions(host)
	disable := func() *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(test.Context(), http.MethodPut, assistantwire.ModulesPath, strings.NewReader(`{"module":"weekly-review","state":"disabled"}`))
		req.Header.Set(assistant.RoleHeader, "full")
		req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		req.Header.Set(assistantwire.DeviceIDHeader, "phone")
		reply := httptest.NewRecorder()
		service.ServeHTTP(reply, req)
		return reply
	}
	writes := store.Puts()
	reply := disable()
	var view assistantwire.ModuleSwitchView
	if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &view) != nil || !slices.Contains(view.Disabled, "weekly-review") || !slices.Contains(view.HotReload, "weekly-review") {
		test.Fatalf("alias projection: %d %s", reply.Code, reply.Body)
	}
	if host.actor != "phone" || host.change.Module != "weekly-review" || host.change.State != assistantwire.ModuleSwitchStateDisabled || store.Puts() != writes {
		test.Fatalf("alias write: %q %+v, local writes: %d", host.actor, host.change, store.Puts()-writes)
	}
	service.SetExtensions(nil)
	if reply := disable(); reply.Code != http.StatusServiceUnavailable || store.Puts() != writes {
		test.Fatalf("detached host: %d %s", reply.Code, reply.Body)
	}
}

func TestModuleReplacementChecksInstallationAtApproval(test *testing.T) {
	ctx, store := test.Context(), new(platformtest.MemStore)
	const alias = "weekly-review"
	legacy := settings.ModuleSwitch{Disabled: []string{alias, "glasses"}}
	if off := legacy.OffFor(nil); !slices.Equal(off, []string{"glasses"}) {
		test.Fatalf("legacy settings overrode the installation: %v", off)
	}
	changes := settings.NewModuleChanges(nil)
	host := new(aliasHost)
	changes.BindAliases(host)
	proposal, err := changes.Prepare(ctx, store, new(kernel.Kernel), json.RawMessage(`{"disabled":["weekly-review","glasses"]}`))
	if err != nil || proposal.Unchanged() {
		test.Fatalf("prepare legacy replacement: %v", err)
	}
	host.enabled = true
	if err := changes.Replace(ctx, store, proposal); !errors.Is(err, approval.ErrStale) || store.Puts() != 0 || host.change.Module != "" {
		test.Fatalf("changed alias should invalidate approval before writing, got %v (%d writes)", err, store.Puts())
	}
}

func TestPrepareModuleReplacementRejectsInvalidIDs(t *testing.T) {
	st := &platformtest.MemStore{}
	for _, tc := range []struct{ raw, want string }{
		{`{"disabled":["missing"]}`, `unknown module "missing"`},
		{`{"disabled":["personal-todos","personal-todos"]}`, `duplicate module "personal-todos"`},
	} {
		_, err := settings.PrepareModuleReplacement(t.Context(), st, new(kernel.Kernel), json.RawMessage(tc.raw))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.raw, err, tc.want)
		}
	}
	if st.Puts() != 0 {
		t.Fatal("validating a module proposal wrote settings")
	}
}

func TestModuleReplacementChecksTheLockedRow(t *testing.T) {
	ctx := t.Context()
	st := &platformtest.MemStore{}
	replacement, err := settings.PrepareModuleReplacement(ctx, st, new(kernel.Kernel), json.RawMessage(`{"disabled":["personal-todos"]}`))
	if err != nil {
		t.Fatal(err)
	}
	other := settings.NewModuleChanges(nil)
	waiting := moduleUpdateStore{st, func() error {
		// A different writer commits while this replacement is about to take the row lock.
		_, err := other.Patch(ctx, st, enableModule(execpoolhost.ModuleID), true)
		return err
	}}
	changes := settings.NewModuleChanges(nil)
	if err := changes.Replace(ctx, waiting, replacement); !errors.Is(err, approval.ErrStale) {
		t.Fatalf("got %v, want stale approval", err)
	}
	if sw, err := settings.ReadModuleSwitch(ctx, st); err != nil || len(sw.Disabled) != 0 ||
		!slices.Equal(sw.Enabled, []string{execpoolhost.ModuleID}) {
		t.Fatalf("stale approval changed the stored switch: %+v, %v", sw, err)
	}
}

type moduleUpdateStore struct {
	*platformtest.MemStore
	beforeLock func() error
}

func (st moduleUpdateStore) UpdateSetting(ctx context.Context, key string, edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if err := st.beforeLock(); err != nil {
		return nil, err
	}
	return st.MemStore.UpdateSetting(ctx, key, edit)
}

func TestModuleChangesRetryPublicationWithoutRewriting(t *testing.T) {
	ctx := t.Context()
	st := &platformtest.MemStore{}
	writeFailed := errors.New("write failed")
	publishFailed := errors.New("publication failed")
	attempts := 0
	changes := settings.NewModuleChanges(func(ctx context.Context, sw settings.ModuleSwitch) error {
		attempts++
		saved, err := settings.ReadModuleSwitch(ctx, st)
		if err != nil || !slices.Equal(saved.Enabled, sw.Enabled) || !slices.Equal(saved.Enabled, []string{execpoolhost.ModuleID}) {
			t.Fatalf("publication received %+v with committed state %+v, %v", sw, saved, err)
		}
		if attempts == 1 {
			return publishFailed
		}
		return nil
	})
	patch := enableModule(execpoolhost.ModuleID)
	st.FailPuts(writeFailed)
	if _, err := changes.Patch(ctx, st, patch, true); !errors.Is(err, writeFailed) || attempts != 0 || st.Puts() != 0 {
		t.Fatalf("failed write: error %v, publication attempts %d, writes %d", err, attempts, st.Puts())
	}
	st.FailPuts(nil)
	if _, err := changes.Patch(ctx, st, patch, true); !errors.Is(err, publishFailed) || attempts != 1 || st.Puts() != 1 {
		t.Fatalf("failed publication: error %v, publication attempts %d, writes %d", err, attempts, st.Puts())
	}
	if _, err := changes.Patch(ctx, st, patch, true); err != nil || attempts != 2 || st.Puts() != 1 {
		t.Fatalf("retry: error %v, publication attempts %d, writes %d", err, attempts, st.Puts())
	}
}

func TestModuleChangesPublishInWriteOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	st := &platformtest.MemStore{}
	replacement, err := settings.PrepareModuleReplacement(ctx, st, new(kernel.Kernel), json.RawMessage(`{"enabled":["execution-pools"]}`))
	if err != nil {
		t.Fatal(err)
	}
	published := make(chan settings.ModuleSwitch, 2)
	releaseFirst := make(chan struct{})
	changes := settings.NewModuleChanges(func(ctx context.Context, sw settings.ModuleSwitch) error {
		published <- sw
		if len(sw.Enabled) == 1 {
			select {
			case <-releaseFirst:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	done := make(chan error, 2)
	go func() { done <- changes.Replace(ctx, st, replacement) }()
	first := nextModulePublication(t, ctx, published)
	if !slices.Equal(first.Enabled, []string{execpoolhost.ModuleID}) {
		t.Fatalf("first publication = %+v", first)
	}
	started := make(chan struct{})
	go func() {
		close(started)
		_, err := changes.Patch(ctx, st, enableModule(modapi.PersonalTodosModule), true)
		done <- err
	}()
	<-started
	select {
	case sw := <-published:
		t.Fatalf("published %+v while the first publication was pending", sw)
	case <-time.After(25 * time.Millisecond):
	}
	close(releaseFirst)
	second := nextModulePublication(t, ctx, published)
	if !slices.Equal(second.Enabled, []string{execpoolhost.ModuleID, modapi.PersonalTodosModule}) {
		t.Fatalf("second publication = %+v", second)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func nextModulePublication(t *testing.T, ctx context.Context, published <-chan settings.ModuleSwitch) settings.ModuleSwitch {
	t.Helper()
	select {
	case sw := <-published:
		return sw
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return settings.ModuleSwitch{}
	}
}

func TestModulePatchPreservesHistoricalSeed(t *testing.T) {
	ctx := t.Context()
	st := &platformtest.MemStore{}
	if err := st.PutSetting(ctx, execpoolhost.PoolsSettingKey, json.RawMessage(`[{"id":"example"}]`)); err != nil {
		t.Fatal(err)
	}
	if off := assistant.ReadModuleSwitch(ctx, st, t.Logf); slices.Contains(off, execpoolhost.ModuleID) {
		t.Fatalf("startup lost the saved pools: %v", off)
	}
	changes := settings.NewModuleChanges(nil)
	if _, err := changes.Patch(ctx, st, enableModule(modapi.PersonalTodosModule), true); err != nil {
		t.Fatal(err)
	}
	var saved db.ModuleSwitch
	if found, err := st.Setting(ctx, db.ModulesSettingKey, &saved); err != nil || !found ||
		!slices.Equal(saved.Enabled, []string{execpoolhost.ModuleID, modapi.PersonalTodosModule}) {
		t.Fatalf("stored choice after startup and PUT: %+v, found %v, error %v", saved, found, err)
	}
}

func enableModule(id string) assistantwire.ModuleSwitchUpdate {
	return assistantwire.ModuleSwitchUpdate{Module: id, State: assistantwire.ModuleSwitchStateEnabled}
}
