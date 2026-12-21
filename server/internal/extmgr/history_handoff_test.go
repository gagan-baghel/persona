//go:build !persona_core_only && !persona_without_knowledge_history && !persona_without_knowledge_ui

package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
)

// Install the actual standalone binary through the signed catalog, including
// a process restart on each side of the handoff. Never grant access to KB data.
func TestHistoryHandoffPostgres(t *testing.T) {
	const id = knowledgeuihost.ModuleID
	ctx := t.Context()
	h := providerHost(t, id)
	h.opts.BuiltinBootstraps = map[string]extension.BuiltinBootstrap{id: settings.BuiltinBootstraps(nil)[id]}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store := h.store.(*db.DB)
	lease, err := store.AcquireManagerWriterLease(ctx, "history-test", 15*time.Minute)
	check(err)
	store.SetWriterLease(lease)
	check(store.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Disabled: []string{id}}))
	startTestExtensions(t, h)
	reg := h.extensions.reg
	restart := func() {
		reg = restartExtensions(h)
		h.startExtensions(ctx)
	}
	disabled := func() {
		t.Helper()
		slot, err := h.BuiltinInstallation(ctx, id)
		check(err)
		if slot.Enabled() || h.extensions.runtimeAt(id) != nil && h.extensions.runtimeAt(id).proc != nil {
			t.Fatal("disabled history still has a producer")
		}
		if _, _, ok := slot.BindAPI(ctx, id); ok {
			t.Fatal("disabled installation accepted work")
		}
	}
	change := func(state assistantwire.ModuleSwitchState) {
		t.Helper()
		check(h.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: id, State: state}, "owner"))
	}
	active := func(source string) context.Context {
		t.Helper()
		if !h.waitForAlias(ctx, id) {
			t.Fatalf("history runtime not ready: %+v", reg.SnapshotExact(id).Problem)
		}
		slot, err := h.BuiltinInstallation(ctx, id)
		check(err)
		row := slot.provider.Record
		if row.Source != source || !row.TrustedBuiltin() || row.Granted.FullHub() || len(row.Granted.Hub) != 0 || row.Granted.Storage != nil {
			t.Fatalf("unexpected %s authority", row.Source)
		}
		run, release, ok := slot.BindAPI(ctx, id)
		if !ok {
			t.Fatal("no active history API")
		}
		t.Cleanup(release)
		var order []int
		_, err = slot.CallJSON(run, http.MethodPost, "/prepare", json.RawMessage(`[{"state":"done"},{"state":""},{"state":"deferred","mode_changed":true}]`), "", &order)
		check(err)
		if !slices.Equal(order, []int{1, 2}) {
			t.Fatalf("wrong order %v", order)
		}
		return run
	}
	retired := func(run context.Context) {
		t.Helper()
		select {
		case <-run.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("old history work was not cancelled")
		}
	}
	disabled()
	change("enabled")
	first := reg.SnapshotExact(id).Record
	run := active(extension.SourceBuiltin)
	change("disabled")
	retired(run)
	disabled()
	restart()
	disabled()
	change("enabled")
	run = active(extension.SourceBuiltin)
	dir := t.TempDir()
	binary := filepath.Join(dir, id)
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/knowledge-history")
	build.Dir = "../../extensions/knowledge-history"
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s: %v", out, err)
	}
	manifest, err := exec.CommandContext(ctx, binary, "manifest").Output()
	check(err)
	if !bytes.Equal(manifest, providerManifest(t, id)) {
		t.Fatal("standalone manifest differs")
	}
	packaged, err := extension.PackagedManifest(manifest, false)
	check(err)
	check(os.WriteFile(filepath.Join(dir, extension.ManifestFile), packaged, 0600))
	if _, err := reg.Preview(ctx, "dir:"+dir, id); err == nil {
		t.Fatal("unsigned package took over")
	}
	mid := stageOfficialVoice(t, h, deviceToken("dev_phone", roleFull), dir)
	record, entry, err := h.marketEntry(mid, id)
	check(err)
	market, err := h.market(record)
	check(err)
	handoff := func() {
		t.Helper()
		check(h.marketsLoad(ctx))
		preview, err := reg.PreviewMarket(ctx, market, mid, entry, id)
		check(err)
		installed, err := reg.UpgradePlan(ctx, id, preview.ID, preview.Digest, nil, "owner")
		check(err)
		if !installed.Record.VerifiedBuiltinPredecessor() || installed.Record.InstalledAt.UnixMicro() != first.InstalledAt.UnixMicro() {
			t.Fatal("lost installation identity")
		}
	}
	handoff()
	retired(run)
	run = active(extension.SourceInstalled)
	restart()
	retired(run)
	run = active(extension.SourceInstalled)
	_, err = reg.Rollback(ctx, id, "owner")
	check(err)
	retired(run)
	run = active(extension.SourceBuiltin)
	for _, keep := range []bool{true, false} {
		first = reg.SnapshotExact(id).Record
		handoff()
		retired(run)
		run = active(extension.SourceInstalled)
		check(reg.Uninstall(ctx, id, keep, "owner"))
		retired(run)
		disabled()
		restart()
		disabled()
		change("enabled")
		run = active(extension.SourceBuiltin)
	}
}
