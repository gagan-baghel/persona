package nodekit

import "testing"

func TestQuotedExecutable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"unix abs", []string{"/usr/local/bin/personad"}, `"/usr/local/bin/personad"`},
		{"fallback second", []string{"", "/opt/persona dir/personad"}, `"/opt/persona dir/personad"`},
		{"windows abs", []string{`C:\Program Files\Persona\personad.exe`}, `"C:\\Program Files\\Persona\\personad.exe"`},
		{"relative rejected", []string{"bin/personad"}, ""},
		{"empty rejected", []string{"", ""}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QuotedExecutable(tc.paths...); got != tc.want {
				t.Fatalf("QuotedExecutable(%q) = %q, want %q", tc.paths, got, tc.want)
			}
		})
	}
}
