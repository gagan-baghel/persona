package runtimesdk

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	defaultSendDedupTTL  = 10 * time.Minute
	defaultSendDedupMax  = 500
	defaultEventDedupTTL = 5 * time.Minute
	defaultEventDedupMax = 1024
)

type sendDedupEntry struct {
	key     string
	at      time.Time
	done    chan struct{}
	res     SendResult
	err     error
	unknown bool
	settled bool
}

// sendDedup deduplicates inbound session.send / session.send_unseen calls by
// client_msg_id with the same semantics as integrations/runtime-sdk/lib/runtime.js:
// in-flight and completed results are shared within TTL; ordinary failures are
// evicted immediately so retries proceed; failures with data.delivered=="unknown"
// stay cached until superseded by session.send_unseen.
type sendDedup struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	entries map[string]*sendDedupEntry
	order   []string
}

func newSendDedup(ttl time.Duration, max int, now func() time.Time) *sendDedup {
	if ttl <= 0 {
		ttl = defaultSendDedupTTL
	}
	if max <= 0 {
		max = defaultSendDedupMax
	}
	if now == nil {
		now = time.Now
	}
	return &sendDedup{
		ttl:     ttl,
		max:     max,
		now:     now,
		entries: make(map[string]*sendDedupEntry),
	}
}

func (d *sendDedup) do(
	ctx context.Context,
	clientMsgID string,
	unseen bool,
	fn func(context.Context) (SendResult, error),
) (SendResult, error) {
	if clientMsgID == "" {
		return fn(ctx)
	}

	d.mu.Lock()
	if existing, ok := d.entries[clientMsgID]; ok {
		canSupersede := existing.settled && unseen && existing.unknown
		expired := existing.settled && d.now().Sub(existing.at) > d.ttl
		if canSupersede || expired {
			d.deleteLocked(clientMsgID)
		} else {
			d.mu.Unlock()
			select {
			case <-existing.done:
				return existing.res, existing.err
			case <-ctx.Done():
				return SendResult{}, ctx.Err()
			}
		}
	}

	entry := &sendDedupEntry{
		key:  clientMsgID,
		at:   d.now(),
		done: make(chan struct{}),
	}
	d.entries[clientMsgID] = entry
	d.order = append(d.order, clientMsgID)
	d.trimLocked(clientMsgID)
	d.mu.Unlock()

	var (
		res     SendResult
		err     error
		settled bool
	)
	defer func() {
		if settled {
			return
		}
		d.mu.Lock()
		entry.err = errors.New("runtimesdk: send handler panicked")
		entry.settled = true
		if d.entries[clientMsgID] == entry {
			d.deleteLocked(clientMsgID)
		}
		close(entry.done)
		d.mu.Unlock()
	}()

	res, err = fn(ctx)
	unknown := isDeliveredUnknown(err)

	d.mu.Lock()
	entry.res = res
	entry.err = err
	entry.unknown = unknown
	entry.settled = true
	settled = true
	if err != nil && !unknown && d.entries[clientMsgID] == entry {
		d.deleteLocked(clientMsgID)
	}
	d.trimLocked(clientMsgID)
	close(entry.done)
	d.mu.Unlock()

	return res, err
}

func (d *sendDedup) trimLocked(keep string) {
	if len(d.entries) <= d.max {
		return
	}
	for i := 0; i < len(d.order) && len(d.entries) > d.max; {
		k := d.order[i]
		e, ok := d.entries[k]
		if !ok {
			d.order = append(d.order[:i], d.order[i+1:]...)
			continue
		}
		if k == keep || !e.settled {
			i++
			continue
		}
		delete(d.entries, k)
		d.order = append(d.order[:i], d.order[i+1:]...)
	}
}

func (d *sendDedup) deleteLocked(key string) {
	delete(d.entries, key)
	for i, k := range d.order {
		if k == key {
			d.order = append(d.order[:i], d.order[i+1:]...)
			break
		}
	}
}

func isDeliveredUnknown(err error) bool {
	if err == nil {
		return false
	}
	var re *RPCError
	if !errors.As(err, &re) || len(re.Data) == 0 {
		return false
	}
	var data SendErrorData
	if json.Unmarshal(re.Data, &data) != nil {
		return false
	}
	return data.Delivered == "unknown"
}

// eventDedup provides bounded TTL-based deduplication for outbound runtime events.
type eventDedup struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	entries map[string]time.Time
	order   []string
}

func newEventDedup(ttl time.Duration, max int, now func() time.Time) *eventDedup {
	if ttl <= 0 {
		ttl = defaultEventDedupTTL
	}
	if max <= 0 {
		max = defaultEventDedupMax
	}
	if now == nil {
		now = time.Now
	}
	return &eventDedup{
		ttl:     ttl,
		max:     max,
		now:     now,
		entries: make(map[string]time.Time),
	}
}

// seen reports whether key was recorded within the TTL window.
func (d *eventDedup) seen(key string) bool {
	if key == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.entries[key]
	if !ok {
		return false
	}
	if d.now().Sub(at) > d.ttl {
		// Remove the queue node too: a key reused after repeated TTL expiries
		// must not leave stale copies in order that grow without bound.
		d.deleteLocked(key)
		return false
	}
	return true
}

// deleteLocked removes the entry and its position in the FIFO order queue.
// Caller must hold d.mu.
func (d *eventDedup) deleteLocked(key string) {
	delete(d.entries, key)
	for i, k := range d.order {
		if k == key {
			d.order = append(d.order[:i], d.order[i+1:]...)
			return
		}
	}
}

// mark records key at the current time, evicting the oldest entry when full.
func (d *eventDedup) mark(key string) {
	if key == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if _, exists := d.entries[key]; !exists {
		d.order = append(d.order, key)
	}
	d.entries[key] = now
	for len(d.entries) > d.max && len(d.order) > 0 {
		oldest := d.order[0]
		d.order = d.order[1:]
		if oldest != key {
			delete(d.entries, oldest)
		}
	}
}

func (d *eventDedup) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.entries)
	d.order = nil
}
