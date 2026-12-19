package hub

import (
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
)

func TestPrivateNetworkHistory(t *testing.T) {
	t.Run("HUB-PRIVATE-NETWORK-ADVERTISE", func(t *testing.T) { // #15747 c4298bf0, #13852 5191d647
		rng := rand.New(rand.NewPCG(0x76716b49ce7d3601, 1))
		type address struct {
			raw    string
			public bool
		}
		corpus := []address{{"hub.example.test", false}, {"https://[fd00::8]:443", false}, {"100.127.255.255", false},
			{"100.128.0.0", true}, {"[::ffff:100.64.0.0]:80", false}, {"https://[2001:db8::1]", true}, {"198.51.100.7", true}}
		for i := range 120 {
			cfg := defaultConfig()
			cfg.Machines, cfg.Public.AdvertiseIPv6 = nil, nil
			cfg.Security.PrivateNetworkOnly = true
			fields := [3]address{}
			for j := range fields {
				fields[j] = corpus[rng.IntN(len(corpus))]
			}
			if i == 0 {
				fields = [3]address{corpus[0], corpus[1], corpus[5]}
			}
			cfg.PublicURL, cfg.Public.Advertise, cfg.Public.LinkAdvertise = fields[0].raw, []string{fields[1].raw}, []string{fields[2].raw}
			err := cfg.checkPrivateNetworkOnly()
			if want := fields[0].public || fields[1].public || fields[2].public; errors.Is(err, errPrivateNetworkConflicts) != want {
				t.Fatalf("fields %+v: %v", fields, err)
			}
			for _, f := range fields {
				if f.public && !strings.Contains(err.Error(), f.raw) {
					t.Fatalf("missing rejected address %q in %v", f.raw, err)
				}
			}
		}
	})
	t.Run("HUB-PRIVATE-NETWORK-BIND-FAMILY", func(t *testing.T) { // #16625 3b076732
		rng := rand.New(rand.NewPCG(0x39451d52f0524071, 1))
		for range 32 {
			last := strconv.Itoa(rng.IntN(255) + 1)
			for _, host := range []string{"0.0.0.0", "127.0.0." + last, "::", "2001:db8::" + last, "", "localhost"} {
				want := "tcp"
				if strings.Contains(host, ".") {
					want = "tcp4"
				}
				if got := tcpNetworkForListenHost(host); got != want {
					t.Fatalf("bind %q selected %s, want %s", host, got, want)
				}
			}
		}
		ln, _, err := listenTCP("0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		host, _, err := net.SplitHostPort(ln.Addr().String())
		if err != nil || netip.MustParseAddr(host) != netip.IPv4Unspecified() {
			t.Fatalf("IPv4 wildcard bound %v", ln.Addr())
		}
	})
}
