//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Without a layer (the module built out or switched off) every core seam is a stable no-op: nothing dangles into the
// module, and the core's own health space, workout upload and stored report are unaffected.
func TestHealthLayerSeamAbsentNoops(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), &memStore{})
	s.healthMod = nil
	ctx := context.Background()

	items, present, err := s.healthItems(ctx)
	if present || err != nil || items != nil {
		t.Fatalf("absent healthItems: items=%v present=%v err=%v", items, present, err)
	}
	if err := s.healthWorkoutReceived(ctx, assistantwire.StrengthWorkout{ID: "w"}); err != nil {
		t.Fatalf("absent healthWorkoutReceived rejected an upload: %v", err)
	}
	if _, ok, err := s.healthWorkoutReport(ctx, "w", "en"); ok || err != nil {
		t.Fatalf("absent healthWorkoutReport: ok=%v err=%v", ok, err)
	}
}

// With a layer the seams hand each call through, returning its items, recording its workout and its report prompt.
func TestHealthLayerSeamDelegates(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), &memStore{})
	layer := &platformtest.HealthLayer{
		ItemIDs:  []string{"water", "strength"},
		Report:   assistantwire.StrengthReportPrompt{Prompt: "assembled", Start: time.Now()},
		ReportOK: true,
	}
	s.healthMod = layer
	ctx := context.Background()

	items, present, err := s.healthItems(ctx)
	if !present || err != nil || !slices.Equal(items, layer.ItemIDs) || layer.ItemsCalls != 1 {
		t.Fatalf("present healthItems: items=%v present=%v err=%v calls=%d", items, present, err, layer.ItemsCalls)
	}
	w := assistantwire.StrengthWorkout{ID: "w1"}
	if err := s.healthWorkoutReceived(ctx, w); err != nil || len(layer.Received) != 1 || layer.Received[0].ID != "w1" {
		t.Fatalf("healthWorkoutReceived delegation: err=%v received=%v", err, layer.Received)
	}
	p, ok, err := s.healthWorkoutReport(ctx, "w1", "en")
	if !ok || err != nil || p.Prompt != "assembled" || len(layer.ReportIDs) != 1 || layer.ReportIDs[0] != "w1" {
		t.Fatalf("healthWorkoutReport delegation: p=%+v ok=%v err=%v ids=%v", p, ok, err, layer.ReportIDs)
	}
}

// The module's failures are surfaced, never hidden as success: an Items error keeps every item flag off, and a report
// error leaves the workout task's stored report in place.
func TestHealthLayerSeamSurfacesErrors(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), &memStore{})
	boom := errors.New("synthetic layer failure")
	s.healthMod = &platformtest.HealthLayer{ItemsErr: boom, ReceiveErr: boom, ReportErr: boom}
	ctx := context.Background()

	if _, _, err := s.healthItems(ctx); !errors.Is(err, boom) {
		t.Fatalf("healthItems error = %v", err)
	}
	if err := s.healthWorkoutReceived(ctx, assistantwire.StrengthWorkout{}); !errors.Is(err, boom) {
		t.Fatalf("healthWorkoutReceived error = %v", err)
	}
	if _, ok, err := s.healthWorkoutReport(ctx, "w", "en"); ok || !errors.Is(err, boom) {
		t.Fatalf("healthWorkoutReport error = %v ok=%v", err, ok)
	}
}

// The health space's prompt advertises the module's tools only while a layer supplies ItemIDs: without one it mentions
// neither health_intake nor health_strength, deterministically in every build.
func TestHealthClaudeMDItemFlagsFollowSeam(t *testing.T) {
	s := newServiceOn(t, healthHub(), &memStore{})
	ctx := context.Background()

	s.healthMod = nil
	if got := s.healthPrompt(ctx, "server").Render(); strings.Contains(got, "`health_intake`") || strings.Contains(got, "`health_strength`") {
		t.Fatal("absent layer advertised a Health module tool in the health space prompt")
	}

	s.healthMod = &platformtest.HealthLayer{ItemIDs: []string{"water", "strength"}}
	got := s.healthPrompt(ctx, "server").Render()
	if !strings.Contains(got, "`health_intake`") || !strings.Contains(got, "`health_strength`") {
		t.Fatalf("present layer's tools missing from the health space prompt: %s", got)
	}

	s.healthMod = &platformtest.HealthLayer{ItemsErr: errors.New("read failed")}
	if got := s.healthPrompt(ctx, "server").Render(); strings.Contains(got, "`health_intake`") || strings.Contains(got, "`health_strength`") {
		t.Fatal("an Items read failure left the module's tools in the health space prompt")
	}
}
