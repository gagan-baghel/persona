package node_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodecmd"
	"github.com/nwverse/persona/server/internal/nodecmd/commandport"
)

func TestOfficeCLI(t *testing.T) {
	if len(os.Args) > 2 && os.Args[2] == "--" {
		handled, err := nodecmd.Run(t.Context(), func() {}, os.Args[3:], nodecmd.Build{})
		t.Fatalf("command did not exit: handled=%v, err=%v", handled, err)
	}
	if _, included := commandport.LookupCommand("office"); !included {
		handled, err := nodecmd.Run(t.Context(), func() {}, []string{"office", "--help"}, nodecmd.Build{})
		if handled || err != nil || strings.Contains(nodecmd.Usage(), "personad office") {
			t.Fatalf("omitted command: handled=%v, err=%v", handled, err)
		}
		return
	}
	if usage := nodecmd.Usage(); strings.Count(usage, "  personad office ") != 1 || !strings.Contains(usage, "  personad office docx|pptx|xlsx|check …\n") {
		t.Fatal("expected exactly one Office command with the supported subcommands")
	}
	dir := t.TempDir()
	standalone := buildOfficeSkill(t)
	invoke := func(code int, binary string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GORACE="+os.Getenv("GORACE")+" atexit_sleep_ms=0")
		cmd.Stdin = strings.NewReader("not an input file")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || (code == 0 && stderr.Len() != 0) || (code != 0 && stdout.Len() != 0) {
			t.Fatalf("office %q: %v, want exit %d; stdout %q, stderr %q", args, err, code, stdout.String(), stderr.String())
		}
		if code != 0 {
			return stderr.String()
		}
		return stdout.String()
	}
	run := func(code int, args ...string) string {
		t.Helper()
		for attempt := 0; ; attempt++ {
			started := time.Now().Unix()
			builtin := invoke(code, os.Args[0], append([]string{"-test.run=^TestOfficeCLI$", "--", "office"}, args...)...)
			program := invoke(code, standalone, args...)
			if builtin == program {
				return builtin
			}
			zipTimestampChanged := code == 0 && args[0] != "check" && started != time.Now().Unix()
			if !zipTimestampChanged || attempt == 2 {
				t.Fatalf("office %q: built-in %q, standalone %q", args, builtin, program)
			}
		}
	}
	usage := run(2)
	if !strings.HasPrefix(usage, "usage:\n  personad office docx ") || !strings.HasSuffix(usage, "Exit 0 ok, 1 failed, 2 usage.\n") {
		t.Fatalf("unexpected usage: %q", usage)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-h"}, usage},
		{[]string{"--help"}, usage},
		{[]string{"help"}, usage},
		{[]string{"check", "one", "two"}, usage},
		{[]string{"other", "input"}, "unknown office command \"other\"\n" + usage},
		{[]string{"docx", "--help"}, "flag: help requested\n"},
		{[]string{"pptx", "--bad"}, "flag provided but not defined: -bad\n"},
		{[]string{"xlsx", "input.csv", "-o"}, "flag needs an argument: -o\n"},
	} {
		if got := run(2, test.args...); got != test.want {
			t.Errorf("office %q: stderr %q, want %q", test.args, got, test.want)
		}
	}
	if got := run(1, "check", "missing.docx"); !strings.HasPrefix(got, "missing.docx is not an Office file:") || strings.Count(got, "\n") != 1 {
		t.Fatalf("unexpected failure: %q", got)
	}
	for _, test := range []struct {
		input, source, output, title string
		args                         []string
	}{
		{"a b.md", "# Plan\n\n~14~16 and ~~old~~", "a b.docx", "Two words", []string{"docx", "a b.md", "--title", "Two words"}},
		{"deck.md", "# Slides\n\n---\n\nMore", "a b.pptx", "Deck", []string{"pptx", "-o", "a b.pptx", "deck.md", "--title=Deck"}},
		{"data.json", `{"sheets":[{"name":"Items","rows":[[1,2]]}]}`, "data.xlsx", "data", []string{"xlsx", "data.json"}},
		{"items.csv", "Item,Count\nOne,1\n", "sales.xlsx", "sales", []string{"xlsx", "items.csv", "-o", "sales.xlsx"}},
	} {
		if err := os.WriteFile(filepath.Join(dir, test.input), []byte(test.source), 0600); err != nil {
			t.Fatal(err)
		}
		var result struct {
			File  string
			Bytes int64
			Check map[string]any
		}
		if err := json.Unmarshal([]byte(run(0, test.args...)), &result); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(dir, test.output))
		if err != nil || info.Size() != result.Bytes || !filepath.IsAbs(result.File) || filepath.Base(result.File) != test.output {
			t.Fatalf("office %q: %+v, stat: %v", test.args, result, err)
		}
		archive, err := zip.OpenReader(result.File)
		if err != nil {
			t.Fatal(err)
		}
		props, err := fs.ReadFile(archive, "docProps/core.xml")
		archive.Close()
		if err != nil || !bytes.Contains(props, []byte("<dc:title>"+test.title+"</dc:title>")) {
			t.Fatalf("%s: title %q not found: %v", test.output, test.title, err)
		}
		var checked map[string]any
		if err := json.Unmarshal([]byte(run(0, "check", result.File)), &checked); err != nil || checked["type"] != test.args[0] || !reflect.DeepEqual(checked, result.Check) {
			t.Fatalf("check %s: %v, got %v, want %v", test.output, err, checked, result.Check)
		}
	}
}
