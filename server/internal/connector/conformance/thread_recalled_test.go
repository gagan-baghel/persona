package conformance

import "testing"

func TestThreadPageAllowsARecalledMessageWithoutContent(t *testing.T) {
	raw := []byte(`{"chat":{"id":"c1","name":"Sam","kind":"dm"},"messages":[` +
		`{"id":"m1","at":"2026-12-09T08:00:00Z","sender":{"name":"Sam"},"recalled":true}]}`)
	page, err := checkThreadPage(50, nil, raw)
	if err != nil {
		t.Fatalf("a recalled message needs no text or media: %v", err)
	}
	if len(page.Messages) != 1 || !page.Messages[0].Recalled {
		t.Fatalf("page = %+v", page)
	}

	raw = []byte(`{"chat":{"id":"c1","name":"Sam","kind":"dm"},"messages":[` +
		`{"id":"m1","at":"2026-12-09T08:00:00Z","sender":{"name":"Sam"}}]}`)
	if _, err := checkThreadPage(50, nil, raw); err == nil {
		t.Fatal("an ordinary empty message must still fail the thread-page invariant")
	}
}
