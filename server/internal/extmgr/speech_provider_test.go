package extmgr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
)

func installSpeechTestProgram(t *testing.T, manager *Manager, id string) {
	t.Helper()
	dir := declarativePackage(t, fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Reader","version":"1.0.0",
		"engines":{"extension_protocol":1},"runtime":{"command":{%q:"program"},"http":true},"activation_events":["on_startup"],
		"permissions":{"hub":["speech.provide"],"network":["speech.example.com"]},
		"contributes":{"speech":[{"id":"%[1]s-read"}],"transcription":[{"id":"%[1]s-listen"}]},
		"settings_check":true,"secrets":[{"name":"key","title":"Service key","hint":"last4"}],
		"configuration":{"type":"object","properties":{"read_answers":{"type":"boolean","default":true}},
		"x-speech-provider":{"credential":"key","meeting_transcription":"%[1]s-listen"}}}`, id, runtime.GOOS+"-"+runtime.GOARCH))
	if err := os.WriteFile(filepath.Join(dir, "self"), sandboxProgram(t), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "program"), []byte("#!/bin/sh\nPERSONA_TEST_PLUGIN=speech exec \"$(dirname \"$0\")/self\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	installForTest(t, manager, dir)
	waitLong(t, "unconfigured speech provider", func() bool {
		info, err := manager.TranscriptionInfo(t.Context(), id+"/"+id+"-listen")
		return err == nil && info.Setup == "key"
	})
}

func TestSpeechProviderPostgres(t *testing.T) {
	if support := sandbox.Probe(); !support.Available() {
		t.Skip(support.Why)
	}
	manager := newTestManager(t)
	store := isolatedExtensionStore(t)
	manager.store, manager.opts.Store = store, store
	choice := assistantwire.MeetingTranscriptionChoice{Default: "device"}
	withAssistant(manager).on(assistantwire.MethodMeetingTranscriptionChoice, func(raw json.RawMessage) (any, error) {
		var request assistantwire.MeetingTranscriptionChoose
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, err
		}
		if request.Set {
			if request.Extension != "reader/reader-listen" {
				return nil, errors.New("wrong transcription reference")
			}
			if request.Use {
				choice.Extension, choice.Default = request.Extension, "hub"
			} else if choice.Extension == request.Extension {
				choice.Extension, choice.Default = "", "device"
			}
		}
		return choice, nil
	})
	startTestExtensions(t, manager)
	manager.extensions.sandboxes.noDefault = false
	registry := manager.extensions.reg
	mux, token := manager.routes(), manager.cfg.Token
	ctx := t.Context()
	const base = "/api/v1/extensions/reader/"
	for _, id := range []string{"reader", "another"} {
		installSpeechTestProgram(t, manager, id)
		if viewOf(manager, id).Status != extensionNeedsSetup {
			t.Fatal("missing credential not shown")
		}
		if _, _, err := manager.TranscriptionDial(ctx, id+"/"+id+"-listen"); err == nil {
			t.Fatal("started a job before setup")
		}
		if code, _ := call(t, mux, "POST", "/api/v1/extensions/"+id+"/speech/"+id+"-read/speak", token, `{"text":"hello"}`); code != 503 {
			t.Fatalf("speech before setup: %d", code)
		}
		endpoint := "/api/v1/extensions/" + id + "/-/secrets/key"
		if code, out := call(t, mux, "PUT", endpoint, token, `{"value":"refused-test-value"}`); code != 400 || strings.Contains(fmt.Sprint(out), "refused-test-value") {
			t.Fatalf("unsafe settings refusal: %d", code)
		}
		key := id + "-private-value"
		code, out := call(t, mux, "PUT", endpoint, token, fmt.Sprintf(`{"value":%q}`, key))
		if code != 200 || !secretSet(out, "key") || strings.Contains(fmt.Sprint(out), key) {
			t.Fatalf("credential save: %d", code)
		}
		sealed, err := store.ExtensionSecrets(ctx, id)
		if err != nil || sealed["key"] == "" || strings.Contains(sealed["key"], key) {
			t.Fatal("credential was not sealed")
		}
		waitLong(t, "credentialed speech provider", func() bool {
			info, err := manager.TranscriptionInfo(ctx, id+"/"+id+"-listen")
			return err == nil && info.Setup == "" && slices.Contains(info.Features, wire.TranscriptionLive)
		})
		if lines, _ := manager.extensions.get(id).stats.Lines(0, key, 10); len(lines) != 0 {
			t.Fatal("private program output reached logs")
		}
	}
	if code, result := call(t, mux, "POST", base+"speech/reader-read/speak", token, `{"text":"hello"}`); code != 200 || result["spoken"] != true {
		t.Fatalf("speech call: %d", code)
	}
	if code, _ := call(t, mux, "POST", base+"speech/reader-read/speak", token, `{"text":"hello","credential":"another"}`); code != 400 {
		t.Fatalf("credential override in speech request: %d", code)
	}
	for _, revoked := range []extension.Permissions{
		{HubAPI: true, Network: []string{"speech.example.com"}},
		{Network: []string{"speech.example.com"}},
		{Hub: []string{"speech.provide"}, Network: []string{"other.example.com"}},
	} {
		program := registry.Snapshot("reader")
		program.Record.Granted = revoked
		if program.SpeechAllowed() {
			t.Fatal("missing named grant or network consent did not fence the provider")
		}
	}
	otherToken := manager.extTokens.issue("another", "Another", []string{extension.ScopeCallPrefix + "reader"})
	if code, _ := call(t, mux, "GET", base+"speech/reader-read/info", otherToken, ""); code == 200 {
		t.Fatal("another extension reached the provider with a generic call grant")
	}
	if code, _ := call(t, mux, "GET", base+"transcription/reader-listen/info", token, ""); code != 404 {
		t.Fatal("app reached a manager-only path")
	}
	conn, done, err := manager.TranscriptionDial(ctx, "reader/reader-listen")
	if err != nil {
		t.Fatal(err)
	}
	_, frame, err := conn.Read(ctx)
	if err != nil || string(frame) != `{"type":"ready"}` {
		t.Fatalf("transcription frame: %s %v", frame, err)
	}
	conn.CloseNow()
	done()
	if code, _ := call(t, mux, "PUT", base+"-/config", token, `{"config":{"meetings":true},"expected_revision":"old"}`); code != 409 || choice.Extension != "" {
		t.Fatal("stale draft changed recording preferences")
	}
	code, detail := call(t, mux, "PUT", base+"-/config", token, `{"config":{"meetings":true,"read_answers":false}}`)
	if code != 200 || choice.Extension != "reader/reader-listen" || choice.Default != "hub" || detail["config"].(map[string]any)["meetings"] != true {
		t.Fatalf("meeting switch: %d, choice %+v", code, choice)
	}
	if saved := string(registry.SavedConfig(registry.Snapshot("reader"))); saved != `{"read_answers":false}` {
		t.Fatalf("host preference in config: %s", saved)
	}
	if _, err := manager.setExtensionSettings("reader", "Reader", json.RawMessage(`{"meetings":false}`)); err == nil {
		t.Fatal("assistant tool can write the host switch")
	}
	waitLong(t, "provider after configuration", func() bool {
		_, err := manager.TranscriptionInfo(ctx, "reader/reader-listen")
		return err == nil
	})
	edit, err := manager.setExtensionSettings("reader", "Reader", json.RawMessage(`{"read_answers":true}`))
	if err != nil || edit.apply == nil {
		t.Fatalf("ordinary setting: %v", err)
	}
	if _, err := edit.apply(ctx, nil); err != nil || choice.Extension != "reader/reader-listen" {
		t.Fatalf("ordinary setting changed the meeting choice: %v", err)
	}
	if code, _ := call(t, mux, "PUT", base+"-/config", token, `{"config":{"read_answers":true,"meetings":false}}`); code != 200 || choice.Extension != "" || choice.Default != "device" {
		t.Fatalf("meeting choice off: %d, %+v", code, choice)
	}
	choice.Extension = "another/another-listen"
	if code, detail := call(t, mux, "GET", base+"-/", token, ""); code != 200 || detail["config"].(map[string]any)["meetings"] != false {
		t.Fatal("recording preferences did not update the switch")
	}
	if code, _ := call(t, mux, "PUT", base+"-/config", token, `{"config":{"read_answers":true,"meetings":false}}`); code != 200 || choice.Extension != "another/another-listen" {
		t.Fatal("turning off an unselected provider reset another choice")
	}
	old := manager.extensions.get("reader")
	if err := registry.SetContribution(ctx, "reader", "speech", "reader-read", false, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.proc.Spec().Init(ctx); err == nil {
		t.Fatal("retired process received credentials")
	}
	waitLong(t, "remaining transcription", func() bool {
		_, err := manager.TranscriptionInfo(ctx, "reader/reader-listen")
		return err == nil
	})
	if code, _ := call(t, mux, "GET", base+"speech/reader-read/info", token, ""); code == 200 {
		t.Fatal("disabled contribution still reachable")
	}
	if err := registry.SetContribution(ctx, "reader", "transcription", "reader-listen", false, "owner"); err != nil {
		t.Fatal(err)
	}
	if keys, err := registry.Secrets(ctx, "reader"); !errors.Is(err, extension.ErrSettingsMoved) || len(keys) > 0 {
		t.Fatal("disabled capabilities still have the key")
	}
	if _, err := manager.TranscriptionInfo(ctx, "reader/reader-listen"); err == nil {
		t.Fatal("disabled transcription still reachable")
	}
	if err := registry.SetContribution(ctx, "reader", "transcription", "reader-listen", true, "owner"); err != nil {
		t.Fatal(err)
	}
	waitLong(t, "restored transcription", func() bool {
		info, err := manager.TranscriptionInfo(ctx, "reader/reader-listen")
		return err == nil && info.Setup == ""
	})
	for _, action := range []string{"disable", "uninstall"} {
		if action == "disable" {
			err = registry.SetEnabled(ctx, "reader", false, "owner")
		} else {
			err = registry.Uninstall(ctx, "reader", false, "owner")
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manager.TranscriptionInfo(ctx, "reader/reader-listen"); err == nil {
			t.Fatalf("%s allowed transcription", action)
		}
		if keys, _ := registry.Secrets(ctx, "reader"); len(keys) != 0 {
			t.Fatalf("%s exposed credentials", action)
		}
	}
	if keys, err := registry.Secrets(ctx, "another"); err != nil || keys["key"] != "another-private-value" {
		t.Fatal("another installation lost its own credential")
	}
	if err := registry.DeleteSecret(ctx, "another", "key", "owner"); err != nil {
		t.Fatal(err)
	}
	waitLong(t, "deleted credential", func() bool {
		info, err := manager.TranscriptionInfo(ctx, "another/another-listen")
		return err == nil && info.Setup == "key"
	})
	if _, _, err := manager.TranscriptionDial(ctx, "another/another-listen"); err == nil {
		t.Fatal("a deleted key still opened a job")
	}
	off := false
	if err := manager.extensions.setSandbox(ctx, registry.Snapshot("another"), &off, "owner"); err != nil {
		t.Fatal(err)
	}
	if current := manager.extensions.get("another"); current == nil || current.proc != nil || current.status != "error" {
		t.Fatal("provider started without confinement")
	}
}
