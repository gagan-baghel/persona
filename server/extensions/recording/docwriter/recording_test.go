package docwriter_test

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/docwriter"
)

func TestPutRecordingPreservesStoppedEndedAtWhenUploadOmitsEndedAt(t *testing.T) {
	ctx := context.Background()
	st, svc := newMemService(t)

	initial := meetingUpload()
	initial.Revision = 1
	if _, err := svc.PutRecording(ctx, docwriter.PutRecordingRequest{
		ID:       testDomain,
		Upload:   initial,
		Duration: 120,
		Complete: false,
	}); err != nil {
		t.Fatalf("initial PutRecording: %v", err)
	}

	stopAt := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)
	if _, err := svc.Stop(ctx, docwriter.StopRequest{ID: testDomain, At: stopAt}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stopped := metaOf(t, st, testDomain)
	wantEnd := initial.StartedAt.Add(120 * time.Second).UTC()
	if !stopped.EndedAt.Equal(wantEnd) {
		t.Fatalf("stopped EndedAt = %v, want %v", stopped.EndedAt, wantEnd)
	}

	// Trailing recorder upload with a newer revision and zero EndedAt must stay
	// complete and preserve the hub-stopped EndedAt.
	trailing := meetingUpload()
	trailing.Revision = 2
	out, err := svc.PutRecording(ctx, docwriter.PutRecordingRequest{
		ID:       testDomain,
		Upload:   trailing,
		Duration: 120,
		Complete: false,
	})
	if err != nil {
		t.Fatalf("trailing PutRecording: %v", err)
	}
	if !out.Complete || !out.Stopped {
		t.Fatalf("trailing outcome = %+v, want complete+stopped", out)
	}
	after := metaOf(t, st, testDomain)
	if !after.Complete {
		t.Fatal("stopped recording lost Complete=true after trailing upload")
	}
	if !after.EndedAt.Equal(wantEnd) {
		t.Fatalf("stopped recording EndedAt = %v, want preserved %v", after.EndedAt, wantEnd)
	}

	// An explicit non-zero EndedAt from the recorder replaces the fallback end time.
	explicitEnd := initial.StartedAt.Add(150 * time.Second).UTC()
	finalUpload := meetingUpload()
	finalUpload.Revision = 3
	if _, err := svc.PutRecording(ctx, docwriter.PutRecordingRequest{
		ID:       testDomain,
		Upload:   finalUpload,
		Duration: 150,
		EndedAt:  explicitEnd,
		Complete: true,
	}); err != nil {
		t.Fatalf("explicit EndedAt PutRecording: %v", err)
	}
	afterExplicit := metaOf(t, st, testDomain)
	if !afterExplicit.EndedAt.Equal(explicitEnd) {
		t.Fatalf("explicit EndedAt = %v, want %v", afterExplicit.EndedAt, explicitEnd)
	}
}
