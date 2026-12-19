// Package netaddr discovers local interface addresses and selects stable public IPv6 candidates.
package netaddr

import (
	"cmp"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
)

// Flags contains Linux IFA_F_* bits, including bits unknown to this package.
// FlagTemporary means secondary on IPv4; it means temporary/privacy on IPv6.
type Flags uint32

// Address flags from Linux include/uapi/linux/if_addr.h.
const (
	FlagTemporary         Flags = 0x01
	FlagNoDAD             Flags = 0x02
	FlagOptimistic        Flags = 0x04
	FlagDADFailed         Flags = 0x08
	FlagHomeAddress       Flags = 0x10
	FlagDeprecated        Flags = 0x20
	FlagTentative         Flags = 0x40
	FlagPermanent         Flags = 0x80
	FlagManageTempAddr    Flags = 0x100
	FlagNoPrefixRoute     Flags = 0x200
	FlagMulticastAutoJoin Flags = 0x400
	FlagStablePrivacy     Flags = 0x800
)

// InfiniteLifetime is the kernel's unlimited lifetime, in seconds.
const InfiniteLifetime uint32 = ^uint32(0)

// Addr is a snapshot of a local interface address, not a reachability result.
// IP has no zone; Interface identifies the interface for scoped addresses.
type Addr struct {
	IP             netip.Addr
	PrefixLen      int
	Interface      string
	InterfaceIndex int
	InterfaceFlags net.Flags
	Virtual        bool
	Flags          Flags
	// FlagsKnown is false outside Linux. Zero flags alone do not mean stable.
	FlagsKnown bool
	// Scope is the Linux routing scope (zero is universe); unknown outside Linux.
	Scope      uint8
	ScopeKnown bool
	// Lifetimes are remaining seconds at List time, not absolute timestamps.
	// Zero means expired only when LifetimesKnown is true; all-ones means forever.
	PreferredLifetime uint32
	ValidLifetime     uint32
	LifetimesKnown    bool
	Class             Class
}

// Temporary reports an IPv6 privacy address, never an IPv4 secondary address.
func (a Addr) Temporary() bool { return a.IP.Is6() && a.Flags&FlagTemporary != 0 }

// Dynamic reports a known address without IFA_F_PERMANENT. Unknown is not dynamic.
func (a Addr) Dynamic() bool { return a.FlagsKnown && a.Flags&FlagPermanent == 0 }

// Class describes an address range, without asserting external reachability.
type Class string

const (
	Unknown        Class = "unknown"
	GlobalIPv6     Class = "global"
	ULA            Class = "ula"
	LinkLocal      Class = "link-local"
	Loopback       Class = "loopback"
	Documentation  Class = "documentation"
	PrivateIPv4    Class = "private-ipv4"
	SharedIPv4     Class = "shared-ipv4"
	PublicIPv4     Class = "public-ipv4"
	Multicast      Class = "multicast"
	Unspecified    Class = "unspecified"
	TransitionIPv6 Class = "transition-ipv6"
	Reserved       Class = "reserved"
)

var (
	globalIPv6    = netip.MustParsePrefix("2000::/3")
	docV6         = netip.MustParsePrefix("2001:db8::/32")
	docV6Extended = netip.MustParsePrefix("3fff::/20")
	sixToFour     = netip.MustParsePrefix("2002::/16")
	teredo        = netip.MustParsePrefix("2001::/32")
)

// Classify identifies the range of an address after unmapping IPv4.
func Classify(ip netip.Addr) Class {
	if !ip.IsValid() {
		return Unknown
	}
	ip = ip.Unmap().WithZone("")
	switch {
	case ip.IsUnspecified():
		return Unspecified
	case ip.IsLoopback():
		return Loopback
	case ip.IsMulticast():
		return Multicast
	case ip.IsLinkLocalUnicast():
		return LinkLocal
	case ip.Is4():
		b := ip.As4()
		switch {
		case b[0] == 192 && b[1] == 0 && b[2] == 2,
			b[0] == 198 && b[1] == 51 && b[2] == 100,
			b[0] == 203 && b[1] == 0 && b[2] == 113:
			return Documentation
		case ip.IsPrivate():
			return PrivateIPv4
		case b[0] == 100 && b[1]&0xc0 == 64:
			return SharedIPv4
		case b[0] == 0, b[0] >= 240,
			b[0] == 198 && b[1]&0xfe == 18,
			b[0] == 192 && b[1] == 0 && b[2] == 0,
			b[0] == 192 && b[1] == 88 && b[2] == 99:
			return Reserved
		default:
			return PublicIPv4
		}
	case ip.IsPrivate():
		return ULA
	}
	switch {
	case docV6.Contains(ip) || docV6Extended.Contains(ip):
		return Documentation
	case sixToFour.Contains(ip) || teredo.Contains(ip):
		return TransitionIPv6
	case globalIPv6.Contains(ip):
		return GlobalIPv6
	default:
		return Reserved
	}
}

// Stable requires a global IPv6 address with known, usable Linux flags, scope and lifetimes.
func Stable(a Addr) bool {
	return a.FlagsKnown && a.ScopeKnown && a.Scope == 0 &&
		a.InterfaceFlags&net.FlagUp != 0 && a.InterfaceFlags&net.FlagLoopback == 0 && !a.Virtual &&
		a.Flags&(FlagTemporary|FlagDeprecated|FlagTentative|FlagDADFailed) == 0 &&
		(!a.LifetimesKnown || (a.PreferredLifetime > 0 && a.ValidLifetime > 0)) && Classify(a.IP) == GlobalIPv6
}

// Candidates sorts stable addresses by kernel flags, lifetime and interface identity.
func Candidates(addrs []Addr) []Addr {
	out := make([]Addr, 0, len(addrs))
	for _, a := range addrs {
		if Stable(a) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, compareCandidates)
	return out
}

func compareCandidates(a, b Addr) int {
	if rank := cmp.Compare(stabilityRank(a), stabilityRank(b)); rank != 0 {
		return rank
	}
	if a.LifetimesKnown != b.LifetimesKnown {
		if a.LifetimesKnown {
			return -1
		}
		return 1
	}
	if a.LifetimesKnown {
		if n := cmp.Or(cmp.Compare(b.PreferredLifetime, a.PreferredLifetime), cmp.Compare(b.ValidLifetime, a.ValidLifetime)); n != 0 {
			return n
		}
	}
	return compareIdentity(a, b)
}

// Select returns fresh metadata for the current stable identity, falling back to the best candidate.
func Select(addrs []Addr, current Addr) (Addr, bool) {
	matches := func(a *Addr) bool { return a.IP == current.IP && a.Interface == current.Interface }
	if current.IP.IsValid() {
		var only *Addr
		for i := range addrs {
			a := &addrs[i]
			if matches(a) && Stable(*a) {
				if only != nil {
					only = nil
					break
				} // Duplicate rows follow Candidates' tie ordering.
				only = a
			}
		}
		if only != nil {
			return *only, true
		}
	}
	candidates := Candidates(addrs)
	for i := range candidates {
		if matches(&candidates[i]) {
			return candidates[i], true
		}
	}
	if len(candidates) == 0 {
		return Addr{}, false
	}
	return candidates[0], true
}

func stabilityRank(a Addr) int {
	if a.Flags&FlagPermanent != 0 {
		return 0
	}
	if a.Flags&(FlagManageTempAddr|FlagStablePrivacy) == FlagStablePrivacy {
		return 2
	}
	return 1
}

func compareIdentity(a, b Addr) int {
	return cmp.Or(strings.Compare(a.Interface, b.Interface), a.IP.Compare(b.IP), cmp.Compare(a.PrefixLen, b.PrefixLen), cmp.Compare(a.InterfaceIndex, b.InterfaceIndex))
}

func virtualName(name string) bool {
	// Fold non-ASCII aliases before the allocation-free ASCII prefix check.
	for i := range len(name) {
		if name[i] >= 0x80 {
			name = strings.ToLower(name)
			break
		}
	}
	// Keep VBoxNet in display case to avoid a private hostname in adjacent binary literals.
	for _, prefix := range []string{"docker", "veth", "br-", "virbr", "tun", "tap", "utun", "tailscale", "wg", "bridge", "vxlan", "dummy", "VBoxNet", "vmnet", "awdl", "llw", "ipsec"} {
		if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

func virtualInterface(name string, resolve func(string) (string, error)) bool {
	if target, err := resolve(filepath.Join("/sys/class/net", name)); err == nil {
		return strings.HasPrefix(target, "/sys/devices/virtual/")
	}
	return virtualName(name)
}

// interfacePrefix avoids formatting the IPNet entries returned by net.Interface.Addrs.
func interfacePrefix(address net.Addr) (netip.Prefix, error) {
	if n, ok := address.(*net.IPNet); ok && n != nil {
		if ip, valid := netip.AddrFromSlice(n.IP); valid {
			ip = ip.Unmap()
			mask := n.Mask
			if ip.Is4() && len(mask) == net.IPv6len {
				mask = mask[12:]
			}
			if bits, total := mask.Size(); total == ip.BitLen() {
				return netip.PrefixFrom(ip, bits), nil
			}
		}
	}
	return netip.ParsePrefix(address.String())
}
