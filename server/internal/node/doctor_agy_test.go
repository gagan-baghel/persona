package node

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDoctorLegacyAgyLaunchAgents(t *testing.T) {
	dir := t.TempDir()
	customDesktopPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>com.example.custom-desktop-label</string>
  <key>ProgramArguments</key><array>
    <string>/opt/homebrew/bin/node</string>
    <string>/Users/example/.persona/runtime-packages/persona-antigravity-runtime/abc/antigravity/desktop.mjs</string>
  </array>
</dict></plist>`
	customCompanionPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>org.example.agy-desktop</string>
  <key>ProgramArguments</key><array>
    <string>/usr/local/bin/node</string>
    <string>/Users/example/bin/desktop-companion.mjs</string>
  </array>
</dict></plist>`
	unrelatedEnvPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>com.example.unrelated</string>
  <key>ProgramArguments</key><array>
    <string>/Users/example/.persona/bin/personad</string>
    <string>node</string>
  </array>
  <key>EnvironmentVariables</key><dict>
    <key>NOTE</key><string>antigravity/desktop.mjs</string>
  </dict>
</dict></plist>`
	want := []string{
		"com.example.custom-desktop.plist",
		"com.persona.antigravity.plist",
		"io.persona.antigravity-companion-old.plist",
		"io.persona.antigravity-companion.plist",
		"org.example.desktop-companion.plist",
	}
	for _, name := range []string{
		"com.persona.antigravity.plist",
		"io.persona.antigravity-companion-old.plist",
		"io.persona.antigravity-companion.plist",
		"com.persona.node.plist",
		"com.persona.antigravity.plist.disabled",
		"other.antigravity.plist",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("legacy agent"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"com.example.custom-desktop.plist":    customDesktopPlist,
		"org.example.desktop-companion.plist": customCompanionPlist,
		"com.example.unrelated.plist":         unrelatedEnvPlist,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "com.persona.antigravity-directory.plist"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.Ja, i18n.ZhHans} {
		c, ok := checkLegacyAgyLaunchAgents(DoctorOptions{Lang: lang, LegacyAgyLaunchAgentsDir: dir})
		if !ok || c.Name != legacyAgyLaunchAgentCheck || c.Status != DoctorWarn || !slices.Equal(c.Items, want) {
			t.Fatalf("%s: check = %+v, included = %v", lang, c, ok)
		}
		if c.Detail == "" || c.Hint == "" || strings.Contains(c.Detail+c.Hint, "node-doctor.") {
			t.Fatalf("%s: missing localization: %+v", lang, c)
		}
	}
	for _, dir := range []string{"", t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if _, ok := checkLegacyAgyLaunchAgents(DoctorOptions{LegacyAgyLaunchAgentsDir: dir}); ok {
			t.Fatalf("empty or missing directory %q included a check", dir)
		}
	}
}

func TestDoctorFixCustomAgyDesktopLaunchAgentUsesPlistLabel(t *testing.T) {
	e := newDoctorEnv(t)
	e.healthy(t)
	dir := t.TempDir()
	body := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>com.example.custom-label</string>
  <key>ProgramArguments</key><array>
    <string>/opt/homebrew/bin/node</string>
    <string>/Users/example/antigravity/desktop.mjs</string>
  </array>
</dict></plist>`
	name := "com.example.custom-file.plist"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e.opts.LegacyAgyLaunchAgentsDir = dir
	e.opts.LaunchdTarget = "gui/123/com.persona.node"
	e.opts.Fix = true
	var calls [][]string
	e.opts.Launchctl = func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, args)
		return "", errors.New("not loaded")
	}
	rep := RunDoctor(t.Context(), e.opts)
	if !slices.Contains(rep.Fixed, legacyAgyLaunchAgentCheck) {
		t.Fatalf("fixed = %v, want %s", rep.Fixed, legacyAgyLaunchAgentCheck)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{"bootout", "gui/123/com.example.custom-label"}) {
		t.Fatalf("launchctl calls = %v, want bootout gui/123/com.example.custom-label", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, name+".disabled")); err != nil {
		t.Fatalf("expected disabled custom plist: %v", err)
	}
}

func TestDoctorFixLegacyAgyLaunchAgents(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		fix, inside, launchctl, block bool
	}{
		{name: "read only", launchctl: true},
		{name: "inside node", fix: true, inside: true, launchctl: true},
		{name: "bootout failure is best effort", fix: true, launchctl: true},
		{name: "without launchctl", fix: true},
		{name: "remove if rename fails", fix: true, launchctl: true, block: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDoctorEnv(t)
			e.healthy(t)
			dir := t.TempDir()
			names := []string{"com.persona.antigravity.plist", "io.persona.antigravity-companion.plist"}
			for _, name := range append(slices.Clone(names), "com.persona.node.plist") {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("legacy agent"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.block {
				if err := os.Mkdir(filepath.Join(dir, names[0]+".disabled"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			e.opts.LegacyAgyLaunchAgentsDir = dir
			e.opts.LaunchdTarget = "gui/123/com.persona.node"
			e.opts.Fix, e.opts.InsideNode = tc.fix, tc.inside
			var calls [][]string
			if tc.launchctl {
				e.opts.Launchctl = func(_ context.Context, args ...string) (string, error) {
					calls = append(calls, args)
					return "", errors.New("not loaded")
				}
			}
			rep := RunDoctor(t.Context(), e.opts)
			fixed := tc.fix && !tc.inside
			if slices.Contains(rep.Fixed, legacyAgyLaunchAgentCheck) != fixed {
				t.Fatalf("fixed = %v, want cleanup = %v", rep.Fixed, fixed)
			}
			for i, name := range names {
				path := filepath.Join(dir, name)
				if fixed {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Fatalf("legacy plist remains: %s: %v", path, err)
					}
					if !tc.block || i != 0 {
						if data, err := os.ReadFile(path + ".disabled"); err != nil || string(data) != "legacy agent" {
							t.Fatalf("disabled plist was not preserved: %s: %v", path, err)
						}
					}
				} else if _, err := os.Stat(path); err != nil {
					t.Fatalf("read-only run changed %s: %v", path, err)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "com.persona.node.plist")); err != nil {
				t.Fatalf("unrelated agent changed: %v", err)
			}
			wantCalls := 0
			if fixed && tc.launchctl {
				wantCalls = len(names)
			}
			if len(calls) != wantCalls {
				t.Fatalf("launchctl calls = %v, want %d", calls, wantCalls)
			}
			for i, call := range calls {
				if !slices.Equal(call, []string{"bootout", "gui/123/" + strings.TrimSuffix(names[i], ".plist")}) {
					t.Fatalf("bootout = %v", call)
				}
			}
			if _, ok := checkLegacyAgyLaunchAgents(e.opts); ok == fixed {
				t.Fatalf("check included after cleanup = %v, fixed = %v", ok, fixed)
			}
			if fixed {
				if again := RunDoctor(t.Context(), e.opts); slices.Contains(again.Fixed, legacyAgyLaunchAgentCheck) {
					t.Fatalf("cleanup is not idempotent: %v", again.Fixed)
				}
			}
		})
	}
}

func TestAgyProxySignature(t *testing.T) {
	old := detectSystemProxy
	t.Cleanup(func() { detectSystemProxy = old })
	detectSystemProxy = func(context.Context) systemProxy {
		return systemProxy{SOCKS: "socks5h://127.0.0.1:1080"}
	}
	want := strings.Join([]string{
		"ALL_PROXY=socks5h://127.0.0.1:1080",
		"NO_PROXY=" + loopbackNoProxy,
		"all_proxy=socks5h://127.0.0.1:1080",
		"no_proxy=" + loopbackNoProxy,
	}, "\n")
	if got := agyProxySignature(t.Context()); got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
	detectSystemProxy = func(context.Context) systemProxy { return systemProxy{} }
	if got := agyProxySignature(t.Context()); got != "" {
		t.Fatalf("no proxy signature = %q", got)
	}
}

func TestAgyProxyChangeDebounce(t *testing.T) {
	for _, initial := range []string{"", "proxy-a"} {
		var change agyProxyChange
		other := "proxy-b"
		if initial != "" {
			other = "" // Removing the proxy must also debounce.
		}
		for _, probe := range []struct {
			sig  string
			want bool
		}{
			{initial, false}, {other, false}, {initial, false},
			{other, false}, {"proxy-c", false}, {other, false},
			{other, true}, {other, true}, {initial, false}, {other, false}, {other, true},
		} {
			if got := change.see(initial, probe.sig); got != probe.want {
				t.Fatalf("initial %q, probe %q: confirmed = %v, want %v", initial, probe.sig, got, probe.want)
			}
		}
	}
}

func TestAgyBridgeProxyRestartWaitsForIdle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX child fixture")
	}
	for _, busy := range []bool{false, true} {
		t.Run(map[bool]string{false: "no connected companion", true: "active companion"}[busy], func(t *testing.T) {
			oldFind, oldCmd, oldProbe, oldSig, oldDrain := findAgyExecutable, agyBridgeCommand, agyBridgeProbeEvery, agyProxySignature, agyBridgeDrainMax
			t.Cleanup(func() {
				findAgyExecutable, agyBridgeCommand, agyBridgeProbeEvery, agyProxySignature, agyBridgeDrainMax = oldFind, oldCmd, oldProbe, oldSig, oldDrain
			})
			agyBridgeProbeEvery, agyBridgeDrainMax = time.Millisecond, time.Nanosecond
			bin := filepath.Join(t.TempDir(), "agy")
			writeAgy(t, bin, "v1")
			findAgyExecutable = func() string { return bin }
			agyBridgeCommand = func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
				return exec.Command("sleep", "30"), nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			requests := make(chan chan string)
			agyProxySignature = func(ctx context.Context) string {
				reply := make(chan string)
				select {
				case requests <- reply:
				case <-ctx.Done():
					return ""
				}
				select {
				case sig := <-reply:
					return sig
				case <-ctx.Done():
					return ""
				}
			}
			host := testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			logs := &syncBuffer{}
			host.logger = log.New(logs, "", 0)
			type result struct {
				restart bool
				err     error
			}
			finished := make(chan result, 1)
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				restart, err := host.runAgyBridge(ctx, bin, nil)
				finished <- result{restart, err}
			}()
			defer func() { cancel(); <-stopped }()
			next := func() chan string {
				t.Helper()
				select {
				case reply := <-requests:
					return reply
				case got := <-finished:
					t.Fatalf("bridge exited before the next probe: %+v", got)
				case <-ctx.Done():
					t.Fatal("timed out waiting for proxy probe")
				}
				return nil
			}
			next() <- "proxy-a" // Initial signature, before child startup.
			probe := next()
			var builtin *runtimeConn
			if busy {
				client, hello := startAgyHello(t, ctx, host, host.builtinAgyInstance())
				defer client.Close()
				if err := <-hello; err != nil {
					t.Fatal(err)
				}
				waitFor(t, "companion registered", func() bool { builtin, _ = host.agyPeers(host.builtinAgyInstance()); return builtin != nil })
				builtin.mu.Lock()
				builtin.sessions = []proto.Session{{SessionID: "s1", Status: proto.StatusWorking}}
				builtin.mu.Unlock()
			}
			probe <- "proxy-b"
			probe = next() // One changed probe cannot restart the child.
			probe <- "proxy-a"
			probe = next() // Returning to the original resets the debounce.
			probe <- "proxy-b"
			probe = next()
			if busy {
				for range 3 {
					probe <- "proxy-b"
					probe = next() // Busy turns survive even beyond the binary drain limit.
				}
				builtin.mu.Lock()
				builtin.sessions[0].Status = proto.StatusIdle
				builtin.mu.Unlock()
			}
			probe <- "proxy-b"
			select {
			case got := <-finished:
				if !got.restart || got.err != nil || !strings.Contains(logs.String(), "agy runtime: system proxy changed; restarting") {
					t.Fatalf("proxy restart = %+v, log: %s", got, logs.String())
				}
			case <-ctx.Done():
				t.Fatal("confirmed proxy change did not restart idle companion")
			}
		})
	}
}
