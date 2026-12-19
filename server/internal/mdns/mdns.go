// Package mdns advertises and browses DNS-SD services over IPv4 and IPv6 multicast, with on-link legacy unicast replies.
package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Service is what this host advertises.
type Service struct {
	Instance string            // unique instance label, e.g. the hub_id (UTF-8, <= 63 bytes; longer is cut)
	Type     string            // e.g. "_persona-hub._tcp" (without ".local.")
	Host     string            // host label without ".local.", e.g. "persona-1a2b3c4d"; empty: derived from Instance
	Port     int               // 1..65535
	TXT      map[string]string // key=value pairs; keep it small (each pair <= 255 bytes, keys printable ASCII without '=')
}

// Entry is one instance seen on the network.
type Entry struct {
	Instance string            // the raw instance label (may contain spaces and dots; nothing escaped)
	Host     string            // e.g. "persona-1a2b3c4d.local." (presentation format: '.' and '\' escaped, space as \032)
	Addrs    []netip.Addr      // A / AAAA seen for Host, sorted (IPv6 link-local carries the receiving interface as zone)
	Port     int               // from the SRV record
	TXT      map[string]string // keys lowercased; a string without '=' is a key with an empty value
	TTL      time.Duration     // from the records; 0 means a goodbye (the instance left or its records expired)
	Seen     time.Time         // when its records last arrived
}

// Options configures Run.
type Options struct {
	Advertise  *Service                         // nil: browse only
	Browse     string                           // service type to look for; "" = don't browse
	Found      func(Entry)                      // called (from Run's goroutine; must not block long) whenever an instance's records arrive or change, and with TTL 0 on goodbye
	Renewed    func(Entry)                      // optional recipient of unchanged lease renewals; defaults to Found
	Interfaces []net.Interface                  // nil: every up, running, multicast-capable interface that is neither loopback nor point-to-point (re-checked every minute)
	QueryEvery time.Duration                    // how often to send a browse query; default 60s, at least 1s (first query at once, a second after 1s)
	Logf       func(format string, args ...any) // nil: silent; may be called from several goroutines
}

const (
	mdnsPort    = 5353
	closeLinger = 50 * time.Millisecond
)

var (
	groupV4 = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: mdnsPort}
	groupV6 = &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: mdnsPort}
)

// Run advertises and browses until cancellation, then sends goodbyes and closes both sockets.
func Run(ctx context.Context, o Options) error {
	r, err := newRunner(o)
	if err != nil {
		return err
	}
	if err := r.listen(); err != nil {
		return err
	}
	defer r.stop()
	if r.p4 != nil {
		r.wg.Go(func() { readSocket(r, false, r.p4.ReadFrom, func(cm *ipv4.ControlMessage) int { return cm.IfIndex }) })
	}
	if r.p6 != nil {
		r.wg.Go(func() { readSocket(r, true, r.p6.ReadFrom, func(cm *ipv6.ControlMessage) int { return cm.IfIndex }) })
	}
	r.loop(ctx)
	return nil
}

type runner struct {
	o           Options
	svc         *served  // nil: not advertising
	br          *browser // nil: not browsing
	browseQuery []byte   // immutable across periodic queries and new memberships
	logf        func(string, ...any)

	readAddrs func(*net.Interface) []netip.Addr // ifaceAddrs; tests count the reads

	p4 *ipv4.PacketConn
	p6 *ipv6.PacketConn

	pkts chan packet
	done chan struct{}
	wg   sync.WaitGroup

	// The legacy unicast reply path; tests replace both.
	prefixes func(*net.Interface) []netip.Prefix             // ifacePrefixes
	unicast  func(b []byte, v6 bool, dst *net.UDPAddr) error // writeTo

	// Owned by the loop goroutine.
	links     map[int]*link     // by interface index
	logged    map[string]string // last error logged per key, so a persistent one is logged once
	recent    map[recentKey]time.Time
	nextPrune time.Time
	lastSend  time.Time
}

// link is an interface the group is joined on.
type link struct {
	ifi      net.Interface
	on4, on6 bool
}

// recentKey limits replies per interface and family, or per legacy unicast sender.
type recentKey struct {
	ifindex int
	v6      bool
	want    asked
	src     netip.Addr // the sender of a legacy unicast query; zero for multicast
}

type packet struct {
	data    []byte
	ifindex int // 0: unknown
	src     *net.UDPAddr
	v6      bool
}

func newRunner(o Options) (*runner, error) {
	r := &runner{o: o, logf: o.Logf, readAddrs: ifaceAddrs, prefixes: ifacePrefixes,
		pkts: make(chan packet, 64), done: make(chan struct{}),
		links: map[int]*link{}, logged: map[string]string{}}
	if r.logf == nil {
		r.logf = func(string, ...any) {}
	}
	r.unicast = r.writeTo
	var err error
	if o.Advertise != nil {
		r.svc, err = newServed(*o.Advertise)
		if err != nil {
			return nil, err
		}
	}
	if o.Browse != "" {
		typ, err := parseType(o.Browse)
		if err != nil {
			return nil, err
		}
		self := ""
		if r.svc != nil && r.svc.typ.equal(typ) {
			self = r.svc.instance
		}
		r.br = newBrowser(typ, self)
		r.br.renewed = o.Renewed
		if r.br.renewed == nil {
			r.br.renewed = o.Found
		}
		r.browseQuery, err = packMessage(&message{questions: []question{{typ, typePTR, classIN}}})
		if err != nil {
			return nil, err
		}
	}
	if r.svc == nil && r.br == nil {
		return nil, errors.New("mdns: nothing to advertise or browse")
	}
	if r.o.QueryEvery <= 0 {
		r.o.QueryEvery = time.Minute
	}
	r.o.QueryEvery = max(r.o.QueryEvery, time.Second)
	return r, nil
}

func (r *runner) listen() error {
	lc := net.ListenConfig{Control: reuseControl}
	ctx := context.Background()
	port := ":" + strconv.Itoa(mdnsPort)
	var failed [2]error
	for i, network := range [...]string{"udp4", "udp6"} {
		v6 := i == 1
		fam := family(v6)
		raw, err := lc.ListenPacket(ctx, network, port)
		if err != nil {
			failed[i] = err
			r.logf("mdns: %s: %v", fam, err)
			continue
		}
		var ctrl, limit, loop error
		option := "ttl"
		if v6 {
			r.p6 = ipv6.NewPacketConn(raw)
			ctrl = r.p6.SetControlMessage(ipv6.FlagInterface, true)
			limit, loop = r.p6.SetMulticastHopLimit(255), r.p6.SetMulticastLoopback(true)
			option = "hop limit"
		} else {
			r.p4 = ipv4.NewPacketConn(raw)
			ctrl = r.p4.SetControlMessage(ipv4.FlagInterface, true)
			limit, loop = r.p4.SetMulticastTTL(255), r.p4.SetMulticastLoopback(true)
		}
		if ctrl != nil {
			r.logf("mdns: %s: no receiving interface, queries go unanswered: %v", fam, ctrl)
		}
		r.note(fam+" "+option, limit)
		r.note(fam+" loopback", loop)
	}
	if r.p4 == nil && r.p6 == nil {
		return fmt.Errorf("mdns: no multicast socket (ipv4: %v; ipv6: %v)", failed[0], failed[1])
	}
	return nil
}

func (r *runner) stop() {
	close(r.done)
	if r.p4 != nil {
		r.p4.Close()
	}
	if r.p6 != nil {
		r.p6.Close()
	}
	r.wg.Wait()
}

// readSocket copies only relevant datagrams off the receiving socket.
func readSocket[C any](r *runner, v6 bool, read func([]byte) (int, *C, net.Addr, error), index func(*C) int) {
	buf := make([]byte, maxPacket+1) // one spare byte distinguishes oversized datagrams
	for {
		n, cm, src, err := read(buf)
		if err != nil {
			select {
			case <-r.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			r.logf("mdns: read %s: %v", family(v6), err)
			select {
			case <-r.done:
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		ua, ok := src.(*net.UDPAddr)
		if !ok || !r.interested(buf[:n], ua) {
			continue
		}
		p := packet{data: slices.Clone(buf[:n]), src: ua, v6: v6}
		if cm != nil {
			p.ifindex = index(cm)
		}
		select {
		case r.pkts <- p:
		case <-r.done:
			return
		default: // the loop is behind: drop rather than stall the socket
		}
	}
}

func (r *runner) loop(ctx context.Context) {
	r.refreshLinks()
	now := time.Now()
	nextLinks := now.Add(time.Minute)
	var nextAnnounce, nextQuery time.Time
	if r.svc != nil {
		nextAnnounce = now
	}
	if r.br != nil {
		nextQuery = now
	}
	firstAnnounce, queryDelay := true, time.Second
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			if r.svc != nil {
				r.announce(r.allLinks(), 0)
			}
			// Let the last multicast loop back before closing the macOS socket.
			if d := closeLinger - time.Since(r.lastSend); d > 0 {
				time.Sleep(d) // sleep-ok: allow the final multicast to leave before closing
			}
			return
		case p := <-r.pkts:
			r.handle(p, time.Now())
		case <-timer.C:
		}
		now = time.Now()
		if !nextAnnounce.IsZero() && !now.Before(nextAnnounce) {
			r.announce(r.allLinks(), recordTTL)
			nextAnnounce = time.Time{}
			if firstAnnounce {
				nextAnnounce, firstAnnounce = now.Add(time.Second), false
			}
		}
		if !nextQuery.IsZero() && !now.Before(nextQuery) {
			r.query(r.allLinks(), r.browseQuery)
			nextQuery, queryDelay = now.Add(queryDelay), r.o.QueryEvery
		}
		if !now.Before(nextLinks) {
			if fresh := r.refreshLinks(); len(fresh) > 0 {
				if r.svc != nil {
					r.announce(fresh, recordTTL)
				}
				if r.br != nil {
					r.query(fresh, r.browseQuery)
				}
			}
			nextLinks = now.Add(time.Minute)
		}
		next := earlier(nextLinks, earlier(nextAnnounce, nextQuery))
		if r.br != nil {
			r.report(r.br.sweep(now))
			next = earlier(next, r.br.next())
		}
		timer.Reset(max(time.Until(next), 0))
	}
}

// Reject unrelated direct labels before copying a datagram; compressed names need full decoding.
func (r *runner) interested(msg []byte, src *net.UDPAddr) bool {
	if len(msg) < 12 || len(msg) > maxPacket || msg[2]&byte(opcodeMask>>8) != 0 {
		return false
	}
	if msg[2]&byte(flagResponse>>8) != 0 {
		return r.br != nil && src.Port == mdnsPort
	}
	s := r.svc
	if s == nil {
		return false
	}
	off := 12
	for left := binary.BigEndian.Uint16(msg[4:]); left > 0 && off < len(msg); left-- {
		n := int(msg[off])
		if n >= 0xc0 {
			return true
		}
		if n > maxLabel || off+1+n > len(msg) {
			return false
		}
		label := msg[off+1 : off+1+n]
		if asciiEqualFold(string(label), s.typ[0]) || asciiEqualFold(string(label), s.instance) ||
			asciiEqualFold(string(label), s.host[0]) || asciiEqualFold(string(label), metaName[0]) {
			return true
		}
		if left == 1 {
			return false
		}
		for off < len(msg) {
			n = int(msg[off])
			off++
			if n == 0 {
				break
			}
			if n >= 0xc0 {
				off++
				break
			}
			if n > maxLabel {
				return false
			}
			off += n
		}
		off += 4 // QTYPE and QCLASS
	}
	return false
}

func (r *runner) handle(p packet, now time.Time) {
	l := r.links[p.ifindex]
	if (l == nil && p.ifindex != 0) || !r.interested(p.data, p.src) {
		return // an interface we do not serve (Linux delivers every interface's multicast to a wildcard socket)
	}
	m, err := unpackMessage(p.data)
	if err != nil {
		return
	}
	if !m.isResponse() {
		if l != nil {
			r.answer(l, p, m, now)
		}
		return
	}
	zone := ""
	if l != nil {
		zone = l.ifi.Name
	}
	found, follow := r.br.apply(m, zone, now)
	r.report(found)
	if len(follow) > 0 {
		links := []*link{l}
		if l == nil {
			links = r.allLinks()
		}
		b, err := packMessage(&message{questions: follow})
		if err != nil {
			r.note("pack query", err)
		} else {
			r.query(links, b)
		}
	}
}

func (r *runner) answer(l *link, p packet, m *message, now time.Time) {
	want := r.svc.match(m.questions)
	if want == (asked{}) {
		return
	}
	legacy := p.src.Port != mdnsPort
	key := recentKey{ifindex: l.ifi.Index, v6: p.v6, want: want}
	if legacy {
		// RFC 6762 §§5.5, 11: only reply to a legacy querier on this link.
		src := p.src.AddrPort().Addr().Unmap().WithZone("")
		if !src.IsValid() || !onLink(src, r.prefixes(&l.ifi)) {
			return
		}
		key = recentKey{want: want, src: src}
	}
	if r.answeredRecently(key, now) {
		return
	}
	var addrs []netip.Addr
	if want.needsAddrs() {
		addrs = r.readAddrs(&l.ifi)
	}
	ans, add := r.svc.build(want, addrs, recordTTL)
	if len(ans) == 0 {
		return
	}
	reply := &message{flags: flagResponse | flagAA, answers: ans, additionals: add}
	if legacy {
		// RFC 6762 §6.7: echo id and questions, clamp TTL, clear cache-flush and QU.
		reply.id, reply.questions = m.id, m.questions
		for i := range reply.questions {
			reply.questions[i].class &^= topBit
		}
		for _, section := range [][]record{ans, add} {
			for i := range section {
				section[i].ttl = min(section[i].ttl, 10)
				section[i].class &^= topBit
			}
		}
	}
	b, err := packMessage(reply)
	if err != nil {
		key := "pack answer"
		if legacy {
			key = "pack reply"
		}
		r.note(key, err)
	} else if legacy {
		r.note("unicast reply", r.unicast(b, p.v6, p.src))
	} else {
		r.send(l, p.v6, b)
	}
}

// onLink accepts IPv6 link-local peers and addresses within a receiving interface prefix.
func onLink(src netip.Addr, prefixes []netip.Prefix) bool {
	if src.Is6() && src.IsLinkLocalUnicast() {
		return true
	}
	for _, pfx := range prefixes {
		if pfx.Contains(src) {
			return true
		}
	}
	return false
}

// writeTo sends b to dst from the socket of its family.
func (r *runner) writeTo(b []byte, v6 bool, dst *net.UDPAddr) error {
	var err error
	if v6 {
		_, err = r.p6.WriteTo(b, nil, dst)
	} else {
		_, err = r.p4.WriteTo(b, nil, dst)
	}
	return err
}

// Suppress only repeats of the same answer. Prune old bursts at most once per second.
func (r *runner) answeredRecently(key recentKey, now time.Time) bool {
	if at, ok := r.recent[key]; ok && now.Sub(at) < time.Second {
		return true
	}
	if len(r.recent) > 64 && !now.Before(r.nextPrune) {
		for k, at := range r.recent {
			if now.Sub(at) >= time.Second {
				delete(r.recent, k)
			}
		}
		r.nextPrune = now.Add(time.Second)
	}
	if r.recent == nil {
		r.recent = make(map[recentKey]time.Time)
	}
	r.recent[key] = now
	return false
}

func (r *runner) report(es []Entry) {
	if r.o.Found == nil {
		return
	}
	for _, e := range es {
		r.o.Found(e)
	}
}

// announce multicasts the service on links, each with its own addresses (ttl 0: goodbye).
func (r *runner) announce(links []*link, ttl uint32) {
	r.sendLinks(links, func(l *link) []byte {
		b, err := r.svc.response(r.readAddrs(&l.ifi), ttl)
		r.note("pack announcement", err)
		return b
	})
}

func (r *runner) query(links []*link, b []byte) {
	r.note("pack query", nil)
	r.sendLinks(links, func(*link) []byte { return b })
}

func (r *runner) sendLinks(links []*link, build func(*link) []byte) {
	for _, l := range links {
		if !l.on4 && !l.on6 {
			continue
		}
		b := build(l)
		if b == nil {
			continue
		}
		if l.on4 {
			r.send(l, false, b)
		}
		if l.on6 {
			r.send(l, true, b)
		}
	}
}

func (r *runner) send(l *link, v6 bool, b []byte) {
	socket, group, _ := r.membership(l, v6)
	err := socket.SetMulticastInterface(&l.ifi)
	if err == nil {
		err = r.writeTo(b, v6, group)
	}
	r.lastSend = time.Now()
	r.note("send "+family(v6)+" on "+l.ifi.Name, err)
}

func (r *runner) allLinks() []*link {
	out := slices.AppendSeq(make([]*link, 0, len(r.links)), maps.Values(r.links))
	slices.SortFunc(out, func(a, b *link) int { return a.ifi.Index - b.ifi.Index })
	return out
}

func (r *runner) candidates() []net.Interface {
	if r.o.Interfaces != nil {
		return r.o.Interfaces
	}
	all, err := net.Interfaces()
	r.note("list interfaces", err)
	const required = net.FlagUp | net.FlagRunning | net.FlagMulticast
	return slices.DeleteFunc(all, func(ifi net.Interface) bool {
		return ifi.Flags&required != required || ifi.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0
	})
}

// refreshLinks reconciles multicast memberships and returns newly joined links.
func (r *runner) refreshLinks() (fresh []*link) {
	seen := map[int]bool{}
	for _, ifi := range r.candidates() {
		seen[ifi.Index] = true
		l := r.links[ifi.Index]
		if l == nil {
			l = &link{}
			r.links[ifi.Index] = l
		}
		l.ifi = ifi
		has4, has6 := false, false
		for _, a := range r.readAddrs(&ifi) {
			has4, has6 = has4 || a.Is4(), has6 || !a.Is4()
		}
		n4 := r.join(l, false, has4)
		n6 := r.join(l, true, has6)
		if n4 || n6 {
			fresh = append(fresh, l)
		}
	}
	for idx, l := range r.links {
		if !seen[idx] {
			r.join(l, false, false)
			r.join(l, true, false)
			delete(r.links, idx)
		}
	}
	return fresh
}

type multicastSocket interface {
	SetMulticastInterface(*net.Interface) error
	JoinGroup(*net.Interface, net.Addr) error
	LeaveGroup(*net.Interface, net.Addr) error
}

func (r *runner) membership(l *link, v6 bool) (multicastSocket, *net.UDPAddr, *bool) {
	if v6 {
		return r.p6, groupV6, &l.on6
	}
	return r.p4, groupV4, &l.on4
}

// Rejoin on refresh to repair dropped memberships; EADDRINUSE indicates an existing one.
func (r *runner) join(l *link, v6, want bool) bool {
	if (v6 && r.p6 == nil) || (!v6 && r.p4 == nil) {
		return false
	}
	socket, group, on := r.membership(l, v6)
	if !want {
		if *on {
			_ = socket.LeaveGroup(&l.ifi, group)
			*on = false
		}
		return false
	}
	err := socket.JoinGroup(&l.ifi, group)
	key := "join " + family(v6) + " on " + l.ifi.Name
	fresh := err == nil
	if errors.Is(err, syscall.EADDRINUSE) {
		err = nil // existing membership
	}
	*on = err == nil
	r.note(key, err)
	return fresh
}

// note logs err under key unless the same error was the last one logged for it; nil clears the key.
func (r *runner) note(key string, err error) {
	if err == nil {
		delete(r.logged, key)
		return
	}
	msg := err.Error()
	if r.logged[key] == msg {
		return
	}
	r.logged[key] = msg
	r.logf("mdns: %s: %v", key, err)
}

// interfaceIPs yields addresses and their kernel masks; a bare IP has no prefix.
func interfaceIPs(ifi *net.Interface) iter.Seq2[netip.Addr, net.IPMask] {
	return func(yield func(netip.Addr, net.IPMask) bool) {
		addrs, err := ifi.Addrs()
		if err != nil {
			return
		}
		for _, a := range addrs {
			var ip net.IP
			var mask net.IPMask
			switch v := a.(type) {
			case *net.IPNet:
				ip, mask = v.IP, v.Mask
			case *net.IPAddr:
				ip = v.IP
			}
			if addr, ok := netip.AddrFromSlice(ip); ok && !yield(addr.Unmap(), mask) {
				return
			}
		}
	}
}

func ifaceAddrs(ifi *net.Interface) (out []netip.Addr) {
	for addr := range interfaceIPs(ifi) {
		if !addr.IsLoopback() && !addr.IsUnspecified() {
			out = append(out, addr)
		}
	}
	return out
}

func ifacePrefixes(ifi *net.Interface) (out []netip.Prefix) {
	for addr, mask := range interfaceIPs(ifi) {
		if ones, bits := mask.Size(); bits == addr.BitLen() {
			out = append(out, netip.PrefixFrom(addr, ones))
		}
	}
	return out
}

func family(v6 bool) string {
	if v6 {
		return "ipv6"
	}
	return "ipv4"
}
