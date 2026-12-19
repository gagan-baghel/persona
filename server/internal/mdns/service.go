package mdns

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"unicode/utf8"
)

// recordTTL is the advertised lifetime in seconds.
const recordTTL = 120

// metaName is the DNS-SD service type enumeration name (RFC 6763 §9).
var metaName = name{"_services", "_dns-sd", "_udp", "local"}

func trimLocal(s string) string {
	s = strings.TrimSuffix(s, ".")
	if i := len(s) - len(".local"); i >= 0 && asciiEqualFold(s[i:], ".local") {
		return s[:i]
	}
	return s
}

// parseType turns a service type such as "_persona-hub._tcp" (".local." optional) into its full name.
func parseType(s string) (name, error) {
	parts := strings.Split(trimLocal(s), ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("mdns: service type %q is not <_service>.<_tcp|_udp>", s)
	}
	for _, p := range parts {
		if len(p) < 2 || len(p) > maxLabel || p[0] != '_' {
			return nil, fmt.Errorf("mdns: bad service type label %q in %q", p, s)
		}
	}
	if proto := asciiLower(parts[1]); proto != "_tcp" && proto != "_udp" {
		return nil, fmt.Errorf("mdns: service type %q must end in _tcp or _udp", s)
	}
	return name{parts[0], parts[1], "local"}, nil
}

// cutLabel shortens s to at most max bytes without splitting a UTF-8 sequence.
func cutLabel(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != utf8.RuneError || size > 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// hostFromInstance builds one ASCII host label from a discovery instance.
func hostFromInstance(inst string) string {
	var b strings.Builder
	separator := false
	for i := range len(inst) {
		c := foldByte(inst[i])
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9') {
			separator = b.Len() > 0
			continue
		}
		if separator {
			b.WriteByte('-')
			separator = false
		}
		b.WriteByte(c)
	}
	h := b.String()
	switch {
	case h == "":
		return "persona"
	case h != "persona" && !strings.HasPrefix(h, "persona-"):
		h = "persona-" + h
	}
	return strings.TrimSuffix(cutLabel(h, maxLabel), "-")
}

// encodeTXT turns the map into sorted, length-prefixed "key=value" strings.
func encodeTXT(m map[string]string) (string, error) {
	keys := slices.AppendSeq(make([]string, 0, len(m)), maps.Keys(m))
	slices.Sort(keys)
	var out strings.Builder
	for _, k := range keys {
		if k == "" {
			return "", errors.New("mdns: empty TXT key")
		}
		for i := 0; i < len(k); i++ {
			if k[i] < 0x20 || k[i] > 0x7e || k[i] == '=' {
				return "", fmt.Errorf("mdns: TXT key %q must be printable ASCII without '='", k)
			}
		}
		s := k + "=" + m[k]
		if len(s) > 255 {
			return "", fmt.Errorf("mdns: TXT entry %q is longer than 255 bytes", k)
		}
		out.WriteByte(byte(len(s)))
		out.WriteString(s)
	}
	return out.String(), nil
}

// decodeTXT keeps the first value per ASCII-folded key, including bare keys.
func decodeTXT(txt string) map[string]string {
	m := make(map[string]string)
	for len(txt) > 0 {
		end := 1 + int(txt[0])
		k, v, _ := strings.Cut(txt[1:end], "=")
		txt = txt[end:]
		if k == "" {
			continue
		}
		k = asciiLower(k)
		if _, dup := m[k]; !dup {
			m[k] = v
		}
	}
	return m
}

// served is a validated Service with its DNS names.
type served struct {
	instance            string
	typ                 name // _persona-hub._tcp.local.
	inst                name // <instance>._persona-hub._tcp.local.
	host                name // <host>.local.
	ptr, meta, srv, txt record
}

func newServed(svc Service) (*served, error) {
	typ, err := parseType(svc.Type)
	if err != nil {
		return nil, err
	}
	inst := cutLabel(svc.Instance, maxLabel)
	if inst == "" {
		return nil, errors.New("mdns: empty instance name")
	}
	host := trimLocal(svc.Host)
	if svc.Host == "" {
		host = hostFromInstance(inst)
	}
	if host == "" {
		return nil, fmt.Errorf("mdns: empty host %q", svc.Host)
	}
	if strings.Contains(host, ".") || len(host) > maxLabel {
		return nil, fmt.Errorf("mdns: host %q must be a single label", svc.Host)
	}
	if svc.Port <= 0 || svc.Port > 0xffff {
		return nil, fmt.Errorf("mdns: bad port %d", svc.Port)
	}
	txt, err := encodeTXT(svc.TXT)
	if err != nil {
		return nil, err
	}
	s := &served{instance: inst, typ: typ, inst: append(name{inst}, typ...), host: name{host, "local"}}
	s.ptr = record{name: typ, typ: typePTR, class: classIN, target: s.inst}
	s.meta = record{name: metaName, typ: typePTR, class: classIN, target: typ}
	s.srv = record{name: s.inst, typ: typeSRV, class: classIN | topBit, port: uint16(svc.Port), target: s.host}
	s.txt = record{name: s.inst, typ: typeTXT, class: classIN | topBit, txt: txt}
	// Fail now rather than on every send if the records cannot be packed (too many or too long TXT entries).
	if _, err := s.response(nil, recordTTL); err != nil {
		return nil, err
	}
	return s, nil
}

// appendAddrs appends eligible, unzoned A and AAAA records.
func (s *served) appendAddrs(out []record, addrs []netip.Addr, ttl uint32, want4, want6 bool) []record {
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() {
			continue
		}
		switch {
		case a.Is4() && want4:
			out = append(out, record{name: s.host, typ: typeA, class: classIN | topBit, ttl: ttl, addr: a})
		case a.Is6() && want6:
			out = append(out, record{name: s.host, typ: typeAAAA, class: classIN | topBit, ttl: ttl, addr: a})
		}
	}
	return out
}

// response packs a PTR announcement with its service and address records.
func (s *served) response(addrs []netip.Addr, ttl uint32) ([]byte, error) {
	ans, add := s.build(asked{ptr: true}, addrs, ttl)
	return packMessage(&message{flags: flagResponse | flagAA, answers: ans, additionals: add})
}

// asked is the set of the service's records a query asks for.
type asked struct {
	ptr, meta, srv, txt, a4, a6 bool
}

// needsAddrs reports whether answers or additional records require interface addresses.
func (w asked) needsAddrs() bool { return w.ptr || w.srv || w.a4 || w.a6 }

// match classifies all questions before reading interface addresses.
func (s *served) match(qs []question) asked {
	var w asked
	for _, q := range qs {
		if c := q.class &^ topBit; c != classIN && c != classANY {
			continue
		}
		all := q.typ == typeANY
		switch {
		case q.name.equal(s.typ):
			w.ptr = w.ptr || q.typ == typePTR || all
		case q.name.equal(metaName):
			w.meta = w.meta || q.typ == typePTR || all
		case q.name.equal(s.inst):
			w.srv = w.srv || q.typ == typeSRV || all
			w.txt = w.txt || q.typ == typeTXT || all
		case q.name.equal(s.host):
			w.a4 = w.a4 || q.typ == typeA || all
			w.a6 = w.a6 || q.typ == typeAAAA || all
		}
	}
	return w
}

// build separates explicitly requested records from the additional records needed to resolve them.
func (s *served) build(w asked, addrs []netip.Addr, ttl uint32) (ans, add []record) {
	for _, part := range [...]struct {
		record        *record
		answer, extra bool
	}{
		{&s.ptr, w.ptr, false}, {&s.meta, w.meta, false}, {&s.srv, w.srv, w.ptr}, {&s.txt, w.txt, w.ptr},
	} {
		if part.answer || part.extra {
			r := *part.record
			r.ttl = ttl
			if part.answer {
				ans = append(ans, r)
			} else {
				add = append(add, r)
			}
		}
	}
	ans = s.appendAddrs(ans, addrs, ttl, w.a4, w.a6)
	if len(ans) == 0 {
		return nil, nil
	}
	if w.ptr || w.srv || w.a4 != w.a6 {
		add = s.appendAddrs(add, addrs, ttl, !w.a4, !w.a6)
	}
	return ans, add
}
