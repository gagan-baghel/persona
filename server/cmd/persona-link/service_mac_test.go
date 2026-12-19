package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/link"
)

func TestMacLinkPlist(t *testing.T) {
	// PERSONA_HOME is the log's directory. linkPlist takes it with filepath, as the macOS install builds every path for
	// the host it runs on (a Mac), so the log path is spelled for this host and the test runs on Windows too (#32585).
	home := filepath.FromSlash("/Users/me/Library/Application Support/Persona")
	plist := linkPlist(`/Applications/Persona Link.app/Contents/Helpers/persona-link`, filepath.Join(home, "link.log"))
	for _, want := range []string{
		`<key>Label</key><string>com.persona.link</string>`,
		`<string>/Applications/Persona Link.app/Contents/Helpers/persona-link</string><string>run</string><string>--log</string>`,
		`<key>PERSONA_HOME</key><string>` + home + `</string>`,
		`<key>RunAtLoad</key><true/>`, `<key>KeepAlive</key><true/>`,
		`<key>StandardOutPath</key><string>/dev/null</string>`,
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %s:\n%s", want, plist)
		}
	}
}

func TestInstallOnMacUsesAnIndependentLaunchdService(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	f.pairHere(t)
	f.onCommand = func(call string) (string, error) {
		if strings.HasPrefix(call, "launchctl bootstrap") {
			f.saveStatus(t, link.Status{State: "connected", Kind: "lan", Address: "https://192.0.2.10:18662", Node: "online", HubName: "Studio"}, 42)
		}
		return "", nil
	}
	if err := install(f.env, []string{"--no-node"}); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if !fileExists(f.binPath()) || !fileExists(f.linkPlistPath()) {
		t.Fatal("the fixed desktop executable or its launchd agent is missing")
	}
	b, err := os.ReadFile(f.linkPlistPath())
	if err != nil || !strings.Contains(string(b), f.binPath()) || strings.Contains(string(b), "--parent") {
		t.Fatalf("agent %s (%v)", b, err)
	}
	for _, call := range []string{"launchctl bootout gui/1000/com.persona.link", "launchctl bootstrap gui/1000 " + f.linkPlistPath()} {
		if !strings.Contains(strings.Join(f.calls, "\n"), call) {
			t.Errorf("did not run %q: %q", call, f.calls)
		}
	}
	r := gather(f.env)
	if r.Service == nil || r.Service.Manager != "launchd" || !r.Service.Installed || r.Service.Active != "loaded" {
		t.Fatalf("service %+v", r.Service)
	}
	if out := r.text(f.now(), "me"); !strings.Contains(out, "后台服务：launchd 用户代理 com.persona.link · loaded") {
		t.Fatalf("status:\n%s", out)
	}
	f.calls = nil
	if err := uninstall(f.env, nil); err != nil {
		t.Fatal(err)
	}
	if fileExists(f.linkPlistPath()) || !fileExists(f.configPath()) || !fileExists(f.binPath()) {
		t.Fatal("uninstall must keep pairing and the program unless --purge is explicit")
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "launchctl bootout gui/1000/com.persona.link") {
		t.Fatalf("calls %q", f.calls)
	}
}

func TestInstallOnMacRetriesTransientBootstrap(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	f.pairHere(t)
	if err := os.MkdirAll(filepath.Dir(f.linkPlistPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.linkPlistPath(), []byte("old agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := f.now()
	bootouts, bootstraps := 0, 0
	f.onCommand = func(call string) (string, error) {
		switch {
		case strings.HasPrefix(call, "launchctl bootout"):
			bootouts++
		case strings.HasPrefix(call, "launchctl bootstrap"):
			bootstraps++
			if bootstraps == 1 {
				return "Bootstrap failed: 5: Input/output error", errors.New("exit status 5")
			}
			f.saveStatus(t, link.Status{State: "connected", Kind: "lan", Address: "https://192.0.2.10:18662", Node: "online"}, 42)
		}
		return "", nil
	}
	if err := installMac(f.env, false, "", false, nil); err != nil {
		t.Fatalf("reinstall after a transient bootstrap failure: %v\n%s", err, f.out)
	}
	if bootstraps != 2 || bootouts != 1 {
		t.Fatalf("bootstraps = %d, bootouts = %d; want 2 and 1", bootstraps, bootouts)
	}
	if elapsed := f.now().Sub(started); elapsed != time.Second {
		t.Fatalf("fake clock advanced %s, want the one-second retry delay", elapsed)
	}
}

func TestInstallOnMacStopsAfterFiveBootstrapFailures(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	f.pairHere(t)
	if err := os.MkdirAll(filepath.Dir(f.linkPlistPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.linkPlistPath(), []byte("old agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	bootouts, bootstraps := 0, 0
	f.onCommand = func(call string) (string, error) {
		switch {
		case strings.HasPrefix(call, "launchctl bootout"):
			bootouts++
		case strings.HasPrefix(call, "launchctl bootstrap"):
			bootstraps++
			return "Bootstrap failed: 5: Input/output error", errors.New("exit status 5")
		}
		return "", nil
	}
	err := installMac(f.env, false, "", false, nil)
	const want = "launchctl bootstrap 失败：Bootstrap failed: 5: Input/output error"
	if err == nil || err.Error() != want {
		t.Fatalf("persistent bootstrap error = %v, want %q", err, want)
	}
	if bootstraps != 5 || bootouts != 1 {
		t.Fatalf("bootstraps = %d, bootouts = %d; want 5 and 1", bootstraps, bootouts)
	}
}

func TestInstallOnMacDoesNotFightAnUnmanagedConnector(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	release, err := link.LockRun(f.configPath())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := install(f.env, []string{"--no-node"}); err == nil || !strings.Contains(err.Error(), "another persona-link is running") {
		t.Fatalf("unmanaged running connector: %v", err)
	}
	if fileExists(f.linkPlistPath()) || len(f.calls) != 0 {
		t.Fatal("the existing connector was replaced")
	}
}

func TestMacServiceStatusIsReadOnly(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	if s := gather(f.env).Service; s == nil || s.Installed || s.Active != "" {
		t.Fatalf("before install: %+v", s)
	}
	if len(f.calls) != 0 {
		t.Fatalf("status launched a service: %q", f.calls)
	}
	if err := os.MkdirAll(filepath.Dir(f.linkPlistPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.linkPlistPath(), []byte("agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.onCommand = func(string) (string, error) { return "", errors.New("not loaded") }
	s := gather(f.env)
	if !s.Service.Installed || s.Service.Active != "" || !strings.Contains(s.text(f.now(), "me"), "已装但未加载") {
		t.Fatalf("loaded status: %+v\n%s", s.Service, s.text(f.now(), "me"))
	}
	var raw map[string]any
	var out strings.Builder
	f.stdout = &out
	_ = status(f.env, []string{"--json"})
	if err := json.Unmarshal([]byte(out.String()), &raw); err != nil {
		t.Fatal(err)
	}
	if _, present := raw["tray"]; present {
		t.Fatal("the retired Windows tray is not a status field")
	}
}

func TestSMAppServiceLoadedParsesLaunchctlPrint(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "darwin"
	f.smAppService = nil
	f.onCommand = func(call string) (string, error) {
		if call == "launchctl print gui/1000/"+smAppServiceLinkLabel {
			return "gui/1000/" + smAppServiceLinkLabel + " = {\n\tstate = running\n}", nil
		}
		return "Could not find service", errors.New("exit status 113")
	}
	if !f.smAppServiceLoaded(smAppServiceLinkLabel) {
		t.Fatal("expected loaded SMAppService connector when launchctl print succeeds")
	}
	if f.smAppServiceLoaded(smAppServiceNodeLabel) {
		t.Fatal("expected unloaded SMAppService node on exit status 113")
	}
	f.onCommand = func(string) (string, error) { return "", nil }
	if f.smAppServiceLoaded(smAppServiceLinkLabel) {
		t.Fatal("empty launchctl output without service block must not report loaded")
	}
}

func TestInstallSkipsLegacyPlistAndUsesThinSymlinksWhenSMAppServiceActive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlinks into .app bundles require Unix semantics")
	}
	f := newFakeEnv(t)
	f.goos = "darwin"
	bundleHelpers := filepath.Join(t.TempDir(), "Persona Link.app", "Contents", "Helpers")
	if err := os.MkdirAll(bundleHelpers, 0o755); err != nil {
		t.Fatal(err)
	}
	bundledLink := filepath.Join(bundleHelpers, "persona-link")
	bundledNode := filepath.Join(bundleHelpers, "persona-node")
	if err := os.WriteFile(bundledLink, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundledNode, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.exe = func() (string, error) { return bundledLink, nil }
	f.smAppService = nil
	f.onCommand = func(call string) (string, error) {
		if call == bundledNode+" node-update-check" {
			return `{"program":"persona-node"}`, nil
		}
		if call == "launchctl print gui/1000/"+smAppServiceLinkLabel ||
			call == "launchctl print gui/1000/"+smAppServiceNodeLabel {
			return call[len("launchctl print "):] + " = {\n\tstate = running\n}", nil
		}
		return "", errors.New("not found")
	}

	if err := installMac(f.env, true, bundledNode, true, nil); err != nil {
		t.Fatalf("installMac: %v\n%s", err, f.out)
	}
	if fileExists(f.linkPlistPath()) || fileExists(filepath.Join(f.home, "Library", "LaunchAgents", nodeLabel+".plist")) {
		t.Fatal("legacy launchd plists must not be created when SMAppService agents are active")
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "launchctl bootout") || strings.HasPrefix(call, "launchctl bootstrap") {
			t.Fatalf("unexpected launchctl mutation while SMAppService active: %q", f.calls)
		}
	}

	wantLink := bundledLink
	if resolved, rerr := filepath.EvalSymlinks(bundledLink); rerr == nil {
		wantLink = resolved
	}
	linkTarget, err := os.Readlink(f.binPath())
	if err != nil || linkTarget != wantLink {
		t.Fatalf("bin persona-link symlink = (%q, %v), want %q", linkTarget, err, wantLink)
	}
	nodeTarget, err := os.Readlink(f.personaNodeBin())
	if err != nil || nodeTarget != bundledNode {
		t.Fatalf("bin persona-node symlink = (%q, %v), want %q", nodeTarget, err, bundledNode)
	}

	svc := f.macServiceState()
	if svc == nil || !svc.Installed || svc.Unit != smAppServiceLinkLabel || svc.Active != "loaded" {
		t.Fatalf("macServiceState = %+v", svc)
	}
	nst := nodeStatus(f.env)
	if !nst.Installed || nst.File != smAppServiceNodeLabel || nst.Running != "loaded" || !nst.HasBin {
		t.Fatalf("nodeStatus = %+v", nst)
	}

	f.out.Reset()
	if err := uninstallMac(f.env); err != nil {
		t.Fatalf("uninstallMac: %v", err)
	}
	if !strings.Contains(f.out.String(), smAppServiceLinkLabel) {
		t.Fatalf("expected SMAppService uninstall hint, got %q", f.out.String())
	}
	f.out.Reset()
	if err := nodeCmd(f.env, []string{"uninstall"}); err != nil {
		t.Fatalf("node uninstall: %v", err)
	}
	if !strings.Contains(f.out.String(), smAppServiceNodeLabel) {
		t.Fatalf("expected SMAppService node uninstall hint, got %q", f.out.String())
	}
}

func TestInstallOnMacAcceptsStatusWrittenDuringBootstrapAndPrintsSMAppServiceInvite(t *testing.T) {
	t.Run("status_written_before_bootstrap_returns", func(t *testing.T) {
		f := newFakeEnv(t)
		f.goos = "darwin"
		f.pairHere(t)
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "launchctl bootstrap") {
				f.saveStatus(t, link.Status{State: "connected", Kind: "lan", Address: "https://192.0.2.10:18662", Node: "online", HubName: "Studio"}, 42)
				f.sleep(100 * time.Millisecond)
			}
			return "", nil
		}
		if err := install(f.env, []string{"--no-node"}); err != nil {
			t.Fatalf("installMac missed status written before launchctl bootstrap returned: %v\n%s", err, f.out)
		}
	})

	t.Run("smappservice_prints_passive_invite", func(t *testing.T) {
		f := newFakeEnv(t)
		f.goos = "darwin"
		f.smAppService = func(label string) bool { return label == smAppServiceLinkLabel }
		if err := install(f.env, []string{"--no-node", "--listen", "--addr", "workstation.example.com"}); err != nil {
			t.Fatalf("install --listen under SMAppService: %v\n%s", err, f.out)
		}
		if !strings.Contains(f.out.String(), "persona://connector?addr=workstation.example.com%3A18663&fp=") {
			t.Fatalf("expected passive pairing invite in output, got:\n%s", f.out)
		}
	})
}

func TestInstallOnMacRollsBackPlistOnBootstrapFailure(t *testing.T) {
	t.Run("fresh_install_removes_plist", func(t *testing.T) {
		f := newFakeEnv(t)
		f.goos = "darwin"
		f.pairHere(t)
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "launchctl bootstrap") {
				return "Bootstrap failed: 5: Input/output error", errors.New("exit status 5")
			}
			return "", nil
		}
		if err := installMac(f.env, false, "", false, nil); err == nil {
			t.Fatal("expected installMac to fail when launchctl bootstrap fails")
		}
		if fileExists(f.linkPlistPath()) {
			t.Fatalf("failed fresh install left plist on disk: %s", f.linkPlistPath())
		}
		if svc := gather(f.env).Service; svc == nil || svc.Installed {
			t.Fatalf("service after failed fresh install = %+v, want Installed=false", svc)
		}
		release, err := link.LockRun(f.configPath())
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err := installMac(f.env, false, "", false, nil); err == nil || !strings.Contains(err.Error(), "another persona-link is running") {
			t.Fatalf("unmanaged connector guard bypassed after failed fresh install: %v", err)
		}
	})

	t.Run("reinstall_restores_previous_plist", func(t *testing.T) {
		f := newFakeEnv(t)
		f.goos = "darwin"
		f.pairHere(t)
		const oldPlist = "previous launchd plist"
		if err := os.MkdirAll(filepath.Dir(f.linkPlistPath()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.linkPlistPath(), []byte(oldPlist), 0o644); err != nil {
			t.Fatal(err)
		}
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "launchctl bootstrap") {
				return "Bootstrap failed: 5: Input/output error", errors.New("exit status 5")
			}
			return "", nil
		}
		if err := installMac(f.env, false, "", false, nil); err == nil {
			t.Fatal("expected installMac reinstall to fail when launchctl bootstrap fails")
		}
		got, err := os.ReadFile(f.linkPlistPath())
		if err != nil {
			t.Fatalf("previous plist missing after failed reinstall: %v", err)
		}
		if string(got) != oldPlist {
			t.Fatalf("plist after failed reinstall = %q, want %q", string(got), oldPlist)
		}
	})
}
