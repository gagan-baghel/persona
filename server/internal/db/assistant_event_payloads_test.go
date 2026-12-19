package db

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

func TestSystemEventPayloadRetention(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	const machine, session = "event-machine", "event-session"
	put := func(id string, body []byte) {
		t.Helper()
		if err := d.PutSystemEventPayload(ctx, machine, session, id, body); err != nil {
			t.Fatal(err)
		}
	}
	get := func(id string) []byte {
		t.Helper()
		got, err := d.SystemEventPayloadPage(ctx, machine, session, id, 0, 128)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	put("expired", []byte("expired content"))
	if err := d.QueryRow(ctx, "UPDATE assistant_event_payloads SET expires_at = now() WHERE id = 'expired' RETURNING id").Scan(new(string)); err != nil {
		t.Fatal(err)
	}
	if got := get("expired"); got != nil {
		t.Fatalf("expired payload remained readable: %q", got)
	}
	put("first", []byte("first payload"))
	var count int
	if err := d.QueryRow(ctx, "SELECT count(*) FROM assistant_event_payloads WHERE id = 'expired'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired row after a spill = %d, %v", count, err)
	}
	var writes sync.WaitGroup
	for i := range systemEventRowsPerConversation {
		writes.Go(func() {
			body := fmt.Appendf(nil, "payload %d", i)
			if err := d.PutSystemEventPayload(ctx, machine, session, fmt.Sprint(i), body); err != nil {
				t.Error(err)
			}
		})
	}
	writes.Wait()
	if got := get("first"); got != nil {
		t.Fatalf("oldest payload remained readable: %q", got)
	}
	for i := range systemEventRowsPerConversation {
		if got := get(fmt.Sprint(i)); !bytes.Equal(got, fmt.Appendf(nil, "payload %d", i)) {
			t.Fatalf("surviving payload %d = %q", i, got)
		}
	}
}

func TestSystemEventPayloadManagerCaps(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	put := func(id string) {
		t.Helper()
		if err := d.PutSystemEventPayload(ctx, "node", "recipient", id, []byte("new event")); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	var size int64
	totals := func(wantRows int) {
		t.Helper()
		err := d.QueryRow(ctx, "SELECT count(*), sum(payload_bytes) FROM assistant_event_payloads").Scan(&count, &size)
		if err != nil || count != wantRows || size > systemEventBytesPerManager {
			t.Fatalf("retention totals = %d rows, %d bytes, %v", count, size, err)
		}
	}
	err := d.QueryRow(ctx, `WITH new_rows AS (
		INSERT INTO assistant_event_payloads (machine_id, session_id, id, expires_at, payload)
		SELECT 'node', 'session-' || n, 'event-' || n, now() + interval '1 day', 'event bytes'::bytea
		FROM generate_series(1, $1) AS n RETURNING id
	) SELECT count(*) FROM new_rows`, systemEventRowsPerManager).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	put("over count")
	totals(systemEventRowsPerManager)

	err = d.QueryRow(ctx, `WITH new_rows AS (
		INSERT INTO assistant_event_payloads (machine_id, session_id, id, expires_at, payload)
		SELECT 'node', 'large-' || n, 'large-' || n, now() + interval '1 day',
			convert_to(repeat('x', $1), 'UTF8')
		FROM generate_series(1, 2) AS n RETURNING id
	) SELECT count(*) FROM new_rows`, systemEventBytesPerManager/2+1).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	put("over bytes")
	totals(2)
	got, err := d.SystemEventPayloadPage(ctx, "node", "large-1", "large-1", 0, 1)
	if err != nil || got != nil {
		t.Fatalf("older large event survived: %q, %v", got, err)
	}
}

func TestSystemEventLaunchBinding(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	const machine, session, id = "event-machine", "new-recipient", "launch-event"
	payload := []byte("stored before launch")
	if err := d.ReserveSystemEventLaunch(ctx, machine, id, payload); err != nil {
		t.Fatal(err)
	}
	read := func(session string) []byte {
		t.Helper()
		got, err := d.SystemEventPayloadPage(ctx, machine, session, id, 0, 128)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if read("") != nil || read(session) != nil {
		t.Fatal("a launch without a confirmed receiver exposed its payload")
	}
	if err := d.BindSystemEventLaunch(ctx, "other-computer", session, id); err == nil {
		t.Fatal("another computer bound the reservation")
	}
	for range 2 {
		if err := d.BindSystemEventLaunch(ctx, machine, session, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.ReserveSystemEventLaunch(ctx, machine, id, []byte("duplicate")); err != nil {
		t.Fatal(err)
	}
	if err := d.BindSystemEventLaunch(ctx, machine, "other-session", id); err == nil {
		t.Fatal("an acknowledged event was reassigned after a repeated reservation")
	}
	if got := read(session); !bytes.Equal(got, payload) || read("other-session") != nil {
		t.Fatalf("payload for the confirmed recipient = %q", got)
	}
}
