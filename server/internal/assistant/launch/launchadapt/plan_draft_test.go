package launchadapt

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestNormalizePlanDraft(t *testing.T) {
	in := assistantwire.LaunchDraftInput{Capability: " plan "}
	normalizePlanDraft(&in)
	if in.Capability != "workspace" || in.LegacyPermissionMode != "plan" || in.PlanThen != "" {
		t.Fatalf("plan capability normalized to %+v", in)
	}

	legacy := assistantwire.LaunchDraftInput{LegacyPermissionMode: "plan"}
	normalizePlanDraft(&legacy)
	if legacy.Capability != "" || legacy.PlanThen != "" {
		t.Fatalf("legacy permission plan must keep readonly semantics: %+v", legacy)
	}

	explicitThen := assistantwire.LaunchDraftInput{Capability: "plan", PlanThen: "full"}
	normalizePlanDraft(&explicitThen)
	if explicitThen.PlanThen != "full" {
		t.Fatalf("explicit planThen was overwritten: %+v", explicitThen)
	}
}
