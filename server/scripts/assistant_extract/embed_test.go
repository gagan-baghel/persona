package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteFoldsNestedEmbedsUnderMovingDirectory(t *testing.T) {
	dir := copyToy(t)
	// Include a sibling whose '-' sorts between "kbshelf" and "kbshelf/first.txt" in ASCII.
	if err := os.WriteFile(filepath.Join(dir, "svc", "kbshelf-extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_nested_embed.go"), []byte(`package svc

import _ "embed"

//go:embed kbshelf/first.txt
var kbShelfFirst string

//go:embed kbshelf-extra.txt
var kbShelfExtra string

func kbNestedEmbeds() string { return kbShelfFirst + kbShelfExtra }
`), 0o644); err != nil {
		t.Fatal(err)
	}

	report := mustRun(t, "report")
	if !strings.Contains(report, "embedded, moves with kb_nested_embed.go, kb_seed.go: kbshelf\n") {
		t.Errorf("report should merge both files onto kbshelf move:\n%s", report)
	}
	if !strings.Contains(report, "embedded, moves with kb_nested_embed.go: kbshelf-extra.txt\n") {
		t.Errorf("report should keep sibling kbshelf-extra.txt move:\n%s", report)
	}
	if strings.Contains(report, ": kbshelf/first.txt\n") {
		t.Errorf("report scheduled redundant nested move kbshelf/first.txt:\n%s", report)
	}

	mustRun(t, "rewrite")

	if got := strings.TrimSpace(readFile(t, filepath.Join(dir, "svc", "knowledge", "kbshelf", "first.txt"))); got != "first" {
		t.Errorf("kbshelf/first.txt = %q, want %q", got, "first")
	}
	if got := readFile(t, filepath.Join(dir, "svc", "knowledge", "kbshelf-extra.txt")); got != "extra" {
		t.Errorf("kbshelf-extra.txt = %q, want %q", got, "extra")
	}
	mustGo(t, dir, "build", "./...")
}
