package extmgr

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

func TestReportDeclaresOnlyEnabledVoiceExtensions(t *testing.T) {
	h := newTestManager(t)
	ps := newExtensionsWith(t.TempDir(), []ExtensionConfig{
		{ID: "talk", Name: "Talk", Kind: "voice", Command: "/bin/true"},
		{ID: "notes", Name: "Notes", Kind: "ui", Command: "/bin/true"},
	}, t.Logf, h)
	h.extensions = ps

	// Disable one extra voice entry to ensure disabled extensions are excluded from VoiceExtensions.
	ps.byID["disabled-voice"] = &hubExtension{id: "disabled-voice", kind: "voice"}
	if err := ps.reg.AddHubJSON(&extension.Manifest{ID: "disabled-voice", Name: "Disabled"}, nil, false); err != nil {
		t.Fatalf("AddHubJSON: %v", err)
	}

	rep := h.report()
	if !rep.VoiceExtensionsDeclared {
		t.Fatal("VoiceExtensionsDeclared = false, want true")
	}
	if !slices.Equal(rep.VoiceExtensions, []string{"talk"}) {
		t.Fatalf("VoiceExtensions = %v, want [talk]", rep.VoiceExtensions)
	}
}
