package codexq

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSkipAvailabilityFollowsOccurrence(t *testing.T) {
	ix := sampleNativeIx(time.Unix(1, 0))
	p := proto.CodexInteractions{Interactions: []proto.Interaction{ix}, NativeEvidence: true,
		SkippableQuestions: []proto.CodexQuestionID{proto.CodexQuestionID(ix.ID)}}
	for _, tc := range []struct {
		name          string
		evidence      bool
		store         any
		same          bool
		wantOffer     bool
		wantLiveOffer bool
	}{
		{"offer and update", true, skipHistoryStub{}, true, true, true},
		{"older peer", false, skipHistoryStub{}, true, false, false},
		{"no durable history", true, nil, true, false, false},
		{"replacement", true, skipHistoryStub{}, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.NativeEvidence = tc.evidence
			listed := BuildListed(ix.MachineID, p, tc.store, func(proto.Interaction) bool { return false }, nil,
				func(ix proto.Interaction, _ bool) proto.Interaction { return ix })
			if got := listed[ix.ID].CanCancel; got != tc.wantOffer {
				t.Fatalf("listed Skip = %t, want %t", got, tc.wantOffer)
			}
			existing := []ExistingCard{NewExistingCard(ix.ID, ix, true, nil, proto.AnswerDelivery{}, false, false)}
			delta := ReconcileExisting(ix.MachineID, tc.evidence, nil, existing, listed,
				func(proto.Interaction, proto.Interaction) bool { return tc.same })
			liveOffer := ix.CanCancel
			delta.EachSkipChange(func(id string, canSkip bool) {
				if id != ix.ID {
					t.Fatalf("updated an unrelated card %q", id)
				}
				liveOffer = canSkip
			})
			if liveOffer != tc.wantLiveOffer {
				t.Fatalf("live Skip = %t, want %t", liveOffer, tc.wantLiveOffer)
			}
		})
	}
}

type skipHistoryStub struct{}

func (skipHistoryStub) SkippedCodexQuestion(context.Context, proto.Interaction) (bool, error) {
	return false, nil
}

type skipOutcomeStub struct {
	matched bool
	kept    *proto.Resolution
	err     error
}

func (s skipOutcomeStub) FinishInteractionOccurrence(context.Context, proto.Interaction, string, *proto.Resolution) (bool, bool, error) {
	return s.matched, false, s.err
}

func (s skipOutcomeStub) InteractionOutcome(context.Context, string) (string, *proto.Resolution, error) {
	return "cancelled", s.kept, nil
}

func TestPersistSkipChecksTheRecordedResolution(t *testing.T) {
	ix := sampleNativeIx(time.Unix(1, 0))
	skip := proto.Resolution{Cancel: true}
	writeFailed := errors.New("could not save skip")
	for _, tc := range []struct {
		name  string
		store skipOutcomeStub
		want  error
	}{
		{"saved", skipOutcomeStub{matched: true, kept: &skip}, nil},
		{"write failed", skipOutcomeStub{err: writeFailed}, writeFailed},
		{"different occurrence", skipOutcomeStub{kept: &skip}, askround.ErrInteractionIDReused},
		{"withdrawal without skip", skipOutcomeStub{matched: true}, askround.ErrInteractionIDReused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := PersistSkip(t.Context(), tc.store, ix, skip, "", time.Second); !errors.Is(err, tc.want) {
				t.Fatalf("PersistSkip = %v, want %v", err, tc.want)
			}
		})
	}
}
