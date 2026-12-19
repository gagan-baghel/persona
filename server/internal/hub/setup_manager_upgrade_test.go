package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/update"
)

func fakeHubWithManagerVersion(t *testing.T, token *string, getInfo func() managerInfo) int {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer "+*token }
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, map[string]any{"ok": true}) })
	mux.HandleFunc("GET /api/v1/endpoints", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"endpoints": []any{}})
	})
	mux.HandleFunc("POST /api/v1/auth/pair-codes", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"token": "jp_test", "url": "http://hub.example.com:1", "expires_at": time.Now().Add(10 * time.Minute)})
	})
	mux.HandleFunc("GET /api/v1/managers", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"managers": []managerInfo{getInfo()}})
	})
	mux.HandleFunc("POST /api/v1/admin/setup-code", func(w http.ResponseWriter, r *http.Request) {
		writeErrCode(w, 409, "already_set", errors.New("set"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	return port
}

func setupServiceModeLinux(t *testing.T, getInfo func() managerInfo) (*setupEnv, *fakeCommands, string) {
	t.Helper()
	home := setupTestHome(t)
	token := "t"
	port := fakeHubWithManagerVersion(t, &token, getInfo)
	cmds := &fakeCommands{replies: map[string]fakeReply{
		"loginctl show-user":         {out: "yes\n"},
		"systemctl --user is-active": {},
	}}
	e, _ := testSetupEnv(t, home, setupOptions{listen: ":" + strconv.Itoa(port), tls: ":18662", json: true}, cmds, "systemctl", "loginctl")
	e.managerWait = time.Second
	file := `{"token":"t","listen":":` + strconv.Itoa(port) + `","database_url":"postgres://x","machines":[{"id":"r1","name":"r1","kind":"ssh"}],"assistant":{"mode":"service"}}`
	if err := os.WriteFile(filepath.Join(e.root, "hub.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := filepath.Join(e.root, "bin", "persona-manager")
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	unitDir := e.unitDir()
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := "[Service]\nExecStart=\"" + pm + "\" assistant\n"
	if err := os.WriteFile(filepath.Join(unitDir, managerconf.BuiltinService+".service"), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	return e, cmds, pm
}

// When `manager install --builtin` restarts the built-in manager service for a new version, `hub setup`
// reports it in every language, does not restart it a second time, and waits until the new version connects.
func TestSetupReportsBuiltinManagerRestartedByInstall(t *testing.T) {
	for _, tc := range []struct {
		lang i18n.Lang
		want string
	}{
		{i18n.En, "the built-in manager has a new version, so it was restarted"},
		{i18n.ZhHans, "内置管理者换了新版本，重启了它"},
		{i18n.Ja, "内蔵マネージャーが新しいバージョンになったため、再起動しました"},
	} {
		t.Run(string(tc.lang), func(t *testing.T) {
			var mu sync.Mutex
			polls := 0
			e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
				mu.Lock()
				defer mu.Unlock()
				polls++
				ver := "v1"
				if polls >= 2 {
					ver = "v2"
				}
				return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service", Version: ver}
			})
			e.l = tc.lang
			installPrefix := filepath.Join(e.root, "bin", "personad") + " manager install --builtin"
			cmds.replies[installPrefix] = fakeReply{
				out: "Binding: kept.\nService: systemd user unit persona-manager-assistant.service, " + managerconf.BuiltinRestartedNewVersion + ".\n",
			}
			cmds.replies[pm+" version -v"] = fakeReply{out: "v2\nchannel release, build 2\n"}

			out := e.out.(interface{ String() string })
			if err := e.setup(context.Background()); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
				t.Fatalf("hub setup restarted manager a second time: %v", cmds.calls)
			}
			s := setupSteps(t, out.String())["manager"]
			if !s.OK || !strings.Contains(s.Detail, tc.want) {
				t.Fatalf("manager step = %+v, want %q", s, tc.want)
			}
			mu.Lock()
			gotPolls := polls
			mu.Unlock()
			if gotPolls < 2 {
				t.Fatalf("polls = %d, expected wait until manager reported v2", gotPolls)
			}
		})
	}
}

// Fallback in `hub setup` when `manager install --builtin` did not restart the active service itself:
// deleted running exe, stale inode, version mismatch, and hash change each trigger a restart and report it,
// while a confirmed current executable does not spuriously restart.
func TestSetupRestartsStaleBuiltinManagerLinux(t *testing.T) {
	t.Run("deleted running exe", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		sum, _ := update.FileSHA256(pm)
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9001\n"}
		e.inspectPID = func(pid int) (string, bool, os.FileInfo, bool) {
			if pid != 9001 {
				return "", false, nil, false
			}
			return pm, true, nil, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("deleted manager exe not restarted: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}
	})

	t.Run("version mismatch", func(t *testing.T) {
		var mu sync.Mutex
		restarted := false
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			mu.Lock()
			defer mu.Unlock()
			ver := "v1"
			if restarted {
				ver = "v2"
			}
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service", Version: ver}
		})
		sum, _ := update.FileSHA256(pm)
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
		cmds.replies[pm+" version -v"] = fakeReply{out: "v2\nchannel release, build 2\n"}
		e.run = func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 3 && args[1] == "restart" && args[2] == managerconf.BuiltinService+".service" {
				mu.Lock()
				restarted = true
				mu.Unlock()
			}
			return cmds.run(ctx, env, name, args...)
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("version mismatch did not restart manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}
	})

	t.Run("binary hash changed then unchanged on rerun", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "old-hash")
		out := e.out.(interface {
			String() string
			Reset()
		})
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("changed hash did not restart manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}

		// Second run: hash now matches, no restart and no "restarted" clause.
		cmds.calls = nil
		out.Reset()
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("rerun: %v\n%s", err, out.String())
		}
		if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
			t.Fatalf("unchanged rerun restarted manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || strings.Contains(s.Detail, "换了新版本") {
			t.Fatalf("unchanged manager step = %+v", s)
		}
		_ = pm
	})

	t.Run("confirmed current exe does not restart", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "stale-stamp")
		curInfo, err := os.Stat(pm)
		if err != nil {
			t.Fatal(err)
		}
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9002\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return pm, false, curInfo, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
			t.Fatalf("current manager exe should not restart: %v", cmds.calls)
		}
	})

	t.Run("restart failure stops setup", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9003\n"}
		cmds.replies["systemctl --user restart "+managerconf.BuiltinService+".service"] = fakeReply{err: true, out: "Failed to restart unit\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return pm, true, nil, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); !errors.Is(err, ErrSetupStopped) {
			t.Fatalf("err = %v, want ErrSetupStopped\n%s", err, out.String())
		}
		if s := setupSteps(t, out.String())["manager"]; s.OK || !strings.Contains(s.Detail, "Failed to restart unit") {
			t.Fatalf("manager step = %+v", s)
		}
	})
}

func TestSetupRestartsStaleBuiltinManagerLaunchd(t *testing.T) {
	home := setupTestHome(t)
	token := "t"
	port := fakeHubWithManagerVersion(t, &token, func() managerInfo {
		return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
	})
	cmds := &fakeCommands{replies: map[string]fakeReply{}}
	e, out := testSetupEnv(t, home, setupOptions{listen: ":" + strconv.Itoa(port), tls: ":18662", json: true}, cmds)
	e.goos, e.uid = "darwin", 501
	e.managerWait = time.Second
	file := `{"token":"t","listen":":` + strconv.Itoa(port) + `","database_url":"postgres://x","machines":[{"id":"r1","name":"r1","kind":"ssh"}],"assistant":{"mode":"service"}}`
	if err := os.WriteFile(filepath.Join(e.root, "hub.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := filepath.Join(e.root, "bin", "persona-manager")
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>` + managerconf.BuiltinLabel + `</string>
  <key>ProgramArguments</key><array><string>` + pm + `</string><string>assistant</string></array>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(agents, managerconf.BuiltinLabel+".plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: launchctl print + lsof sees a stale inode -> kickstarts and reports restart.
	info, err := os.Stat(pm)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := update.FileDevIno(info)
	if !ok {
		t.Skip("no unix dev/ino metadata")
	}
	target := "gui/501/" + managerconf.BuiltinLabel
	sum, _ := update.FileSHA256(pm)
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
	cmds.replies["launchctl print "+target] = fakeReply{
		out: fmt.Sprintf("%s = {\n\tstate = running\n\tprogram = %s\n\tpid = 8123\n}\n", target, pm),
	}
	cmds.replies["/usr/sbin/lsof -a -p 8123 -d txt -F0fiDn"] = fakeReply{
		out: fmt.Sprintf("p8123\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino+1, pm),
	}
	if err := e.setup(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !cmds.called("launchctl kickstart -k " + target) {
		t.Fatalf("stale macOS manager not kickstarted: %v", cmds.calls)
	}
	if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
		t.Fatalf("manager step = %+v", s)
	}

	// Case 2: lsof confirms current inode -> no kickstart even with stale stamp.
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "stale-stamp")
	cmds.replies["/usr/sbin/lsof -a -p 8123 -d txt -F0fiDn"] = fakeReply{
		out: fmt.Sprintf("p8123\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino, pm),
	}
	cmds.calls = nil
	out.Reset()
	if err := e.setup(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if cmds.called("launchctl kickstart -k " + target) {
		t.Fatalf("current macOS manager should not kickstart: %v", cmds.calls)
	}
}

// Split hub binary (`persona-hub`) upgraded without changing `personad` (or running hub exe deleted)
// restarts the hub service on both Linux systemd and macOS launchd.
func TestSetupRestartsSplitHubWhenPersonaHubChanges(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		e, cmds, bin := splitSetup(t, "persona 1.0 abc\n")
		t.Setenv("PERSONA_HUB_SOCKET", "0")
		cmds.replies["systemctl --user is-active"] = fakeReply{}
		cmds.replies["systemctl --user is-active --quiet personad.socket"] = fakeReply{err: true}
		// Initial setup installs persona-hub unit and writes both stamps.
		_ = serviceReport(t, e, &Config{Listen: ":18662"}, bin)

		// Replace only persona-hub on disk: must restart personad.service for new version.
		hubBin := filepath.Join(e.root, "bin", "persona-hub")
		if err := os.WriteFile(hubBin, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmds.calls = nil
		report := serviceReport(t, e, &Config{Listen: ":18662"}, bin)
		if !cmds.called("systemctl --user restart personad") || !strings.Contains(report, "hub 换了新版本，重启了它") {
			t.Fatalf("persona-hub update did not restart hub: calls %v\n%s", cmds.calls, report)
		}

		// Running hub exe deleted while stamps match: must still restart.
		cmds.calls = nil
		cmds.replies["systemctl --user show -p MainPID --value personad"] = fakeReply{out: "6001\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return hubBin, true, nil, true
		}
		report = serviceReport(t, e, &Config{Listen: ":18662"}, bin)
		if !cmds.called("systemctl --user restart personad") || !strings.Contains(report, "hub 换了新版本，重启了它") {
			t.Fatalf("deleted hub exe did not restart hub: calls %v\n%s", cmds.calls, report)
		}
	})

	t.Run("darwin", func(t *testing.T) {
		e, cmds, bin, setup := macSetup(t, "persona 1.0 abc\n")
		_ = setup("")
		delete(cmds.replies, "launchctl print")

		// Replace only persona-hub on disk: must kickstart com.persona.hub.
		hubBin := filepath.Join(e.root, "bin", "persona-hub")
		if err := os.WriteFile(hubBin, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmds.calls = nil
		report := setup("")
		if !cmds.called("launchctl kickstart -k gui/501/"+hubLaunchdLabel) || !strings.Contains(report, "hub 换了新版本") {
			t.Fatalf("mac persona-hub update did not kickstart hub: calls %v\n%s", cmds.calls, report)
		}
		_ = bin
	})
}
