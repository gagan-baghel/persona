package traexhome

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestWriterOwnersParsesAndLiveness(t *testing.T) {
	home := t.TempDir()
	id := "33333333-3333-4333-8333-333333333333"
	dir := filepath.Join(home, "thread-writer-locks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".owner.json"),
		[]byte(`{"pid":`+strconv.Itoa(os.Getpid())+`,"process_name":"traex app-server"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	owners := WriterOwners(home)
	o, ok := owners[id]
	if !ok {
		t.Fatal("owner not parsed")
	}
	if o.ProcessName != "traex app-server" || o.PID != os.Getpid() {
		t.Fatalf("owner = %+v", o)
	}
	if !o.Alive() {
		t.Fatal("self PID should be alive")
	}

	// A parsed lock with a non-positive pid is skipped.
	if err := os.WriteFile(filepath.Join(dir, "55555555-5555-4555-8555-555555555555.owner.json"),
		[]byte(`{"pid":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := WriterOwners(home)["55555555-5555-4555-8555-555555555555"]; ok {
		t.Fatal("pid=0 owner must be skipped")
	}
}

func TestResolveHomeExplicitWins(t *testing.T) {
	got := Config{Home: "/tmp/custom-trae"}.ResolveHome()
	if got != "/tmp/custom-trae" {
		t.Fatalf("home = %q", got)
	}
}
