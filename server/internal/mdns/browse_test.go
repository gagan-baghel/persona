package mdns

import (
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"
)

type browseFixture struct {
	typ, inst, host       name
	ptr, srv, txt, a4, ll record
}

func newFixture(t *testing.T) browseFixture {
	typ := mustType(t, "_persona-hub._tcp")
	inst := append(name{"Hub A"}, typ...)
	host := name{"persona-a", "local"}
	return browseFixture{
		typ:  typ,
		inst: inst,
		host: host,
		ptr:  record{name: typ, typ: typePTR, class: classIN, ttl: 120, target: inst},
		srv:  record{name: inst, typ: typeSRV, class: classIN | topBit, ttl: 120, port: 8443, target: host},
		txt:  record{name: inst, typ: typeTXT, class: classIN | topBit, ttl: 120, txt: txtFields("hub_id=a")},
		a4:   record{name: host, typ: typeA, class: classIN | topBit, ttl: 120, addr: netip.MustParseAddr("192.0.2.1")},
		ll:   record{name: host, typ: typeAAAA, class: classIN | topBit, ttl: 120, addr: netip.MustParseAddr("fe80::1")},
	}
}

func browserFixture(t *testing.T) (browseFixture, *browser, time.Time) {
	t.Helper()
	f := newFixture(t)
	return f, newBrowser(f.typ, ""), time.Unix(1_000_000, 0)
}

func withTTL(r record, ttl uint32) record { r.ttl = ttl; return r }

func TestRawTXTChangesAreReported(t *testing.T) {
	f, b, now := browserFixture(t)
	for _, field := range []string{"tls", "TLS=bad", "tls=worse"} {
		f.txt.txt = txtFields(field, "tls=duplicate", "")
		m, err := unpackMessage(must(packMessage(resp(f.srv, f.txt))))
		requireNoError(t, err)
		found, _ := b.apply(m, "", now)
		if len(found) != 1 || !maps.Equal(found[0].TXT, decodeTXT(txtFields(field))) {
			t.Fatalf("lost change to %q: %+v", field, found)
		}
		if again, _ := b.apply(m, "", now); len(again) != 0 {
			t.Fatalf("repeated TXT produced a second callback: %+v", again)
		}
	}
}

func wantExpiry(t *testing.T, b *browser, want time.Time) {
	t.Helper()
	if got := b.next(); !got.Equal(want) {
		t.Fatalf("next expiry %v, want %v", got, want)
	}
}

func resp(rs ...record) *message {
	return &message{flags: flagResponse | flagAA, answers: rs}
}

func qtypes(qs []question) []uint16 {
	var out []uint16
	for _, q := range qs {
		out = append(out, q.typ)
	}
	return out
}

// Records arrive in pieces: a PTR alone, then SRV + TXT, then the addresses.
func TestBrowserAggregates(t *testing.T) {
	f, b, t0 := browserFixture(t)

	found, follow := b.apply(resp(f.ptr), "eth0", t0)
	requiref(t, len(found) == 0, "PTR alone reported %+v", found)
	requiref(t, slices.Equal(qtypes(follow), []uint16{typeSRV, typeTXT}) && follow[0].name.equal(f.inst), "follow-up after PTR = %+v", follow)
	if _, follow = b.apply(resp(f.ptr), "eth0", t0.Add(time.Second)); len(follow) != 0 {
		t.Errorf("follow-up repeated within %v: %+v", followEvery, follow)
	}

	t1 := t0.Add(6 * time.Second)
	found, follow = b.apply(resp(f.srv, f.txt), "eth0", t1)
	requiref(t, len(found) == 1, "SRV + TXT: found %+v", found)
	e := found[0]
	if e.Instance != "Hub A" || e.Host != "persona-a.local." || e.Port != 8443 || e.Addrs != nil ||
		!maps.Equal(e.TXT, map[string]string{"hub_id": "a"}) || e.TTL != 120*time.Second || !e.Seen.Equal(t1) {
		t.Errorf("SRV + TXT: got %+v", e)
	}
	checkf(t, slices.Equal(qtypes(follow), []uint16{typeA, typeAAAA}) && follow[0].name.equal(f.host), "follow-up after SRV = %+v", follow)

	found, _ = b.apply(resp(f.a4, f.ll), "eth0", t1.Add(time.Second))
	want := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("fe80::1%eth0")}
	requiref(t, len(found) == 1 && slices.Equal(found[0].Addrs, want), "addresses: got %+v, want %v", found, want)

	// The same records again: nothing new to report.
	if found, follow = b.apply(resp(f.ptr, f.srv, f.txt, f.a4), "eth0", t1.Add(2*time.Second)); len(found)+len(follow) != 0 {
		t.Errorf("unchanged records reported %+v / asked %+v", found, follow)
	}

	// TXT changes: reported again.
	txt2 := f.txt
	txt2.txt = txtFields("hub_id=a", "name=Lab")
	found, _ = b.apply(resp(txt2), "eth0", t1.Add(3*time.Second))
	checkf(t, len(found) == 1 && found[0].TXT["name"] == "Lab" && len(found[0].Addrs) == 2, "TXT change: got %+v", found)

	// An address goodbye removes just that address.
	gone := withTTL(f.ll, 0)
	found, _ = b.apply(resp(gone), "eth0", t1.Add(4*time.Second))
	checkf(t, len(found) == 1 && slices.Equal(found[0].Addrs, want[:1]), "address goodbye: got %+v", found)

	// The instance's goodbye.
	bye := withTTL(f.ptr, 0)
	found, _ = b.apply(resp(bye), "eth0", t1.Add(5*time.Second))
	requiref(t, len(found) == 1 && found[0].TTL == 0 && found[0].Instance == "Hub A", "goodbye: got %+v", found)
	if len(b.insts) != 0 {
		t.Errorf("goodbye left %d instances", len(b.insts))
	}
	if found, _ = b.apply(resp(bye), "eth0", t1.Add(6*time.Second)); len(found) != 0 {
		t.Errorf("second goodbye reported %+v", found)
	}
}

func TestBrowserGoodbyeBeforeReport(t *testing.T) {
	f, b, now := browserFixture(t)
	b.apply(resp(f.ptr), "", now)
	bye := withTTL(f.ptr, 0)
	if found, _ := b.apply(resp(bye), "", now); len(found) != 0 {
		t.Errorf("never-reported instance said goodbye: %+v", found)
	}
}

func TestRunnerRenewsUnchangedLeasesAndDatesAddressChanges(t *testing.T) {
	f := newFixture(t)
	for _, separate := range []bool{false, true} {
		var changes, renewals []Entry
		o := Options{Browse: "_persona-hub._tcp", Found: func(e Entry) { changes = append(changes, e) }}
		if separate {
			o.Renewed = func(e Entry) { renewals = append(renewals, e) }
		}
		r, err := newRunner(o)
		requireNoError(t, err)
		start := time.Unix(10000, 0)
		p := packet{src: &net.UDPAddr{Port: mdnsPort}, data: must(packMessage(resp(withTTL(f.srv, 3600), f.txt, f.a4)))}
		for minute := range 12 {
			at := start.Add(time.Duration(minute) * time.Minute)
			r.handle(p, at)
			r.handle(p, at) // duplicate on another socket
			r.report(r.br.sweep(at))
		}
		observed := changes
		if separate {
			requiref(t, len(changes) == 1, "identical records produced %d changes", len(changes))
			observed = append(slices.Clone(changes), renewals...)
		}
		requiref(t, len(observed) == 12, "received %d observations", len(observed))
		for minute, e := range observed {
			requiref(t, e.Seen.Equal(start.Add(time.Duration(minute)*time.Minute)) && e.TXT["hub_id"] == "a",
				"minute %d: lease %+v", minute, e)
		}
		// Only the host's address arrives; the original SRV is still valid.
		at := start.Add(22 * time.Minute)
		r.report(r.br.sweep(at))
		p.data = must(packMessage(resp(f.ll)))
		r.handle(p, at)
		e := changes[len(changes)-1]
		requiref(t, e.Seen.Equal(at) && slices.Contains(e.Addrs, f.ll.addr), "address update %+v", e)
	}
}

func TestBrowserIgnoresSelf(t *testing.T) {
	f := newFixture(t)
	b := newBrowser(f.typ, "HUB a")
	found, follow := b.apply(resp(f.ptr, f.srv, f.txt, f.a4), "", time.Now())
	checkf(t, len(found)+len(follow)+len(b.insts) == 0, "own records were used: %+v %+v", found, follow)
}

func TestBrowserOtherTypeIgnored(t *testing.T) {
	f := newFixture(t)
	b := newBrowser(mustType(t, "_other._tcp"), "")
	if found, follow := b.apply(resp(f.ptr, f.srv, f.txt, f.a4), "", time.Now()); len(found)+len(follow) != 0 {
		t.Errorf("other type: %+v %+v", found, follow)
	}
}

func TestBrowserExpiry(t *testing.T) {
	f, b, t0 := browserFixture(t)
	short := withTTL(f.a4, 10)
	found, _ := b.apply(resp(f.ptr, f.srv, f.txt, short, f.ll), "eth0", t0)
	requiref(t, len(found) == 1 && len(found[0].Addrs) == 2, "got %+v", found)
	if next := b.next(); !next.Equal(t0.Add(10 * time.Second)) {
		t.Errorf("next = %v, want +10s", next.Sub(t0))
	}
	if found = b.sweep(t0.Add(9 * time.Second)); len(found) != 0 {
		t.Errorf("early sweep reported %+v", found)
	}
	found = b.sweep(t0.Add(10 * time.Second))
	checkf(t, len(found) == 1 && len(found[0].Addrs) == 1 && found[0].Addrs[0] == netip.MustParseAddr("fe80::1%eth0"), "address expiry: got %+v", found)
	found = b.sweep(t0.Add(120 * time.Second))
	checkf(t, len(found) == 1 && found[0].TTL == 0, "instance expiry: got %+v", found)
	checkf(t, len(b.insts) == 0 && b.next().IsZero(), "expired instance still cached")
}

func TestBrowserHostMove(t *testing.T) {
	f, b, now := browserFixture(t)
	b.apply(resp(f.ptr, f.srv, f.a4), "", now)
	moved := f.srv
	moved.target = name{"persona-b", "local"}
	found, _ := b.apply(resp(moved), "", now.Add(time.Second))
	checkf(t, len(found) == 1 && found[0].Host == "persona-b.local." && len(found[0].Addrs) == 0, "host move: got %+v", found)
}

func TestBrowserLimits(t *testing.T) {
	f := newFixture(t)
	b := newBrowser(f.typ, "")
	var rs []record
	for i := range maxInstances + 50 {
		r := f.ptr
		r.target = append(name{"hub-" + strconv.Itoa(i)}, f.typ...)
		rs = append(rs, r)
	}
	b.apply(resp(rs...), "", time.Now())
	if len(b.insts) != maxInstances {
		t.Errorf("cached %d instances, want %d", len(b.insts), maxInstances)
	}

	b = newBrowser(f.typ, "")
	rs = []record{f.ptr, f.srv}
	for i := range maxHostAddrs + 10 {
		a := f.a4
		a.addr = netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)})
		rs = append(rs, a)
	}
	found, _ := b.apply(resp(rs...), "", time.Now())
	if len(found) != 1 || len(found[0].Addrs) != maxHostAddrs {
		t.Errorf("addresses kept: %d", len(found[0].Addrs))
	}
}

func TestBrowserClampsTTL(t *testing.T) {
	f := newFixture(t)
	b := newBrowser(f.typ, "")
	long := withTTL(f.ptr, 0xffffffff)
	srv := withTTL(f.srv, 0xffffffff)
	found, _ := b.apply(resp(long, srv), "", time.Now())
	checkf(t, len(found) == 1 && found[0].TTL == maxTTL, "got %+v", found)
}

// Pending TXT survives until its own expiry, then a PTR or SRV takes over the lifetime.
func TestBrowserTXTOnlySurvivesSweepAndDefersLifetimeToSRV(t *testing.T) {
	f, b, t0 := browserFixture(t)

	txt := withTTL(f.txt, 4500)
	found, follow := b.apply(resp(txt), "eth0", t0)
	requiref(t, len(found) == 0, "TXT alone reported %+v", found)
	requiref(t, slices.Equal(qtypes(follow), []uint16{typeSRV, typeTXT}) && follow[0].name.equal(f.inst), "follow-up after TXT = %+v", follow)

	// runner.loop calls sweep(now) right after handle(p, now) on the same tick.
	if gone := b.sweep(t0); len(gone) != 0 {
		t.Fatalf("same-turn sweep reported %+v", gone)
	}
	if len(b.insts) != 1 {
		t.Fatalf("same-turn sweep dropped TXT-only instance; len(insts) = %d", len(b.insts))
	}
	wantExpiry(t, b, t0.Add(4500*time.Second))

	// A repeated TXT within followEvery must remain throttled.
	if _, follow = b.apply(resp(txt), "eth0", t0.Add(time.Second)); len(follow) != 0 {
		t.Fatalf("follow-up repeated within %v after TXT: %+v", followEvery, follow)
	}

	// SRV arrives 2s later with a 120s TTL: TXT is preserved and SRV sets the authoritative expiry.
	t1 := t0.Add(2 * time.Second)
	found, _ = b.apply(resp(f.srv), "eth0", t1)
	requiref(t, len(found) == 1, "SRV after TXT: found %+v, want 1", found)
	if !maps.Equal(found[0].TXT, map[string]string{"hub_id": "a"}) || found[0].TTL != 120*time.Second {
		t.Fatalf("SRV after TXT: got %+v", found[0])
	}
	wantExpiry(t, b, t1.Add(120*time.Second))

	// A subsequent long-TTL TXT on an already-live instance must not extend its authoritative expiry.
	txtUpdate := withTTL(f.txt, 4500)
	txtUpdate.txt = txtFields("hub_id=a", "v=2")
	found, _ = b.apply(resp(txtUpdate), "eth0", t1.Add(time.Second))
	requiref(t, len(found) == 1 && found[0].TXT["v"] == "2", "live TXT update: got %+v", found)
	wantExpiry(t, b, t1.Add(120*time.Second))

	// Instance expires on SRV's TTL, not TXT's 4500s TTL.
	gone := b.sweep(t1.Add(120 * time.Second))
	requiref(t, len(gone) == 1 && gone[0].TTL == 0, "expiry after SRV TTL: got %+v", gone)
	requiref(t, len(b.insts) == 0 && b.next().IsZero(), "instance remained cached after SRV expiry")

	// TXT(4500s) -> PTR(120s) also hands liveness to PTR while preserving the cached TXT until SRV arrives.
	t2 := t0.Add(200 * time.Second)
	b.apply(resp(txt), "eth0", t2)
	t3 := t2.Add(2 * time.Second)
	b.apply(resp(f.ptr), "eth0", t3)
	wantExpiry(t, b, t3.Add(120*time.Second))
	found, _ = b.apply(resp(f.srv), "eth0", t3.Add(time.Second))
	requiref(t, len(found) == 1 && maps.Equal(found[0].TXT, map[string]string{"hub_id": "a"}), "SRV after TXT->PTR lost TXT: %+v", found)
}

func TestBrowserTXTOnlyExpiresQuietly(t *testing.T) {
	f, b, t0 := browserFixture(t)

	txt := withTTL(f.txt, 30)
	b.apply(resp(txt), "", t0)
	if gone := b.sweep(t0.Add(29 * time.Second)); len(gone) != 0 || len(b.insts) != 1 {
		t.Fatalf("before TXT expiry: gone=%+v len=%d", gone, len(b.insts))
	}
	if gone := b.sweep(t0.Add(30 * time.Second)); len(gone) != 0 || len(b.insts) != 0 || !b.next().IsZero() {
		t.Fatalf("at TXT expiry: gone=%+v len=%d next=%v", gone, len(b.insts), b.next())
	}
}

func TestBrowserTXTGoodbyeHandling(t *testing.T) {
	f, b, t0 := browserFixture(t)

	txtBye := withTTL(f.txt, 0)

	// Unknown instance TXT goodbye must neither cache a stub nor emit follow-up queries.
	found, follow := b.apply(resp(txtBye), "", t0)
	if len(found) != 0 || len(follow) != 0 || len(b.insts) != 0 {
		t.Fatalf("unknown TXT goodbye: found=%+v follow=%+v len=%d", found, follow, len(b.insts))
	}

	// Pending TXT-only instance receiving TXT goodbye is dropped cleanly without follow-ups.
	b.apply(resp(f.txt), "", t0)
	found, follow = b.apply(resp(txtBye), "", t0.Add(time.Second))
	if len(found) != 0 || len(follow) != 0 || len(b.insts) != 0 {
		t.Fatalf("pending TXT goodbye: found=%+v follow=%+v len=%d", found, follow, len(b.insts))
	}

	// Live instance (with PTR+SRV) receiving TXT goodbye clears TXT but stays alive.
	t1 := t0.Add(10 * time.Second)
	found, _ = b.apply(resp(f.ptr, f.srv, f.txt), "", t1)
	requiref(t, len(found) == 1 && len(found[0].TXT) == 1, "live seed: %+v", found)
	found, _ = b.apply(resp(txtBye), "", t1.Add(time.Second))
	requiref(t, len(found) == 1 && len(found[0].TXT) == 0 && found[0].TTL != 0, "live TXT goodbye: got %+v", found)
	requiref(t, len(b.insts) == 1, "live instance dropped on TXT goodbye")
}

func TestBrowserZeroLengthTXTInvalidSRVAndDeduplicatedFollow(t *testing.T) {
	t.Run("zero_length_txt_wire_rdata_is_ignored_and_preserves_cached_txt", func(t *testing.T) {
		f, b, t0 := browserFixture(t)
		found, _ := b.apply(resp(f.ptr, f.srv, f.txt, f.a4), "eth0", t0)
		requiref(t, len(found) == 1 && found[0].TXT["hub_id"] == "a", "seed failed: %+v", found)

		// Craft a wire response carrying a 0-byte TXT record (rdlength == 0) for Hub A, which RFC 6763 §6.1 forbids.
		var wire []byte
		wire = append(wire, 0, 0, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0)
		for _, lbl := range f.inst {
			wire = append(wire, byte(len(lbl)))
			wire = append(wire, lbl...)
		}
		wire = append(wire, 0)
		wire = append(wire, 0, byte(typeTXT), 0x80, 1, 0, 0, 0, 120, 0, 0) // TXT IN|flush TTL=120 rdlength=0
		m, err := unpackMessage(wire)
		requiref(t, err == nil, "unpackMessage: %v", err)
		if len(m.answers) != 0 {
			t.Fatalf("zero-length TXT RDATA was accepted: %+v", m.answers)
		}
		if found, _ = b.apply(m, "eth0", t0.Add(time.Second)); len(found) != 0 || b.insts["hub a"].txt["hub_id"] != "a" {
			t.Fatalf("cached TXT wiped by zero-length TXT RDATA: found=%+v txt=%v", found, b.insts["hub a"].txt)
		}
	})

	t.Run("invalid_non_goodbye_srv_port_zero_or_root_target_ignored", func(t *testing.T) {
		f, b, t0 := browserFixture(t)

		zeroPort := f.srv
		zeroPort.port = 0
		if found, _ := b.apply(resp(f.ptr, zeroPort, f.a4), "eth0", t0); len(found) != 0 {
			t.Fatalf("port-0 SRV reported entry: %+v", found)
		}

		// Seed a valid live instance, then inject a non-goodbye SRV with root "." target (nil labels).
		t1 := t0.Add(10 * time.Second)
		if found, _ := b.apply(resp(f.ptr, f.srv, f.txt, f.a4), "eth0", t1); len(found) != 1 {
			t.Fatalf("live seed failed: %+v", found)
		}
		rootTarget := f.srv
		rootTarget.target = nil
		if found, _ := b.apply(resp(rootTarget), "eth0", t1.Add(time.Second)); len(found) != 0 {
			t.Fatalf("root-target SRV reported %+v", found)
		}
		in := b.insts["hub a"]
		requiref(t, in != nil && in.host != nil && len(in.addrs) != 0, "root-target SRV poisoned live instance: %+v", in)
	})

	t.Run("follow_questions_are_deterministic_and_deduplicated_per_host", func(t *testing.T) {
		typ := mustType(t, "_persona-hub._tcp")
		sharedHost := name{"persona-shared", "local"}
		instB := append(name{"Hub B"}, typ...)
		instA := append(name{"Hub A"}, typ...)
		srvB := record{name: instB, typ: typeSRV, class: classIN | topBit, ttl: 120, port: 8443, target: sharedHost}
		srvA := record{name: instA, typ: typeSRV, class: classIN | topBit, ttl: 120, port: 8444, target: sharedHost}

		for range 20 {
			b := newBrowser(typ, "")
			_, follow := b.apply(resp(srvB, srvA), "eth0", time.Unix(1_000_000, 0))
			if len(follow) != 2 || !slices.Equal(qtypes(follow), []uint16{typeA, typeAAAA}) || !follow[0].name.equal(sharedHost) {
				t.Fatalf("shared-host follow questions duplicated or unordered: %+v", follow)
			}
		}

		ptrB := record{name: typ, typ: typePTR, class: classIN, ttl: 120, target: instB}
		ptrA := record{name: typ, typ: typePTR, class: classIN, ttl: 120, target: instA}
		for range 20 {
			b := newBrowser(typ, "")
			_, follow := b.apply(resp(ptrB, ptrA), "eth0", time.Unix(1_000_000, 0))
			requiref(t, len(follow) == 4 && follow[0].name.equal(instA) && follow[2].name.equal(instB), "PTR follow questions out of deterministic order: %+v", follow)
		}
	})
}
