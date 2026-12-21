package kblexicon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormNameFoldsFullWidthAndPunctuation(t *testing.T) {
	got := NormName("  Ｎｅｗ－Ｐｌａｔｆｏｒｍ！  ")
	want := NormName("new platform")
	if got != want || got != "newplatform" {
		t.Fatalf("NormName full-width = %q, want %q", got, want)
	}
}

func TestEquivalentsAndDomainClassification(t *testing.T) {
	lex := buildTestFile(fileWire{
		Version: 1,
		Equivalents: [][]string{
			{"阿尔法", "alpha", "ALP", "alpha"},
		},
		Domains: []domainWire{{
			ID: "platform", Names: []string{"平台", "Platform"}, Terms: []string{"网关", "gateway"},
		}},
	})
	if got := lex.Equivalents("阿尔法"); len(got) != 2 || got[0] != "alpha" || got[1] != "ALP" {
		t.Fatalf("Equivalents = %#v", got)
	}
	if got := lex.Equivalents("missing"); got != nil {
		t.Fatalf("missing equivalent = %#v", got)
	}
	if domain, ok := lex.MatchAncestor("平台研发", nil); !ok || domain.ID() != "platform" {
		t.Fatalf("ancestor match = %+v, %v", domain, ok)
	}
	if domain, ok := lex.ClassifyTopic("API 网关", nil, ""); !ok || domain.ID() != "platform" {
		t.Fatalf("topic name match = %+v, %v", domain, ok)
	}
	if _, ok := lex.ClassifyTopic(" unrelated ", nil, "nothing"); ok {
		t.Fatal("unrelated topic classified")
	}
}

func TestBuildAppliesHardCaps(t *testing.T) {
	file := fileWire{Version: 1, Equivalents: make([][]string, MaxEquivalentClasses+1), Domains: make([]domainWire, MaxDomains+1)}
	for i := range file.Equivalents {
		file.Equivalents[i] = []string{fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i), fmt.Sprintf("c%d", i), fmt.Sprintf("d%d", i),
			fmt.Sprintf("e%d", i), fmt.Sprintf("f%d", i), fmt.Sprintf("g%d", i), fmt.Sprintf("h%d", i),
			fmt.Sprintf("i%d", i), fmt.Sprintf("j%d", i), fmt.Sprintf("k%d", i), fmt.Sprintf("l%d", i), "overflow"}
	}
	for i := range file.Domains {
		file.Domains[i] = domainWire{ID: fmt.Sprintf("d%d", i)}
	}
	lex := buildTestFile(file)
	if len(lex.classes) != MaxEquivalentClasses {
		t.Fatalf("classes = %d, want %d", len(lex.classes), MaxEquivalentClasses)
	}
	if got := len(lex.classes[0]); got != MaxEquivalentsPerClass {
		t.Fatalf("entries per class = %d, want %d", got, MaxEquivalentsPerClass)
	}
	if len(lex.Domains()) != MaxDomains {
		t.Fatalf("domains = %d, want %d", len(lex.Domains()), MaxDomains)
	}
}

func TestLoaderAtomicSnapshotAndTTL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".lexicon.json")
	var warnings []string
	l := NewLoader(path, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	l.ttl = time.Minute

	if got := l.Get(); len(got.Domains()) != 0 || len(warnings) != 1 {
		t.Fatalf("missing file: lex=%+v warnings=%v", got, warnings)
	}
	l.Get()
	if len(warnings) != 1 {
		t.Fatalf("missing file warned more than once: %v", warnings)
	}
	writeLexicon(t, path, `{"version":1,"equivalents":[["阿尔法","alpha"]]}`)
	now = now.Add(30 * time.Second)
	if got := l.Get(); got.Equivalents("阿尔法") != nil {
		t.Fatal("TTL checked the changed file too early")
	}
	now = now.Add(31 * time.Second)
	if got := l.Get(); len(got.Equivalents("阿尔法")) != 1 {
		t.Fatalf("changed file not loaded: %#v", got.Equivalents("阿尔法"))
	}
	if len(warnings) != 1 {
		t.Fatalf("successful load left warnings: %v", warnings)
	}

	writeLexicon(t, path, `{broken`)
	if got := l.Reload(); got.Equivalents("阿尔法") != nil {
		t.Fatal("broken JSON did not fall back to an empty lexicon")
	}
	if len(warnings) != 2 || !strings.Contains(warnings[1], "kb lexicon") {
		t.Fatalf("invalid JSON warning = %v", warnings)
	}
}

func TestLoaderRejectsUnsupportedVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lexicon.json")
	writeLexicon(t, path, `{"version":99,"equivalents":[["alpha","beta"]]}`)
	lex := NewLoader(path, nil).Reload()
	if got := lex.Equivalents("alpha"); got != nil {
		t.Fatalf("unsupported version loaded: %v", got)
	}
}

func writeLexicon(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func buildTestFile(file fileWire) *Lexicon {
	domains := make([]Domain, 0, len(file.Domains))
	for _, domain := range file.Domains {
		domains = append(domains, newDomain(domain.ID, domain.Names, domain.Terms))
	}
	return buildLexicon(file.Equivalents, domains)
}
