package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteAddsUnaliasedImportAlongsideAliasedAndBlankImports(t *testing.T) {
	dir := copyToy(t)
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_aliased_import.go"), []byte(`package svc

import tx "example.com/toy/textx"

func kbAliasedForward(s string) string {
	return tx.Clip(oneLine(s), 4)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_blank_import.go"), []byte(`package svc

import _ "example.com/toy/textx"

func kbBlankForward(s string) string {
	return oneLine(s)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "rewrite")

	aliased := readFile(t, filepath.Join(dir, "svc", "knowledge", "kb_aliased_import.go"))
	if !strings.Contains(aliased, `tx "example.com/toy/textx"`) || !strings.Contains(aliased, "\t\"example.com/toy/textx\"\n") {
		t.Errorf("kb_aliased_import.go missing aliased or unaliased textx import:\n%s", aliased)
	}
	blank := readFile(t, filepath.Join(dir, "svc", "knowledge", "kb_blank_import.go"))
	if !strings.Contains(blank, `_ "example.com/toy/textx"`) || !strings.Contains(blank, "\t\"example.com/toy/textx\"\n") {
		t.Errorf("kb_blank_import.go missing blank or unaliased textx import:\n%s", blank)
	}
	mustGo(t, dir, "build", "./...")
}

func TestDropUnusedImportsPreservesBlankAndOtherAliasedImportsOfSamePath(t *testing.T) {
	dir := copyToy(t)
	servicePath := filepath.Join(dir, "svc", "service.go")
	orig := readFile(t, servicePath)
	updated := strings.Replace(orig, "\t\"sync\"\n", "\t_ \"sync\"\n\t\"sync\"\n\tsyn1 \"sync\"\n\tsyn2 \"sync\"\n", 1)
	updated = strings.Replace(updated, "\tkbMu  sync.Mutex\n", "\tkbMu    sync.Mutex\n\tkbExtra syn2.Mutex\n\tkeepMu  syn1.Mutex\n", 1)
	if updated == orig {
		t.Fatal("failed to patch toy service.go")
	}
	if err := os.WriteFile(servicePath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_extra_lock.go"), []byte(`package svc

func (s *Service) kbUseExtraLock() {
	s.kbExtra.Lock()
	s.kbExtra.Unlock()
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "rewrite")

	got := readFile(t, servicePath)
	if !strings.Contains(got, `_ "sync"`) {
		t.Errorf("service.go dropped blank _ \"sync\" import:\n%s", got)
	}
	if !strings.Contains(got, `syn1 "sync"`) {
		t.Errorf("service.go dropped still-used syn1 \"sync\" import:\n%s", got)
	}
	if strings.Contains(got, "\t\"sync\"\n") {
		t.Errorf("service.go kept unused unaliased \"sync\" import:\n%s", got)
	}
	if strings.Contains(got, `syn2 "sync"`) {
		t.Errorf("service.go kept unused syn2 \"sync\" import:\n%s", got)
	}
	mustGo(t, dir, "build", "./...")
}

func TestRewriteAddsImportToEmptyImportBlock(t *testing.T) {
	dir := copyToy(t)
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_empty_import.go"), []byte(`package svc

import ()

func kbEmptyImportForward(s string) string {
	return oneLine(s)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_comment_import.go"), []byte(`package svc

import (
	// placeholder comment
)

func kbCommentImportForward(s string) string {
	return oneLine(s)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "rewrite")

	for _, name := range []string{"kb_empty_import.go", "kb_comment_import.go"} {
		got := readFile(t, filepath.Join(dir, "svc", "knowledge", name))
		if !strings.Contains(got, `"example.com/toy/textx"`) {
			t.Errorf("%s missing added textx import:\n%s", name, got)
		}
	}
	mustGo(t, dir, "build", "./...")
}
