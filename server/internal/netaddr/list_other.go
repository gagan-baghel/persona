//go:build !linux

package netaddr

import (
	"fmt"
	"net"
	"slices"
)

// List uses interface names to identify virtual interfaces and leaves Linux-only metadata unknown.
func List() ([]Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("netaddr: interfaces: %w", err)
	}
	var out []Addr
	for _, iface := range interfaces {
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("netaddr: interface addresses: %w", err)
		}
		virtual := virtualName(iface.Name)
		for _, address := range addresses {
			p, err := interfacePrefix(address)
			if err != nil {
				return nil, fmt.Errorf("netaddr: interface prefix: %w", err)
			}
			out = append(out, Addr{IP: p.Addr(), PrefixLen: p.Bits(), Interface: iface.Name, InterfaceIndex: iface.Index, InterfaceFlags: iface.Flags, Virtual: virtual, Class: Classify(p.Addr())})
		}
	}
	slices.SortFunc(out, compareIdentity)
	return out, nil
}
