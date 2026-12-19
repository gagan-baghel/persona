package startops

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestOriginDevice(t *testing.T) {
	cases := []struct {
		name  string
		role  string
		dev   string
		guest bool
		want  string
	}{
		{"paired full device", "full", "dev_phone_1", false, "dev_phone_1"},
		{"hub-verified voice extension startMain", "extension", "dev_phone_voice", false, "dev_phone_voice"},
		{"guest start never carries origin device", "full", "dev_phone_1", true, ""},
		{"extension id rejected", "extension", "extension:bot", false, ""},
		{"pairing code rejected", "full", "pair_deadbeef", false, ""},
		{"empty device header", "extension", "", false, ""},
		{"control char rejected", "full", "dev_bad\x01", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", nil)
			if tc.role != "" {
				r.Header.Set(assistantwire.RoleHeader, tc.role)
			}
			if tc.dev != "" {
				r.Header.Set(assistantwire.DeviceIDHeader, tc.dev)
			}
			if got := OriginDevice(r, tc.guest); got != tc.want {
				t.Fatalf("OriginDevice() = %q, want %q", got, tc.want)
			}
		})
	}
}
