package netaddr

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
)

// Use independent wire fixtures so the same Linux policy runs on every builder.
func addressMessage(t *testing.T, index int, ip [4]byte) []byte {
	t.Helper()
	b := wire(t, ipv4Wire)
	binary.LittleEndian.PutUint32(b[20:24], uint32(index))
	copy(b[36:40], ip[:]) // IFA_LOCAL after the point-to-point peer address.
	return b
}

func snapshotOf(parts [][]byte, ifaces map[int]localInterface) ([]Addr, error) {
	return readSnapshot(func() ([]byte, error) {
		if len(parts) == 0 {
			return nil, io.ErrUnexpectedEOF
		}
		part := parts[0]
		parts = parts[1:]
		return part, nil
	}, binary.LittleEndian, ifaces)
}

func TestNetaddrHistory(t *testing.T) {
	t.Run("NETADDR-VIRTUAL", func(t *testing.T) { // d1e8009023d8
		rng := rand.New(rand.NewPCG(0x51cd6ec4e76fae7d, 1))
		missing := func(string) (string, error) { return "", os.ErrNotExist }
		for _, name := range []string{"VBoxNet", "utun", "tailscale", "bridge", "eth", "en"} {
			want := name != "eth" && name != "en"
			for range 48 {
				b := []byte(strings.ToLower(name) + "12")
				for i, v := range b {
					if v >= 'a' && v <= 'z' && rng.IntN(2) == 0 {
						b[i] -= 'a' - 'A'
					}
				}
				if virtualInterface(string(b), missing) != want {
					t.Fatalf("name %q: want virtual=%v", b, want)
				}
				for _, kernelVirtual := range []bool{true, false} {
					path := "/sys/devices/pci/net"
					if kernelVirtual {
						path = "/sys/devices/virtual/net"
					}
					if virtualInterface(string(b), func(string) (string, error) { return path, nil }) != kernelVirtual {
						t.Fatal("sysfs precedence", string(b))
					}
				}
			}
		}
	})
	// The snapshot supplies every address and its real interface class. Link
	// applies its container fallback to these rows; hub setup owns LAN persistence.
	for _, tc := range []struct {
		id        string
		seed      uint64
		container bool
	}{
		{"NETADDR-CONTAINER-FALLBACK", 0xd4804297efa9e67e, true}, // 8b84dbc59e03
		{"NETADDR-VPN-SETUP", 0x97dd8c296fee868c, false},         // 5f83c3522de6
	} {
		t.Run(tc.id, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(tc.seed, 1))
			done := wire(t, doneWire)
			for i := 0; i < 48; i++ {
				lan := [4]byte{192, 168, byte(rng.Uint32()), 7}
				ifaces := map[int]localInterface{1: {"eth0", net.FlagUp, tc.container}, 2: {"utun7", net.FlagUp, true}}
				for range 2 { // VPN reconnects while the LAN's address stays fixed.
					parts := [][]byte{addressMessage(t, 1, lan)}
					if !tc.container || i%2 != 0 {
						parts = append(parts, addressMessage(t, 2, [4]byte{10, 0, 0, byte(rng.Uint32())}))
					}
					rng.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
					rows, err := snapshotOf(append(parts, done), ifaces)
					if err != nil || len(rows) != len(parts) {
						t.Fatalf("snapshot %d: %v, %v", i, rows, err)
					}
					for j, a := range rows {
						if a.Class != PrivateIPv4 || a.InterfaceFlags != net.FlagUp {
							t.Fatal("lost LAN metadata", a)
						}
						if j == 0 && (a.IP != netip.AddrFrom4(lan) || a.Interface != "eth0" || a.Virtual != tc.container) {
							t.Fatal("lost ethernet address or class", a)
						}
						if j == 1 && (a.Interface != "utun7" || !a.Virtual || a.IP == netip.AddrFrom4(lan)) {
							t.Fatal("lost VPN identity", a)
						}
					}
				}
			}
		})
	}
	t.Run("NETADDR-NETLINK-DUMP", func(t *testing.T) { // 9eccc384c3c7
		rng := rand.New(rand.NewPCG(0x7ab0702c3395e6d2, 1))
		done := wire(t, doneWire)
		ifaces := map[int]localInterface{1: {"eth0", net.FlagUp, false}}
		for failures := 0; failures <= 3; failures++ {
			for range 16 {
				attempt := 0
				got, err := retryDump(64, 1024, nil, func(size int) ([]Addr, error) {
					attempt++
					if (attempt == 1 && size != 64) || (attempt > 1 && size != 1024) {
						t.Fatal("wrong retry size", size)
					}
					part := addressMessage(t, 1, [4]byte{10, 0, 0, byte(attempt)})
					finish := bytes.Clone(done)
					if attempt <= failures {
						if rng.IntN(2) == 0 {
							binary.LittleEndian.PutUint16(finish[6:8], nlDumpInterrupted)
						} else {
							return []Addr{stableAddr(255)}, errDumpInterrupted
						}
					}
					return snapshotOf([][]byte{part, finish}, ifaces)
				})
				if failures == 3 {
					if got != nil || !errors.Is(err, errDumpInterrupted) || attempt != 3 {
						t.Fatal("published incomplete generation", got, err, attempt)
					}
				} else if err != nil || len(got) != 1 || attempt != failures+1 || got[0].IP != v4(10, 0, 0, byte(attempt)) {
					t.Fatal("mixed dump generations", got, err, attempt)
				}
			}
		}
	})
}

func TestSelectMatchesSortedCandidates(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 794))
	for range 768 {
		rows := make([]Addr, rng.IntN(40))
		for i := range rows {
			a := stableAddr(byte(rng.IntN(8)))
			a.Flags = Flags(rng.Uint32N(4)) << 7
			a.PreferredLifetime = rng.Uint32N(20)
			a.ValidLifetime = rng.Uint32N(30)
			a.Virtual = rng.IntN(7) == 0
			rows[i] = a
		}
		current := stableAddr(byte(rng.IntN(12)))
		candidates := Candidates(rows)
		var want Addr
		if len(candidates) > 0 {
			want = candidates[0]
			if i := slices.IndexFunc(candidates, func(a Addr) bool { return a.IP == current.IP && a.Interface == current.Interface }); i >= 0 {
				want = candidates[i]
			}
		}
		if got, ok := Select(rows, current); ok != (len(candidates) > 0) || got != want {
			t.Fatalf("current %v: got %+v, want %+v", current.IP, got, want)
		}
	}
}

func TestInterfacePrefixMatchesText(t *testing.T) {
	for _, ip := range []net.IP{net.IPv4(192, 0, 2, 7), net.IP{192, 0, 2, 7}, net.ParseIP("2001:db8::5")} {
		for _, width := range []int{32, 128} {
			for ones := 0; ones <= width; ones++ {
				n := &net.IPNet{IP: ip, Mask: net.CIDRMask(ones, width)}
				want, e := netip.ParsePrefix(n.String())
				got, err := interfacePrefix(n)
				if (e == nil) != (err == nil) || got != want {
					t.Fatalf("%v: %v %v; want %v %v", n, got, err, want, e)
				}
			}
		}
	}
}
