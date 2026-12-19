package schedule

import "testing"

func TestFailureFingerprintKeepsModelSuffixesAndStatusCodes(t *testing.T) {
	same := [][2]string{
		{"API Error: 503 request_id=abc123 at 2026-11-27T16:39:16Z after 1.2s", "api error: 503 request_id=def456 at 2026-11-28T01:02:03Z after 350ms"},
		{"failed call 1234567890123", "failed call 9876543210987"},
		{"hash deadbeefdeadbeefdeadbeef", "hash cafebabecafebabecafebabe"},
		{"conversation_id=abc123", "conversation_id=xyz789"},
	}
	for _, pair := range same {
		if failureFingerprint(pair[0]) != failureFingerprint(pair[1]) {
			t.Fatalf("volatile text changed the fingerprint: %q vs %q", pair[0], pair[1])
		}
	}
	different := [][2]string{
		{"API Error: 503 model m-20250929", "API Error: 503 model m-20250930"},
		{"API Error: 429", "API Error: 503"},
		{"model gpt-5.2", "model gpt-5.3"},
	}
	for _, pair := range different {
		if failureFingerprint(pair[0]) == failureFingerprint(pair[1]) {
			t.Fatalf("meaningful text was folded: %q vs %q", pair[0], pair[1])
		}
	}
}
