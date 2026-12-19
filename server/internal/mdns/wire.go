package mdns

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Raw DNS labels preserve dots inside service instance names.

const (
	typeA    uint16 = 1
	typePTR  uint16 = 12
	typeTXT  uint16 = 16
	typeAAAA uint16 = 28
	typeSRV  uint16 = 33
	typeANY  uint16 = 255

	classIN   uint16 = 1
	classANY  uint16 = 255
	classMask uint16 = 0x7fff
	// topBit is the cache-flush bit on a record's class and the unicast-response (QU) bit on a question's class.
	topBit uint16 = 0x8000

	flagResponse uint16 = 0x8000
	flagAA       uint16 = 0x0400
	opcodeMask   uint16 = 0x7800

	maxPacket   = 9000 // RFC 6762 §17
	maxLabel    = 63
	maxNameWire = 255
)

var (
	errMalformed = errors.New("mdns: malformed message")
	errTooBig    = errors.New("mdns: message too big")
	// Bound all label and pointer work by the packet length.
	errNameBudget = fmt.Errorf("%w: names read too many labels and compression pointers", errMalformed)
)

// name holds unescaped labels, most specific first, without the root.
type name []string

func (n name) equal(m name) bool { return slices.EqualFunc(n, m, asciiEqualFold) }

// wireKey builds every compression suffix from one immutable, exact-case string.
func (n name) wireKey() (string, error) {
	var raw [maxNameWire - 1]byte // the trailing root is implicit
	size := 0
	for _, label := range n {
		if len(label) == 0 || len(label) > maxLabel {
			return "", errors.New("mdns: bad label length in " + strconv.Quote(n.String()))
		}
		end := size + 1 + len(label)
		if end <= len(raw) {
			raw[size] = byte(len(label))
			copy(raw[size+1:end], label)
		}
		size = end
	}
	if size > len(raw) {
		return "", errors.New("mdns: name too long: " + strconv.Quote(n.String()))
	}
	return string(raw[:size]), nil
}

// String escapes label separators and control bytes in DNS presentation format.
func (n name) String() string {
	if len(n) == 0 {
		return "."
	}
	var b strings.Builder
	for _, s := range n {
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch {
			case c == '.' || c == '\\':
				b.WriteByte('\\')
				b.WriteByte(c)
			case c <= ' ' || c == 0x7f:
				b.WriteByte('\\')
				b.WriteByte('0' + c/100)
				b.WriteByte('0' + c/10%10)
				b.WriteByte('0' + c%10)
			default:
				b.WriteByte(c)
			}
		}
		b.WriteByte('.')
	}
	return b.String()
}

func foldByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// DNS folds only ASCII letters (RFC 6762 §16).
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if foldByte(s[i]) != s[i] {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				b[j] = foldByte(b[j])
			}
			return string(b)
		}
	}
	return s
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if foldByte(a[i]) != foldByte(b[i]) {
			return false
		}
	}
	return true
}

type question struct {
	name  name
	typ   uint16
	class uint16 // with the QU bit
}

// record is one resource record; which rdata fields matter depends on typ.
type record struct {
	name  name
	typ   uint16
	class uint16 // with the cache-flush bit
	ttl   uint32

	target name       // PTR, SRV
	port   uint16     // SRV
	txt    string     // validated TXT RDATA, a sequence of length-prefixed strings
	addr   netip.Addr // A, AAAA
}

type message struct {
	id, flags                         uint16
	questions                         []question
	answers, authorities, additionals []record
}

func (m *message) isResponse() bool { return m.flags&flagResponse != 0 }

// builder packs a message, compressing repeated name suffixes.
type builder struct {
	buf  []byte
	comp map[string]int // exact wire form of a suffix -> its offset
}

func (b *builder) u16(v uint16) { b.buf = binary.BigEndian.AppendUint16(b.buf, v) }
func (b *builder) u32(v uint32) { b.buf = binary.BigEndian.AppendUint32(b.buf, v) }

func (b *builder) name(n name) error {
	key, err := n.wireKey()
	if err != nil {
		return err
	}
	if b.comp == nil {
		b.comp = make(map[string]int, len(n))
	} // A validated name contributes at most one suffix per label.
	for _, label := range n {
		if off, ok := b.comp[key]; ok {
			b.u16(0xC000 | uint16(off))
			return nil
		}
		if len(b.buf) <= 0x3fff {
			b.comp[key] = len(b.buf)
		}
		size := 1 + len(label)
		b.buf = append(b.buf, key[:size]...)
		key = key[size:]
	}
	b.buf = append(b.buf, 0)
	return nil
}

func (b *builder) record(r *record) error {
	if err := b.name(r.name); err != nil {
		return err
	}
	b.u16(r.typ)
	b.u16(r.class)
	b.u32(r.ttl)
	at := len(b.buf)
	b.u16(0) // rdlength, patched below
	switch r.typ {
	case typeA:
		a := r.addr.Unmap()
		if !a.Is4() {
			return errors.New("mdns: A record needs an IPv4 address")
		}
		v := a.As4()
		b.buf = append(b.buf, v[:]...)
	case typeAAAA:
		if !r.addr.Is6() || r.addr.Is4In6() {
			return errors.New("mdns: AAAA record needs an IPv6 address")
		}
		v := r.addr.As16()
		b.buf = append(b.buf, v[:]...)
	case typePTR, typeSRV:
		if r.typ == typeSRV {
			b.u32(0) // zero priority and weight
			b.u16(r.port)
		}
		if err := b.name(r.target); err != nil {
			return err
		}
	case typeTXT:
		if len(r.txt) == 0 {
			b.buf = append(b.buf, 0) // RFC 6763 §6.1: an empty TXT record holds one empty string
		}
		b.buf = append(b.buf, r.txt...)
	default:
		return errors.New("mdns: cannot pack record type " + strconv.Itoa(int(r.typ)))
	}
	rdlen := len(b.buf) - at - 2
	if rdlen > 0xffff {
		return errTooBig
	}
	binary.BigEndian.PutUint16(b.buf[at:], uint16(rdlen))
	return nil
}

func packMessage(m *message) ([]byte, error) {
	b := builder{buf: make([]byte, 0, 512)}
	b.u16(m.id)
	b.u16(m.flags)
	for _, n := range []int{len(m.questions), len(m.answers), len(m.authorities), len(m.additionals)} {
		if n > 0xffff {
			return nil, errTooBig
		}
		b.u16(uint16(n))
	}
	for _, q := range m.questions {
		if err := b.name(q.name); err != nil {
			return nil, err
		}
		b.u16(q.typ)
		b.u16(q.class)
	}
	for _, sec := range [][]record{m.answers, m.authorities, m.additionals} {
		for i := range sec {
			if err := b.record(&sec[i]); err != nil {
				return nil, err
			}
		}
	}
	if len(b.buf) > maxPacket {
		return nil, errTooBig
	}
	return b.buf, nil
}

// Each memo tracks the furthest byte read so cached names respect RDATA boundaries.
type suffix struct {
	at, limit, cost, size int
	labels                name
}

type nameDecoder struct {
	budget       int // one unit per label or pointer, including memoized work
	validateOnly bool
	memo         [16]suffix
	scratch      [maxNameWire]byte
}

// Cache both the name and its first pointer target.
func (d *nameDecoder) readName(msg []byte, off int) (name, int, error) {
	pos, run, next := off, off, 0
	size, count, initial := 0, 0, d.budget
	target, targetSize, targetCount, targetBudget := -1, 0, 0, 0
	var tail name
	prefixSize, limit := 0, 0
	for {
		if pos >= len(msg) {
			return nil, 0, errMalformed
		}
		c := int(msg[pos])
		switch {
		case c == 0:
			prefixSize, limit = size, max(limit, pos+1)
			if next == 0 {
				next = pos + 1
			}
		case c <= maxLabel:
			end := pos + 1 + c
			if end > len(msg) || size+1+c >= maxNameWire {
				return nil, 0, errMalformed
			}
			if d.budget--; d.budget < 0 {
				return nil, 0, errNameBudget
			}
			if !d.validateOnly {
				copy(d.scratch[size:], msg[pos:end])
			}
			size += c + 1
			count++
			pos = end
			continue
		case c >= 0xc0 && pos+1 < len(msg):
			ptr := (c&0x3f)<<8 | int(msg[pos+1])
			if ptr >= run {
				return nil, 0, errMalformed
			}
			if d.budget--; d.budget < 0 {
				return nil, 0, errNameBudget
			}
			limit = max(limit, pos+2)
			if next == 0 {
				next, target = pos+2, ptr
				targetSize, targetCount, targetBudget = size, count, d.budget
			}
			hit := &d.memo[ptr%len(d.memo)]
			// Walk an overlong suffix to preserve budget-error precedence.
			if hit.limit == 0 || hit.at != ptr || hit.limit > len(msg) || size+hit.size >= maxNameWire {
				pos, run = ptr, ptr
				continue
			}
			if d.budget -= hit.cost; d.budget < 0 {
				d.budget = -1
				return nil, 0, errNameBudget
			}
			tail = hit.labels
			limit = max(limit, hit.limit)
			if pos == off {
				// A single pointer must not evict its own cached target.
				if slot := &d.memo[off%len(d.memo)]; slot != hit {
					*slot = suffix{off, limit, hit.cost + 1, hit.size, tail}
				}
				return tail, next, nil
			}
			prefixSize = size
			size += hit.size
		default:
			return nil, 0, errMalformed
		}
		break
	}
	labels := tail
	if !d.validateOnly && count > 0 {
		// Freeze just the local labels. Shared suffixes already own their bytes.
		raw := string(d.scratch[:prefixSize])
		labels = make(name, count+len(tail))
		for i := range count {
			n := int(raw[0]) + 1
			labels[i], raw = raw[1:n], raw[n:]
		}
		copy(labels[count:], tail)
	}
	d.memo[off%len(d.memo)] = suffix{off, limit, initial - d.budget, size, labels}
	if target >= 0 {
		var suffixLabels name
		if !d.validateOnly {
			suffixLabels = labels[targetCount:]
		}
		d.memo[target%len(d.memo)] = suffix{target, limit, targetBudget - d.budget, size - targetSize, suffixLabels}
	}
	return labels, next, nil
}

// readRecord skips unsupported or malformed RDATA, propagating structural and budget errors.
func (d *nameDecoder) readRecord(msg []byte, off int) (r record, ok bool, next int, err error) {
	n, off, err := d.readName(msg, off)
	if err != nil {
		return record{}, false, 0, err
	}
	if off+10 > len(msg) {
		return record{}, false, 0, errMalformed
	}
	r = record{name: n, typ: binary.BigEndian.Uint16(msg[off:]), class: binary.BigEndian.Uint16(msg[off+2:]), ttl: binary.BigEndian.Uint32(msg[off+4:])}
	rd := off + 10
	end := rd + int(binary.BigEndian.Uint16(msg[off+8:]))
	if end > len(msg) {
		return record{}, false, 0, errMalformed
	}
	if r.class&classMask != classIN {
		return r, false, end, nil
	}
	switch r.typ {
	case typeA:
		if end-rd != 4 {
			return r, false, end, nil
		}
		r.addr = netip.AddrFrom4([4]byte(msg[rd:end]))
	case typeAAAA:
		if end-rd != 16 {
			return r, false, end, nil
		}
		r.addr = netip.AddrFrom16([16]byte(msg[rd:end]))
	case typePTR, typeSRV:
		if r.typ == typeSRV {
			if end-rd < 7 {
				return r, false, end, nil
			}
			r.port = binary.BigEndian.Uint16(msg[rd+4:])
			rd += 6
		}
		t, e, err := d.readName(msg[:end], rd)
		if err == errNameBudget {
			return record{}, false, 0, err
		}
		if err != nil || e != end {
			return r, false, end, nil
		}
		r.target = t
	case typeTXT:
		if rd == end {
			return r, false, end, nil
		}
		for p := rd; p < end; {
			p += 1 + int(msg[p])
			if p > end {
				return r, false, end, nil
			}
		}
		r.txt = string(msg[rd:end])
	default:
		return r, false, end, nil
	}
	return r, true, end, nil
}

// unpackMessage bounds cumulative label and pointer work by packet size.
func unpackMessage(msg []byte) (*message, error) {
	if len(msg) < 12 || len(msg) > maxPacket {
		return nil, errMalformed
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	// Validate large question sets before allocating their labels.
	if qd > 16 {
		d := nameDecoder{budget: len(msg), validateOnly: true}
		if _, err := d.questions(msg, qd, nil); err != nil {
			return nil, err
		}
	}
	m := &message{id: binary.BigEndian.Uint16(msg), flags: binary.BigEndian.Uint16(msg[2:])}
	d := nameDecoder{budget: len(msg)}
	off, err := d.questions(msg, qd, m)
	if err != nil {
		return nil, err
	}
	secs := [3]*[]record{&m.answers, &m.authorities, &m.additionals}
	for i, sec := range secs {
		for range binary.BigEndian.Uint16(msg[6+2*i:]) {
			r, ok, next, err := d.readRecord(msg, off)
			if err != nil {
				return nil, err
			}
			if ok {
				*sec = append(*sec, r)
			}
			off = next
		}
	}
	return m, nil
}

func (d *nameDecoder) questions(msg []byte, count int, m *message) (int, error) {
	off := 12
	for range count {
		n, next, err := d.readName(msg, off)
		if err != nil {
			return 0, err
		}
		if next+4 > len(msg) {
			return 0, errMalformed
		}
		if m != nil {
			if m.questions == nil {
				m.questions = make([]question, 0, count)
			}
			m.questions = append(m.questions, question{n, binary.BigEndian.Uint16(msg[next:]), binary.BigEndian.Uint16(msg[next+2:])})
		}
		off = next + 4
	}
	return off, nil
}
