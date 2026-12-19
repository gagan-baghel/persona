package cachewarm

import "bytes"

// Cloud Code reports usage at the end of a stream, not in message_start.
type cloudResponseTap struct {
	p                   *Proxy
	c                   *captured
	valid, stream, done bool
	buf                 []byte
	scanned             int
}

func (t *cloudResponseTap) capture(data []byte) {
	_, u, ok := t.p.provider().usage(data, t.stream)
	if !ok {
		return
	}
	p := t.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.blocked || t.c == nil || t.c.generation != p.generation {
		return
	}
	c := *t.c
	c.promptTokens = u.Prompt
	if p.last != nil && c.sessionID == p.last.sessionID && c.at.Before(p.last.at) {
		return
	}
	if last := p.last; last != nil && (c.sessionID == "" || c.sessionID != last.sessionID) && c.promptTokens <= last.promptTokens {
		return
	}
	p.commitLocked(&c)
}
func (t *cloudResponseTap) Write(v []byte) (int, error) {
	n := len(v)
	if !t.valid || t.done {
		return n, nil
	}
	t.scanned += n
	if t.scanned > bodyMost {
		t.done = true
		t.buf = nil
		return n, nil
	}
	if !t.stream {
		if len(t.buf)+n > 1<<20 {
			t.done = true
			t.buf = nil
			return n, nil
		}
		t.buf = append(t.buf, v...)
		t.capture(t.buf)
		return n, nil
	}
	for len(v) > 0 {
		i := bytes.IndexByte(v, '\n')
		if i < 0 {
			if len(t.buf)+len(v) <= 1<<20 {
				t.buf = append(t.buf, v...)
			} else {
				t.done = true
				t.buf = nil
			}
			break
		}
		if len(t.buf)+i > 1<<20 {
			t.done = true
			t.buf = nil
			break
		}
		t.buf = append(t.buf, v[:i]...)
		line := bytes.TrimSpace(t.buf)
		if bytes.HasPrefix(line, []byte("data:")) {
			t.capture(bytes.TrimSpace(line[5:]))
		}
		t.buf = nil
		v = v[i+1:]
	}
	return n, nil
}
