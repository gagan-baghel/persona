package mdns

import (
	"encoding/binary"
	"errors"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
)

func historyRand(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, 0x4e45542d41554431))
}

func TestMDNSHistory(t *testing.T) {
	now := time.Unix(10000, 0)
	t.Run("MDNS-DECODER-BUDGET", func(t *testing.T) { // #2892, #3333
		rng := historyRand(0x092d7bc20b2d0bcb)
		for trial := range 128 {
			labels := make(name, 1+rng.IntN(20))
			for i := range labels {
				labels[i] = []string{"a", "b.c", "D"}[rng.IntN(3)]
			}
			n := 2 + rng.IntN(8)
			if trial == 0 {
				labels, n = name{"a"}, 2
			}
			qs := make([]question, n)
			for i := range qs {
				qs[i] = question{labels, typePTR, classIN}
			}
			p := must(packMessage(&message{questions: qs}))
			// The first name costs L. Every repetition costs a pointer plus L.
			work := len(labels)*n + n - 1
			for _, limit := range []int{work - 1, work, work + 1} {
				d := nameDecoder{budget: limit}
				var m message
				end, err := d.questions(p, n, &m)
				if limit < work {
					if !errors.Is(err, errNameBudget) || d.budget != -1 {
						t.Fatalf("trial %d work %d budget %d: %v, left %d", trial, work, limit, err, d.budget)
					}
				} else if err != nil || end != len(p) || d.budget != limit-work || len(m.questions) != n ||
					!slices.Equal(m.questions[n-1].name, labels) {
					t.Fatalf("trial %d budget %d: end %d, left %d, err %v", trial, limit, end, d.budget, err)
				}
			}
		}
	})
	t.Run("MDNS-FOLLOW", func(t *testing.T) { // #20329
		rng := historyRand(0x204f812833898915)
		f := newFixture(t)
		for trial := range 128 {
			b := newBrowser(f.typ, "")
			var rs []record
			type need struct {
				host string
				typ  uint16
			}
			want := map[need]int{}
			hosts := 1 + rng.IntN(3)
			for i := range 2 + rng.IntN(6) {
				host := "host" + strconv.Itoa(i%hosts)
				srv := f.srv
				srv.name = append(name{"instance" + strconv.Itoa(i)}, f.typ...)
				srv.target = name{host, "local"}
				rs = append(rs, srv)
				want[need{host, typeA}], want[need{host, typeAAAA}] = 1, 1
			}
			if trial == 0 || trial%3 == 1 {
				// Force two distinct instances to share an unresolved target.
				rs[1].target = rs[0].target
				want = map[need]int{}
				for _, r := range rs {
					want[need{r.target[0], typeA}], want[need{r.target[0], typeAAAA}] = 1, 1
				}
			}
			if trial%3 == 2 {
				addr := f.a4
				addr.name = rs[0].target
				delete(want, need{addr.name[0], typeA})
				delete(want, need{addr.name[0], typeAAAA})
				rs = append(rs, addr)
			}
			rng.Shuffle(len(rs), func(i, j int) { rs[i], rs[j] = rs[j], rs[i] })
			_, qs := b.apply(resp(rs...), "", now)
			got := map[need]int{}
			for _, q := range qs {
				if q.class != classIN || len(q.name) != 2 || q.name[1] != "local" {
					t.Fatalf("trial %d: %+v", trial, q)
				}
				got[need{q.name[0], q.typ}]++
			}
			if !maps.Equal(got, want) {
				t.Fatalf("trial %d: follow %v want %v", trial, got, want)
			}
		}
	})
	t.Run("MDNS-HOST-LABEL", func(t *testing.T) { // #20329
		rng := historyRand(0x390724889cb2816e)
		for trial := range 128 {
			s := testService()
			s.Instance, s.Host = "PERSONA", ""
			want := "persona"
			id := strconv.Itoa(rng.IntN(10000))
			switch trial % 6 {
			case 1:
				s.Host = "Host" + id + ".LoCaL."
				want = "Host" + id
			case 2:
				s.Instance = "--Lab. " + id + "--"
				want = "persona-lab-" + id
			case 3:
				s.Instance = "Persona-" + id
				want = "persona-" + id
			case 4:
				s.Instance = strings.Repeat("a", 63+rng.IntN(10))
				want = "persona-" + strings.Repeat("a", maxLabel-len("persona-"))
			case 5:
				s.Instance = "..."
			}
			m, err := unpackMessage(must(buildResponse(s, nil, recordTTL)))
			if err != nil || len(m.additionals) == 0 || !slices.Equal(m.additionals[0].target, name{want, "local"}) {
				t.Fatalf("trial %d instance %q explicit %q want %s: %+v, %v", trial, s.Instance, s.Host, want, m, err)
			}
		}
	})
	t.Run("MDNS-IRRELEVANT-QUERY", func(t *testing.T) { // #2892
		rng := historyRand(0xc3dccfe7eb7c0855)
		r, l, sent := legacyRunner(t)
		reads := 0
		r.readAddrs = func(*net.Interface) []netip.Addr { reads++; return testAddrs() }
		for trial := range 128 {
			foreign := name{"_other" + strconv.Itoa(rng.IntN(8)), "_tcp", "local"}
			qs := []question{{foreign, typePTR, classIN}}
			wantReads, wantSends := 0, 0
			switch trial % 6 {
			case 1:
				qs = append(qs, question{r.svc.typ, typePTR, classANY | topBit})
				wantReads, wantSends = 1, 1
			case 2:
				qs = append(qs, question{r.svc.host, typeTXT, classIN})
			case 3:
				qs = append(qs, question{metaName, typeANY, classIN})
				wantSends = 1
			case 4:
				qs = append(qs, question{r.svc.inst, typeSRV, 2})
			case 5:
				qs = append(qs, question{r.svc.inst, typeTXT, classIN})
				wantSends = 1
			}
			m := &message{questions: qs}
			if trial > 5 && rng.IntN(5) == 0 {
				m.flags = flagResponse
				wantReads, wantSends = 0, 0
			}
			p := packet{data: must(packMessage(m)), ifindex: l.ifi.Index, src: &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 40000}}
			before := reads
			*sent = nil
			r.handle(p, now.Add(time.Duration(trial)*time.Second))
			if reads-before != wantReads || len(*sent) != wantSends {
				t.Fatalf("trial %d: reads/replies %d/%d want %d/%d", trial, reads-before, len(*sent), wantReads, wantSends)
			}
		}
	})
	t.Run("MDNS-RECORD-VALIDITY", func(t *testing.T) { // #20329
		rng := historyRand(0x2592334758dc9fe7)
		f := newFixture(t)
		for trial := range 128 {
			b := newBrowser(f.typ, "")
			b.apply(resp(f.srv), "", now)
			port := f.srv.port
			for step := range 8 {
				r := f.srv
				action := rng.IntN(4)
				if step == 0 {
					action = trial % 2
				}
				old := port
				switch action {
				case 0:
					r.port = 0
				case 1:
					r.target = nil
				case 2:
					r.port = uint16(1 + rng.IntN(65535))
					port = r.port
				case 3:
					r.ttl = 0
					port = 0
				}
				found, _ := b.apply(resp(r), "", now.Add(time.Duration(step)*time.Second))
				in := b.insts["hub a"]
				if (in == nil) != (port == 0) || in != nil && (port != in.port || !in.host.equal(f.host)) ||
					(len(found) > 0) != (old != port) || len(found) > 0 && (found[0].TTL == 0) != (port == 0) {
					t.Fatalf("trial %d step %d action %d: found %+v state %+v wanted port %d", trial, step, action, found, in, port)
				}
			}
		}
	})
	t.Run("MDNS-TXT-LIFETIME", func(t *testing.T) { // #17492
		rng := historyRand(0x02adeb638aa13e74)
		f := newFixture(t)
		for trial := range 128 {
			b := newBrowser(f.typ, "")
			txt, srv := f.txt, f.srv
			txt.ttl = uint32(10 + rng.IntN(100))
			srv.ttl = uint32(1 + rng.IntN(5))
			goodbye := txt
			goodbye.ttl = 0
			b.apply(resp(goodbye), "", now)
			if len(b.insts) != 0 {
				t.Fatal("unknown TXT goodbye allocated an instance")
			}
			b.apply(resp(txt), "", now)
			pendingEnd := now.Add(time.Duration(txt.ttl) * time.Second)
			at := pendingEnd.Add(time.Duration(trial%3-1) * time.Nanosecond)
			if found := b.sweep(at); len(found) != 0 {
				t.Fatalf("pending TXT reported %v", found)
			}
			found, _ := b.apply(resp(srv), "", at)
			if len(found) != 1 || (found[0].TXT["hub_id"] == "a") != at.Before(pendingEnd) {
				t.Fatalf("trial %d after pending sweep: %+v", trial, found)
			}
			b.apply(resp(txt), "", at)
			end := at.Add(time.Duration(srv.ttl) * time.Second)
			if !b.next().Equal(end) || len(b.sweep(end.Add(-time.Nanosecond))) != 0 {
				t.Fatalf("trial %d: wrong authoritative expiry", trial)
			}
			if gone := b.sweep(end); len(gone) != 1 || gone[0].TTL != 0 || len(b.insts) != 0 || len(b.hosts) != 0 {
				t.Fatalf("trial %d goodbye %+v", trial, gone)
			}
		}
	})
	t.Run("MDNS-TXT-WIRE", func(t *testing.T) { // #20329
		rng := historyRand(0xb05a3ff4500ab526)
		f := newFixture(t)
		for trial := range 128 {
			b := newBrowser(f.typ, "")
			b.apply(resp(f.srv, f.txt), "", now)
			value := strconv.Itoa(rng.IntN(10000))
			r := f.txt
			r.txt = ""
			want := map[string]string{}
			switch trial % 3 {
			case 0:
				want = map[string]string{"hub_id": "a"}
			case 2:
				r.txt = txtFields("a="+value, "A=ignored", "flag")
				want = map[string]string{"a": value, "flag": ""}
			}
			p := must(packMessage(resp(r)))
			if trial%3 == 0 {
				p = p[:len(p)-1]
				binary.BigEndian.PutUint16(p[len(p)-2:], 0)
			}
			m, err := unpackMessage(p)
			if err != nil {
				t.Fatal(err)
			}
			found, _ := b.apply(m, "", now)
			if !maps.Equal(b.insts["hub a"].txt, want) || (len(found) == 0) != (trial%3 == 0) {
				t.Fatalf("trial %d: got %+v want %v", trial, found, want)
			}
		}
	})
	t.Run("MDNS-UNICAST-SCOPE", func(t *testing.T) { // #2897
		rng := historyRand(0x1653bb18e2f160b4)
		r, l, sent := legacyRunner(t)
		last := map[netip.Addr]time.Time{}
		at := now
		for trial := range 128 {
			onLink := rng.IntN(3) != 0
			octet := byte(1 + rng.IntN(5))
			if trial < 3 {
				onLink, octet = true, 1
			}
			ip := netip.AddrFrom4([4]byte{192, 0, 2, octet})
			if !onLink {
				ip = netip.AddrFrom4([4]byte{198, 51, 100, octet})
			}
			step := time.Duration(rng.IntN(400)) * time.Millisecond
			if trial == 1 {
				step = time.Second - time.Nanosecond
			}
			if trial == 2 {
				step = time.Nanosecond
			}
			at = at.Add(step)
			want := onLink && at.Sub(last[ip]) >= time.Second
			*sent = nil
			r.handle(oneShotQuery(t, l, metaName, uint16(trial), netip.AddrPortFrom(ip, uint16(40000+rng.IntN(1000))).String()), at)
			if (len(*sent) == 1) != want {
				t.Fatalf("trial %d sender %v elapsed %v replies %v", trial, ip, at.Sub(last[ip]), *sent)
			}
			if want {
				last[ip] = at
			}
		}
	})
}

func TestDiscoverySuppressionBoundAndLiveness(t *testing.T) {
	r, _, _ := legacyRunner(t)
	now := time.Unix(10000, 0)
	for i := range 192 {
		key := recentKey{ifindex: i}
		if r.answeredRecently(key, now) || !r.answeredRecently(key, now) {
			t.Fatalf("unexpected suppression for interface %d", i)
		}
	}
	if !r.answeredRecently(recentKey{}, now.Add(time.Second-time.Nanosecond)) || r.answeredRecently(recentKey{}, now.Add(time.Second)) || len(r.recent) != 1 {
		t.Fatal("W4/R13 suppression boundary")
	}
	for _, service := range []string{"_persona-hub._tcp", compat.DiscoveryService, "_other._tcp"} {
		f := newFixture(t)
		typ := mustType(t, service)
		f.srv.name = append(name{"Hub A"}, typ...)
		f.txt.name = f.srv.name
		for _, port := range []string{"-1", "0", "1", "65535", "65536", "9999999999999999999999"} {
			b := newBrowser(typ, "")
			f.txt.txt = txtFields("TLS="+port, "hub_id=a")
			m := resp(f.srv, f.txt, f.a4)
			for minute := range 13 {
				at := now.Add(time.Duration(minute) * time.Minute)
				if len(b.sweep(at)) != 0 {
					t.Fatal("live instance expired")
				}
				found, _ := b.apply(m, "", at)
				if minute != 0 {
					if len(found) != 0 {
						t.Fatalf("unchanged advertisement reported at minute %d", minute)
					}
					continue
				}
				if len(found) != 1 || !found[0].Seen.Equal(at) || found[0].Port != int(f.srv.port) {
					t.Fatalf("W5 minute %d: %+v", minute, found)
				}
				if found[0].TXT["tls"] != port {
					t.Fatalf("%s tls %q want %q", service, found[0].TXT["tls"], port)
				}
				found[0].TXT["hub_id"] = "callback-owned"
				found[0].Addrs[0] = netip.Addr{}
				if b.insts["hub a"].txt["hub_id"] != "a" || !b.insts["hub a"].reported.Addrs[0].IsValid() {
					t.Fatal("callback mutated cache")
				}
			}
		}
	}
}

// A legal pointer may refer to a previous pointer. Exercise the exact logical
// debit and verify that memoized labels survive reuse of the packet buffer.
func TestNameMemoReferencesAndBoundaries(t *testing.T) {
	rng := historyRand(0x092d7bc20b2d0bcb)
	for trial := range 128 {
		labels := name{"a.b", strings.Repeat("X", 1+rng.IntN(63))}
		key, err := labels.wireKey()
		if err != nil {
			t.Fatal(err)
		}
		first := []byte(key + "\x00")
		ptr := len(first)
		wire := append(first, 0xc0, 0, 0xc0, byte(ptr))
		d := nameDecoder{budget: 2 + 3 + 4}
		for i, start := range []int{0, ptr, ptr + 2} {
			got, next, err := d.readName(wire, start)
			if err != nil || !slices.Equal(got, labels) || next != []int{ptr, ptr + 2, ptr + 4}[i] {
				t.Fatalf("trial %d name %d: %q next %d, %v", trial, i, got, next, err)
			}
			if i == 2 {
				clear(wire)
				if !slices.Equal(got, labels) || d.budget != 0 {
					t.Fatalf("trial %d mutable result %q budget %d", trial, got, d.budget)
				}
			}
		}
	}
}

func TestHostIndexTracksMovesAndSharedAddresses(t *testing.T) {
	f := newFixture(t)
	b := newBrowser(f.typ, "")
	now := time.Unix(10000, 0)
	second := f.srv
	second.name = append(name{"Hub B"}, f.typ...)
	f.srv.target = name{"lab.a", "local"}
	second.target = name{"LAB.A", "LOCAL"}
	ip := f.ll
	ip.name = f.srv.target
	found, _ := b.apply(resp(f.srv, second, ip), "link0", now)
	if len(found) != 2 || len(b.hosts) != 1 {
		t.Fatalf("shared host: %+v", found)
	}
	second.target = name{"lab", "a", "local"}
	b.apply(resp(second), "link0", now)
	found, _ = b.apply(resp(ip), "link1", now)
	if len(found) != 1 || found[0].Instance != "Hub A" || len(found[0].Addrs) != 2 {
		t.Fatalf("moved host received old address: %+v", found)
	}
	ip.name = second.target
	found, _ = b.apply(resp(ip), "link2", now)
	if len(found) != 1 || found[0].Instance != "Hub B" || found[0].Addrs[0].Zone() != "link2" {
		t.Fatalf("address on new host: %+v", found)
	}
	bye := second
	bye.ttl = 0
	b.apply(resp(bye), "", now)
	if len(b.hosts) != 1 || len(b.sweep(now.Add(2*time.Minute))) != 1 || len(b.hosts) != 0 {
		t.Fatal("reverse host index survived goodbye or expiry")
	}
}

// MDNS-DECODER-BUDGET (#2892, #3333). When a prefix makes a cached suffix
// too long, charge the valid steps in order, including inside skipped RDATA.
func TestNameMemoLengthAndBudgetErrorOrder(t *testing.T) {
	label := strings.Repeat("x", maxLabel)
	tail, err := (name{label, label, label}).wireKey()
	if err != nil {
		t.Fatal(err)
	}
	p := append([]byte(tail), 0)
	start := len(p)
	p = append(p, byte(len(label)))
	p = append(p, label...)
	p = append(p, 0xc0, 0)
	for _, tc := range []struct {
		budget, left int
		err          error
	}{
		{3, -1, errNameBudget}, {4, 0, errMalformed}, {5, 1, errMalformed},
	} {
		d := nameDecoder{budget: 3}
		if _, _, err := d.readName(p, 0); err != nil {
			t.Fatal(err)
		}
		d.budget = tc.budget
		if _, _, err := d.readName(p, start); err != tc.err || d.budget != tc.left {
			t.Fatalf("budget %d: %v left %d, want %v left %d", tc.budget, err, d.budget, tc.err, tc.left)
		}
	}
}
