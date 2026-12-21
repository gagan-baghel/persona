package admissionline

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestExternalSignalsApprovalCardShowsMachineDiff(t *testing.T) {
	before := assistantwire.AdmissionSettings{}
	after := assistantwire.AdmissionSettings{ExternalSignals: map[string]assistantwire.ExternalSignalConfig{
		"machine-a": {Enabled: true, HostMemoryMinAvailableBytes: 3 << 30,
			HeavyJobsMaxAgeSeconds: 60, HostMemoryMaxAgeSeconds: 15},
	}}
	names := map[string]string{"machine-a": "Build box"}
	text := NamedChangeCard(i18n.En, before, after, "", names, nil, nil)
	if !strings.Contains(text, "External memory signals") || !strings.Contains(text, "Build box") {
		t.Fatalf("approval card omitted external signal change:\n%s", text)
	}
	if !strings.Contains(text, "3.0 GiB") || !strings.Contains(text, "60s") {
		t.Fatalf("approval card omitted external signal values:\n%s", text)
	}
	same := NamedChangeCard(i18n.En, after, after, "", names, nil, nil)
	if strings.Contains(same, "External memory signals") {
		t.Fatalf("unchanged external signals rendered as a diff:\n%s", same)
	}
}
