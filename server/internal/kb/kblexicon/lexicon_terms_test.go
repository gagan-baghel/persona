package kblexicon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortNoiseTermsAndLatinBoundaries(t *testing.T) {
	lex := buildTestFile(fileWire{
		Equivalents: [][]string{{"AI", "alp", "alpha"}},
		Domains:     []domainWire{{ID: "platform", Names: []string{"Platform"}, Terms: []string{"alp", "网关"}}},
	})
	if got := lex.Equivalents("AI"); got != nil {
		t.Fatalf("short Latin noise term was indexed: %v", got)
	}
	if _, ok := lex.MatchAncestor("alp", nil); !ok {
		t.Fatal("exact three-letter term did not match")
	}
	for _, text := range []string{"alpine", "scalp"} {
		if _, ok := lex.MatchAncestor(text, nil); ok {
			t.Fatalf("Latin substring %q matched inside a longer word", text)
		}
	}
	if ContainsFolded("alpha gateway", "alp") {
		t.Fatal("short Latin term matched the beginning of a longer word")
	}
	if !ContainsFolded("alp gateway", "alp") || !ContainsFolded("网关 alp", "网关") {
		t.Fatal("whole Latin or CJK term did not match")
	}
}

func TestDuplicateTermAcrossGroupsWarnsAndKeepsFirstClass(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lexicon.json")
	writeLexicon(t, path, `{"version":1,"equivalents":[["alpha","beta"],["alpha","gamma","delta"]]}`)
	var warnings []string
	l := NewLoader(path, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	lex := l.Reload()
	if lex.duplicateTerms != 1 {
		t.Fatalf("duplicateTerms = %d, want 1", lex.duplicateTerms)
	}
	if got := lex.Equivalents("alpha"); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("first equivalence class was not retained: %v", got)
	}
	if got := lex.Equivalents("gamma"); len(got) != 1 || got[0] != "delta" {
		t.Fatalf("later class retained the duplicate term: %v", got)
	}
	if len(lex.classes) != 2 || len(lex.classes[1]) != 2 || lex.classes[1][0] != "gamma" || lex.classes[1][1] != "delta" {
		t.Fatalf("later class terms = %v, want [gamma delta]", lex.classes)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "more than one equivalence group") {
		t.Fatalf("duplicate warning = %v", warnings)
	}
}

func TestDuplicateOnlyTermInLaterClassDropsWholeClass(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lexicon.json")
	writeLexicon(t, path, `{"version":1,"equivalents":[["alpha","beta"],["alpha","gamma"]]}`)
	var warnings []string
	l := NewLoader(path, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	lex := l.Reload()
	if got := lex.Equivalents("gamma"); got != nil {
		t.Fatalf("gamma belongs to a collapsed singleton class: %v", got)
	}
	if len(lex.classes) != 1 {
		t.Fatalf("classes = %d, want only the first class", len(lex.classes))
	}
	if lex.duplicateTerms != 1 || len(warnings) != 1 {
		t.Fatalf("duplicateTerms = %d, warnings = %v; want one of each", lex.duplicateTerms, warnings)
	}
}

func TestLoaderIgnoresOversizedAndNonRegularLexicon(t *testing.T) {
	t.Run("oversized", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ".lexicon.json")
		if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxLexiconBytes+1)), 0o600); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		lex := NewLoader(path, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }).Reload()
		if len(lex.Domains()) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], "exceeds") {
			t.Fatalf("oversized lexicon: domains=%d warnings=%v", len(lex.Domains()), warnings)
		}
	})
	t.Run("non-regular", func(t *testing.T) {
		dir := t.TempDir()
		var warnings []string
		lex := NewLoader(dir, func(format string, args ...any) { warnings = append(warnings, format) }).Reload()
		if len(lex.Domains()) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], "not a regular file") {
			t.Fatalf("directory lexicon: domains=%d warnings=%v", len(lex.Domains()), warnings)
		}
	})
}
