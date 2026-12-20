package featurechanneladapt

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// labsWindow is the generated display-window metadata for one feature (labsWindows in fields_gen.go): the owner that
// answers for the trial, the UTC calendar day its Labs showcase ends (YYYY-MM-DD) and the named advanced settings
// target it settles into. The display rule is featurechannel.ProjectPlacement; this type only carries the registry's
// declared facts.
type labsWindow struct {
	feature featurechannel.Feature
	owner   string
	until   string
	target  string
}

// labsWindowFor is the declared window for f, and whether the registry gives f one. A feature without a window keeps
// its old projection and carries no display fields.
func labsWindowFor(f featurechannel.Feature) (labsWindow, bool) {
	for _, w := range labsWindows() {
		if w.feature == f {
			return w, true
		}
	}
	return labsWindow{}, false
}

// applyDisplay sets the additive display-placement fields on decision for f at the injectable calendar day today. It
// never touches Effective, Source or Stage: display expiry is presentation only and cannot change the decision.
func applyDisplay(decision *assistantwire.FeatureDecision, f featurechannel.Feature, today time.Time) {
	window, ok := labsWindowFor(f)
	if !ok {
		return
	}
	until := mustDay(window.until)
	todayDay := mustDay(today.UTC().Format("2006-01-02"))
	var placement placementWire
	featurechannel.ProjectPlacement(until, todayDay).Accept(&placement)
	decision.DisplayPlacement = placement.wire
	decision.SettingsTarget = window.target
}

// mustDay parses a calendar date the registry or the clock formatted; both are guaranteed well formed, so a failure is
// a registry/generated-code defect rather than a caller error.
func mustDay(raw string) featurechannel.Day {
	day, failed := outcome.Unpack(featurechannel.ParseDay(raw))
	if failed != nil {
		defect.Raise("featurechanneladapt.applyDisplay", "a display window date is not a calendar day: "+raw)
	}
	return day
}

// placementWire is a placement's wire name: "labs" or "advanced".
type placementWire struct{ wire string }

func (w *placementWire) VisitLabs()     { w.wire = "labs" }
func (w *placementWire) VisitAdvanced() { w.wire = "advanced" }
