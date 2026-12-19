package main

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/mdns"
)

// A hub's name is whatever any host on the LAN advertises over mDNS: discover prints it with every control character
// made visible, one line per hub, so a spoofed advert cannot run terminal sequences or fake the installer's question
// printed under it. --json is for scripts and keeps the name as it was heard: encoding/json escapes C0 control
// characters (ESC included) but writes DEL and C1 characters raw, so that output is not terminal-safe.
func TestDiscoverPrintsAdvertisedNamesInert(t *testing.T) {
	f := newFakeEnv(t)
	old := browseHubs
	defer func() { browseHubs = old }()
	hostile := "Home\x1b]52;c;aGk=\x07\x1b[2J\u009b1A\r\n装成 node 服务？[Y/n] \xff"
	hubs := []foundHub{
		{HubID: "h1", Name: hostile, Addresses: []string{"https://192.0.2.5:18662"}},
		{HubID: "h2\x1b]0;pwned\x07\nfake", Addresses: []string{"https://192.0.2.6:18662"}}, // no name: the id is shown
	}
	browseHubs = func(context.Context, time.Duration) ([]foundHub, error) { return hubs, nil }
	if err := discover(f.env, nil); err != nil {
		t.Fatal(err)
	}
	out := f.out.String()
	assertInertLines(t, out, len(hubs))
	for _, want := range []string{"hub「Home<ESC>]52;c;aGk=<U+0007><ESC>[2J<U+009B>1A<U+000D><U+000A>装成 node 服务？[Y/n] \uFFFD」 · https://192.0.2.5:18662\n",
		"hub「h2<ESC>]0;pwned<U+0007><U+000A>fake」 · https://192.0.2.6:18662\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}

	f.out.Reset()
	if err := discover(f.env, []string{"--json"}); err != nil {
		t.Fatal(err)
	}
	var got []foundHub
	if err := json.Unmarshal(f.out.Bytes(), &got); err != nil || len(got) != 2 || got[0].Name != strings.ToValidUTF8(hostile, "\uFFFD") {
		t.Fatalf("%v %+v", err, got)
	}
	// As docs/operations/link.md says: ESC comes out escaped, C1 raw.
	if js := f.out.String(); strings.ContainsRune(js, '\x1b') || !strings.Contains(js, `\u001b`) || !strings.ContainsRune(js, '\u009b') {
		t.Errorf("--json no longer escapes ESC and keeps C1 raw; update link.md: %q", js)
	}
}

// assertInertLines: out is valid UTF-8 and holds exactly lines lines, with no control character but the newline ending
// each.
func assertInertLines(t *testing.T, out string, lines int) {
	t.Helper()
	if !utf8.ValidString(out) {
		t.Errorf("output is not UTF-8: %q", out)
	}
	if strings.ContainsFunc(out, func(r rune) bool { return r != '\n' && unicode.Is(unicode.Cc, r) }) {
		t.Errorf("raw control characters in %q", out)
	}
	if n := strings.Count(out, "\n"); n != lines || !strings.HasSuffix(out, "\n") {
		t.Errorf("%d lines, want %d: %q", n, lines, out)
	}
}

func TestDiscoverRejectsInvalidWait(t *testing.T) {
	f := newFakeEnv(t)
	old := browseHubs
	defer func() { browseHubs = old }()
	browseHubs = func(_ context.Context, d time.Duration) ([]foundHub, error) {
		t.Errorf("browseHubs called with invalid wait %v", d)
		return nil, nil
	}
	for _, bad := range []string{"NaN", "nan", "-NaN", "+Inf", "-Inf", "0", "-1", "61", "abc"} {
		err := discover(f.env, []string{"--wait", bad})
		want := explainLanguage(i18n.En, link.NewTextError("link-cli.discover_wait_invalid", nil, i18n.Args{"value": strconv.Quote(bad)}))
		if err == nil || explainLanguage(i18n.En, err) != want {
			t.Errorf("discover(--wait %q) = %v, want %q", bad, err, want)
		}
	}
}

func TestBrowseCompatibleHubsValidatesPortAndDeduplicatesAddresses(t *testing.T) {
	old := runMDNS
	t.Cleanup(func() { runMDNS = old })
	runMDNS = func(ctx context.Context, o mdns.Options) error {
		if o.Browse != hubService {
			return nil
		}
		o.Found(mdns.Entry{
			Port: 18662,
			TTL:  time.Minute,
			TXT:  map[string]string{"hub_id": "h-valid", "name": "Office", "tls": "70000"},
			Addrs: []netip.Addr{
				{},
				netip.MustParseAddr("192.0.2.5"),
				netip.MustParseAddr("::ffff:192.0.2.5"),
				netip.MustParseAddr("192.0.2.5"),
			},
		})
		o.Found(mdns.Entry{
			Port:  0,
			TTL:   time.Minute,
			TXT:   map[string]string{"hub_id": "h-zero-port", "name": "ZeroPort"},
			Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.9")},
		})
		o.Found(mdns.Entry{
			Port:  70000,
			TTL:   time.Minute,
			TXT:   map[string]string{"hub_id": "h-overflow-port", "name": "Overflow"},
			Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.10")},
		})
		o.Found(mdns.Entry{
			Port:  18662,
			TTL:   time.Minute,
			TXT:   map[string]string{"hub_id": "h-stale-bad-update", "name": "Stale"},
			Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.11")},
		})
		o.Found(mdns.Entry{
			Port:  0,
			TTL:   time.Minute,
			TXT:   map[string]string{"hub_id": "h-stale-bad-update", "name": "Stale"},
			Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.11")},
		})
		o.Found(mdns.Entry{
			Port:  18662,
			TTL:   time.Minute,
			TXT:   map[string]string{"hub_id": "h-linklocal", "name": "LinkLocal"},
			Addrs: []netip.Addr{netip.MustParseAddr("fe80::1%en0")},
		})
		return nil
	}
	hubs, err := browseCompatibleHubs(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(hubs) != 2 {
		t.Fatalf("got %d hubs (%+v), want 2", len(hubs), hubs)
	}
	// Sorted by Name: "LinkLocal" then "Office".
	if hubs[0].HubID != "h-linklocal" || hubs[0].Addresses == nil || len(hubs[0].Addresses) != 0 {
		t.Fatalf("link-local hub = %+v, want non-nil empty addresses", hubs[0])
	}
	if hubs[1].HubID != "h-valid" || !slices.Equal(hubs[1].Addresses, []string{"https://192.0.2.5:18662"}) {
		t.Fatalf("valid hub = %+v, want [https://192.0.2.5:18662]", hubs[1])
	}
	raw, err := json.Marshal(hubs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"addresses":null`) {
		t.Fatalf("expected non-null JSON addresses array, got %s", raw)
	}
}

func TestBrowseCompatibleHubsDropsZonelessIPv6LinkLocal(t *testing.T) {
	old := runMDNS
	t.Cleanup(func() { runMDNS = old })
	runMDNS = func(ctx context.Context, o mdns.Options) error {
		if o.Browse != hubService {
			return nil
		}
		o.Found(mdns.Entry{
			Port: 18662,
			TTL:  time.Minute,
			TXT:  map[string]string{"hub_id": "h-mixed", "name": "Mixed"},
			Addrs: []netip.Addr{
				netip.MustParseAddr("fe80::1"),
				netip.MustParseAddr("fe80::2%en0"),
				netip.MustParseAddr("fd00::5"),
				netip.MustParseAddr("198.51.100.7"),
			},
		})
		o.Found(mdns.Entry{
			Port: 18662,
			TTL:  time.Minute,
			TXT:  map[string]string{"hub_id": "h-only-ll", "name": "OnlyLL"},
			Addrs: []netip.Addr{
				netip.MustParseAddr("fe80::abcd"),
			},
		})
		return nil
	}
	hubs, err := browseCompatibleHubs(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(hubs) != 2 {
		t.Fatalf("got %d hubs (%+v), want 2", len(hubs), hubs)
	}
	wantMixed := []string{"https://[fd00::5]:18662", "https://198.51.100.7:18662"}
	if hubs[0].HubID != "h-mixed" || !slices.Equal(hubs[0].Addresses, wantMixed) {
		t.Fatalf("mixed hub = %+v, want addresses %v", hubs[0], wantMixed)
	}
	if hubs[1].HubID != "h-only-ll" || len(hubs[1].Addresses) != 0 {
		t.Fatalf("only-link-local hub = %+v, want empty addresses", hubs[1])
	}
}
