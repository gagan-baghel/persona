package hub

import (
	"context"
	"crypto/rand"
	"net/http"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// The clarification/trusted-submission context keys are part of the root
// delegation protocol: several root files (held_starts.go, fleet_link.go,
// project_review.go, bus_forward.go, assistant_channels.go) read or write them,
// and the package-hub white-box tests exercise the helpers directly. SHARE-1
// moved the full-device admission logic into hub/publicshare; these protocol
// keys and the node-call envelope assembler stay here.

type trustedSubmissionKey struct{}
type clarificationRequestProofKey struct{}
type verifiedClarificationKey struct{}

func withClarificationRequestProof(r *http.Request, token string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), clarificationRequestProofKey{}, token))
}

func clarificationRequestProof(ctx context.Context) string {
	token, _ := ctx.Value(clarificationRequestProofKey{}).(string)
	return token
}

func withVerifiedClarification(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, verifiedClarificationKey{}, devicewire.Submission{
		ID: devicewire.SubmissionID(rand.Text()), Kind: devicewire.SubmissionApprovalClarification, OriginalText: text,
	})
}

// captureHumanSubmission runs the moved admission through the sharing service.
func (h *Hub) captureHumanSubmission(r *http.Request, text string) *http.Request {
	return h.sharing().CaptureHumanSubmission(r, text)
}

// captureOwnerAnswer reuses full-device admission, without carrying a human
// message submission. Owner-only operations also check the enrolled device binding.
func (h *Hub) captureOwnerAnswer(r *http.Request) *http.Request {
	return h.sharing().CaptureOwnerAnswer(r)
}

// attachNodeCaller excludes manager-originated device.call, regardless of any
// principal retained on a tool's transport. Reserved fields live in the envelope.
func attachNodeCaller(ctx context.Context, p *devicewire.NodeCall) {
	p.LegacyTodoStart = isLegacyTodoStart(ctx)
	p.AllowTodoCreationID = isAllowTodoCreationID(ctx)
	if v, ok := verifiedDelegatedShareOf(ctx); ok && devicewire.IsSessionStart(p.Method) {
		caller := v.Caller
		authority := v.Authority
		p.Caller = &caller
		p.Authority = &authority
		p.ShareMode = v.Mode
		p.Submission = nil
		return
	}
	caller := devicewire.Caller{Kind: devicewire.CallerKindSystem}
	if _, manager := callerOf(ctx); !manager {
		if c := devicewire.CallerOf(ctx); c.Kind == devicewire.CallerKindDevice {
			caller = c
		}
	}
	p.Caller = &caller
	if caller.Kind == devicewire.CallerKindDevice {
		if submission, ok := ctx.Value(trustedSubmissionKey{}).(devicewire.Submission); ok {
			p.Submission = &submission
		}
	}
	if submission, ok := ctx.Value(verifiedClarificationKey{}).(devicewire.Submission); ok {
		// A manager's call reaches here only after the hub consumed the exact
		// one-time proof. The manager itself can never attach this Submission.
		p.Submission = &submission
	}
}
