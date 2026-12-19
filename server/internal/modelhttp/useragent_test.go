package modelhttp

import (
	"net/http"
	"testing"
)

func TestUserAgent(t *testing.T) {
	SetVersion("1.2.3")
	t.Cleanup(func() { SetVersion("dev") })
	if got := UserAgent(); got != "Persona/1.2.3" {
		t.Fatalf("UserAgent() = %q", got)
	}
	for _, custom := range []string{"custom-client", ""} {
		h := http.Header{}
		h.Set("User-Agent", custom)
		SetDefaultUserAgent(h)
		if got := h.Get("User-Agent"); got != custom {
			t.Errorf("custom User-Agent = %q, want %q", got, custom)
		}
	}
	// Forwarded JSON may carry a non-canonical key. net/http only recognizes the
	// canonical key when deciding whether to send its own default User-Agent.
	raw := http.Header{"user-agent": {"forwarded-client"}}
	SetDefaultUserAgent(raw)
	if got := raw.Get("User-Agent"); got != "forwarded-client" {
		t.Errorf("forwarded User-Agent = %q", got)
	}
	duplicate := http.Header{"User-Agent": {"canonical"}, "user-agent": {"duplicate"}}
	SetDefaultUserAgent(duplicate)
	if got := duplicate.Get("User-Agent"); got != "canonical" || len(duplicate) != 1 {
		t.Errorf("duplicate User-Agent headers = %v", duplicate)
	}
	h := http.Header{}
	SetDefaultUserAgent(h)
	if got := h.Get("User-Agent"); got != "Persona/1.2.3" {
		t.Errorf("default User-Agent = %q", got)
	}
}

func TestUserAgentSafetyAndDeterminism(t *testing.T) {
	t.Cleanup(func() { SetVersion("dev") })

	// Nil header must be a safe no-op rather than panicking.
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("SetDefaultUserAgent(nil) panicked: %v", r)
			}
		}()
		SetDefaultUserAgent(nil)
	}()

	// Control characters in version strings must be ignored so User-Agent stays single-line.
	SetVersion("2.0.0")
	SetVersion("bad\r\nX-Injected: 1")
	if got := UserAgent(); got != "Persona/2.0.0" {
		t.Fatalf("UserAgent() accepted control chars: %q", got)
	}

	// Multiple non-canonical User-Agent keys must pick the lexicographically first key ("USER-AGENT" before "user-agent")
	// deterministically across repeated map allocations.
	for i := range 32 {
		mixed := http.Header{
			"user-agent": {"lower"},
			"USER-AGENT": {"upper"},
		}
		SetDefaultUserAgent(mixed)
		if got := mixed.Get("User-Agent"); got != "upper" || len(mixed) != 1 {
			t.Fatalf("iter %d: non-deterministic canonicalization = %v, want upper", i, mixed)
		}
	}

	// Concurrent SetVersion and UserAgent/SetDefaultUserAgent must be race-free under -race.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			SetVersion("2.0.1")
			SetVersion("2.0.2")
		}
	}()
	for range 100 {
		hdr := http.Header{}
		SetDefaultUserAgent(hdr)
		if hdr.Get("User-Agent") == "" {
			t.Fatal("empty default User-Agent")
		}
	}
	<-done
}
