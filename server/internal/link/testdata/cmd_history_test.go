// This companion is overlaid into cmd/persona-link to exercise its private command
// entry points and mDNS test seam without changing the command or using the network.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/mdns"
)

func TestLinkCommandHistory(t *testing.T) {
	t.Run("purge interrupted writes", func(t *testing.T) {
		f := newFakeEnv(t)
		f.pairHere(t)
		path := f.configPath()
		var stages []string
		for _, target := range []string{path, link.StatusPath(path), link.RouteHintPath(path)} {
			stages = append(stages, target+".tmp", target+".tmp.link-1234567890")
		}
		other := filepath.Join(filepath.Dir(path), ".other.json-1234567890")
		for _, file := range append(slices.Clone(stages), other) {
			if err := os.WriteFile(file, []byte("test credential"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := uninstall(f.env, []string{"--purge"}); err != nil {
			t.Fatal(err)
		}
		for _, file := range stages {
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("stage %s survived purge: %v", file, err)
			}
		}
		if _, err := os.Stat(other); err != nil {
			t.Fatalf("unrelated file: %v", err)
		}
	})
	// LINK-DISCOVER, #20224/#20639/#19814. Permute advertisements on both
	// service names. Invalid wait arguments must never invoke either browser.
	t.Run("LINK-DISCOVER", func(t *testing.T) {
		r := rand.New(rand.NewPCG(0x49e0f5022f984391, 1))
		f := newFakeEnv(t)
		old := runMDNS
		defer func() { runMDNS = old }()
		for i := range 32 {
			port := 1 + r.IntN(65535)
			lanIP := netip.AddrFrom4([4]byte{192, 168, 1, 4})
			addrs := []netip.Addr{lanIP, netip.AddrFrom16([16]byte{10: 0xff, 11: 0xff, 12: 192, 13: 168, 14: 1, 15: 4}), netip.MustParseAddr("fe80::2"), netip.MustParseAddr("2001:db8::1")}
			r.Shuffle(len(addrs), func(i, j int) { addrs[i], addrs[j] = addrs[j], addrs[i] })
			runMDNS = func(_ context.Context, o mdns.Options) error {
				for range 2 {
					o.Found(mdns.Entry{TXT: map[string]string{"hub_id": "one", "name": "Home"}, Addrs: addrs, TTL: time.Minute, Port: port})
				}
				return nil
			}
			f.out.Reset()
			if err := discover(f.env, []string{"--json"}); err != nil {
				t.Fatal(err)
			}
			var hubs []foundHub
			if err := json.Unmarshal(f.out.Bytes(), &hubs); err != nil {
				t.Fatal(err)
			}
			suffix := ":" + strconv.Itoa(port)
			if len(hubs) != 1 || hubs[0].HubID != "one" || !slices.Equal(hubs[0].Addresses, []string{"https://" + lanIP.String() + suffix, "https://[2001:db8::1]" + suffix}) {
				t.Fatalf("round %d: %+v", i, hubs)
			}
		}
		runMDNS = func(context.Context, mdns.Options) error { t.Error("started browser for invalid wait"); return nil }
		for _, value := range []string{"NaN", "+Inf", "-Inf", "0", strconv.Itoa(61 + r.IntN(1024))} {
			if err := discover(f.env, []string{"--wait", value}); err == nil {
				t.Fatalf("accepted --wait %s", value)
			}
		}
	})
	// LINK-ROUTE-FLAGS, #20320. Reject repetitions and conflicts regardless of order.
	t.Run("LINK-ROUTE-FLAGS", func(t *testing.T) {
		r := rand.New(rand.NewPCG(0x9c57b7db293bf9b7, 1))
		f := newFakeEnv(t)
		f.pairHere(t)
		before, err := os.ReadFile(f.configPath())
		if err != nil {
			t.Fatal(err)
		}
		for i := range 48 {
			flags := []string{"--always", "--no-always"}
			a, b := r.IntN(2), r.IntN(2)
			if i < 4 {
				a, b = i/2, i%2
			}
			args := []string{"user@example.org", flags[a], flags[b]}
			if r.IntN(2) == 0 {
				args[0], args[1] = args[1], args[0]
			}
			if err := sshCmd(f.env, args); !errors.Is(err, errUsage) {
				t.Fatalf("%v: %v", args, err)
			}
			pairFlags := []string{"--ssh-always", "--no-ssh-always"}
			pairArgs := []string{"--ssh", "user@example.org", pairFlags[a], pairFlags[b], "persona://link?token=example"}
			if err := pairCmd(f.env, pairArgs); !errors.Is(err, errUsage) {
				t.Fatalf("pair %v: %v", pairArgs, err)
			}
			after, err := os.ReadFile(f.configPath())
			if err != nil || !slices.Equal(before, after) {
				t.Fatalf("invalid selectors changed config: %v", err)
			}
		}
	})
}
