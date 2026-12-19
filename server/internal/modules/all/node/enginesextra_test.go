//go:build !persona_without_engines_extra && !persona_core_only

package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/engineport"
	"github.com/nwverse/persona/server/internal/proto"
)

func init() { want = append(want, "engines-extra") }

func TestExtraEngineDrivers(t *testing.T) {
	drivers, on := engineport.Get(moduleswitch.Set{})
	if !on {
		t.Fatal("missing extra drivers")
	}
	for _, kind := range proto.EngineHostIDs {
		opened := drivers.Open(kind, nil)
		if kind != host.Tern && kind != host.Rex {
			if drivers.Has(kind) || opened != nil {
				t.Errorf("extra driver registered for core engine %q", kind)
			}
			continue
		}
		if !drivers.Has(kind) || opened == nil || opened.Kind() != kind || opened == drivers.Open(kind, nil) {
			t.Fatalf("%s: expected a fresh host, got %T", kind, opened)
		}
		_, launches := opened.(host.Launcher)
		_, watches := opened.(host.Watcher)
		_, organizes := opened.(host.Organizer)
		_, foreground := opened.(host.ForegroundNamer)
		if !launches || !watches || !organizes || !foreground {
			t.Errorf("%s lost a shared terminal capability", kind)
		}
		_, splits := opened.(host.Splitter)
		_, closesSlot := opened.(host.SlotCloser)
		if want := kind == host.Rex; splits != want || closesSlot != want {
			t.Errorf("%s: split=%t close slot=%t, want both %t", kind, splits, closesSlot, want)
		}
	}
}

func TestExtraBotmuxPort(t *testing.T) {
	bm, on := engineport.GetBotmux(moduleswitch.Set{})
	if !on {
		t.Fatal("missing BotMux port")
	}
	// The service implements every strong method; FindBin may be "" where no CLI is installed, but the classifiers and
	// the host factory must behave.
	// The service implements every strong method; the classifiers answer false for a non-botmux error and the scan
	// returns a value (possibly an empty candidate list) without the CLI installed.
	_ = bm.OwnerCandidates()
	if _, ok := bm.OwnerRefusalKind(nil); ok {
		t.Fatal("OwnerRefusalKind(nil) must be false")
	}
	if _, _, ok := bm.DaemonDown(nil); ok {
		t.Fatal("DaemonDown(nil) must be false")
	}
	// The adapter builds the concrete module host behind the strong interface.
	h := bm.OpenHost("", nil)
	if h == nil || h.Kind() != host.Botmux {
		t.Fatalf("OpenHost = %T, want a BotMux host", h)
	}
	if _, ok := h.(engineport.BotmuxHost); !ok {
		t.Fatalf("opened host %T does not implement engineport.BotmuxHost", h)
	}

	// The runtime switch removes the provider even though the module is built in.
	if _, off := engineport.GetBotmux(moduleswitch.Off("engines-extra")); off {
		t.Fatal("BotMux port still present with engines-extra switched off")
	}
	// Turning every *other* module off keeps engines-extra's BotMux seam.
	if _, only := engineport.GetBotmux(moduleswitch.Off("computer-use", "screen-share", "phone-extra")); !only {
		t.Fatal("BotMux port absent when only other modules are off")
	}
}

func TestExtraEngineProviderConflict(t *testing.T) {
	defer func() {
		if got := recover(); got != "moduleswitch: port node/engineport provided twice" {
			t.Fatalf("second provider: %v", got)
		}
		current, on := engineport.Get(moduleswitch.Set{})
		if !on || !current.Has(host.Rex) || !current.Has(host.Tern) {
			t.Fatal("the rejected provider displaced a registered driver")
		}
	}()
	engineport.Provide("another")
}

func TestExtraEngineProbeAndLaunch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test CLIs use a POSIX shell")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	drivers, _ := engineport.Get(moduleswitch.Set{})
	for _, test := range []struct {
		row         proto.Engine
		pane        string
		wantActions string
		script      string
	}{
		{proto.Engine{ID: "tern", Name: "Tern", Version: "0.9.13"}, "tern:9", "inspect\ninspect\ncreate\nrun\n", `case "$*" in
--version) echo 'tern 0.9.13' ;;
"inspect --window  --json") echo inspect >> "$ACTIONS"; [ "$DOWN" = 1 ] && exit 1; echo '{}' ;;
"new --window  session app --cwd /work/app --json") echo create >> "$ACTIONS"; echo '{"session":7,"tab":8,"block":9}' ;;
"run --window  9 agent") echo run >> "$ACTIONS" ;;
*) echo unexpected >> "$ACTIONS"; exit 1 ;;
esac`},
		{proto.Engine{ID: "rex", Name: "Rex", Version: "0.1.0"}, "rex:block:new", "create\nsend\nenter\n", `case "$*" in
version) echo 'rex 0.1.0' ;;
"--autostart=false api call server.status") [ "$DOWN" = 1 ] && exit 1; echo '{}' ;;
"--autostart=false api call session.create -")
  echo create >> "$ACTIONS"
  echo '{"session_id":"session:new","initial_windows":[{"window_id":"window:new","block_ids":["block:new"]}]}' ;;
"--autostart=false send -s session:new -b block:new") read -r input; [ "$input" = agent ] && echo send >> "$ACTIONS" ;;
"--autostart=false send-key -s session:new -b block:new enter") echo enter >> "$ACTIONS" ;;
*) echo unexpected >> "$ACTIONS"; exit 1 ;;
esac`},
	} {
		if err := os.WriteFile(filepath.Join(bin, test.row.ID), []byte("#!/bin/sh\n"+test.script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		actions := filepath.Join(bin, test.row.ID+".log")
		t.Setenv("ACTIONS", actions)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if got := drivers.Probe(ctx, test.row.ID); got != (proto.Engine{ID: test.row.ID, Name: test.row.Name}) {
			t.Errorf("canceled probe = %+v", got)
		}
		for _, down := range []string{"1", "0"} {
			t.Setenv("DOWN", down)
			want := test.row
			want.Available = down == "0"
			if got := drivers.Probe(t.Context(), test.row.ID); got != want {
				t.Errorf("probe = %+v, want %+v", got, want)
			}
		}
		launch := drivers.Open(test.row.ID, nil).(host.Launcher)
		created, err := launch.CreateSpace(t.Context(), "/work/app", "app")
		if err != nil || created.Pane.String() != test.pane {
			t.Fatalf("%s create: %+v, %v", test.row.ID, created, err)
		}
		if err := launch.Run(t.Context(), host.ParsePane(test.pane), "agent"); err != nil {
			t.Fatalf("%s run: %v", test.pane, err)
		}
		if got, err := os.ReadFile(actions); err != nil || string(got) != test.wantActions {
			t.Errorf("%s actions: %q, %v", test.row.ID, got, err)
		}
	}
}

// A fresh host must rediscover a saved pane, including after its event stream
// disconnects. Record every write attempt, even if the caller ignores an error.
func TestRexDriverRestoresSavedPane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test CLI uses a POSIX shell")
	}
	const script = `#!/bin/sh
case "$*" in
version) echo version >> "$ACTIONS"; echo 'rex 0.1.0' ;;
"--autostart=false api call server.status") echo probe >> "$ACTIONS"; echo '{}' ;;
"--autostart=false ls --json") echo '{"sessions":[{"session_id":"session:old"}]}' ;;
"--autostart=false api call -s session:old session.view")
  if [ -f "$CLOSED" ]; then
    echo '{"session_id":"session:old","windows":[]}'
  else
    echo '{"session_id":"session:old","windows":[{"window_id":"window:old","layers":[{"blocks":[
      {"block_id":"block:old","creator_name":"com.superlogical.terminal"}]}]}]}'
  fi ;;
"--autostart=false block call -s session:old -b block:old process") echo '{"foreground":{"pid":42,"name":"claude"}}' ;;
"--autostart=false block call -s session:old -b block:old title") echo '{"title":"Existing agent"}' ;;
"--autostart=false block call -s session:old -b block:old program_status") echo 'unknown block method' >&2; exit 1 ;;
"--autostart=false capture -s session:old -b block:old --format=text --trim --unwrap") printf 'first\nlast\n' ;;
"--autostart=false events --all --json")
  echo '{"type":"session_event","payload":{"session_id":"session:old","event":{"type":"window_created"}}}'
  echo 'connection refused' >&2; exit 1 ;;
"--autostart=false api call -s session:old block.close -")
  read -r body
  echo "$body" > "$CLOSED"
  echo close >> "$ACTIONS" ;;
"--autostart=false api call -s session:old session.list_clients -") echo '{"clients":[]}' ;;
"--autostart=false api call -s session:old session.destroy -")
  echo destroy >> "$ACTIONS"
  echo 'cleanup failed' >&2; exit 1 ;;
*) echo "$*" >> "$ACTIONS"; exit 1 ;;
esac
`
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	actions, closed := filepath.Join(bin, "actions"), filepath.Join(bin, "closed")
	t.Setenv("ACTIONS", actions)
	t.Setenv("CLOSED", closed)
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	off, _ := engineport.Get(moduleswitch.Off("engines-extra"))
	if got := off.Probe(ctx, host.Rex); got != (proto.Engine{ID: "rex", Name: "Rex"}) || off.Open(host.Rex, nil) != nil {
		t.Fatalf("disabled Rex: %+v", got)
	}

	drivers, _ := engineport.Get(moduleswitch.Set{})
	pane := host.ParsePane("rex:block:old")
	var diagnostic string
	open := func() host.Host {
		t.Helper()
		if got := drivers.Probe(ctx, host.Rex); !got.Available || got.Version != "0.1.0" {
			t.Fatalf("probe = %+v", got)
		}
		h := drivers.Open(host.Rex, func(format string, args ...any) { diagnostic = fmt.Sprintf(format, args...) })
		a, err := h.Agent(ctx, pane)
		if err != nil || a.PaneID != "rex:block:old" || a.WorkspaceID != "session:old" || a.Agent != "claude" {
			t.Fatalf("saved pane without program status: %+v, %v", a, err)
		}
		return h
	}
	var changes int
	err := open().(host.Watcher).Watch(ctx, nil, func(bool) { changes++ })
	if !errors.Is(err, host.ErrNotRunning) || changes != 2 {
		t.Fatalf("stream ended after %d callbacks: %v", changes, err)
	}
	h := open()
	if got, err := h.Read(ctx, pane, host.ReadOpts{Source: "recent-unwrapped", Lines: 1}); err != nil || got != "last\n" {
		t.Fatalf("scrollback = %q, %v", got, err)
	}
	if err := h.(host.Organizer).Close(ctx, pane, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(closed); err != nil || !strings.Contains(string(got), `"block_id":"block:old"`) {
		t.Fatalf("closed block = %s, %v", got, err)
	}
	if !strings.Contains(diagnostic, "session:old") || !strings.Contains(diagnostic, "cleanup failed") {
		t.Fatalf("missing cleanup diagnostic: %q", diagnostic)
	}
	if got, err := os.ReadFile(actions); err != nil || string(got) != "version\nprobe\nversion\nprobe\nclose\ndestroy\n" {
		t.Fatalf("unexpected actions on saved session: %q, %v", got, err)
	}
}

// Reopening a saved pane after a disconnect must never create a session or
// run a command. Log unexpected calls even if the host ignores their errors.
func TestTernDriverRestoresSavedPane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test CLI uses a POSIX shell")
	}
	const script = `#!/bin/sh
case "$*" in
--version) echo version >> "$ACTIONS"; echo 'tern 0.9.13 (8c6dfbd)' ;;
"inspect --window  --json") echo '{"clients":[{"kind":"window","window":"w2"}]}' ;;
"inspect --window w2 --json")
  if [ -f "$CLOSED" ]; then
    echo '{"sessions":[{"id":7,"tabs":[]}]}'
  else
    echo '{"sessions":[{"id":7,"tabs":[{"id":8,"blocks":[{"id":9,"program":"/bin/sh","live":true}]}]}]}'
  fi ;;
"process --window w2 9 --json") echo '{"pane":9,"foreground":{"pid":42,"name":"claude","argv":["claude"]}}' ;;
"capture --window w2 9 --scrollback") printf 'first\nlast\n' ;;
"events --window  --filter "*)
  echo '{"event":"bell","pane":9}'
  echo 'no Tern is running' >&2; exit 1 ;;
"close --window w2 9") : > "$CLOSED"; echo close >> "$ACTIONS" ;;
"kill --window w2 session 7") echo kill >> "$ACTIONS"; echo 'permission denied' >&2; exit 1 ;;
*) echo "$*" >> "$ACTIONS"; exit 1 ;;
esac
`
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	actions := filepath.Join(home, "actions")
	t.Setenv("ACTIONS", actions)
	t.Setenv("CLOSED", filepath.Join(home, "closed"))
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "tern"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	off, _ := engineport.Get(moduleswitch.Off("engines-extra"))
	if got := off.Probe(ctx, host.Tern); got != (proto.Engine{ID: "tern", Name: "Tern"}) || off.Open(host.Tern, nil) != nil {
		t.Fatalf("disabled Tern: %+v", got)
	}

	drivers, _ := engineport.Get(moduleswitch.Set{})
	pane := host.ParsePane("tern:9")
	var diagnostic string
	open := func() host.Host {
		t.Helper()
		if got := drivers.Probe(ctx, host.Tern); got != (proto.Engine{ID: "tern", Name: "Tern", Available: true, Version: "0.9.13"}) {
			t.Fatalf("probe = %+v", got)
		}
		h := drivers.Open(pane.Kind, func(format string, args ...any) { diagnostic = fmt.Sprintf(format, args...) })
		a, err := h.Agent(ctx, pane)
		if err != nil || a.PaneID != "tern:9" || a.WorkspaceID != "7" || a.TabID != "8" || a.Agent != "claude" {
			t.Fatalf("saved pane: %+v, %v", a, err)
		}
		return h
	}
	var changes []bool
	err := open().(host.Watcher).Watch(ctx, nil, func(urgent bool) { changes = append(changes, urgent) })
	if !errors.Is(err, host.ErrNotRunning) || !slices.Equal(changes, []bool{false, true}) {
		t.Fatalf("stream ended after %v: %v", changes, err)
	}
	h := open()
	if got, err := h.Read(ctx, pane, host.ReadOpts{Source: "recent", Lines: 1}); err != nil || got != "last\n" {
		t.Fatalf("scrollback = %q, %v", got, err)
	}
	if err := h.(host.Organizer).Close(ctx, pane, "7", "8"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diagnostic, "session 7") || !strings.Contains(diagnostic, "permission denied") {
		t.Fatalf("missing cleanup diagnostic: %q", diagnostic)
	}
	if got, err := os.ReadFile(actions); err != nil || string(got) != "version\nversion\nclose\nkill\n" {
		t.Fatalf("unexpected actions on saved session: %q, %v", got, err)
	}
}

// On Linux the resident node may have only a system PATH. A non-executable
// local file and a macOS app bundle must both leave Tern unavailable.
func TestTernDriverRequiresExecutableOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux binary lookup")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	for dir, mode := range map[string]os.FileMode{
		".local/bin":                           0o600,
		"Applications/Tern.app/Contents/MacOS": 0o700,
	} {
		dir = filepath.Join(home, dir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tern"), []byte("#!/bin/sh\necho '{}'\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	drivers, _ := engineport.Get(moduleswitch.Set{})
	if got := drivers.Probe(ctx, host.Tern); got != (proto.Engine{ID: "tern", Name: "Tern"}) {
		t.Fatalf("unavailable Tern: %+v", got)
	}
	h := drivers.Open(host.Tern, nil)
	if _, err := h.(host.Launcher).CreateSpace(ctx, "/work", "app"); !errors.Is(err, host.ErrNotRunning) {
		t.Fatalf("start without Tern: %v", err)
	}
	err := h.SendText(ctx, host.ParsePane("tern:9"), "input")
	if !errors.Is(err, host.ErrNotRunning) || !errors.Is(err, host.ErrNotDelivered) {
		t.Fatalf("input without Tern: %v", err)
	}
}
