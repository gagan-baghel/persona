package botcard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

// visualCorpusDir holds deterministic persona-view fixtures for the visual evaluation corpus.
const visualCorpusDir = "testdata/visual-corpus"

// corpusFamilies names the Feishu Card element tags that must survive compilation for each
// non-degrade fixture. Diagram/html/interactive families have no native Feishu renderer; those
// fixtures pair them with a static markdown piece the compiler can still emit.
var corpusFamilies = map[string][]string{
	"kpi-stat-grid.json":             {"column_set"},
	"metric-hero.json":               {"column_set"},
	"line-multi-series.json":         {"chart"},
	"line-compound-interest.json":    {"chart"},
	"bar-quarterly.json":             {"chart"},
	"pie-channel-share.json":         {"chart"},
	"donut-budget.json":              {"chart"},
	"area-cumulative.json":           {"chart"},
	"table-results.json":             {"table"},
	"text-markdown-notes.json":       {"markdown"},
	"diagram-crane-mechanism.json":   {"markdown"},
	"diagram-cause-effect.json":      {"markdown"},
	"whatif-compound-interest.json":  {"chart", "markdown"},
	"dashboard-kpi-chart-table.json": {"column_set", "chart", "table"},
}

// TestViewFeishuVisualCorpus compiles every corpus fixture through the strict wire parser and the
// Feishu compiler. Valid fixtures must produce bounded, family-complete native elements; degrade
// fixtures (unsupported or bound-only) must compile to zero elements.
func TestViewFeishuVisualCorpus(t *testing.T) {
	entries, err := os.ReadDir(visualCorpusDir)
	if err != nil {
		t.Fatalf("read corpus dir: %v", err)
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		names = append(names, ent.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("visual corpus is empty")
	}

	valid, degrade := 0, 0
	seenManifest := map[string]bool{}
	for _, name := range names {
		name := name
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(visualCorpusDir, name))
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			v, err := wire.ParseAssistantView(raw)
			if err != nil {
				t.Fatalf("ParseAssistantView: %v", err)
			}
			els := ViewFeishuElements(v, nil)

			if strings.HasSuffix(name, ".degrade.json") {
				degrade++
				if len(els) != 0 {
					t.Fatalf("degrade fixture must yield zero native elements, got %d: %s", len(els), mustJSON(t, els))
				}
				return
			}

			valid++
			if len(els) == 0 {
				t.Fatal("valid corpus fixture must compile to at least one Feishu element")
			}
			if got := CountComponents(els); got > viewFeishuMaxComponents {
				t.Fatalf("component count %d exceeds budget %d", got, viewFeishuMaxComponents)
			}
			marshaled, err := json.Marshal(els)
			if err != nil {
				t.Fatalf("marshal elements: %v", err)
			}
			if len(marshaled) > viewFeishuMaxBytes {
				t.Fatalf("marshaled bytes %d exceeds budget %d", len(marshaled), viewFeishuMaxBytes)
			}
			tables := 0
			for _, el := range els {
				tables += tableCountOf(el)
			}
			if tables > MaxCardTables {
				t.Fatalf("table count %d exceeds platform limit %d", tables, MaxCardTables)
			}

			want, ok := corpusFamilies[name]
			if !ok {
				t.Fatalf("no family manifest entry for %s", name)
			}
			seenManifest[name] = true
			tags := map[string]int{}
			for _, el := range els {
				m, ok := el.(map[string]any)
				if !ok {
					continue
				}
				if tag, ok := m["tag"].(string); ok {
					tags[tag]++
				}
			}
			for _, family := range want {
				if tags[family] == 0 {
					t.Fatalf("expected family %q in elements, got tags %v", family, tags)
				}
			}
		})
	}

	if valid < 14 {
		t.Errorf("valid corpus fixtures = %d, want at least 14", valid)
	}
	if degrade != 3 {
		t.Errorf("degrade fixtures = %d, want 3", degrade)
	}
	for name := range corpusFamilies {
		if !seenManifest[name] {
			t.Errorf("manifest entry %s has no matching corpus file", name)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
