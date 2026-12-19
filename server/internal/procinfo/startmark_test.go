package procinfo

import (
	"testing"
	"time"
)

func TestCanonicalStartMark(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		// Canonical marks.
		{name: "linux canonical", raw: "linux:253125168", want: "linux:253125168", ok: true},
		{name: "linux zero", raw: "linux:0", want: "linux:0", ok: true},
		{name: "darwin canonical", raw: "darwin:1764780000.42", want: "darwin:1764780000.42", ok: true},
		{name: "darwin zero usec", raw: "darwin:1764780000.0", want: "darwin:1764780000.0", ok: true},
		{name: "darwin zero sec nonzero usec", raw: "darwin:0.1", want: "darwin:0.1", ok: true},
		{name: "windows canonical", raw: "windows:133444736001234567", want: "windows:133444736001234567", ok: true},

		// Legacy osproc formats normalized strictly into canonical marks.
		{name: "legacy linux ticks", raw: "ticks:253125168", want: "linux:253125168", ok: true},
		{name: "legacy linux ticks zero", raw: "ticks:0", want: "linux:0", ok: true},
		{name: "legacy darwin usec", raw: "usec:1764780000000042", want: "darwin:1764780000.42", ok: true},
		{name: "legacy darwin usec exact sec", raw: "usec:1764780000000000", want: "darwin:1764780000.0", ok: true},
		{name: "legacy darwin usec sub-second", raw: "usec:1", want: "darwin:0.1", ok: true},
		{name: "legacy windows ft epoch", raw: "ft:0", want: "windows:116444736000000000", ok: true},
		{name: "legacy windows ft modern", raw: "ft:1700000000123456700", want: "windows:133444736001234567", ok: true},

		// Invalid, malformed, or non-canonical values must be rejected.
		{name: "empty", raw: ""},
		{name: "no prefix", raw: "253125168"},
		{name: "unknown prefix", raw: "bsd:123"},
		{name: "empty value", raw: "linux:"},
		{name: "linux negative", raw: "linux:-1"},
		{name: "linux plus", raw: "linux:+1"},
		{name: "linux leading zero", raw: "linux:01"},
		{name: "linux trailing char", raw: "linux:123x"},
		{name: "linux whitespace", raw: "linux: 123"},
		{name: "ticks leading zero", raw: "ticks:0123"},
		{name: "ticks alpha", raw: "ticks:abc"},
		{name: "darwin missing dot", raw: "darwin:1764780000"},
		{name: "darwin extra dot", raw: "darwin:1764780000.1.2"},
		{name: "darwin zero timestamp", raw: "darwin:0.0"},
		{name: "darwin leading zero usec", raw: "darwin:1764780000.042"},
		{name: "darwin usec overflow", raw: "darwin:1764780000.1000000"},
		{name: "darwin negative sec", raw: "darwin:-1.5"},
		{name: "darwin negative usec", raw: "darwin:1.-5"},
		{name: "usec zero", raw: "usec:0"},
		{name: "usec negative", raw: "usec:-10"},
		{name: "usec leading zero", raw: "usec:010"},
		{name: "windows zero", raw: "windows:0"},
		{name: "windows negative", raw: "windows:-1"},
		{name: "windows leading zero", raw: "windows:01"},
		{name: "ft not multiple of 100ns", raw: "ft:1700000000123456701"},
		{name: "ft leading zero", raw: "ft:0100"},
		{name: "ft alpha", raw: "ft:abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CanonicalStartMark(tc.raw)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("CanonicalStartMark(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
			}
			if ok {
				again, ok2 := CanonicalStartMark(got)
				if !ok2 || again != got {
					t.Fatalf("CanonicalStartMark(%q) not idempotent: (%q, %v)", got, again, ok2)
				}
			}
		})
	}
}

func TestWindowsStartMarkTime(t *testing.T) {
	want := time.Unix(1700000000, 123456700)
	for _, raw := range []string{"windows:133444736001234567", "ft:1700000000123456700"} {
		got, ok := WindowsStartMarkTime(raw)
		if !ok || !got.Equal(want) {
			t.Fatalf("WindowsStartMarkTime(%q) = (%v, %v), want (%v, true)", raw, got, ok, want)
		}
	}
	epoch, ok := WindowsStartMarkTime("windows:116444736000000000")
	if !ok || !epoch.Equal(time.Unix(0, 0)) {
		t.Fatalf("Unix epoch mark = (%v, %v)", epoch, ok)
	}
	for _, bad := range []string{"", "linux:123", "darwin:10.5", "windows:0", "windows:bad", "ft:101"} {
		if got, ok := WindowsStartMarkTime(bad); ok {
			t.Fatalf("WindowsStartMarkTime(%q) unexpectedly succeeded: %v", bad, got)
		}
	}
}
