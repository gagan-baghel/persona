package extension

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const speechManifest = `{"manifest_version":1,"id":"reader","name":"Reader","version":"1.0.0",
		"engines":{"extension_protocol":1},"runtime":{"command":"reader","http":true},"activation_events":["on_startup"],
		"contributes":{"speech":[{"id":"say"}],"transcription":[{"id":"listen"}]},
		"permissions":{"hub":["speech.provide"],"network":["speech.example.com"]},
		"secrets":[{"name":"token","title":"Key"}],"configuration":{"type":"object","properties":{},
		"x-speech-provider":{"credential":"token","meeting_transcription":"listen"}}}`

func TestSpeechProviderContract(t *testing.T) {
	const manifest = speechManifest
	if err := wire.ValidateJSON("Manifest", []byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{`"hub":["speech.provide"]`, `"hub_api":true`}, {`"hub":["speech.provide"]`, `"hub":["transcription"]`},
		{`"speech.provide"`, `"speech.provide","kb.read"`}, {`"network"`, `"hub_api":true,"network"`},
		{`"speech.example.com"`, ``}, {`speech.example.com`, `*.example.com`}, {`speech.example.com`, `config:address`},
		{`speech.example.com`, `localhost`}, {`"network"`, `"launcher_keys":true,"network"`},
		{`"title":"Key"`, `"title":"Key","required":true`},
		{`"x-speech-provider":{"credential":"token","meeting_transcription":"listen"}`, `"title":"Reader"`},
		{`"http":true`, `"http":true,"rpc":"none"`}, {`"credential":"token"`, `"credential":"other"`},
		{`"meeting_transcription":"listen"`, `"meeting_transcription":"say"`}, {`"credential":`, `"key":`},
		{`"properties":{}`, `"properties":{"meetings":{"type":"boolean"}}`},
		{`"properties":{}`, `"properties":{"token":{"type":"string"}}`},
		{`,"transcription":[{"id":"listen"}]`, ``}, {`"credential":"token"`, `"credential":"token","value":"literal"`},
	} {
		if _, err := Parse([]byte(strings.Replace(manifest, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted %q instead of %q", change[1], change[0])
		}
	}
	legacy := Permissions{HubAPI: true}
	if legacy.Covers(Permissions{Hub: []string{"speech.provide"}}) || slices.Contains(EveryScope(), "speech.provide") {
		t.Fatal("full access inherited speech consent")
	}
	for _, lang := range i18n.Langs {
		if title, ok := ScopeTitleIn(lang, "speech.provide"); !ok || title == "" || strings.Contains(title, "extension-permissions.") {
			t.Errorf("missing consent in %s", lang)
		}
	}
}

type pausedSpeechStore struct {
	*memStore
	afterRead func()
}

func (store *pausedSpeechStore) ExtensionSecrets(ctx context.Context, id string) (map[string]string, error) {
	sealed, err := store.memStore.ExtensionSecrets(ctx, id)
	if store.afterRead != nil {
		store.afterRead()
	}
	return sealed, err
}

func TestSpeechProviderLiveGrant(t *testing.T) {
	manifest, err := Parse([]byte(speechManifest))
	if err != nil {
		t.Fatal(err)
	}
	store := &pausedSpeechStore{memStore: newMemStore()}
	registry := NewRegistry(t.TempDir(), store, rot13{}, 202611100000)
	ctx := t.Context()
	if err := registry.AddStandardBuiltin(manifest, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Load(ctx); err != nil {
		t.Fatal(err)
	}
	offer := registry.SnapshotExact("reader")
	if err := registry.SetSpeechCredential(ctx, offer, "test-credential", "test"); err != nil {
		t.Fatal(err)
	}
	replacement := *manifest
	replacement.SettingsCheck = true
	registry.extensions["reader"].Full = &replacement
	registry.extensions["reader"].Manifest = &replacement
	registry.SettingsCheck = func(context.Context, *Extension, json.RawMessage, map[string]string) error {
		t.Fatal("a replacement received the previous provider's pending credential")
		return nil
	}
	if err := registry.SetSpeechCredential(ctx, offer, "candidate", "test"); !errors.Is(err, ErrSettingsMoved) {
		t.Fatal("setup followed an ID across provider replacement")
	}
	registry.SettingsCheck = nil
	if values, err := registry.Secrets(ctx, "reader"); err != nil || values["token"] != "test-credential" {
		t.Fatalf("approved standard installation: %v", err)
	}
	store.afterRead = func() {
		registry.mu.Lock()
		defer registry.mu.Unlock()
		registry.extensions["reader"].Record.Granted = Permissions{HubAPI: true, Network: manifest.Permissions.Network}
	}
	for range 2 {
		if values, err := registry.Secrets(ctx, "reader"); !errors.Is(err, ErrSettingsMoved) || len(values) != 0 {
			t.Fatal("released a credential after revocation")
		}
	}
	if err := registry.SetSecret(ctx, "reader", "token", "replacement", "test"); !errors.Is(err, ErrSettingsMoved) {
		t.Fatal("replaced a credential without live consent")
	}
}

func TestPendingBuiltinSpeechPermissionReturnsDedicatedError(t *testing.T) {
	const legacyJSON = `{"manifest_version":1,"id":"reader","name":"Reader","version":"1.0.0",
		"engines":{"extension_protocol":1},"runtime":{"command":"reader","http":true},"activation_events":["on_startup"],
		"contributes":{"speech":[{"id":"say"}],"transcription":[{"id":"listen"}]},
		"permissions":{"network":["speech.example.com"]},
		"secrets":[{"name":"token","title":"Key"}],"configuration":{"type":"object","properties":{}}}`
	legacyManifest, err := Parse([]byte(legacyJSON))
	if err != nil {
		t.Fatal(err)
	}
	upgradedManifest, err := Parse([]byte(speechManifest))
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	ctx := t.Context()
	legacy := NewRegistry(t.TempDir(), store, rot13{}, 202611100000)
	if err := legacy.AddBuiltin(legacyManifest, "", false); err != nil {
		t.Fatal(err)
	}
	if err := legacy.SetEnabled(ctx, "reader", true, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := legacy.SetSecret(ctx, "reader", "token", "saved-key", "owner"); err != nil {
		t.Fatal(err)
	}

	registry := NewRegistry(t.TempDir(), store, rot13{}, 202611100000)
	if err := registry.AddStandardBuiltin(upgradedManifest, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Load(ctx); err != nil {
		t.Fatal(err)
	}
	pending := registry.SnapshotExact("reader")
	if !pending.PendingSpeechPermission() || pending.SpeechAllowed() {
		t.Fatalf("expected pending speech permission upgrade, got pending=%v allowed=%v", pending.PendingBuiltin != nil, pending.SpeechAllowed())
	}
	if values, err := registry.Secrets(ctx, "reader"); !errors.Is(err, ErrPendingPermissions) || len(values) != 0 {
		t.Fatalf("Secrets while pending = (%v, %v), want ErrPendingPermissions", values, err)
	}
	if err := registry.SetSecret(ctx, "reader", "token", "new-key", "owner"); !errors.Is(err, ErrPendingPermissions) {
		t.Fatalf("SetSecret while pending = %v, want ErrPendingPermissions", err)
	}
	if err := registry.SetSpeechCredential(ctx, pending, "new-key", "owner"); !errors.Is(err, ErrPendingPermissions) {
		t.Fatalf("SetSpeechCredential while pending = %v, want ErrPendingPermissions", err)
	}
	missing := registry.Missing(i18n.With(ctx, i18n.En), pending)
	wantMissing := i18n.T(i18n.En, "extension-status.pending_permissions")
	if !slices.Contains(missing, wantMissing) {
		t.Fatalf("Missing while pending = %v, want %q", missing, wantMissing)
	}
	if slices.Contains(missing, i18n.T(i18n.En, "extension-status.settings_moved")) {
		t.Fatalf("Missing while pending still reported settings_moved: %v", missing)
	}

	if err := registry.ApproveBuiltinUpgrade(ctx, "reader", Digest(pending.PendingBuiltin), "owner"); err != nil {
		t.Fatal(err)
	}
	if values, err := registry.Secrets(ctx, "reader"); err != nil || values["token"] != "saved-key" {
		t.Fatalf("Secrets after approval = (%v, %v), want saved-key", values, err)
	}
	if err := registry.SetSecret(ctx, "reader", "token", "new-key", "owner"); err != nil {
		t.Fatalf("SetSecret after approval = %v", err)
	}
	if missing := registry.Missing(ctx, registry.SnapshotExact("reader")); len(missing) != 0 {
		t.Fatalf("Missing after approval = %v, want empty", missing)
	}
}
