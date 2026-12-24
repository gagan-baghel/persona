package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convpins"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/settingshape"
	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	chat      = g.Root + "/conversations/" + g.Other
	pin       = chat + "/pin"
	second    = "conv-c-0003"
	otherPin  = g.Root + "/conversations/" + second + "/pin"
	direction = g.Root + "/directions/" + g.Other
	convert   = direction + "/end-and-pin"
)

func TestMain(main *testing.M) { os.Exit(testhome.Main(func() int { return dbtest.Main(main) })) }

type node struct {
	*g.Node
	mu      sync.Mutex
	profile *w.Profile
	sidebar bool
}

func (host *node) Snapshot(_ context.Context, snapshot w.Snapshot) (w.SnapshotResult, error) {
	host.mu.Lock()
	host.profile = snapshot.Profile
	host.mu.Unlock()
	return w.SnapshotResult{}, nil
}

func (host *node) Tell(event string, payload any) error {
	if card, ok := payload.(w.FleetInteraction); ok && event == w.EventFleetInteraction && card.Interaction.ToolName == "persona_settings" {
		select {
		case host.Cards <- card.Interaction:
		default:
		}
	}
	return nil
}

func (host *node) Broadcast(_ context.Context, event w.Broadcast) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(event.Message, &fields) == nil && string(fields["type"]) == `"assistant_settings"` && fields["sidebar"] != nil {
		host.mu.Lock()
		host.sidebar = true
		host.mu.Unlock()
	}
}

func manager(store assistant.Store) (*assistant.Service, *node) {
	host := &node{Node: g.Inventory("mac", g.Main, g.Other, second, "supervisor")}
	service := assistant.New(assistant.Options{Store: func() assistant.Store { return store }, Hub: g.ObservedHub{Hub: host}, Modules: []modapi.Module{}})
	return service, host
}

func seed(t *testing.T, store assistant.Store, initial assistant.Settings) {
	t.Helper()
	initial.Main, initial.MachineID = g.Main, "mac"
	g.Put(t, store, settings.ProfileKey, initial)
}

func profile(t *testing.T, store assistant.Store) assistant.Settings {
	t.Helper()
	return g.Read[assistant.Settings](t, store, settings.ProfileKey)
}

func wantActiveDirection(t *testing.T, service http.Handler, id string, active bool) {
	t.Helper()
	result := new(g.Trace).Do(t, service, "GET", g.Root+"/leaders", "", 200)
	var response struct {
		Directions []w.LeaderChangedEvent `json:"leaders"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(response.Directions, func(d w.LeaderChangedEvent) bool { return d.ID == id && !d.Ended }) != active {
		t.Fatalf("want active direction %s = %v, got %v", id, active, response.Directions)
	}
}

// Compare the persisted wire field, including order and legacy entries that the active directory omits.
func wantStoredDirectionIDs(t *testing.T, store assistant.Store, ids ...string) {
	t.Helper()
	row := g.Read[struct {
		IDs []string `json:"leaders"`
	}](t, store, settings.ProfileKey)
	if !slices.Equal(row.IDs, ids) {
		t.Fatalf("saved direction IDs = %v, want %v", row.IDs, ids)
	}
}

func wantPins(t *testing.T, value assistant.Settings, ids ...string) {
	t.Helper()
	var want []w.ConversationPin
	for _, id := range ids {
		want = append(want, w.ConversationPin{ConversationID: wireids.ConversationID(id), MachineID: "mac"})
	}
	if !slices.Equal(value.PinnedConversations, want) {
		t.Fatalf("pins = %+v; want %+v", value.PinnedConversations, want)
	}
}

func view(t *testing.T, service http.Handler, role string, trusted, supported bool) assistant.Settings {
	t.Helper()
	request := httptest.NewRequest("GET", g.Root, nil)
	request.Header.Set(w.RoleHeader, role)
	request.Header.Set(w.ManagerHeader, w.AssistantID)
	if trusted {
		request.Header.Set(w.ConversationPinsHeader, "1")
	}
	response := httptest.NewRecorder()
	service.ServeHTTP(response, request)
	var result struct {
		assistant.Settings
		Supported  *bool `json:"conversation_pins_supported"`
		Orthogonal *bool `json:"conversation_pins_orthogonal"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Supported == nil || *result.Supported != supported || result.Orthogonal == nil || *result.Orthogonal != supported {
		t.Fatalf("profile: %d, support %v; want %v; %.350s", response.Code, result.Supported, supported, response.Body.String())
	}
	return result.Settings
}

func edit(t *testing.T, service http.Handler, method, path string, changed bool) {
	t.Helper()
	editWithEnded(t, service, method, path, changed, strings.HasSuffix(path, "/end-and-pin"))
}

func editWithEnded(t *testing.T, service http.Handler, method, path string, changed, ended bool) {
	t.Helper()
	trace := new(g.Trace)
	result := trace.Do(t, service, method, path, "", 200)
	var receipt w.EndAndPinReceipt
	id := strings.Split(path, "/")[5]
	if json.Unmarshal(result.Body.Bytes(), &receipt) != nil || string(receipt.ConversationID) != id || receipt.Changed != changed || receipt.Pinned != (method == "POST") || receipt.Ended != ended {
		t.Fatalf("%s %s = %s (want changed=%v ended=%v)", method, path, result.Body, changed, ended)
	}
	if changed {
		trace.WantEvents(t, 1, w.AssistantID)
	} else {
		trace.WantEvents(t, 0)
	}
}

func TestManagerProjectionAndSnapshotReplay(t *testing.T) {
	store := new(g.CompositeStore)
	seed(t, store, assistant.Settings{Leaders: []string{"existing"}, PinnedDirectionsMigrated: true})
	service, host := manager(store)
	wantPins(t, view(t, service, "full", true, true))
	edit(t, service, "POST", pin, true)
	host.mu.Lock()
	published, sidebar := host.profile, host.sidebar
	host.mu.Unlock()
	if published == nil || !slices.Contains(published.Keep, w.SessionRef{MachineID: "mac", SessionID: g.Other}) || sidebar {
		t.Fatalf("missing explicit Keep or invalidation included sidebar: %+v, %t", published, sidebar)
	}
	wantPins(t, view(t, service, "full", false, false), g.Other)
	stale := g.JSON(t, map[string]any{"pinned_conversations": profile(t, store).PinnedConversations, "notes": "older client"})
	full := new(g.Trace).Do(t, service, "GET", g.Root, "", 200).Body.String()
	edit(t, service, "POST", otherPin, true)
	edit(t, service, "POST", pin, false)
	wantPins(t, view(t, service, "full", true, true), second, g.Other)
	wantPins(t, view(t, service, "extension", true, false))
	for _, method := range []string{"PUT", "PATCH"} {
		new(g.Trace).Do(t, service, method, g.Root, full, 409)
		wantPins(t, profile(t, store), second, g.Other)
		for _, payload := range []string{stale, `{"pinned_conversations":[],"notes":"test"}`, `{"notes":"legacy"}`} {
			new(g.Trace).Do(t, service, method, g.Root, payload, 200)
			actual := profile(t, store)
			wantPins(t, actual, second, g.Other)
			if !slices.Equal(actual.Leaders, []string{"existing"}) {
				t.Fatal(actual.Leaders)
			}
		}
	}
	edit(t, service, "DELETE", pin, true)
	edit(t, service, "DELETE", pin, false)
	wantPins(t, profile(t, store), second)
	legacy, _ := manager(&platformtest.MemStore{})
	wantPins(t, view(t, legacy, "full", true, false))
	new(g.Trace).Do(t, legacy, "POST", pin, "", 503)
}

func TestOlderManagerPreservesUnknownPinsAcrossPromotion(t *testing.T) {
	store := new(g.Store)
	seed(t, store, assistant.Settings{ConversationOrder: []string{g.Other, second}})
	service, _ := manager(store)
	edit(t, service, "POST", pin, true)
	edit(t, service, "POST", otherPin, true)
	type oldProfile struct {
		Leaders []string `json:"leaders"`
	}
	legacy := g.Read[settingshape.Preserving[oldProfile]](t, store, settings.ProfileKey)
	g.Put(t, store, settings.ProfileKey, legacy.With(oldProfile{Leaders: []string{g.Other}}))
	wantPins(t, profile(t, store), second, g.Other)
	upgraded, _ := manager(store)
	wantPins(t, view(t, upgraded, "full", true, true), second, g.Other)
	new(g.Trace).Do(t, upgraded, "PATCH", g.Root, `{"notes":"newer client"}`, 200)
	value := profile(t, store)
	wantPins(t, value, second, g.Other)
	wantStoredDirectionIDs(t, store, g.Other)
	if !slices.Equal(value.ConversationOrder, []string{g.Other, second}) {
		t.Fatal("upgrade reordered conversations")
	}
	new(g.Trace).Do(t, upgraded, "PATCH", g.Root, `{"main":"`+second+`"}`, 200)
	wantPins(t, profile(t, store), g.Other)
}

type unreadableLedger struct{ *g.Store }

func (store unreadableLedger) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == convpins.ArchiveKey {
		return false, errors.New("archive unavailable")
	}
	return store.Store.Setting(ctx, key, out)
}

func TestUnreadableEvidenceCannotPublishAnEmptyKeep(t *testing.T) {
	store := unreadableLedger{new(g.Store)}
	seed(t, store, assistant.Settings{PinnedConversations: []w.ConversationPin{{MachineID: "mac", ConversationID: g.Other}}})
	service, host := manager(store)
	new(g.Trace).Do(t, service, "GET", g.Root, "", 503)
	service.Resync(t.Context())
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.profile != nil && host.profile.Keep != nil {
		t.Fatalf("published replacement Keep on error: %v", host.profile.Keep)
	}
}

func TestSelectedManagerScopesDataCapabilityAndEvents(t *testing.T) {
	const selected = "m-010203"
	store := new(g.Store)
	seed(t, store, assistant.Settings{})
	host := g.Inventory("mac", g.Main, g.Other)
	host.Rows[1].Manager = selected
	service := assistant.New(assistant.Options{ID: selected, Store: func() assistant.Store { return store }, Hub: g.ObservedHub{Hub: host}, Modules: []modapi.Module{}})
	new(g.Trace).Do(t, service, "POST", pin, "", 404)
	for _, step := range []struct{ method, path, body string }{{"POST", pin, ""}, {"GET", g.Root, ""}, {"PUT", g.Root, `{"notes":"one"}`}, {"PATCH", g.Root, `{"notes":"two"}`}} {
		trace := new(g.Trace)
		request := httptest.NewRequestWithContext(trace.Context(t.Context()), step.method, step.path, strings.NewReader(step.body))
		request.Header.Set(w.RoleHeader, "full")
		request.Header.Set(w.ManagerHeader, selected)
		request.Header.Set(w.ConversationPinsHeader, "1")
		result := httptest.NewRecorder()
		service.ServeHTTP(result, request)
		if result.Code != 200 {
			t.Fatalf("%s: %d %.150s", step.method, result.Code, result.Body.String())
		}
		if step.method == "POST" {
			trace.WantEvents(t, 1, selected)
			continue
		}
		var projection struct {
			Supported  bool `json:"conversation_pins_supported"`
			Orthogonal bool `json:"conversation_pins_orthogonal"`
			assistant.Settings
		}
		if json.Unmarshal(result.Body.Bytes(), &projection) != nil || !projection.Supported || !projection.Orthogonal {
			t.Fatalf("missing capability on %s", step.method)
		}
		wantPins(t, projection.Settings, g.Other)
	}
	other, _ := manager(&platformtest.MemStore{})
	wantPins(t, view(t, other, "full", true, false))
}

func TestClientCannotAttestPinCapabilities(t *testing.T) {
	store := new(g.Store)
	seed(t, store, assistant.Settings{})
	service, _ := manager(store)
	for _, method := range []string{"PUT", "PATCH"} {
		result := new(g.Trace).Do(t, service, method, g.Root, `{"conversation_pins_supported":true,"conversation_pins_orthogonal":true,"notes":"test"}`, 200)
		var fields map[string]any
		if err := json.Unmarshal(result.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"conversation_pins_supported", "conversation_pins_orthogonal"} {
			if fields[key] != false || strings.Contains(g.ReadRow(t, store, settings.ProfileKey).JSON, key) {
				t.Errorf("%s accepted client capability %s", method, key)
			}
		}
	}
}

func TestDirectionTransitions(t *testing.T) {
	for _, method := range []string{"make", "start"} {
		t.Run(method, func(t *testing.T) {
			store := new(g.Store)
			seed(t, store, assistant.Settings{BackgroundSupervisor: "supervisor"})
			g.Put(t, store, "assistant.route_offers", map[string]any{g.Other: map[string]any{"machine_id": "mac", "at": time.Now().UTC()}})
			service, _ := manager(store)
			for _, id := range []string{g.Main, "supervisor"} {
				new(g.Trace).Refusal(t, service, "POST", g.Root+"/conversations/"+id+"/pin", "")
			}
			new(g.Trace).Refusal(t, service, "POST", convert, "")
			edit(t, service, "POST", pin, true)
			edit(t, service, "POST", otherPin, true)
			new(g.Trace).Do(t, service, "POST", direction+"/"+method, "", 200)
			wantPins(t, profile(t, store), second, g.Other)
			edit(t, service, "POST", pin, false)
			// Unpinning an active direction atomically removes its pin and ends the direction.
			editWithEnded(t, service, "DELETE", pin, true, true)
			wantPins(t, profile(t, store), second)
			wantActiveDirection(t, service, g.Other, false)
			wantStoredDirectionIDs(t, store)
			// Promote again, then verify legacy end-and-pin conversion keeps the pin and ends the direction.
			new(g.Trace).Do(t, service, "POST", direction+"/make", "", 200)
			wantActiveDirection(t, service, g.Other, true)
			wantPins(t, profile(t, store), g.Other, second)
			edit(t, service, "POST", convert, true)
			edit(t, service, "POST", convert, false)
			after := profile(t, store)
			wantPins(t, after, g.Other, second)
			if len(after.Leaders) != 0 {
				t.Fatal(after.Leaders)
			}
			new(g.Trace).Do(t, service, "POST", direction+"/make", "", 200)
			new(g.Trace).Do(t, service, "POST", direction+"/end", `{"pin":true}`, 200)
			wantPins(t, profile(t, store), g.Other, second)
		})
	}
}

func TestMigrationOnFirstProfileReadOrWrite(t *testing.T) {
	for _, method := range []string{"GET", "PUT", "PATCH"} {
		t.Run(method, func(t *testing.T) {
			store := new(g.Store)
			seed(t, store, assistant.Settings{Leaders: []string{g.Other}})
			service, _ := manager(store)
			if method == "GET" {
				got := view(t, service, "full", true, true)
				if got.PinnedDirectionsMigrated {
					t.Fatal("leaked the internal marker")
				}
				wantPins(t, got, g.Other)
			} else {
				new(g.Trace).Do(t, service, method, g.Root, `{"pinned_directions_migrated":true,"pinned_conversations":[],"notes":"new"}`, 200)
			}
			saved := profile(t, store)
			if !saved.PinnedDirectionsMigrated {
				t.Fatal("migration marker missing")
			}
			wantPins(t, saved, g.Other)
			editWithEnded(t, service, "DELETE", pin, true, true)
			restarted, _ := manager(store)
			wantPins(t, view(t, restarted, "full", true, true))
			wantStoredDirectionIDs(t, store)
		})
	}
}

func TestPromotionPinsOnceAndEndPreservesChoice(t *testing.T) {
	store := new(g.Store)
	seed(t, store, assistant.Settings{})
	service, _ := manager(store)
	trace := new(g.Trace)
	trace.Do(t, service, "POST", direction+"/make", "", 200)
	wantPins(t, profile(t, store), g.Other)
	// Unpinning an active direction ends it and drops its pin; making it a direction again pins it anew.
	editWithEnded(t, service, "DELETE", pin, true, true)
	wantPins(t, profile(t, store))
	wantStoredDirectionIDs(t, store)
	new(g.Trace).Do(t, service, "POST", direction+"/make", "", 200)
	wantPins(t, profile(t, store), g.Other)
	// Ending via /directions/{id}/end preserves the current pin state.
	new(g.Trace).Do(t, service, "POST", direction+"/end", "", 200)
	wantPins(t, profile(t, store), g.Other)
	// Unpinning an ordinary pinned chat drops only the pin without ending any direction.
	edit(t, service, "DELETE", pin, true)
	wantPins(t, profile(t, store))
}

func fullProfile(leads ...string) assistant.Settings {
	initial := assistant.Settings{Leaders: leads}
	for index := range convpins.Limit {
		initial.PinnedConversations = append(initial.PinnedConversations, w.ConversationPin{ConversationID: wireids.ConversationID(fmt.Sprintf("pin-%d", index)), MachineID: "mac"})
	}
	return initial
}

func TestPromotionAtPinLimit(t *testing.T) {
	store := new(g.Store)
	initial := fullProfile()
	seed(t, store, initial)
	service, _ := manager(store)
	new(g.Trace).Do(t, service, "POST", direction+"/make", "", 200)
	restarted, _ := manager(store)
	v := view(t, restarted, "full", true, true)
	wantActiveDirection(t, restarted, g.Other, true)
	if !slices.Equal(v.PinnedConversations, initial.PinnedConversations) {
		t.Fatal("full list blocked promotion or changed across restart")
	}
	edit(t, restarted, "DELETE", g.Root+"/conversations/pin-0/pin", true)
	edit(t, restarted, "POST", pin, true)
}

func TestFullConversionAndRefusalsDoNotPublish(t *testing.T) {
	store := new(g.Store)
	initial := fullProfile(g.Other)
	initial.PinnedDirectionsMigrated = true
	seed(t, store, initial)
	service, host := manager(store)
	before := g.ReadRow(t, store, settings.ProfileKey)
	for _, path := range []string{convert, otherPin} {
		trace := new(g.Trace)
		answer := trace.Do(t, service, "POST", path, "", 409)
		trace.WantEvents(t, 0)
		if !strings.Contains(answer.Body.String(), "conversation_pin_limit") {
			t.Fatal(answer.Body)
		}
	}
	if g.ReadRow(t, store, settings.ProfileKey) != before {
		t.Fatal("capacity refusal changed the profile")
	}
	host.Rows[2].Assistant = false
	new(g.Trace).Do(t, service, "POST", otherPin, "", 404)
	host.Rows[2].Assistant = true
	host.Rows[2].Space = "work"
	new(g.Trace).Do(t, service, "POST", otherPin, "", 404)
	host.Rows[2].Space = ""
	host.Rows[2].Manager = "other"
	new(g.Trace).Do(t, service, "POST", otherPin, "", 404)
}

func TestDeleteCleanupAndRetry(t *testing.T) {
	store := new(g.Store)
	seed(t, store, assistant.Settings{})
	service, _ := manager(store)
	edit(t, service, "POST", pin, true)
	// A pinned conversation is protected from accidental deletion until unpinned.
	new(g.Trace).Do(t, service, "DELETE", chat, `{"machine_id":"mac"}`, 400)
	wantPins(t, profile(t, store), g.Other)
	// Simulate a pre-existing tombstone with a stale pin still in the profile (e.g. partial delete retry).
	g.Put(t, store, db.ConversationDeletionsKey, map[string]any{
		`["mac","` + g.Other + `"]`: map[string]any{"machine_id": "mac", "session_id": g.Other, "at": time.Now().UTC()},
	})
	service, _ = manager(store)
	trace := new(g.Trace)
	trace.BeforeCAS = func() {
		if g.ReadRow(t, store, db.ConversationDeletionsKey).Rev == 0 {
			t.Fatal("cleanup ran before the tombstone")
		}
		g.Put(t, store, settings.ProfileKey, profile(t, store))
	}
	trace.Do(t, service, "DELETE", chat, `{"machine_id":"mac"}`, 409)
	wantPins(t, profile(t, store), g.Other)
	wantPins(t, view(t, service, "full", true, true))
	new(g.Trace).Do(t, service, "DELETE", chat, `{"machine_id":"mac"}`, 200)
	wantPins(t, profile(t, store))
	new(g.Trace).Do(t, service, "POST", pin, "", 410)
}

func TestMenuSaveRacingFirstUnpin(t *testing.T) {
	store := new(g.Store)
	seed(t, store, assistant.Settings{Leaders: []string{g.Other}})
	g.Put(t, store, settings.DirectionsKey, map[string]any{g.Other: map[string]string{"machine_id": "mac"}})
	service, _ := manager(store)
	peer, _ := manager(store)
	// Both writers see an unmigrated row. Only the peer may seed the pin.
	const body = `{"main_context_menu":true}`
	trace := &g.Trace{BeforeCAS: func() {
		first := new(g.Trace)
		first.Do(t, peer, "PATCH", g.Root, `{"main_context_menu":false}`, 200)
		first.WantCAS(t, 1, map[string]int64{
			settings.ProfileKey: 1, settings.DirectionsKey: 1, convpins.ArchiveKey: 0, db.ConversationDeletionsKey: 0,
		}, settings.ProfileKey)
		first.WantEvents(t, 0, w.AssistantID)
		wantPins(t, profile(t, store), g.Other)
		editWithEnded(t, peer, "DELETE", pin, true, true)
	}}
	trace.Refusal(t, service, "PUT", g.Root, body)
	if saved := profile(t, store); !saved.PinnedDirectionsMigrated || saved.MainContextMenu != w.LabOff {
		t.Fatal("late migration replaced the peer's choice")
	}
	wantPins(t, profile(t, store))
	retry := new(g.Trace)
	retry.Do(t, service, "PUT", g.Root, body, 200)
	retry.WantCAS(t, 1, map[string]int64{settings.ProfileKey: 3}, settings.ProfileKey)
	retry.WantEvents(t, 0, w.AssistantID)
	restarted, _ := manager(store)
	wantPins(t, view(t, restarted, "full", true, true))
	if saved := profile(t, store); !saved.PinnedDirectionsMigrated || saved.MainContextMenu != w.LabOn {
		t.Fatal("steady menu save failed")
	}
}

type langResponseRecorder struct {
	*httptest.ResponseRecorder
	lang i18n.Lang
}

func (r langResponseRecorder) Lang() i18n.Lang { return r.lang }

func TestDirectionLimit100AndLocalizedHTTPResponses(t *testing.T) {
	const limit = 100
	store := new(g.Store)
	leaders := make([]string, limit)
	for i := range leaders {
		leaders[i] = fmt.Sprintf("lead-%03d", i)
	}
	seed(t, store, assistant.Settings{Leaders: leaders})
	service, host := manager(store)
	// Confirm 100 leaders are active (above the old 20-leader cap) and the 101st fails with localized 409.
	wantStoredDirectionIDs(t, store, leaders...)
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		req := httptest.NewRequest("POST", direction+"/make", nil)
		req.Header.Set(w.RoleHeader, "full")
		rec := httptest.NewRecorder()
		service.ServeHTTP(langResponseRecorder{ResponseRecorder: rec, lang: lang}, req)
		var out map[string]string
		want := i18n.T(lang, "assistant-conversations.direction_limit", i18n.Args{"max": limit})
		if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["error"] != want {
			t.Fatalf("%s direction/make at limit: %d %s (want %q)", lang, rec.Code, rec.Body.String(), want)
		}
	}
	// Verify assistant.leaders via persona_settings also enforces 100 with localized error text.
	over := make([]string, 0, limit+1)
	rows := []proto.Session{{SessionID: g.Main, MachineID: "mac", Assistant: true}}
	for i := range limit + 1 {
		id := fmt.Sprintf("dir-%03d", i)
		over = append(over, id)
		rows = append(rows, proto.Session{SessionID: id, MachineID: "mac", Assistant: true})
	}
	host.Rows = rows
	rawOver, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.leaders", "value": over})
	reply := service.Tool(t.Context(), assistant.ToolCall{
		Name:      "persona_settings",
		MachineID: "mac",
		SessionID: g.Main,
		Arguments: rawOver,
	})
	wantDefault := i18n.T(i18n.Default, "assistant-conversations.direction_limit", i18n.Args{"max": limit})
	var replyText string
	for _, block := range reply.Content {
		replyText += block.Text
	}
	if !reply.IsError || !strings.Contains(replyText, wantDefault) {
		t.Fatalf("persona_settings assistant.leaders over limit = %+v, want error containing %q", reply, wantDefault)
	}
}

type outsideDirStore struct {
	*g.Store
	outside map[string]db.OutsideDirection
}

func (s *outsideDirStore) OutsideDirections(context.Context) (map[string]db.OutsideDirection, error) {
	return s.outside, nil
}

func TestUnpinEndsActiveDirectionRecordsEndedAtAndRejectsOutside(t *testing.T) {
	store := &outsideDirStore{
		Store:   new(g.Store),
		outside: map[string]db.OutsideDirection{"dir-outside": {MachineID: "mac", SessionID: "agent-1"}},
	}
	seed(t, store, assistant.Settings{
		Leaders:             []string{g.Other, "dir-outside"},
		PinnedConversations: []w.ConversationPin{{ConversationID: wireids.ConversationID(g.Other), MachineID: "mac"}},
	})
	g.Put(t, store, settings.DirectionsKey, map[string]any{
		g.Other:       map[string]any{"machine_id": "mac", "name": "Release Direction"},
		"dir-outside": map[string]any{"name": "Outside Direction"},
	})
	service, _ := manager(store)

	// Profile exposes direction_limit = 100.
	resp := new(g.Trace).Do(t, service, "GET", g.Root, "", 200)
	var meta struct {
		DirectionLimit int `json:"direction_limit"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil || meta.DirectionLimit != 100 {
		t.Fatalf("GET %s direction_limit = %d (err=%v), want 100", g.Root, meta.DirectionLimit, err)
	}

	// Unpinning an outside direction is refused with 409 conversation_role_conflict without mutating leaders.
	refusal := new(g.Trace).Do(t, service, "DELETE", g.Root+"/conversations/dir-outside/pin", "", 409)
	if !strings.Contains(refusal.Body.String(), "conversation_role_conflict") {
		t.Fatalf("unpin outside direction = %s, want conversation_role_conflict", refusal.Body.String())
	}
	wantStoredDirectionIDs(t, store, g.Other, "dir-outside")

	// Unpinning a conversation-backed active direction atomically drops pin, ends direction, and records EndedAt.
	editWithEnded(t, service, "DELETE", pin, true, true)
	wantPins(t, profile(t, store))
	wantStoredDirectionIDs(t, store, "dir-outside")
	wantActiveDirection(t, service, g.Other, false)

	dirs := g.Read[map[string]struct {
		EndedAt *time.Time `json:"ended_at"`
	}](t, store, settings.DirectionsKey)
	if dirs[g.Other].EndedAt == nil {
		t.Fatalf("direction %s EndedAt was not persisted on unpin", g.Other)
	}
}
