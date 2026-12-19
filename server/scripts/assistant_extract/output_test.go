package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTypeStrCompositeSetTypesBuild(t *testing.T) {
	dir := copyToy(t)
	if err := os.WriteFile(filepath.Join(dir, "svc", "host_composite.go"), []byte(`package svc

import "io"

func (s *Service) inspectComposite(
	x struct {
		E *kbEntry `+"`json:\"e\"`"+`
		*kbMeta
	},
	handler interface {
		io.Reader
		Handle(*kbEntry) error
	},
) {}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_composite.go"), []byte(`package svc

func (s *Service) kbUseComposite() {
	s.inspectComposite(struct {
		E *kbEntry `+"`json:\"e\"`"+`
		*kbMeta
	}{}, nil)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "rewrite")

	hostGo := readFile(t, filepath.Join(dir, "svc", "knowledge", "host.go"))
	for _, want := range []string{`"io"`, `E *Entry`, `*Meta`, `io.Reader`, `Handle(*Entry) error`} {
		if !strings.Contains(hostGo, want) {
			t.Errorf("host.go lacks %q:\n%s", want, hostGo)
		}
	}
	wireGo := readFile(t, filepath.Join(dir, "svc", "knowledge_wire.go"))
	for _, want := range []string{`"io"`, `E *knowledge.Entry`, `*knowledge.Meta`, `io.Reader`, `Handle(*knowledge.Entry) error`} {
		if !strings.Contains(wireGo, want) {
			t.Errorf("knowledge_wire.go lacks %q:\n%s", want, wireGo)
		}
	}
	mustGo(t, dir, "build", "./...")
}

func TestTypeStrCompositeRootTypesTracked(t *testing.T) {
	dir := copyToy(t)
	if err := os.WriteFile(filepath.Join(dir, "svc", "host_root.go"), []byte(`package svc

type rootCfg struct{ Name string }

func (s *Service) withRootComposite(
	x struct{ Cfg rootCfg },
	handler interface{ Load(rootCfg) },
) {}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc", "kb_root.go"), []byte(`package svc

func (s *Service) kbUseRoot() {
	s.withRootComposite(struct{ Cfg rootCfg }{}, nil)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	host := mustRun(t, "host")
	for _, want := range []string{
		"// TODO: root types to move down or narrow: rootCfg",
		"Cfg svc.rootCfg",
		"Load(svc.rootCfg)",
	} {
		if !strings.Contains(host, want) {
			t.Errorf("host output lacks %q:\n%s", want, host)
		}
	}

	report := mustRun(t, "report")
	wantReport := "root types in Host signatures (move them down or narrow the method): rootCfg"
	if !strings.Contains(report, wantReport) {
		t.Errorf("report lacks %q:\n%s", wantReport, report)
	}
}
