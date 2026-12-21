package checkup

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Source reads already collected evidence. Empty values mean the owning
// component has no usable snapshot. Implementations must not refresh caches,
// run a doctor, send a notification, or trigger a model or permission prompt.
// Hub and Push carry status only: the Hub doctor's private report is not a wire contract.
// NotificationPermission must describe only the requesting device, not other devices.
type Source interface {
	Hub(context.Context) devicewire.DoctorStatus
	Readiness(context.Context) readiness.Record
	ExecutionDoctor(context.Context) []devicewire.DoctorCheck
	Integrations(context.Context, assistantwire.IntegrationSource) []assistantwire.IntegrationAvailability
	NotificationPermission(context.Context, string) devicewire.DevicePrefResult
	Push(context.Context) devicewire.DoctorStatus
}

type finding struct{ rank uint8 }

var (
	unverified     = finding{0}
	ready          = finding{1}
	needsAttention = finding{2}
	failed         = finding{3}
)

func worse(a, b finding) finding {
	if a.rank >= b.rank {
		return a
	}
	return b
}

func doctor(s devicewire.DoctorStatus) finding {
	switch s {
	case devicewire.DoctorStatusOK:
		return ready
	case devicewire.DoctorStatusWarn:
		return needsAttention
	case devicewire.DoctorStatusFail:
		return failed
	default:
		return unverified
	}
}

func model(last *readiness.Readiness, checks []devicewire.DoctorCheck) finding {
	state := unverified
	var launcher, modelReady bool
	if last != nil {
		for _, step := range last.Steps {
			switch step.ID {
			case readiness.StepClaude, readiness.StepModel:
				if readiness.Blocks(step) {
					return failed
				}
				if step.State == readiness.StepProblem {
					state = needsAttention
				}
				launcher = launcher || step.ID == readiness.StepClaude && (step.State == readiness.StepOK || step.State == readiness.StepSkipped)
				modelReady = modelReady || step.ID == readiness.StepModel && step.State == readiness.StepOK
			}
		}
	}
	if launcher && modelReady && state == unverified {
		state = ready
	}
	for _, check := range checks {
		if check.Name == models.DoctorExecutionChannelsCheck {
			if result := doctor(check.Status); result == needsAttention || result == failed {
				state = worse(state, result)
			}
		}
	}
	return state
}

func pairing(last *readiness.Readiness) finding {
	if last == nil {
		return unverified
	}
	for _, step := range last.Steps {
		if step.ID != readiness.StepComputer {
			continue
		}
		switch step.Code {
		case proto.CodeMachinePending:
			return needsAttention
		case proto.CodeNoMachine:
			return failed
		}
		// A paired computer may be offline; that does not undo pairing.
		if last.Machine != nil {
			return ready
		}
	}
	return unverified
}

func integration(list []assistantwire.IntegrationAvailability) finding {
	result := unverified
	for _, item := range list {
		switch item.State {
		case assistantwire.IntegrationStateAvailable, assistantwire.IntegrationStateModuleOff, assistantwire.IntegrationStateDisabled:
			result = worse(result, ready)
		case assistantwire.IntegrationStateNeedsSetup, assistantwire.IntegrationStateReadOnly:
			result = worse(result, needsAttention)
		case assistantwire.IntegrationStateUnavailable:
			if item.Reason != assistantwire.IntegrationReasonReadFailed {
				result = worse(result, failed)
				continue
			}
			fallthrough
		default:
			result = worse(result, needsAttention)
		}
	}
	return result
}

func permission(p devicewire.DevicePrefResult) finding {
	if p.Status == devicewire.DevicePrefStatusOk {
		switch p.Value {
		case devicewire.DevicePrefValueOn:
			return ready
		case devicewire.DevicePrefValueOff:
			return needsAttention
		}
	}
	// A requirement for a local gesture does not prove permission was denied.
	return unverified
}

// Assess returns one setup report from the owner's read-only evidence.
func Assess(ctx context.Context, source Source, deviceID string, lang i18n.Lang) assistantwire.SetupCheckup {
	last := source.Readiness(ctx).Last
	return report(lang, [7]finding{
		doctor(source.Hub(ctx)), model(last, source.ExecutionDoctor(ctx)),
		integration(source.Integrations(ctx, assistantwire.IntegrationSourceChannels)),
		integration(source.Integrations(ctx, assistantwire.IntegrationSourceConnectors)),
		permission(source.NotificationPermission(ctx, deviceID)), doctor(source.Push(ctx)), pairing(last),
	})
}
