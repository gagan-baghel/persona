//go:build !persona_core_only && !persona_without_knowledge_history && !persona_without_knowledge_ui

package knowledge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/knowledge-history"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/knowledgeuihost/historyadapt"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// Link only the importer. The knowledge tests provide their own connector ports.
func init() {
	const id = knowledgeuihost.ModuleID
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: id, Subcommand: id, Manifest: kbhistory.Manifest, Locales: kbhistory.Locales,
		Run: kbhistory.Run, EnabledByDefault: true,
	})
}

// Disable the real program while the connector holds a page. The stale
// answer cannot commit, even if the same program is enabled again.
func TestHistoryDisableDuringImportPostgres(t *testing.T) {
	const id = knowledgeuihost.ModuleID
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	store, err := db.Open(ctx, newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	check(err)
	t.Cleanup(store.Close)
	lease, err := store.AcquireManagerWriterLease(ctx, "history-import", 5*time.Minute)
	check(err)
	store.SetWriterLease(lease)
	dir, err := os.MkdirTemp("", "history-")
	check(err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	manager := extmgr.New(extmgr.Options{
		Dir: dir, Store: store, Modules: moduleswitch.Off("lark"),
		Config:               &extmgr.Config{Token: rand.Text(), Listen: ":18660", PublicURL: "http://hub.example:18660"},
		BuiltinModuleAliases: []string{id},
		BuiltinBootstraps:    map[string]extension.BuiltinBootstrap{id: db.BootstrapDefaultOnBuiltin},
	})
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- manager.Run(run) }()
	t.Cleanup(func() { cancel(); check(<-done) })
	select {
	case <-manager.Started():
	case <-time.After(30 * time.Second):
		t.Fatal("extension manager did not start")
	}
	h := newKBCheckpointHarness(t)
	h.s.ui = historyadapt.New(knowledgeUIHost{h.s})
	h.s.BindHistory(manager)
	h.f.logf = t.Logf
	index := false
	h.f.hello.KB.History.Sources[0].NeedsSearchIndex = &index
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Kind: "dm", Name: "Example"}}, time.Now().UTC())
	h.f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsArchives, func(json.RawMessage) (any, error) {
		return assistantwire.Archives{Archives: []assistantwire.ArchiveSource{{ID: "example", History: true, HistoryFill: "local"}}}, nil
	})
	change := func(state assistantwire.ModuleSwitchState) {
		t.Helper()
		check(manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: id, State: state}, "owner"))
		if h.s.HistoryAvailable(ctx) != (state == "enabled") {
			t.Fatalf("wrong importer availability after %s", state)
		}
	}
	calls := 0
	h.f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsHistory, func(json.RawMessage) (any, error) {
		calls++
		if calls == 1 {
			change("disabled")
			change("enabled")
		}
		return connectorwire.HistoryPage{Messages: []kbwire.SourceMessage{{ID: "one", At: time.Now().Add(-time.Minute), Text: "permitted", Type: "TEXT"}}}, nil
	})
	change("enabled")
	h.s.kbHistoryRound(ctx)
	if _, ok := h.e.Store.Chat("example-thread"); ok || calls != 1 {
		t.Fatalf("stale page committed or never requested: calls=%d", calls)
	}
	h.s.kbHistoryRound(ctx)
	change("disabled")
	h.s.kbHistoryRound(ctx)
	st, ok, err := h.e.Store.HistoryState("example-thread")
	check(err)
	if !ok || st.Written != 1 || calls != 2 {
		t.Fatalf("checkpoint %+v after %d calls", st, calls)
	}
	if _, err := h.s.HistoryTool(ctx, "kb_history_status", nil); err == nil {
		t.Fatal("disabled importer exposed a tool")
	}
}
