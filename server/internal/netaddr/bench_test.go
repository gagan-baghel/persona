package netaddr

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"
)

func BenchmarkSelect(b *testing.B) {
	addrs := make([]Addr, 256)
	for i := range addrs {
		addrs[i] = stableAddr(byte(i))
	}
	for b.Loop() {
		if _, ok := Select(addrs, addrs[127]); !ok {
			b.Fatal("no candidate")
		}
	}
}

func BenchmarkVirtualName(b *testing.B) {
	for b.Loop() {
		if !virtualName("VbOxNeT7") {
			b.Fatal("unclassified interface")
		}
	}
}

func BenchmarkNetlinkNotification(b *testing.B) {
	noop := make([]byte, 16)
	binary.LittleEndian.PutUint32(noop, 16)
	data := bytes.Repeat(noop, 64)
	for b.Loop() {
		if addressChange(data, binary.LittleEndian) {
			b.Fatal("unexpected change")
		}
	}
}

func BenchmarkAddressClass(b *testing.B) {
	for _, s := range []string{"192.0.2.7", "2001:db8::1", "fd00::1"} {
		b.Run(s, func(b *testing.B) {
			ip := netip.MustParseAddr(s)
			for b.Loop() {
				Classify(ip)
			}
		})
	}
}
