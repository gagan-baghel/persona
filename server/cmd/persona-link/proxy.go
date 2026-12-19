package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
)

// proxyInvalid is status --json's proxy for a link.json setting that cannot be used.
const proxyInvalid = "invalid"

// proxyFlag is --proxy <url> and --proxy-always / --no-proxy-always on pair and install: saved as persona-link proxy
// saves them, before pairing, so the pairing goes through the proxy too.
type proxyFlag struct {
	value             string
	set               bool
	always, alwaysSet bool
	first, firstSet   bool
}

func (f *proxyFlag) consume(args []string, i int) (next int, ok bool, err error) {
	switch args[i] {
	case "--proxy-first", "--no-proxy-first":
		if f.firstSet {
			return i, true, errUsage
		}
		f.first, f.firstSet = args[i] == "--proxy-first", true
		return i, true, nil
	case "--proxy-always", "--no-proxy-always":
		if f.alwaysSet {
			return i, true, errUsage
		}
		f.always, f.alwaysSet = args[i] == "--proxy-always", true
		return i, true, nil
	}
	v, next, ok, err := flagValue(args, i, "--proxy")
	if ok && err == nil {
		if f.set {
			return next, true, errUsage
		}
		f.value, f.set = v, true
	}
	return next, ok, err
}

// any: a proxy flag is there.
func (f proxyFlag) any() bool { return f.set || f.alwaysSet || f.firstSet }

// noProxyURL: v, given to --proxy, is no proxy URL: off, empty (the environment's again) or a flag such as --env.
func noProxyURL(v string) bool {
	v = strings.TrimSpace(v)
	return v == "" || v == link.ProxyOff || strings.HasPrefix(v, "-")
}

func (f proxyFlag) validate(saved *link.Config, ssh *link.SSH) error {
	raw := saved.Proxy
	if f.set {
		raw = strings.TrimSpace(f.value)
	}
	hasURL := raw != "" && raw != link.ProxyOff
	if f.first || f.always {
		if !hasURL {
			if f.first {
				return link.ErrProxyFirstNeedsURL
			}
			return link.ErrProxyAlwaysNeedsURL
		}
		if _, err := link.ParseProxy(raw); err != nil {
			return err
		}
	}
	effectiveSSH := ssh
	if effectiveSSH == nil {
		effectiveSSH = saved.SSH
	}
	if effectiveSSH == nil || !effectiveSSH.Always {
		return nil
	}
	clearsURL := f.set && !hasURL
	switch {
	case f.first:
		return link.ErrProxyFirstSSHAlways
	case f.always && ssh != nil:
		return link.NewTextError("link-cli.proxy_always_ssh_default", nil)
	case f.always:
		return link.ErrProxyAlwaysSSHAlways
	case ssh != nil && !clearsURL && saved.ProxyFirst && !f.firstSet:
		return link.ErrProxyFirstSSHAlways
	case ssh != nil && !clearsURL && saved.ProxyAlways && !f.alwaysSet:
		return link.ErrSSHAlwaysProxyAlways
	}
	return nil
}

// save saves the flags as persona-link proxy saves them; on pair and install, through routeFlags.saveProxy.
func (f proxyFlag) save(e *env) error {
	if f.set {
		if err := link.SetProxy(e.configPath(), f.value); err != nil {
			return err
		}
	}
	if f.alwaysSet {
		if err := link.SetProxyAlways(e.configPath(), f.always); err != nil {
			return err
		}
	}
	if f.firstSet {
		return link.SetProxyFirst(e.configPath(), f.first)
	}
	return nil
}

// proxyCmd is `persona-link proxy [<url> | --off | --env] [--always | --no-always]`: show or set active mode's
// outbound proxy in link.json, and whether the link always uses it (docs/operations/link.md "Outbound proxy").
// Nothing it prints carries the proxy's user name or password.
func proxyCmd(e *env, args []string) error {
	var flags routeFlags
	proxy := &flags.proxy
	for _, a := range args {
		switch {
		case (a == "--first" || a == "--no-first") && !proxy.firstSet:
			proxy.first, proxy.firstSet = a == "--first", true
		case (a == "--always" || a == "--no-always") && !proxy.alwaysSet:
			proxy.always, proxy.alwaysSet = a == "--always", true
		case proxy.set:
			return errUsage
		case a == "--off":
			proxy.value, proxy.set = link.ProxyOff, true
		case a == "--env":
			proxy.value, proxy.set = "", true
		case strings.HasPrefix(a, "-"):
			return errUsage
		default:
			proxy.value, proxy.set = a, true
		}
	}
	if err := flags.check(); err != nil {
		return err
	}
	if err := flags.saveProxy(e, nil); err != nil {
		return err
	}
	c, err := link.Read(e.configPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	setting, key := "", "link-cli.proxy_current"
	if c != nil {
		setting = c.Proxy
		if c.ProxyAlways {
			key = "link-cli.proxy_current_always"
		} else if c.ProxyFirst {
			key = "link-cli.proxy_current_first"
		}
	}
	fmt.Fprintln(e.stdout, terminalText(key, i18n.Args{"proxy": proxySettingText(setting)}))
	return nil
}

// proxySettingText is link.json's proxy setting for a person: the URL without its credentials, off, or not set.
func proxySettingText(raw string) string {
	switch raw {
	case "":
		return terminalText("link-cli.proxy_unset")
	case link.ProxyOff:
		return terminalText("link-cli.proxy_off")
	}
	if shown := link.RedactedProxy(raw); shown != "" {
		return shown
	}
	return terminalText("link-errors.proxy_invalid") // a hand-edited value: nothing of it is shown
}
