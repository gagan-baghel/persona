package updateprogram

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestExecProgramFromFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/exec_start.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Line, Program string }
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	const home = "/home/u"
	for _, c := range cases {
		unit := filepath.Join(t.TempDir(), "a.service")
		if err := os.WriteFile(unit, []byte("[Service]\n"+c.Line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got := ""
		if p := UnitPrograms(unit, nil, home); len(p) > 0 {
			got = p[len(p)-1]
		}
		if want := strings.ReplaceAll(c.Program, "<home>", home); got != want {
			t.Errorf("%s: %q, want %q", c.Line, got, want)
		}
	}
}

// The service the hub runs in, from its cgroup: a hub started by hand (a login session, a terminal) runs in none.
func TestCgroupUnit(t *testing.T) {
	for cgroup, want := range map[string]struct {
		name string
		user bool
	}{
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/personad.service\n":         {"personad.service", true},
		"12:pids:/system.slice/persona.service\n1:name=systemd:/system.slice/persona.service\n": {"persona.service", false},
		"0::/user.slice/user-1000.slice/session-3.scope\n":                                      {},
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/vte-spawn-1.scope\n":        {},
		"0::/user.slice/user-1000.slice/user@1000.service\n":                                    {},
		"0::/\n": {},
	} {
		if name, user := CgroupUnit(cgroup); name != want.name || user != want.user {
			t.Errorf("%q: %q %v, want %+v", cgroup, name, user, want)
		}
	}
}

// What systemd says of a unit: it counts when it is enabled (or started without being asked for) or active.
func TestUnitOn(t *testing.T) {
	for show, want := range map[string][2]bool{
		"UnitFileState=enabled\nActiveState=inactive\n":  {true, true},
		"ActiveState=active\nUnitFileState=disabled\n":   {true, true},
		"UnitFileState=static\nActiveState=inactive\n":   {true, true},
		"UnitFileState=disabled\nActiveState=inactive\n": {false, true},
		"UnitFileState=masked\nActiveState=inactive\n":   {false, true},
		"UnitFileState=\nActiveState=inactive\n":         {false, true}, // not found
		"":                                               {false, false},
		"Failed to connect to bus: No medium found\n":    {false, false},
	} {
		if on, known := UnitOn(show); on != want[0] || known != want[1] {
			t.Errorf("%q: on %v known %v, want %v", show, on, known, want)
		}
	}
}

func TestReadBinaryPlist(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.plist")
	if err := os.WriteFile(file, []byte("bplist00\x00\x01"), 0o644); err != nil {
		t.Fatal(err)
	}
	xml := filepath.Join(dir, "a.xml")
	agentRunning := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>com.persona.manager.assistant</string>
  <key>ProgramArguments</key><array><string>%s/persona-manager</string><string>assistant</string></array>
</dict></plist>
`
	if err := os.WriteFile(xml, []byte(strings.ReplaceAll(agentRunning, "%s", "/x")), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "tools")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$*\" = \"-convert xml1 -o - " + file + "\" ] && exec cat " + xml + "\nexit 1\n"
	tool := filepath.Join(tools, "plutil")
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	job, ok := ReadLaunchdJob(file)
	if !ok || !slices.Equal(job.Args(), []string{"/x/persona-manager", "assistant"}) {
		t.Fatalf("%+v %v", job, ok)
	}
}
