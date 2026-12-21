package docwriter_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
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

type createRaceStore struct {
	*memKBStore
	mu          sync.Mutex
	armed       bool
	onFirstRace func(ctx context.Context) error
}

func (s *createRaceStore) Commit(ctx context.Context, c kbdoc.Commit) (kbdoc.CommitReceipt, error) {
	s.mu.Lock()
	fire := s.armed
	s.armed = false
	s.mu.Unlock()
	if fire {
		if err := s.onFirstRace(ctx); err != nil {
			return kbdoc.CommitReceipt{}, err
		}
		return kbdoc.CommitReceipt{}, &kbdoc.Error{Code: kbdoc.CodeConflict, Field: "base_revision", Message: "concurrent create won"}
	}
	return s.memKBStore.Commit(ctx, c)
}

func TestPutRecordingCASRetryUpdatesCreatedFlag(t *testing.T) {
	t.Run("retry updates existing recording", func(t *testing.T) {
		ctx := context.Background()
		base := NewMemStore()
		seedSvc := newTestService(t, base)
		racer := &createRaceStore{
			memKBStore: base,
			armed:      true,
			onFirstRace: func(ctx context.Context) error {
				u := meetingUpload()
				u.Revision = 1
				_, err := seedSvc.PutRecording(ctx, docwriter.PutRecordingRequest{ID: testDomain, Upload: u, Duration: 60})
				return err
			},
		}
		svc := newTestService(t, racer)
		u := meetingUpload()
		u.Revision = 2
		out, err := svc.PutRecording(ctx, docwriter.PutRecordingRequest{ID: testDomain, Upload: u, Duration: 90})
		if err != nil {
			t.Fatalf("PutRecording after create race: %v", err)
		}
		if out.Status != docwriter.StatusStored || !out.Changed {
			t.Fatalf("outcome = %+v, want stored+changed", out)
		}
		if out.Created {
			t.Fatal("PutRecording updated an existing recording after CAS retry; Created must be false")
		}
	})

	t.Run("retry becomes stale", func(t *testing.T) {
		ctx := context.Background()
		base := NewMemStore()
		seedSvc := newTestService(t, base)
		racer := &createRaceStore{
			memKBStore: base,
			armed:      true,
			onFirstRace: func(ctx context.Context) error {
				u := meetingUpload()
				u.Revision = 5
				_, err := seedSvc.PutRecording(ctx, docwriter.PutRecordingRequest{ID: testDomain, Upload: u, Duration: 60})
				return err
			},
		}
		svc := newTestService(t, racer)
		u := meetingUpload()
		u.Revision = 2
		out, err := svc.PutRecording(ctx, docwriter.PutRecordingRequest{ID: testDomain, Upload: u, Duration: 90})
		if err != nil {
			t.Fatalf("PutRecording stale after create race: %v", err)
		}
		if out.Status != docwriter.StatusStale || out.Changed {
			t.Fatalf("outcome = %+v, want stale+unchanged", out)
		}
		if out.Created {
			t.Fatal("stale PutRecording after CAS retry must not report Created=true")
		}
	})
}
