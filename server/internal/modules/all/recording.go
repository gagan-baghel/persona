//go:build !persona_without_recording && !persona_core_only

package all

import (
	recordingext "github.com/nwverse/persona/server/extensions/recording"
	recordingkbport "github.com/nwverse/persona/server/extensions/recording/kbport"
	recordingsessionport "github.com/nwverse/persona/server/extensions/recording/sessionport"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/kb/kbdocadapt"
	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
	"github.com/nwverse/persona/server/internal/modules/recording"
	"github.com/nwverse/persona/server/internal/recordinghost"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Compile-time binding of the Core kbdocadapt forwarder to the recording
// extension's narrow store port. kbdocadapt lives in Core and must not import
// the extension port, so the composition root asserts the structural match
// (Wave B2-3a.5, Tracking #34719).
var _ recordingkbport.Store = (*kbdocadapt.Adapter)(nil)

// The recordingwire-side domain-neutral port is the same six-method surface as
// the extension kbport.Store, and the Core adapter satisfies it too (PR-B2-5a,
// Tracking #34719): the recording module consumes core.KBDoc() directly as
// recordingkbport.Store.
var _ recordingkbport.Store = (recordingwire.KBDocStore)(nil)
var _ recordingwire.KBDocStore = (*kbdocadapt.Adapter)(nil)

// Compile-time binding of the resident meeting-session service's scalar adapter
// to the recording extension's domain-neutral session port (Wave B3, S2,
// PR-B3-6). The adapter lives in meetingsessionapp (the adapter layer cannot
// import application and application already imports the adapt mapping), uses
// only basic types and never imports the extension; this root is the one place
// the structural match is asserted.
var _ recordingsessionport.Port = (*meetingsessionapp.PortAdapter)(nil)

// The recording module: its layer, which the assistant reaches through internal/recordinghost.
func init() {
	modules = append(modules, recording.Module{})
	recordinghost.Provide(recording.Module{}.Info().ID,
		func(h recordinghost.Host, knobs *recordinghost.Knobs) recordinghost.Layer {
			return recording.New(h, knobs)
		})

	// Transitional registration for the standalone recording standard extension
	// (Tracking #34719, PR-B2-3a). The extension ships its kbport store contract
	// and the Core kbdocadapt adapter first; the recording writers still live in
	// internal/modules/recording. It is bundled but off by default so the
	// installed extension is inert until the later Wave B PRs move the writers.
	// The existing recordinghost seam above is untouched and stays the active path.
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module:           "recording",
		Subcommand:       "recording",
		Summary:          "Run the recording standard extension",
		Manifest:         recordingext.Manifest,
		Run:              recordingext.Run,
		EnabledByDefault: false,
	})
}
