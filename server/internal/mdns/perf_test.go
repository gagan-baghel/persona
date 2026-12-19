package mdns

import (
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

func BenchmarkPackLabels(b *testing.B) {
	n := make(name, 96)
	for i := range n {
		n[i] = "x"
	}
	m := &message{questions: []question{{n, typePTR, classIN}}}
	for b.Loop() {
		if _, err := packMessage(m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnpackAnnouncement(b *testing.B) {
	s, err := newServed(testService())
	if err != nil {
		b.Fatal(err)
	}
	p, err := s.response(testAddrs(), recordTTL)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := unpackMessage(p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBrowserAddressRefresh(b *testing.B) {
	typ := name{"_example", "_tcp", "local"}
	browser := newBrowser(typ, "")
	now := time.Unix(100, 0)
	var update record
	for i := range maxInstances {
		label := "n" + strconv.Itoa(i)
		host := name{strings.ToUpper(label), "local"}
		srv := record{name: append(name{label}, typ...), typ: typeSRV, port: 8080, target: host, ttl: 120}
		update = record{name: name{label, "local"}, typ: typeA, addr: netip.AddrFrom4([4]byte{192, 0, 2, 1}), ttl: 120}
		browser.apply(resp(srv, update), "", now)
	}
	m := resp(update)
	for b.Loop() {
		if found, _ := browser.apply(m, "", now); len(found) != 0 {
			b.Fatal("unchanged address reported")
		}
	}
}
