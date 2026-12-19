package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
)

// The managers' command line, run as persona-manager (this test binary again): the version, the usage, the
// mistakes and the manager commands at the top level and after "manager", each with its exit code.
func TestPersonaManagerCommandLine(t *testing.T) {
	if args := os.Getenv("PERSONA_MANAGER_TEST_ARGS"); args != "" {
		os.Args = append([]string{"persona-manager"}, strings.Split(args, "\x1f")...)
		main()
		os.Exit(0)
	}
	home := t.TempDir()
	run := func(args ...string) (string, int) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPersonaManagerCommandLine$")
		cmd.Env = append(os.Environ(), "PERSONA_MANAGER_TEST_ARGS="+strings.Join(args, "\x1f"), "HOME="+home,
			"PERSONA_HOME="+filepath.Join(home, ".persona"))
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"version", "-v"}, 0, "channel "},
		{[]string{"--help"}, 0, "persona-manager assistant"},
		{[]string{"help"}, 0, "persona-manager assistant"},
		{[]string{"tailcat-key", "x"}, 2, "persona-manager tailcat-key takes no arguments"},
		{[]string{"bogus"}, 2, "persona-manager manager join"},            // manager.Main's usage, as typed
		{[]string{"manager", "bogus"}, 2, "persona-manager manager join"}, // personad's form
		{[]string{"manager"}, 2, "persona-manager manager join"},          // as personad manager: the usage, exit 2
		{[]string{"node", "bogus"}, 2, "persona-manager node -h"},         // the node's commands (the local node it starts)

		// A flag mistake: the flag's message and the usage, exit 2 (capabilities' was 1, with a log timestamp).
		{[]string{"capabilities", "--bogus"}, 2, "flag provided but not defined: -bogus"},
		{[]string{"status", "--json"}, 2, "flag provided but not defined: -json"},
	} {
		out, code := run(c.args...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d and %q in %q", c.args, code, c.code, c.want, out)
		}
	}
}

func TestPersonaManagerUsageSpeaksTheTerminalLanguage(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct {
		name, setting, want string
	}{
		{name: "en", setting: "en", want: "persona-manager manager join <hub address> <install code>"},
		{name: "zh-Hans", setting: "zh-Hans", want: "persona-manager manager join <hub 地址> <安装码>"},
		{name: "ja", setting: "ja", want: "persona-manager manager join <ハブアドレス> <インストールコード>"},
		{name: "unknown", setting: "ko", want: "persona-manager manager join <hub address> <install code>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, args := range [][]string{{"manager", "help"}, {"manager", "bogus"}} {
				cmd := exec.Command(os.Args[0], "-test.run=^TestPersonaManagerCommandLine$")
				for _, kv := range os.Environ() {
					if !strings.HasPrefix(kv, "PERSONA_LANG=") && !strings.HasPrefix(kv, "LC_ALL=") &&
						!strings.HasPrefix(kv, "LC_MESSAGES=") && !strings.HasPrefix(kv, "LANG=") {
						cmd.Env = append(cmd.Env, kv)
					}
				}
				cmd.Env = append(cmd.Env, "PERSONA_MANAGER_TEST_ARGS="+strings.Join(args, "\x1f"), "HOME="+home,
					"PERSONA_HOME="+filepath.Join(home, ".persona"), "PERSONA_LANG="+tc.setting)
				out, err := cmd.CombinedOutput()
				code := 0
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				wantCode := 0
				if args[1] == "bogus" {
					wantCode = 2
				}
				if code != wantCode || !strings.Contains(string(out), tc.want) {
					t.Fatalf("%q: exit %d, want %d and %q in %q", args, code, wantCode, tc.want, out)
				}
			}
		})
	}
}

func TestPersonaManagerVersionAndModuleCommandArgs(t *testing.T) {
	home := t.TempDir()
	runSplit := func(args ...string) (stdout, stderr string, code int) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestPersonaManagerCommandLine$")
		cmd.Env = append(os.Environ(), "PERSONA_MANAGER_TEST_ARGS="+strings.Join(args, "\x1f"), "HOME="+home,
			"PERSONA_HOME="+filepath.Join(home, ".persona"))
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
		err := cmd.Run()
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return outBuf.String(), errBuf.String(), code
	}

	for _, helpArg := range []string{"-h", "--help", "-help", "help"} {
		out, errOut, code := runSplit("version", helpArg)
		if code != 0 || !strings.Contains(out, "usage: persona-manager version [-v]") || errOut != "" {
			t.Errorf("version %s: exit %d, stdout=%q, stderr=%q", helpArg, code, out, errOut)
		}
	}
	for _, args := range [][]string{
		{"version", "--bogus"},
		{"version", "extra"},
		{"version", "-v", "extra"},
		{"--version", "extra"},
		{"--version", "-v"},
		{"-v", "extra"},
	} {
		out, errOut, code := runSplit(args...)
		if code != 2 || !strings.Contains(errOut, "usage: persona-manager version [-v]") || out != "" {
			t.Errorf("%q: exit %d, stdout=%q, stderr=%q, want exit 2 with usage on stderr", args, code, out, errOut)
		}
	}

	for _, name := range moduleCommands {
		if _, ok := builtinext.LookupProgram(name); !ok {
			continue
		}
		for _, helpArg := range []string{"-h", "--help", "-help", "help"} {
			out, errOut, code := runSplit(name, helpArg)
			want := "usage: persona-manager " + name
			if code != 0 || !strings.Contains(out, want) || errOut != "" {
				t.Errorf("%s %s: exit %d, stdout=%q, stderr=%q, want exit 0 with %q on stdout", name, helpArg, code, out, errOut, want)
			}
		}
		for _, bad := range [][]string{
			{name, "--bogus"},
			{name, "extra"},
			{name, "-h", "extra"},
		} {
			out, errOut, code := runSplit(bad...)
			want := "persona-manager " + name + " takes no arguments"
			if code != 2 || !strings.Contains(errOut, want) || out != "" {
				t.Errorf("%q: exit %d, stdout=%q, stderr=%q, want exit 2 with %q on stderr", bad, code, out, errOut, want)
			}
		}
	}
}

func TestPersonaManagerTopLevelHelpArgs(t *testing.T) {
	home := t.TempDir()
	runSplit := func(args ...string) (stdout, stderr string, code int) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestPersonaManagerCommandLine$")
		cmd.Env = append(os.Environ(), "PERSONA_MANAGER_TEST_ARGS="+strings.Join(args, "\x1f"), "HOME="+home,
			"PERSONA_HOME="+filepath.Join(home, ".persona"))
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
		err := cmd.Run()
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return outBuf.String(), errBuf.String(), code
	}

	wantUsage := usageText() + "\n"
	for _, helpArg := range []string{"-h", "--help", "-help", "help"} {
		out, errOut, code := runSplit(helpArg)
		if code != 0 || out != wantUsage || errOut != "" {
			t.Errorf("%q: exit %d, stdout=%.120q, stderr=%.120q; want exit 0 with usage on stdout", helpArg, code, out, errOut)
		}
	}
	for _, bad := range [][]string{
		{"-h", "extra"},
		{"--help", "extra"},
		{"-help", "extra"},
		{"help", "bogus"},
	} {
		out, errOut, code := runSplit(bad...)
		if code != 2 || errOut != wantUsage || out != "" {
			t.Errorf("%q: exit %d, stdout=%.120q, stderr=%.120q; want exit 2 with usage on stderr", bad, code, out, errOut)
		}
	}
}
