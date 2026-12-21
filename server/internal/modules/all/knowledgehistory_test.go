//go:build !persona_without_knowledge_history && !persona_without_knowledge_ui && !persona_core_only

package all

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// Exercise the real driver and archive together. Only the source is synthetic.
type historyImportHost struct {
	knowledgeuihost.Host
	assets assistantwire.KBHistoryAssets
	page   connectorwire.HistoryPage
	pages  int
}

func (h *historyImportHost) HistoryAssets(context.Context) (assistantwire.KBHistoryAssets, error) {
	return h.assets, nil
}
func (*historyImportHost) Connected() bool { return true }

func (*historyImportHost) Logf(string, ...any) {}
func (*historyImportHost) History(context.Context) *assistantwire.KBHistory {
	index := false
	return &assistantwire.KBHistory{Enabled: true, Sources: []assistantwire.KBHistorySource{{Name: "example", Profile: "standard", NeedsSearchIndex: &index}}}
}
func (*historyImportHost) Archives(context.Context) ([]assistantwire.ArchiveSource, error) {
	return []assistantwire.ArchiveSource{{ID: "example", History: true, HistoryFill: "local", Sources: []string{"other"}}}, nil
}
func (h *historyImportHost) HistoryPage(context.Context, string, connectorwire.HistoryQuery) (connectorwire.HistoryPage, error) {
	h.pages++
	return h.page, nil
}

func TestHistoryImportUsesHostRulesAndFiles(t *testing.T) {
	store, err := kb.NewStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	// Daily collection keeps the group, but this import keeps only personal windows.
	sel := kb.Defaults()
	sel.Messages.Rules[kb.RuleGroup] = kb.MessageRule{On: true}
	rules := kb.Defaults().Messages
	span, back := 1, 2
	rules.Rules[kb.RuleGroup] = kb.MessageRule{}
	rules.Rules[kb.RuleMentions] = kb.MessageRule{On: true, Context: &span}
	sel.History = map[string]kb.HistorySelection{"example": {Messages: &rules, BackDays: &back}}
	e := &kb.Engine{Store: store, TextDays: 365, Selection: func() *kb.Selection { return &sel }}
	host := &historyImportHost{assets: e.HistoryAssets(func(context.Context, string, bool) bool { return true })}
	layer, ok := knowledgeuihost.New(moduleswitch.Set{}, host)
	if !ok {
		t.Fatal("history module missing")
	}
	now := time.Now().In(store.Zone())
	start := time.Date(now.Year(), now.Month(), now.Day()-1, 12, 0, 0, 0, store.Zone())
	p := kb.NewHistoryPlan("example")
	chat := connectorwire.HistoryChat{ID: "thread", Kind: "group", Name: "Group", Source: "other"}
	if err := p.Regenerate([]connectorwire.HistoryChat{chat}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.ApproveHistory(p, now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		id := strconv.Itoa(i)
		host.page.Messages = append(host.page.Messages, kbwire.SourceMessage{ID: id, Type: "TEXT", Text: "line-" + id, At: start.Add(time.Duration(i) * time.Minute), Mentioned: i == 3})
	}
	for range 2 {
		if err := layer.RunScheduled(t.Context(), store.Dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := knowledgeuihost.New(moduleswitch.Off(knowledgeuihost.ModuleID), host); ok {
		t.Fatal("import still enabled")
	}
	reopened, err := kb.NewStore(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	id := kb.ChatID("other", "thread")
	st, ok, err := reopened.HistoryState(id)
	if err != nil || !ok || st.State != kb.HistoryDone || st.Plan == nil || st.Plan.Days != back || host.pages != 1 {
		t.Fatalf("checkpoint %+v, err %v, pages %d", st, err, host.pages)
	}
	c, ok := reopened.Chat(id)
	if !ok || c.Pending != 0 || c.Connector != "example" || c.HistoryMode != kb.HistoryAnchor {
		t.Fatalf("chat %+v", c)
	}
	dir := filepath.Join(store.Dir, kb.KindChat, id)
	raw, err := os.ReadFile(filepath.Join(dir, "messages", start.Format(time.DateOnly)+".md"))
	text := string(raw)
	if err != nil || strings.Count(text, "line-") != 3 || !strings.Contains(text, "line-2") || !strings.Contains(text, "line-3") || !strings.Contains(text, "line-4") {
		t.Fatalf("window %q, %v", text, err)
	}
	ledger, err := os.ReadFile(filepath.Join(dir, "retention.json"))
	if err != nil || !strings.Contains(string(ledger), kb.RuleMentions) {
		t.Fatalf("retention %s, %v", ledger, err)
	}
}
