package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindReceiversKeepsReceiverWhenSignatureNamesC(t *testing.T) {
	dir := copyToy(t)
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_sig_c.go"), []byte(`package svc

func (s *Service) kbUnusedParam(c string) int {
	return len(s.kb.notes)
}

func (s *Service) kbNamedResult() (c int) {
	s.logf("kb: %d notes", len(s.kb.notes))
	return
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "rewrite")

	got := readFile(t, filepath.Join(dir, "svc", "knowledge", "kb_sig_c.go"))
	for _, want := range []string{
		"func (s *Component) kbUnusedParam(c string) int {",
		"func (s *Component) kbNamedResult() (c int) {",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("kb_sig_c.go lacks %q:\n%s", want, got)
		}
	}
	mustGo(t, dir, "build", "./...")
}
