package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportMembersRefusesTagSharedWithExportedField(t *testing.T) {
	dir := copyToy(t)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("svc/kb_shared_tag.go", `package svc

type kbSharedTag struct {
	hidden, Public int
}

type kbSharedAlreadyIgnored struct {
	secret, Ignored int `+"`json:\"-\"`"+`
}

type kbUnexportedPair struct {
	first, second int
}
`)
	write("svc/shared_tag_use.go", `package svc

func useSharedTag(a kbSharedTag, b kbSharedAlreadyIgnored, c kbUnexportedPair) int {
	return a.hidden + a.Public + b.secret + b.Ignored + c.first
}
`)

	report := mustRun(t, "report")
	for _, want := range []string{
		"kb_shared_tag.go:4: hidden cannot be exported as Hidden: its declaration shares a tag with an exported field: split the declaration",
		"shared_tag_use.go:4: hidden of a set type stays unexported: export it or add a component method",
		"- field secret (kb_shared_tag.go) -> Secret: 1 uses in shared_tag_use.go",
		"- field first (kb_shared_tag.go) -> First: 1 uses in shared_tag_use.go",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}

	mustRun(t, "rewrite")
	got := readFile(t, filepath.Join(dir, "svc/knowledge/kb_shared_tag.go"))
	if !strings.Contains(got, "\thidden, Public int\n") {
		t.Errorf("kbSharedTag field declaration was altered:\n%s", got)
	}
	if !strings.Contains(got, "\tSecret, Ignored int `json:\"-\"`\n") {
		t.Errorf("kbSharedAlreadyIgnored was not exported safely:\n%s", got)
	}
	if !strings.Contains(got, "\tFirst, second int `json:\"-\"`\n") {
		t.Errorf("kbUnexportedPair was not exported safely:\n%s", got)
	}
}
