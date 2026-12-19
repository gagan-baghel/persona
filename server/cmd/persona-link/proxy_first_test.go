package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/link"
)

func TestProxyFirstCommandAndStatus(t *testing.T) {
	f := newFakeEnv(t)
	t.Setenv("PERSONA_LANG", "en")
	t.Setenv("HTTPS_PROXY", "http://env.example:8080")
	if err := proxyCmd(f.env, []string{"--first"}); !errors.Is(err, link.ErrProxyFirstNeedsURL) {
		t.Fatalf("first without saved URL: %v", err)
	}
	if _, err := os.Stat(f.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal created config: %v", err)
	}
	f.pairHere(t)
	run := func(args ...string) string {
		t.Helper()
		f.out.Reset()
		if err := proxyCmd(f.env, args); err != nil {
			t.Fatal(err)
		}
		noSecret(t, "proxy", f.out.String())
		return f.out.String()
	}
	run(proxyWithSecret, "--always")
	if got := run("--first"); !strings.Contains(got, "try the proxy first") {
		t.Fatal(got)
	}
	f.out.Reset()
	_ = status(f.env, nil)
	text := f.out.String()
	noSecret(t, "status", text)
	proxy := strings.Index(text, "http://proxy.example:8080")
	direct := strings.Index(text, "https://192.0.2.10")
	if proxy < 0 || direct < proxy || !strings.Contains(text, "try the proxy first") || strings.Contains(text, "proxy-only") {
		t.Fatal(text)
	}
	checkStatus := func(first bool) {
		t.Helper()
		f.out.Reset()
		_ = status(f.env, []string{"--json"})
		noSecret(t, "status --json", f.out.String())
		var fields map[string]any
		if err := json.Unmarshal(f.out.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		if value, exists := fields["proxy_first"]; exists != first || (first && value != true) {
			t.Fatalf("proxy_first: %v", fields)
		}
	}
	checkStatus(true)
	if c := readConfig(t, f); !c.ProxyFirst || c.ProxyAlways {
		t.Fatal("first did not replace always")
	}
	if err := sshCmd(f.env, []string{"user@example.com", "--always"}); !errors.Is(err, link.ErrProxyFirstSSHAlways) {
		t.Fatalf("ssh --always with proxy-first: %v", err)
	}
	if c := readConfig(t, f); c.SSH != nil || !c.ProxyFirst {
		t.Fatal("SSH conflict changed the saved routes")
	}
	for _, args := range [][]string{{"--first", "--always"}, {"--first", "--no-always"}, {"--no-first", "--always"}, {"--no-first", "--no-always"}, {"--first", "--first"}, {"--first", "--no-first"}, {"--off", "--first"}, {"--first", "--env"}} {
		if err := proxyCmd(f.env, args); !errors.Is(err, errUsage) {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, off := range []string{"--no-first", "--always", "--off", "--env"} {
		run(proxyWithSecret, "--first")
		run(off)
		checkStatus(false)
		if got := readConfig(t, f).ProxyAlways; got != (off == "--always") {
			t.Fatalf("%s: proxy_always = %v", off, got)
		}
	}
	if _, err := link.SetSSH(f.configPath(), &link.SSH{Server: "user@example.com", Target: "127.0.0.1:18663", Always: true}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(f.configPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := proxyCmd(f.env, []string{proxyWithSecret, "--first"}); !errors.Is(err, link.ErrProxyFirstSSHAlways) {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(f.configPath()); err != nil || !bytes.Equal(before, after) {
		t.Fatal("proxy command changed config on SSH conflict", err)
	}
}

func TestProxyFirstPairInstallAndHelp(t *testing.T) {
	for _, command := range []string{"pair", "install"} {
		t.Run(command, func(t *testing.T) {
			f := newFakeEnv(t)
			f.pairHere(t)
			if _, err := link.SetSSH(f.configPath(), &link.SSH{Server: "user@example.com", Target: "127.0.0.1:18663", Always: true}); err != nil {
				t.Fatal(err)
			}
			for _, on := range []bool{true, false} {
				flag := "--no-proxy-first"
				sshFlag := "--ssh-always"
				if on {
					flag = "--proxy-first"
					sshFlag = "--no-ssh-always"
				}
				args := []string{"--proxy", proxyWithSecret, flag, "--ssh", "user@example.com", sshFlag}
				var err error
				if command == "pair" {
					err = pairCmd(f.env, append(args, "persona://link?token=jp_x"))
				} else {
					err = install(f.env, append(args, "--no-node"))
				}
				c := readConfig(t, f)
				if c.Proxy != proxyWithSecret || c.ProxyFirst != on {
					t.Fatalf("%s %s did not save the requested policy: %v", command, flag, err)
				}
				if c.SSH == nil || (on && c.SSH.Always) || (command == "install" && !on && !c.SSH.Always) {
					t.Fatalf("%s %s: SSH = %+v, error = %v", command, flag, c.SSH, err)
				}
				run := pairCmd
				if command == "install" {
					run = install
				}
				if err := run(f.env, []string{"--listen", flag}); err == nil || !strings.Contains(err.Error(), "--proxy-first") {
					t.Fatalf("%s --listen %s: %v", command, flag, err)
				}
			}
		})
	}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Setenv("PERSONA_LANG", lang)
		for _, sub := range []string{"pair", "install", "proxy"} {
			flag := "--no-proxy-first"
			if sub == "proxy" {
				flag = "--no-first"
			}
			if !strings.Contains(subcommandHelp(sub), flag) {
				t.Errorf("%s %s help missing %s", lang, sub, flag)
			}
		}
	}
}
