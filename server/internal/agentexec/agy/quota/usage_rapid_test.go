package quota

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestRapidAgyWindowsAggregation checks the bucket->window aggregation invariants: percentages stay
// bounded, lengths are positive, (length, model) pairs are unique and ordered, and an elapsed reset
// drops the bucket while an open/future reset survives.
func TestRapidAgyWindowsAggregation(t *testing.T) {
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 16).Draw(t, "buckets")
		buckets := make([]bucket, n)
		raws := make([]json.RawMessage, n)
		eligible := 0
		for i := 0; i < n; i++ {
			remaining := rapid.Float64Range(0, 1).Draw(t, "remaining")
			b := bucket{
				ID:                rapid.SampledFrom([]string{"5h", "weekly", "5h-1", "credits"}).Draw(t, "id"),
				Window:            rapid.SampledFrom([]string{"5h", "weekly", "7d", ""}).Draw(t, "window"),
				RemainingFraction: &remaining,
				ModelID:           rapid.SampledFrom([]string{"", "Gemini Models", "Claude and GPT models"}).Draw(t, "model"),
			}
			if rapid.Bool().Draw(t, "hasReset") {
				reset := now.Add(time.Duration(rapid.IntRange(-3600, 3600).Draw(t, "resetSec")) * time.Second)
				b.ResetTime = reset.Format(time.RFC3339Nano)
			}
			buckets[i] = b
			if Minutes(b.Window.(string), b.ID) > 0 {
				eligible++
			}
		}
		idx := 0
		decodeAt := func(_ json.RawMessage) (bucket, bool) {
			b := buckets[idx]
			idx++
			return b, true
		}
		got := windows([]group{{Name: "g", Buckets: raws}}, decodeAt, now)

		seen := map[[2]any]bool{}
		prevMinutes := -1
		for _, w := range got {
			if w.WindowMinutes <= 0 {
				t.Fatalf("non-positive minutes %d", w.WindowMinutes)
			}
			if w.UsedPercent < 0 || w.UsedPercent > 100 {
				t.Fatalf("percent out of range %v", w.UsedPercent)
			}
			if w.WindowMinutes < prevMinutes {
				t.Fatalf("windows out of order at %d", w.WindowMinutes)
			}
			prevMinutes = w.WindowMinutes
			key := [2]any{w.WindowMinutes, w.Model}
			if seen[key] {
				t.Fatalf("duplicate window %+v", key)
			}
			seen[key] = true
			if w.ResetsAt != nil && !w.ResetsAt.After(now) {
				t.Fatalf("elapsed reset survived: %v", w.ResetsAt)
			}
		}
		if len(got) > eligible {
			t.Fatalf("produced %d windows from at most %d eligible buckets", len(got), eligible)
		}
	})
}

// TestRapidHTTPPortBoundary checks the native.log port extraction accepts only 1..65535.
func TestRapidHTTPPortBoundary(t *testing.T) {
	for _, tc := range []struct {
		port string
		want int
	}{{"1", 1}, {"65535", 65535}, {"0", 0}, {"65536", 0}, {"70000", 0}, {"99999999999", 0}} {
		got := HTTPPort([]byte("random port at " + tc.port + " for HTTP\n"))
		if got != tc.want {
			t.Fatalf("HTTPPort(%s) = %d, want %d", tc.port, got, tc.want)
		}
	}
	rapid.Check(t, func(t *rapid.T) {
		port := rapid.IntRange(-10, 70000).Draw(t, "port")
		log := []byte("random port at " + strconv.Itoa(port) + " for HTTP\n")
		got := HTTPPort(log)
		want := 0
		if port > 0 && port <= 65535 {
			want = port
		}
		if got != want {
			t.Fatalf("HTTPPort(%d) = %d, want %d", port, got, want)
		}
		if HTTPPort([]byte("no port here")) != 0 {
			t.Fatal("missing port must be 0")
		}
	})
}

// TestRapidParseCLIStatusBoundary pins the tri-state CLI classification against an independent
// oracle of the documented branches: a decoded SUCCESS envelope reads only after a clean exit;
// otherwise an unsupported refusal wins, a still-running command is unsupported, and any other
// failure is failed.
func TestRapidParseCLIStatusBoundary(t *testing.T) {
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		exited := rapid.Bool().Draw(t, "exited")
		hasJSON := rapid.Bool().Draw(t, "hasJSON")
		unsupportedRefusal := false
		var stdout, stderr []byte
		if hasJSON {
			stdout = []byte(`{"command":{"name":"usage","data":{"buckets":[]}},"status":"SUCCESS"}`)
		} else {
			stdout = []byte(rapid.SampledFrom([]string{"", "some shell noise\n", `{"command":{"name":"other"}}`}).Draw(t, "noise"))
			unsupportedRefusal = rapid.Bool().Draw(t, "unsupportedRefusal")
			if unsupportedRefusal {
				stderr = []byte(`error: unexpected argument "usage" found`)
			}
		}
		windows, status := ParseCLIUsage(stdout, stderr, exited, now)

		var want int
		switch {
		case hasJSON && exited:
			want = CLIStatusRead
		case hasJSON:
			want = CLIStatusFailed
		case !exited || unsupportedRefusal:
			want = CLIStatusUnsupported
		default:
			want = CLIStatusFailed
		}
		if status != want {
			t.Fatalf("status = %d, want %d (exited=%v json=%v refusal=%v)", status, want, exited, hasJSON, unsupportedRefusal)
		}
		if status != CLIStatusRead && len(windows) != 0 {
			t.Fatalf("non-read status %d must carry no windows, got %d", status, len(windows))
		}
	})
}

// TestParseUserStatusJSONEnvelope locks the exported JSON envelope field: the inner userStatus
// value is decoded through an anonymous envelope, so the envelope field must stay exported even
// though its type is unexported. Lowercasing it silently yields ok=false and empty identity.
func TestParseUserStatusJSONEnvelope(t *testing.T) {
	payload := []byte(`{"userStatus":{"email":"agent@example.com","name":"Agent User",` +
		`"planStatus":{"planInfo":{"planName":"Pro"}},"userTier":{"id":"tier-1","name":"Ultra"}}}`)
	us, ok := ParseUserStatusJSON(payload)
	if !ok {
		t.Fatal("ParseUserStatusJSON returned ok=false for a complete envelope")
	}
	// Preserved precedence: the display name starts from the email; the plan starts from userTier.name.
	if us.Email != "agent@example.com" || us.Name != "agent@example.com" || us.Plan != "Ultra" {
		t.Fatalf("identity = %+v, want email-derived name and userTier plan", us)
	}

	// Without an email, the profile name and the nested plan name are used.
	legacy, ok := ParseUserStatusJSON([]byte(`{"userStatus":{"name":"Agent User",` +
		`"planStatus":{"planInfo":{"planName":"Pro"}}}}`))
	if !ok || legacy.Name != "Agent User" || legacy.Plan != "Pro" {
		t.Fatalf("legacy identity = %+v ok=%v, want profile name and planStatus plan", legacy, ok)
	}

	if _, ok := ParseUserStatusJSON([]byte(`{"userStatus":{}}`)); ok {
		t.Fatal("empty identity must not report ok")
	}
}
