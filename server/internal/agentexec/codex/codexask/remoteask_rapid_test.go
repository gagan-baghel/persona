package codexask

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// TestRapidRemoteClaimGuardsTruthTable exercises the three claim guards over
// every generated flag combination and checks them against an independent
// boolean oracle.
func TestRapidRemoteClaimGuardsTruthTable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ready := rapid.Bool().Draw(t, "ready")
		threadExists := rapid.Bool().Draw(t, "exists")
		joined := rapid.Bool().Draw(t, "joined")
		finished := rapid.Bool().Draw(t, "finished")
		existing := rapid.Bool().Draw(t, "existing")

		if got, want := CanStartClaim(ready, threadExists, joined, finished, existing),
			ready && threadExists && joined && !finished && !existing; got != want {
			t.Fatalf("CanStartClaim = %v want %v", got, want)
		}
		if got, want := CanRegisterClaim(ready, finished, existing),
			ready && !finished && !existing; got != want {
			t.Fatalf("CanRegisterClaim = %v want %v", got, want)
		}
		claimCurrent := rapid.Bool().Draw(t, "current")
		provisional := rapid.Bool().Draw(t, "provisional")
		ctxDone := rapid.Bool().Draw(t, "ctxDone")
		if got, want := CanDeliver(claimCurrent, finished, ready, joined, provisional, ctxDone),
			claimCurrent && !finished && ready && joined && !provisional && !ctxDone; got != want {
			t.Fatalf("CanDeliver = %v want %v", got, want)
		}
	})
}

// TestRapidRemoteClaimLifecycle models one request key through start, register
// and delivery. The invariant is that a key is finished at most once, a tracked
// or finished key cannot be claimed again, and a claim delivers only while it
// is current and every guard holds.
func TestRapidRemoteClaimLifecycle(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		const key = "k1"
		var ready, joined, provisional bool
		finished := false
		registered := false // c.asks[key] != nil
		current := true     // this worker still owns the claim
		ctxDone := false
		delivered := 0

		for step := 0; step < rapid.IntRange(1, 120).Draw(t, "steps"); step++ {
			switch rapid.IntRange(0, 7).Draw(t, "op") {
			case 0: // Connection/thread state changes.
				ready = rapid.Bool().Draw(t, "ready")
				joined = rapid.Bool().Draw(t, "joined")
				provisional = rapid.Bool().Draw(t, "provisional")
				ctxDone = rapid.Bool().Draw(t, "ctxDone")
			case 1: // First claim attempt under the start guard.
				if CanStartClaim(ready, true, joined, finished, registered) && !registered && !finished {
					// Locked re-check then registration.
					if CanRegisterClaim(ready, finished, registered) {
						registered = true
						current = true
					}
				}
			case 2: // A competing start must be rejected once tracked/finished.
				if registered || finished {
					if CanStartClaim(ready, true, joined, finished, registered) {
						t.Fatalf("tracked/finished key %s passed start guard", key)
					}
					if CanRegisterClaim(ready, finished, registered) {
						t.Fatalf("tracked/finished key %s passed register guard", key)
					}
				}
			case 3: // The owning worker's post-answer delivery check.
				if registered && CanDeliver(current, finished, ready, joined, provisional, ctxDone) {
					finished = true
					registered = false
					delivered++
				}
			case 4: // A superseded worker loses currentness.
				current = rapid.Bool().Draw(t, "current")
			case 5: // Context cancellation.
				ctxDone = true
			case 6: // A new request generation reuses the key after finish.
				if finished {
					finished = false
					registered = false
					current = true
					ctxDone = false
					delivered = 0
				}
			case 7: // A stale worker's delivery is always rejected.
				if !current && CanDeliver(current, finished, ready, joined, provisional, ctxDone) {
					t.Fatalf("stale worker passed delivery guard")
				}
			}
			if delivered > 1 {
				t.Fatalf("key delivered %d times in one generation", delivered)
			}
		}
	})
}

// TestRapidValidRemoteResolution generates resolutions and checks the
// acceptance predicate against an independent oracle. The question-cancel
// policy uses the real Resolution.IsQuestionCancel rule in both.
func TestRapidValidRemoteResolution(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		reqErr := rapid.Bool().Draw(t, "reqErr")
		ctxErr := rapid.Bool().Draw(t, "ctxErr")
		dismiss := rapid.Bool().Draw(t, "dismiss")
		remembered := rapid.Bool().Draw(t, "remembered")
		late := rapid.Bool().Draw(t, "late")
		cancel := rapid.Bool().Draw(t, "cancel")
		answeredByAssistant := rapid.Bool().Draw(t, "assistant")
		fromSupervisor := rapid.Bool().Draw(t, "supervisor")
		ixQuestion := rapid.Bool().Draw(t, "question-kind")
		canCancel := rapid.Bool().Draw(t, "can-cancel")

		res := proto.Resolution{
			Dismiss:    dismiss,
			Remembered: remembered,
			Late:       late,
			Cancel:     cancel,
			AnsweredBy: "",
		}
		if answeredByAssistant {
			res.AnsweredBy = proto.AnsweredByAssistant
		}
		ix := proto.Interaction{}
		if ixQuestion {
			ix.Kind = proto.IxQuestion
		} else {
			ix.Kind = proto.IxPermission
		}
		ix.CanCancel = canCancel

		var reqErrV, ctxErrV error
		if reqErr {
			reqErrV = errors.New("call failed")
		}
		if ctxErr {
			ctxErrV = context.DeadlineExceeded
		}
		validCancel := ix.Kind != proto.IxQuestion || (ix.CanCancel && res.IsQuestionCancel())
		want := reqErrV == nil && ctxErrV == nil && !dismiss && !remembered &&
			(res.AnsweredBy == "" || fromSupervisor) && !late && (!cancel || validCancel)

		if got := ValidRemoteResolution(reqErrV, ctxErrV, res, fromSupervisor, ix); got != want {
			t.Fatalf("ValidRemoteResolution = %v want %v (res=%+v ix=%+v)", got, want, res, ix)
		}
	})
}

// TestRapidRefusedFollowUp truth-tables the follow-up render condition.
func TestRapidRefusedFollowUp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		method := rapid.SampledFrom([]string{
			"item/commandExecution/requestApproval",
			"execCommandApproval",
			"item/fileChange/requestApproval",
			"applyPatchApproval",
			"item/tool/requestUserInput",
			"mcpServer/elicitation/request",
		}).Draw(t, "method")
		kind := rapid.SampledFrom([]string{proto.IxPermission, proto.IxElicitation, proto.IxQuestion}).Draw(t, "kind")
		allow := rapid.Bool().Draw(t, "allow")
		hasMsg := rapid.Bool().Draw(t, "message")
		cancel := rapid.Bool().Draw(t, "cancel")
		actionCancel := rapid.Bool().Draw(t, "action-cancel")

		res := proto.Resolution{Allow: &allow, Cancel: cancel}
		if hasMsg {
			res.Message = "please use a different approach"
		}
		if actionCancel {
			res.Action = "cancel"
		}
		ix := proto.Interaction{Kind: kind}

		want := method != "execCommandApproval" && method != "applyPatchApproval" &&
			method != "item/tool/requestUserInput" &&
			kind == proto.IxPermission && res.Allow != nil && !*res.Allow &&
			hasMsg && !cancel && res.Action != "cancel"

		if got := RefusedFollowUp(method, ix, res); got != want {
			t.Fatalf("RefusedFollowUp(%s) = %v want %v", method, got, want)
		}
	})
}
