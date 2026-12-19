package mdns

import (
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"
)

const (
	maxInstances = 256            // instances cached per browser; more are ignored
	maxHostAddrs = 32             // addresses kept per instance
	maxTTL       = 24 * time.Hour // longer TTLs are cut, so a bogus record cannot pin an instance forever
	followEvery  = 5 * time.Second
)

// instRecords are the records one message carries for one instance of the browsed type.
type instRecords struct {
	label         string // the instance label as seen
	ptr, srv, txt *record
}

// group indexes answers and additionals by instance in first-seen order.
func group(m *message, typ name, addrs []*record) ([]*instRecords, []*record) {
	var insts []*instRecords
	byKey := map[string]*instRecords{}
	get := func(label string) *instRecords {
		k := asciiLower(label)
		g := byKey[k]
		if g == nil {
			g = &instRecords{label: label}
			byKey[k] = g
			insts = append(insts, g)
		}
		return g
	}
	for _, sec := range [][]record{m.answers, m.additionals} {
		for i := range sec {
			r := &sec[i]
			switch r.typ {
			case typePTR:
				if r.name.equal(typ) && len(r.target) == len(typ)+1 && r.target[1:].equal(typ) {
					get(r.target[0]).ptr = r
				}
			case typeSRV, typeTXT:
				if len(r.name) != len(typ)+1 || !r.name[1:].equal(typ) {
					continue
				}
				if r.typ == typeSRV && r.ttl > 0 && (r.port == 0 || len(r.target) == 0) {
					continue
				}
				g := get(r.name[0])
				if r.typ == typeSRV {
					g.srv = r
				} else {
					g.txt = r
				}
			case typeA, typeAAAA:
				addrs = append(addrs, r)
			}
		}
	}
	return insts, addrs
}

// gone reports whether the records say the instance left: its PTR or SRV came with TTL 0.
func (g *instRecords) gone() bool {
	return (g.ptr != nil && g.ptr.ttl == 0) || (g.srv != nil && g.srv.ttl == 0)
}

func clampTTL(ttl uint32) time.Duration {
	d := time.Duration(ttl) * time.Second
	return min(d, maxTTL)
}

// instance is what the browser knows about one instance, gathered over several messages.
type instance struct {
	label    string
	ttl      time.Duration
	expire   time.Time // the instance is dropped (and reported gone) after this
	host     name      // nil until an SRV arrives
	port     uint16
	txt      map[string]string
	rawTXT   string                   // immutable TXT RDATA, without the per-element slice
	addrs    map[netip.Addr]time.Time // address -> expiry
	seen     time.Time
	asked    time.Time // last follow-up query for missing records
	reported *Entry    // what Found last got; nil if never reported
}

func (in *instance) entry() Entry {
	e := Entry{Instance: in.label, Port: int(in.port), TXT: maps.Clone(in.txt), TTL: in.ttl, Seen: in.seen}
	if in.host != nil {
		e.Host = in.host.String()
	}
	e.Addrs = slices.SortedFunc(maps.Keys(in.addrs), netip.Addr.Compare)
	return e
}

func (in *instance) goodbye(now time.Time) Entry {
	e := in.entry()
	e.TTL = 0
	e.Seen = now
	return e
}

// sameContent compares what a caller cares about: not TTL or Seen.
func sameContent(a, b Entry) bool {
	return a.Instance == b.Instance && a.Host == b.Host && a.Port == b.Port &&
		slices.Equal(a.Addrs, b.Addrs) && maps.Equal(a.TXT, b.TXT)
}

// A single Run goroutine owns the discovery cache.
type browser struct {
	typ     name
	self    string // our own instance label, lowercased; its records are ignored
	insts   map[string]*instance
	hosts   map[hostKey][]*instance
	renewed func(Entry)
}

func newBrowser(typ name, self string) *browser {
	return &browser{typ: typ, self: asciiLower(self), insts: map[string]*instance{},
		hosts: map[hostKey][]*instance{}}
}

// Two-label hosts use folded labels directly; longer names use escaped presentation form.
type hostKey struct{ label, domain string }

func indexHost(n name) hostKey {
	if len(n) == 2 {
		return hostKey{asciiLower(n[0]), asciiLower(n[1])}
	}
	return hostKey{domain: asciiLower(n.String())}
}

func (b *browser) setHost(in *instance, host name) {
	if !in.host.equal(host) {
		if in.host != nil {
			k := indexHost(in.host)
			members := b.hosts[k]
			i := slices.Index(members, in)
			members = slices.Delete(members, i, i+1)
			if len(members) == 0 {
				delete(b.hosts, k)
			} else {
				b.hosts[k] = members
			}
			clear(in.addrs)
		}
		if host != nil {
			k := indexHost(host)
			b.hosts[k] = append(b.hosts[k], in)
		}
	}
	in.host = host
}

func (b *browser) forget(found []Entry, key string, in *instance, now time.Time) []Entry {
	if in.reported != nil {
		found = append(found, in.goodbye(now))
	}
	b.setHost(in, nil)
	delete(b.insts, key)
	return found
}

// The comparison snapshot is private. Found callbacks own their TXT and address slices.
func (in *instance) publish(e Entry) Entry {
	snapshot := e
	snapshot.TXT = in.txt // TXT maps are replaced, never edited in place
	in.reported = &snapshot
	e.Addrs = slices.Clone(e.Addrs)
	return e
}

// apply merges one response, scopes link-local addresses, and schedules reports and missing-record queries.
func (b *browser) apply(m *message, zone string, now time.Time) (found []Entry, follow []question) {
	var addrBuf [8]*record
	groups, addrs := group(m, b.typ, addrBuf[:0])
	touched := map[*instance]bool{}
	for _, g := range groups {
		key := asciiLower(g.label)
		if b.self != "" && key == b.self {
			continue
		}
		in := b.insts[key]
		pendingGoodbye := g.ptr == nil && g.srv == nil && g.txt.ttl == 0 && (in == nil || in.ttl == 0)
		if g.gone() || pendingGoodbye {
			if in != nil {
				found = b.forget(found, key, in, now)
			}
			continue
		}
		if in == nil {
			if len(b.insts) >= maxInstances {
				continue
			}
			in = &instance{addrs: map[netip.Addr]time.Time{}}
			b.insts[key] = in
		}
		changed := in.label != g.label
		in.label = g.label
		in.seen = now
		if in.ttl == 0 && (g.ptr != nil || g.srv != nil) {
			in.expire = now // first authoritative lifetime replaces any pending TXT expiry
		}
		for _, r := range []*record{g.srv, g.ptr} {
			if r != nil {
				in.ttl = clampTTL(r.ttl) // PTR supplies the public TTL when both are present
				in.expire = later(in.expire, now.Add(in.ttl))
			}
		}
		if g.srv != nil {
			changed = changed || !slices.Equal(in.host, g.srv.target) || in.port != g.srv.port
			b.setHost(in, g.srv.target)
			in.port = g.srv.port
		}
		if g.txt != nil {
			if g.txt.ttl == 0 {
				changed = changed || len(in.txt) != 0
				in.rawTXT, in.txt = "", nil
			} else {
				if in.rawTXT != g.txt.txt {
					txt := decodeTXT(g.txt.txt)
					changed = changed || !maps.Equal(in.txt, txt)
					in.rawTXT, in.txt = g.txt.txt, txt
				}
				if in.ttl == 0 {
					in.expire = later(in.expire, now.Add(clampTTL(g.txt.ttl)))
				}
			}
		}
		touched[in] = changed
	}
	for _, a := range addrs {
		addr := a.addr
		if addr.Is6() && addr.IsLinkLocalUnicast() && zone != "" {
			addr = addr.WithZone(zone)
		}
		for _, in := range b.hosts[indexHost(a.name)] {
			_, existed := in.addrs[addr]
			changed := false
			if a.ttl == 0 {
				if !existed {
					continue
				}
				delete(in.addrs, addr)
				changed = true
			} else if existed || len(in.addrs) < maxHostAddrs {
				in.addrs[addr] = now.Add(clampTTL(a.ttl))
				changed = !existed
			} else {
				continue
			}
			in.seen = now
			touched[in] = touched[in] || changed
		}
	}
	var missing []*instance
	for in, changed := range touched {
		if (in.host == nil || len(in.addrs) == 0) && now.Sub(in.asked) >= followEvery {
			in.asked = now
			missing = append(missing, in)
		}
		if in.host == nil {
			continue // not reportable until the SRV is known
		}
		if in.reported == nil || changed {
			if e := in.entry(); in.reported == nil || !sameContent(*in.reported, e) {
				found = append(found, in.publish(e))
				continue
			}
		}
		// Coalesce duplicate packets but renew the caller's lease while advertisements continue.
		if b.renewed != nil && now.Sub(in.reported.Seen) >= min(time.Minute, in.ttl/2) {
			in.reported.Seen, in.reported.TTL = in.seen, in.ttl
			e := *in.reported
			e.Addrs, e.TXT = slices.Clone(e.Addrs), maps.Clone(e.TXT)
			b.renewed(e)
		}
	}
	// A host shared by several instances needs just one A/AAAA query pair.
	slices.SortFunc(missing, func(a, b *instance) int { return strings.Compare(asciiLower(a.label), asciiLower(b.label)) })
	askedHosts := map[hostKey]bool{}
	for _, in := range missing {
		n, first, second := in.host, typeA, typeAAAA
		if n == nil {
			n, first, second = append(name{in.label}, b.typ...), typeSRV, typeTXT
		} else {
			key := indexHost(n)
			if askedHosts[key] {
				continue
			}
			askedHosts[key] = true
		}
		follow = append(follow, question{n, first, classIN}, question{n, second, classIN})
	}
	sortEntries(found)
	return found, follow
}

// sweep drops expired instances (reporting them gone) and expired addresses (reporting the change).
func (b *browser) sweep(now time.Time) (found []Entry) {
	for key, in := range b.insts {
		if !now.Before(in.expire) {
			found = b.forget(found, key, in, now)
			continue
		}
		changed := false
		for a, exp := range in.addrs {
			if !now.Before(exp) {
				delete(in.addrs, a)
				changed = true
			}
		}
		if changed && in.reported != nil {
			found = append(found, in.publish(in.entry()))
		}
	}
	sortEntries(found)
	return found
}

// next is when sweep has something to do; zero if nothing is cached.
func (b *browser) next() time.Time {
	var t time.Time
	for _, in := range b.insts {
		t = earlier(t, in.expire)
		for _, exp := range in.addrs {
			t = earlier(t, exp)
		}
	}
	return t
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// earlier returns the earlier of a and b, treating zero as "none".
func earlier(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func sortEntries(es []Entry) {
	slices.SortFunc(es, func(a, b Entry) int { return strings.Compare(a.Instance, b.Instance) })
}
