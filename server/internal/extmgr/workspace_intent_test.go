package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/boundthread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

type workspaceTestStore struct {
	*keepStore
	read func(db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error)
}

func (store *workspaceTestStore) ExtensionConversationBinding(_ context.Context, key db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error) {
	return store.read(key)
}

func workspaceFixture(t *testing.T) (*Manager, context.Context, *extension.Extension) {
	t.Helper()
	manager := newTestManager(t)
	manager.extensions = newExtensions(t.TempDir(), nil, manager.logf)
	manager.extensions.reg = memorySourceRegistry(t, map[string]string{
		"example-lists": `{"ui":[{"id":"lists","title":"Lists","placement":"extension_page"}],"prompts":` + listPrompts + `}`,
	})
	installed := manager.extensions.reg.GetExact("example-lists")
	installed.Record.InstalledAt = time.Unix(1700000000, 123456789)
	installed.Record.StorageID = "list-storage"
	installed.Manifest.ConversationScopes = listScopes("lists")
	ctx := withPrincipal(t.Context(), principal{Hub: "owner-hub", ID: "first-device", Role: roleFull})
	return manager, ctx, manager.extensions.reg.SnapshotExact(installed.Record.ID)
}

func TestWorkspaceIntentRejectsUntrustedInput(t *testing.T) {
	manager, ctx, source := workspaceFixture(t)
	validate := func(raw string) error {
		_, err := manager.ValidateWorkspaceIntent(ctx, source, "lists", json.RawMessage(raw))
		return err
	}
	if err := validate(listIntent); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"session_id", "machine_id", "extension_id", "owner_scope", "installation_scope", "manager_scope", "ui", "send_now", "system_prompt", "tools", "object_ref"} {
		if err := validate(strings.TrimSuffix(listIntent, "}") + `,"` + field + `":"obj_aaaa"}`); err == nil {
			t.Errorf("accepted injected %s", field)
		}
	}
	for _, raw := range []string{
		`{"scope":"other","object_ref":"obj_7f2a"}`,
		`{"scope":"checklist","object_ref":"obj_7f2a/other"}`,
		`{"scope":"checklist","object_ref":"obj_7f2a","context_ref":"obj_7f2a"}`,
		`{"scope":"checklist","object_ref":"obj_7f2a","prompt_id":"other"}`,
	} {
		if err := validate(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := manager.ValidateWorkspaceIntent(ctx, source, "other", json.RawMessage(listIntent)); err == nil {
		t.Fatal("accepted another page")
	}
	for _, change := range []func(*extension.Record){
		func(record *extension.Record) { record.ID = "another-extension" },
		func(record *extension.Record) { record.StorageID = "another-installation" },
		func(record *extension.Record) { record.InstalledAt = record.InstalledAt.Add(time.Second) },
	} {
		forged := *source
		change(&forged.Record)
		if _, err := manager.ValidateWorkspaceIntent(ctx, &forged, "lists", json.RawMessage(listIntent)); err == nil {
			t.Error("accepted a forged installation")
		}
	}
}

func TestWorkspaceIntentRevocation(t *testing.T) {
	for _, disabled := range []string{"ui/lists", "prompts/review-list", "extension"} {
		t.Run(disabled, func(t *testing.T) {
			manager, ctx, source := workspaceFixture(t)
			registry := manager.extensions.reg
			target, err := manager.ValidateWorkspaceIntent(ctx, source, "lists", json.RawMessage(listIntent))
			if err != nil {
				t.Fatal(err)
			}
			disable := func() {
				if point, id, ok := strings.Cut(disabled, "/"); ok {
					err = registry.SetContribution(ctx, source.Record.ID, point, id, false, "test")
				} else {
					err = registry.SetEnabled(ctx, source.Record.ID, false, "test")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			manager.store = &workspaceTestStore{newKeepStore(), func(key db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error) {
				disable()
				return &db.ExtensionConversationBinding{ExtensionConversationKey: key, Status: "active", Revision: 7,
					Conversation: assistantwire.SessionRef{MachineID: "machine", SessionID: "chat"}}, nil
			}}
			if _, ref, revision, err := manager.ResolveWorkspaceConversation(ctx, target); err == nil || ref != nil || revision != 0 {
				t.Fatal("a binding escaped after revocation during the lookup")
			}
			for _, snapshot := range []*extension.Extension{source, registry.SnapshotExact(source.Record.ID)} {
				if _, err := manager.ValidateWorkspaceIntent(ctx, snapshot, "lists", json.RawMessage(listIntent)); err == nil {
					t.Fatal("accepted a revoked intent")
				}
			}
		})
	}
}

func TestWorkspaceBindingAuthority(t *testing.T) {
	manager, ctx, source := workspaceFixture(t)
	target, err := manager.ValidateWorkspaceIntent(ctx, source, "lists", json.RawMessage(listIntent))
	if err != nil {
		t.Fatal(err)
	}
	manager.store = &workspaceTestStore{newKeepStore(), func(db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error) {
		t.Fatal("unauthorized binding lookup")
		return nil, nil
	}}
	for _, caller := range []principal{
		{}, {Hub: "owner-hub", ID: "limited", Role: roleAnswer},
		{Hub: "owner-hub", ID: "paired", Role: roleFull, Paired: true},
		{Hub: "owner-hub", ID: "extension", Role: roleFull, Extension: source.Record.ID, Scopes: []string{"assistant.read"}},
	} {
		other := withPrincipal(t.Context(), caller)
		if _, err := manager.ValidateWorkspaceIntent(other, source, "lists", json.RawMessage(listIntent)); err == nil {
			t.Error("accepted a non-owner intent")
		}
		if _, _, _, err := manager.ResolveWorkspaceConversation(other, target); err == nil {
			t.Error("accepted a non-owner lookup")
		}
	}
	other := withPrincipal(t.Context(), principal{Hub: "other-hub", ID: "first-device", Role: roleFull})
	if _, _, _, err := manager.ResolveWorkspaceConversation(other, target); err == nil {
		t.Fatal("replayed across owners")
	}
	if _, _, _, err := manager.ResolveWorkspaceConversation(ctx, WorkspaceIntent{}); err == nil {
		t.Fatal("accepted an unverified target")
	}
	manager.opts.ManagerID = "other-manager"
	if _, _, _, err := manager.ResolveWorkspaceConversation(ctx, target); err == nil {
		t.Fatal("replayed across managers")
	}
	manager.opts.ManagerID = ""
	manager.extensions.reg.GetExact(source.Record.ID).Record.InstalledAt = source.Record.InstalledAt.Add(time.Second)
	if _, _, _, err := manager.ResolveWorkspaceConversation(ctx, target); err == nil {
		t.Fatal("replayed across reinstallations")
	}
}

func TestWorkspaceBindingResolution(t *testing.T) {
	manager, ctx, source := workspaceFixture(t)
	target, err := manager.ValidateWorkspaceIntent(ctx, source, "lists", json.RawMessage(listIntent))
	if err != nil || len(source.Record.Granted.Hub) != 0 {
		t.Fatalf("expected an intent without hub permissions: %v", err)
	}
	root := assistantwire.SessionRef{MachineID: "machine", SessionID: "logical"}
	for _, test := range []struct {
		stored                     string
		archived, missing, foreign bool
		want                       boundthread.Status
		ref, refused               bool
	}{
		{stored: "active", want: boundthread.StatusActive(), ref: true},
		{stored: "active", archived: true, want: boundthread.StatusArchived(), ref: true},
		{stored: "active", missing: true, want: boundthread.StatusInvalidated()},
		{stored: "invalidated", want: boundthread.StatusInvalidated()},
		{stored: "unbound", want: boundthread.StatusUnbound()},
		{stored: "replaced", want: boundthread.StatusUnbound()},
		{stored: "active", foreign: true, refused: true},
		{stored: "unknown", refused: true},
	} {
		manager.store = &workspaceTestStore{newKeepStore(), func(key db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error) {
			if key.OwnerScope != "owner-hub" || key.ManagerScope != assistantwire.AssistantID || key.InstallationScope != "list-storage@1700000000123456" ||
				key.ExtensionID != source.Record.ID || key.ScopeKind != "checklist" || key.ObjectRef != "obj_7f2a" {
				t.Fatalf("wrong host key: %+v", key)
			}
			if test.foreign {
				key.ObjectRef = "obj_aaaa"
			}
			row := &db.ExtensionConversationBinding{ExtensionConversationKey: key, Status: test.stored, Archived: test.archived, Revision: 9}
			if !test.missing {
				row.Conversation = root
			}
			return row, nil
		}}
		status, ref, revision, err := manager.ResolveWorkspaceConversation(ctx, target)
		if test.refused {
			if !errors.Is(err, errWorkspaceUnavailable) || ref != nil || revision != 0 {
				t.Errorf("leaked untrusted row: %+v", test)
			}
		} else if err != nil || status != test.want || (ref != nil) != test.ref || ref != nil && *ref != root || revision != 9 {
			t.Errorf("%+v: got %v, %v, %d, %v", test, status, ref, revision, err)
		}
	}
}

func TestWorkspaceBindingPostgres(t *testing.T) {
	manager, ctx, source := workspaceFixture(t)
	store, managerID := tokenRecordOn(t)
	manager.store, manager.opts.ManagerID = store, managerID
	resolve := func(raw string, want boundthread.Status) *assistantwire.SessionRef {
		t.Helper()
		target, err := manager.ValidateWorkspaceIntent(ctx, source, "lists", json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		device := withPrincipal(t.Context(), principal{Hub: "owner-hub", ID: "second-device", Role: roleFull})
		status, ref, _, err := manager.ResolveWorkspaceConversation(device, target)
		if err != nil || status != want || status.HasConversation() != (ref != nil) {
			t.Fatalf("unexpected resolution: %v, %v, %v", status, ref, err)
		}
		return ref
	}
	resolve(listIntent, boundthread.StatusUnbound())
	root := assistantwire.SessionRef{MachineID: "machine", SessionID: "logical-" + randomHex(8)}
	if err := store.AdoptConversation(ctx, root.MachineID, root.SessionID, "segment-"+root.SessionID, "codex", "history"); err != nil {
		t.Fatal(err)
	}
	installation, _, _, err := manager.workspaceInstallation(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	key := db.ExtensionConversationKey{ExtensionInstallation: installation, ScopeKind: "checklist", ObjectRef: "obj_7f2a"}
	revision, err := store.CreateExtensionConversationBinding(ctx, key, root)
	if err != nil {
		t.Fatal(err)
	}
	if ref := resolve(`{"scope":"checklist","object_ref":"obj_7f2a"}`, boundthread.StatusActive()); *ref != root {
		t.Fatalf("wrong root: %v", ref)
	}
	resolve(strings.Replace(listIntent, "obj_7f2a", "obj_abcd", 1), boundthread.StatusUnbound())
	if err := store.InvalidateExtensionConversation(ctx, key, revision); err != nil {
		t.Fatal(err)
	}
	resolve(listIntent, boundthread.StatusInvalidated())
}
