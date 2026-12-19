package meetingbook

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/recordinghost"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// fakeCapture is a scripted recordinghost.Capture. It embeds the interface so untested methods stay out of the way;
// the seven projected hooks plus Artifacts are overridden.
type fakeCapture struct {
	recordinghost.Capture
	mu sync.Mutex

	putOut recordingwire.RecordingPut
	putErr error
	puts   []fakePutCall

	stopState recordingwire.CaptureStopState
	stopErr   error
	stops     []string

	attErr error
	att    []fakeAttCall

	appendNext int
	appendErr  error
	appends    []fakeAppendCall

	artifact      recordingwire.Artifact
	artifactAdded bool
	artifactErr   error
	artifactIDs   []string

	active    []recordingwire.ActiveCapture
	activeErr error
	kinds     []recordingwire.CaptureKind

	snap    recordingwire.CaptureLiveSnapshot
	snapErr error
	snapIDs []string

	artifacts []recordingwire.Artifact
}

type fakePutCall struct {
	id string
	u  recordingwire.RecordingUpload
}
type fakeAttCall struct {
	id         string
	attendance string
}
type fakeAppendCall struct {
	id   string
	from int
	n    int
}

func (f *fakeCapture) Put(_ context.Context, id string, u recordingwire.RecordingUpload) (recordingwire.RecordingPut, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, fakePutCall{id: id, u: u})
	return f.putOut, f.putErr
}

func (f *fakeCapture) Stop(_ context.Context, id string) (recordingwire.CaptureStopState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, id)
	return f.stopState, f.stopErr
}

func (f *fakeCapture) SetAttendance(_ context.Context, id, attendance string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.att = append(f.att, fakeAttCall{id: id, attendance: attendance})
	return f.attErr
}

func (f *fakeCapture) AppendLive(_ context.Context, id string, from int, segs []recordingwire.LiveSegment) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appends = append(f.appends, fakeAppendCall{id: id, from: from, n: len(segs)})
	return f.appendNext, f.appendErr
}

func (f *fakeCapture) UpsertArtifact(_ context.Context, id string, _ recordingwire.ArtifactUpsert) (recordingwire.Artifact, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.artifactIDs = append(f.artifactIDs, id)
	return f.artifact, f.artifactAdded, f.artifactErr
}

func (f *fakeCapture) ActiveCaptures(_ context.Context, kind recordingwire.CaptureKind) ([]recordingwire.ActiveCapture, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kinds = append(f.kinds, kind)
	return f.active, f.activeErr
}

func (f *fakeCapture) LiveSnapshot(_ context.Context, id string) (recordingwire.CaptureLiveSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapIDs = append(f.snapIDs, id)
	return f.snap, f.snapErr
}

func (f *fakeCapture) Artifacts(_ context.Context, _ string) ([]recordingwire.Artifact, error) {
	return f.artifacts, nil
}

func newProjectorPair(t *testing.T, inner recordinghost.Capture) (recordinghost.Capture, *meetingsessionapp.Service) {
	t.Helper()
	svc := meetingsessionapp.NewService(nil)
	cap := ProjectCapture(inner, func() *meetingsessionapp.Service { return svc })
	if cap == nil {
		t.Fatal("ProjectCapture returned nil for a non-nil inner")
	}
	return cap, svc
}

func TestProjectCaptureNilContracts(t *testing.T) {
	t.Parallel()
	if got := ProjectCapture(nil, func() *meetingsessionapp.Service { return meetingsessionapp.NewService(nil) }); got != nil {
		t.Fatalf("nil inner must return nil, got %T", got)
	}
	inner := &fakeCapture{}
	if got := ProjectCapture(inner, nil); got == nil || got != recordinghost.Capture(inner) {
		t.Fatal("nil sessionFn must return the inner capture unchanged")
	}
}

func TestProjectCapturePutProjectsIdentityAttendanceAndEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Active capture-bearing upload with the role on the room upload (the in-process Lark path). The writer's
	// authoritative Put result carries the post-write role; the decorator projects that, not the request.
	fake := &fakeCapture{}
	cap, svc := newProjectorPair(t, fake)
	setStoredPut := func(attendance string) {
		fake.putOut = recordingwire.RecordingPut{Status: recordingwire.RecordingStored, Attendance: attendance}
	}
	setStoredPut(recordingwire.AttendanceListener)
	u := recordingwire.RecordingUpload{
		Title: "Standup",
		Room:  &recordingwire.RoomUpload{Attendance: recordingwire.AttendanceListener},
		Capture: &recordingwire.MeetingCapture{
			Kind:      recordingwire.CaptureKindLark,
			MeetingID: recordingwire.CaptureMeetingID("meeting-9"),
		},
	}
	if _, err := cap.Put(ctx, "rec-1", u); err != nil {
		t.Fatal(err)
	}
	got, ok := svc.CaptureOf("rec-1")
	if !ok {
		t.Fatal("Put must upsert the projection")
	}
	if got.Source != meetingsessionwire.CaptureSource("lark") || got.ExternalID != meetingsessionwire.CaptureExternalID("meeting-9") {
		t.Fatalf("source/external = %q/%q", got.Source, got.ExternalID)
	}
	if got.Title != "Standup" || got.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("title/attendance = %q/%q", got.Title, got.Attendance)
	}

	// A top-level attendance role is read from the authoritative Put result too.
	setStoredPut(recordingwire.AttendanceParticipant)
	if _, err := cap.Put(ctx, "rec-2", recordingwire.RecordingUpload{
		Attendance: recordingwire.AttendanceParticipant,
		Capture:    &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark},
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := svc.CaptureOf("rec-2"); !ok || got.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("authoritative attendance not projected: %+v ok=%v", got, ok)
	}

	// A partial upload without Capture metadata still merges the title into an existing projection. For a room
	// meeting an upload that omits Room makes the writer clear the role, so the authoritative result is "off" and
	// the old listener must not linger (the clear is covered exhaustively below).
	setStoredPut(recordingwire.AttendanceOff)
	if _, err := cap.Put(ctx, "rec-1", recordingwire.RecordingUpload{Title: "Renamed"}); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.CaptureOf("rec-1")
	if got.Title != "Renamed" || got.Source != "lark" {
		t.Fatalf("partial upload must refresh title while preserving identity: %+v", got)
	}
	if got.Attendance != "" {
		t.Fatalf("authoritative off must clear the old role, got %q", got.Attendance)
	}

	// A partial upload for an unknown domain is ignored rather than creating a sparse projection.
	setStoredPut(recordingwire.AttendanceOff)
	if _, err := cap.Put(ctx, "rec-unknown", recordingwire.RecordingUpload{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CaptureOf("rec-unknown"); ok {
		t.Fatal("capture-less upload for an unknown domain must not create a projection")
	}

	// Terminal uploads end the projection regardless of the put's attendance.
	setStoredPut(recordingwire.AttendanceParticipant)
	end := time.Now()
	if _, err := cap.Put(ctx, "rec-1", recordingwire.RecordingUpload{Complete: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CaptureOf("rec-1"); ok {
		t.Fatal("Complete upload must remove the projection")
	}
	if _, err := cap.Put(ctx, "rec-2", recordingwire.RecordingUpload{EndedAt: &end}); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CaptureOf("rec-2"); ok {
		t.Fatal("EndedAt upload must remove the projection")
	}
}

func TestProjectCapturePutErrorDoesNotProject(t *testing.T) {
	t.Parallel()
	fake := &fakeCapture{putErr: errors.New("readonly")}
	cap, svc := newProjectorPair(t, fake)
	if _, err := cap.Put(context.Background(), "rec-err", recordingwire.RecordingUpload{
		Capture: &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark},
	}); err == nil {
		t.Fatal("Put error must propagate")
	}
	if _, ok := svc.CaptureOf("rec-err"); ok {
		t.Fatal("failed Put must not project")
	}
}

func TestProjectCaptureStopStates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	fake := &fakeCapture{stopState: recordingwire.CaptureStopStopping}
	cap, svc := newProjectorPair(t, fake)
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-stop", State: meetingsessionwire.CaptureStateActive})
	state, err := cap.Stop(ctx, "rec-stop")
	if err != nil || state != recordingwire.CaptureStopStopping {
		t.Fatalf("Stop = %q, %v", state, err)
	}
	if _, ok := svc.CaptureOf("rec-stop"); !ok {
		t.Fatal("stopping must keep the projection active until the terminal upload/snapshot")
	}

	fake.stopState = recordingwire.CaptureStopEnded
	if _, err := cap.Stop(ctx, "rec-stop"); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CaptureOf("rec-stop"); ok {
		t.Fatal("ended stop must remove the projection")
	}

	fake.stopErr = errors.New("missing")
	if _, err := cap.Stop(ctx, "rec-stop"); err == nil {
		t.Fatal("Stop error must propagate")
	}
}

func TestProjectCaptureSetAttendance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{}
	cap, svc := newProjectorPair(t, fake)

	if err := cap.SetAttendance(ctx, "rec-a", "participant"); err != nil {
		t.Fatal(err)
	}
	got, ok := svc.CaptureOf("rec-a")
	if !ok || got.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("attendance not projected: %+v ok=%v", got, ok)
	}

	// An unparseable role (off/notes) is passed through but not projected.
	if err := cap.SetAttendance(ctx, "rec-a", "off"); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.CaptureOf("rec-a")
	if got.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("off must not overwrite the role, got %q", got.Attendance)
	}

	fake.attErr = errors.New("denied")
	if err := cap.SetAttendance(ctx, "rec-a", "listener"); err == nil {
		t.Fatal("SetAttendance error must propagate")
	}
	got, _ = svc.CaptureOf("rec-a")
	if got.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatal("failed SetAttendance must not project")
	}
}

func TestProjectCaptureAppendLive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{appendNext: 14}
	cap, svc := newProjectorPair(t, fake)

	next, err := cap.AppendLive(ctx, "rec-live", 0, []recordingwire.LiveSegment{{}})
	if err != nil || next != 14 {
		t.Fatalf("AppendLive = %d, %v", next, err)
	}
	got, ok := svc.CaptureOf("rec-live")
	if !ok || got.LiveLineCount != 14 {
		t.Fatalf("live count not projected: %+v ok=%v", got, ok)
	}

	fake.appendErr = errors.New("readonly")
	if _, err := cap.AppendLive(ctx, "rec-live", 14, nil); err == nil {
		t.Fatal("AppendLive error must propagate")
	}
	got, _ = svc.CaptureOf("rec-live")
	if got.LiveLineCount != 14 {
		t.Fatal("failed AppendLive must not move the count")
	}
}

func TestProjectCaptureUpsertArtifact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{artifactAdded: true}
	cap, svc := newProjectorPair(t, fake)

	if _, added, err := cap.UpsertArtifact(ctx, "rec-art", recordingwire.ArtifactUpsert{}); err != nil || !added {
		t.Fatalf("UpsertArtifact added=%v err=%v", added, err)
	}
	got, _ := svc.CaptureOf("rec-art")
	if got.ArtifactCount != 1 {
		t.Fatalf("artifact count = %d, want 1", got.ArtifactCount)
	}

	fake.artifactAdded = false
	if _, added, err := cap.UpsertArtifact(ctx, "rec-art", recordingwire.ArtifactUpsert{}); err != nil || added {
		t.Fatalf("UpsertArtifact = added=%v err=%v", added, err)
	}
	got, _ = svc.CaptureOf("rec-art")
	if got.ArtifactCount != 1 {
		t.Fatalf("non-material upsert must not increment, count=%d", got.ArtifactCount)
	}

	fake.artifactErr = errors.New("boom")
	if _, _, err := cap.UpsertArtifact(ctx, "rec-art", recordingwire.ArtifactUpsert{}); err == nil {
		t.Fatal("UpsertArtifact error must propagate")
	}
}

func TestProjectCaptureActiveCapturesSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{active: []recordingwire.ActiveCapture{
		{
			ID:         "rec-1",
			Title:      "Live one",
			Attendance: "participant",
			Capture:    recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark, MeetingID: "ext-1"},
		},
		{ID: "rec-2", Capture: recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark}},
	}}
	cap, svc := newProjectorPair(t, fake)

	// A stale Lark entry and an other-source entry exist before the authoritative sync.
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-old", Source: "lark", Title: "Old"})
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-web", Source: "web"})

	active, err := cap.ActiveCaptures(ctx, recordingwire.CaptureKindLark)
	if err != nil || len(active) != 2 {
		t.Fatalf("ActiveCaptures = %d, %v", len(active), err)
	}
	if fake.kinds[0] != recordingwire.CaptureKindLark {
		t.Fatal("kind must pass through unchanged")
	}
	if _, ok := svc.CaptureOf("rec-old"); ok {
		t.Fatal("stale lark entry must be synced away")
	}
	if _, ok := svc.CaptureOf("rec-web"); !ok {
		t.Fatal("other-source entry must survive a lark-scoped sync")
	}
	got, ok := svc.CaptureOf("rec-1")
	if !ok || got.Source != "lark" || got.ExternalID != "ext-1" || got.Title != "Live one" ||
		got.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("active capture not projected: %+v ok=%v", got, ok)
	}

	// An error from the inner port must not sync.
	fake.activeErr = errors.New("kb down")
	if _, err := cap.ActiveCaptures(ctx, ""); err == nil {
		t.Fatal("ActiveCaptures error must propagate")
	}
}

func TestProjectCaptureLiveSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ended := time.Now()

	// Active snapshot with real counts.
	fake := &fakeCapture{snap: recordingwire.CaptureLiveSnapshot{
		Topics:     []recordingwire.LiveTopic{{}},
		Highlights: []recordingwire.LiveHighlight{{}, {}},
		Artifacts:  []recordingwire.Artifact{{}},
	}}
	cap, svc := newProjectorPair(t, fake)
	snap, err := cap.LiveSnapshot(ctx, "rec-snap")
	if err != nil || len(snap.Topics) != 1 {
		t.Fatalf("LiveSnapshot = %+v, %v", snap, err)
	}
	got, ok := svc.CaptureOf("rec-snap")
	if !ok {
		t.Fatal("snapshot must project counts")
	}
	if got.TopicCount != 1 || got.HighlightCount != 2 || got.ArtifactCount != 1 {
		t.Fatalf("counts = %+v", got)
	}

	// Terminal snapshot removes the projection.
	fake.snap = recordingwire.CaptureLiveSnapshot{Complete: true, EndedAt: ended}
	if _, err := cap.LiveSnapshot(ctx, "rec-snap"); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.CaptureOf("rec-snap"); ok {
		t.Fatal("terminal snapshot must remove the projection")
	}

	fake.snapErr = errors.New("read failed")
	if _, err := cap.LiveSnapshot(ctx, "rec-snap"); err == nil {
		t.Fatal("LiveSnapshot error must propagate")
	}
}

func TestProjectCapturePassesThroughOtherMethods(t *testing.T) {
	t.Parallel()
	fake := &fakeCapture{artifacts: []recordingwire.Artifact{{}}}
	cap, _ := newProjectorPair(t, fake)
	arts, err := cap.Artifacts(context.Background(), "rec-1")
	if err != nil || len(arts) != 1 {
		t.Fatalf("Artifacts passthrough = %d, %v", len(arts), err)
	}
}

func TestProjectCaptureSnapshotEndToEndWithRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := meetingsessionapp.NewService(nil)
	if err := svc.PutGuest(ctx, "room-e2e", meetingsessionwire.GuestRecord{
		MachineID: "m1",
		Kind:      meetingsessionwire.GuestKindMeeting,
		DomainID:  "rec-e2e",
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeCapture{
		appendNext: 2,
		putOut:     recordingwire.RecordingPut{Status: recordingwire.RecordingStored, Attendance: recordingwire.AttendanceParticipant},
	}
	cap := ProjectCapture(fake, func() *meetingsessionapp.Service { return svc })

	u := recordingwire.RecordingUpload{
		Title: "End to end",
		Room:  &recordingwire.RoomUpload{Attendance: recordingwire.AttendanceParticipant},
		Capture: &recordingwire.MeetingCapture{
			Kind:      recordingwire.CaptureKindLark,
			MeetingID: recordingwire.CaptureMeetingID("meeting-e2e"),
		},
	}
	if _, err := cap.Put(ctx, "rec-e2e", u); err != nil {
		t.Fatal(err)
	}
	if _, err := cap.AppendLive(ctx, "rec-e2e", 0, []recordingwire.LiveSegment{{}, {}}); err != nil {
		t.Fatal(err)
	}

	snap, err := svc.Snapshot(ctx, "m1", "room-e2e")
	if err != nil {
		t.Fatal(err)
	}
	if snap.DomainID != "rec-e2e" || snap.Room == nil {
		t.Fatalf("room binding missing: %+v", snap)
	}
	if snap.Capture == nil {
		t.Fatal("Snapshot must aggregate the projected capture")
	}
	if snap.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("attendance = %q", snap.Attendance)
	}
	if snap.Capture.LiveLineCount != 2 || snap.Capture.ExternalID != "meeting-e2e" {
		t.Fatalf("capture = %+v", snap.Capture)
	}
	if snap.Revision != snap.Capture.Revision {
		t.Fatalf("revision %d must track capture %d", snap.Revision, snap.Capture.Revision)
	}
}

func TestProjectCaptureConcurrent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{appendNext: 1, active: []recordingwire.ActiveCapture{
		{ID: "rec-c", Capture: recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark}},
	}}
	svc := meetingsessionapp.NewService(nil)
	cap := ProjectCapture(fake, func() *meetingsessionapp.Service { return svc })

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "rec-c"
			_, _ = cap.Put(ctx, id, recordingwire.RecordingUpload{
				Title:   "t",
				Capture: &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark},
				Room:    &recordingwire.RoomUpload{Attendance: recordingwire.AttendanceListener},
			})
			_, _ = cap.Stop(ctx, id)
			_ = cap.SetAttendance(ctx, id, "participant")
			_, _ = cap.AppendLive(ctx, id, 0, nil)
			_, _, _ = cap.UpsertArtifact(ctx, id, recordingwire.ArtifactUpsert{})
			_, _ = cap.ActiveCaptures(ctx, recordingwire.CaptureKindLark)
			_, _ = cap.LiveSnapshot(ctx, id)
		}(i)
	}
	wg.Wait()
}

// fakeOptionalCapture embeds the base fake and adds the two optional production capabilities, recording the calls
// so the decorator's forwarding can be asserted.
type fakeOptionalCapture struct {
	*fakeCapture
	mu        sync.Mutex
	askCalls  []fakeAskCall
	markCalls []fakeMarkCall
	askOut    recordingwire.LiveAsk
	askErr    error
	markErr   error
}

type fakeAskCall struct {
	id    string
	askID string
	at    float64
}
type fakeMarkCall struct {
	id string
	at time.Time
}

func (f *fakeOptionalCapture) AskFromCaptions(_ context.Context, id, askID string, at float64) (recordingwire.LiveAsk, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.askCalls = append(f.askCalls, fakeAskCall{id: id, askID: askID, at: at})
	return f.askOut, f.askErr
}

func (f *fakeOptionalCapture) MarkCaptureOwnerAsked(_ context.Context, id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markCalls = append(f.markCalls, fakeMarkCall{id: id, at: at})
	return f.markErr
}

// fakeAskOnly implements only the caption-ask capability.
type fakeAskOnly struct {
	*fakeCapture
}

func (f *fakeAskOnly) AskFromCaptions(context.Context, string, string, float64) (recordingwire.LiveAsk, error) {
	return recordingwire.LiveAsk{}, nil
}

// fakeMarkOnly implements only the owner-marker capability.
type fakeMarkOnly struct {
	*fakeCapture
}

func (f *fakeMarkOnly) MarkCaptureOwnerAsked(context.Context, string, time.Time) error { return nil }

func TestProjectCapturePreservesOptionalCapabilities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sessionFn := func() *meetingsessionapp.Service { return meetingsessionapp.NewService(nil) }

	// An inner with neither capability keeps the decorator without them: no faked implementations.
	plain := ProjectCapture(&fakeCapture{}, sessionFn)
	if _, ok := plain.(captureCaptionAsker); ok {
		t.Fatal("decorator must not implement AskFromCaptions when inner does not")
	}
	if _, ok := plain.(captureOwnerMarker); ok {
		t.Fatal("decorator must not implement MarkCaptureOwnerAsked when inner does not")
	}

	// Ask-only exposes just the ask capability.
	askOnly := ProjectCapture(&fakeAskOnly{fakeCapture: &fakeCapture{}}, sessionFn)
	if _, ok := askOnly.(captureCaptionAsker); !ok {
		t.Fatal("ask-only inner must expose AskFromCaptions")
	}
	if _, ok := askOnly.(captureOwnerMarker); ok {
		t.Fatal("ask-only inner must not expose MarkCaptureOwnerAsked")
	}

	// Mark-only exposes just the marker capability.
	markOnly := ProjectCapture(&fakeMarkOnly{fakeCapture: &fakeCapture{}}, sessionFn)
	if _, ok := markOnly.(captureOwnerMarker); !ok {
		t.Fatal("mark-only inner must expose MarkCaptureOwnerAsked")
	}
	if _, ok := markOnly.(captureCaptionAsker); ok {
		t.Fatal("mark-only inner must not expose AskFromCaptions")
	}

	// Both capabilities are exposed and calls are forwarded to the inner, with values and errors intact.
	inner := &fakeOptionalCapture{
		fakeCapture: &fakeCapture{},
		askOut:      recordingwire.LiveAsk{ID: "ask-9"},
	}
	wrapped := ProjectCapture(inner, sessionFn)
	asker, ok := wrapped.(captureCaptionAsker)
	if !ok {
		t.Fatal("both-capable inner must expose AskFromCaptions")
	}
	marker, ok := wrapped.(captureOwnerMarker)
	if !ok {
		t.Fatal("both-capable inner must expose MarkCaptureOwnerAsked")
	}
	ask, err := asker.AskFromCaptions(ctx, "rec-1", "ask-1", 12.5)
	if err != nil || ask.ID != "ask-9" {
		t.Fatalf("AskFromCaptions not forwarded: %+v %v", ask, err)
	}
	when := time.Unix(1700000000, 0).UTC()
	if err := marker.MarkCaptureOwnerAsked(ctx, "rec-1", when); err != nil {
		t.Fatal(err)
	}
	inner.mu.Lock()
	defer inner.mu.Unlock()
	if len(inner.askCalls) != 1 || inner.askCalls[0] != (fakeAskCall{id: "rec-1", askID: "ask-1", at: 12.5}) {
		t.Fatalf("AskFromCaptions call not forwarded exactly: %+v", inner.askCalls)
	}
	if len(inner.markCalls) != 1 || inner.markCalls[0].id != "rec-1" || !inner.markCalls[0].at.Equal(when) {
		t.Fatalf("MarkCaptureOwnerAsked call not forwarded exactly: %+v", inner.markCalls)
	}
}

func TestProjectCapturePutStaleAndExpiredSkipProjection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	capture := &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark}

	t.Run("stale terminal keeps active projection and creates nothing", func(t *testing.T) {
		t.Parallel()
		fake := &fakeCapture{putOut: recordingwire.RecordingPut{Status: recordingwire.RecordingStale}}
		cap, svc := newProjectorPair(t, fake)
		svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-stale", State: meetingsessionwire.CaptureStateActive, Title: "live"})

		if _, err := cap.Put(ctx, "rec-stale", recordingwire.RecordingUpload{Complete: true}); err != nil {
			t.Fatal(err)
		}
		if _, ok := svc.CaptureOf("rec-stale"); !ok {
			t.Fatal("a stale terminal upload must not delete the active projection")
		}
		if _, err := cap.Put(ctx, "rec-stale-new", recordingwire.RecordingUpload{Capture: capture}); err != nil {
			t.Fatal(err)
		}
		if _, ok := svc.CaptureOf("rec-stale-new"); ok {
			t.Fatal("a stale capture upload must not create a projection")
		}
	})

	t.Run("expired creates nothing and does not revive ended", func(t *testing.T) {
		t.Parallel()
		fake := &fakeCapture{putOut: recordingwire.RecordingPut{Status: recordingwire.RecordingExpired}}
		cap, svc := newProjectorPair(t, fake)

		if _, err := cap.Put(ctx, "rec-exp-new", recordingwire.RecordingUpload{Capture: capture}); err != nil {
			t.Fatal(err)
		}
		if _, ok := svc.CaptureOf("rec-exp-new"); ok {
			t.Fatal("an expired capture upload must not create a projection")
		}

		svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-exp", State: meetingsessionwire.CaptureStateActive})
		svc.ProjectCaptureEnd("rec-exp")
		if _, err := cap.Put(ctx, "rec-exp", recordingwire.RecordingUpload{Capture: capture, Title: "late"}); err != nil {
			t.Fatal(err)
		}
		if _, ok := svc.CaptureOf("rec-exp"); ok {
			t.Fatal("an expired upload must not revive an ended projection")
		}
	})
}

func TestProjectCapturePutStoppedEndsProjection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &fakeCapture{putOut: recordingwire.RecordingPut{
		Status:  recordingwire.RecordingStored,
		Stopped: true,
	}}
	cap, svc := newProjectorPair(t, fake)
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "rec-stop", State: meetingsessionwire.CaptureStateActive})

	// The request itself is not terminal, but the authoritative result says the hub stopped the meeting.
	put, err := cap.Put(ctx, "rec-stop", recordingwire.RecordingUpload{
		Capture: &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !put.Stopped {
		t.Fatal("the Stopped result must pass through unchanged")
	}
	if _, ok := svc.CaptureOf("rec-stop"); ok {
		t.Fatal("put.Stopped must end and remove the active projection")
	}
}

// TestProjectCapturePutStoppedWinsOverStaleAndExpired covers the PR #35111 residual P2: the writer stamps put.Stopped
// from the stored recording before its stale/expired early returns, so a delayed older upload can be both stale (or
// expired) and authoritative-stopped. The stopped fact must end the projection; a stale result that is not stopped must
// keep the active projection untouched.
func TestProjectCapturePutStoppedWinsOverStaleAndExpired(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for _, status := range []recordingwire.RecordingPutStatus{
		recordingwire.RecordingStale,
		recordingwire.RecordingExpired,
	} {
		status := status
		t.Run(string(status)+" stopped removes active projection", func(t *testing.T) {
			t.Parallel()
			fake := &fakeCapture{putOut: recordingwire.RecordingPut{Status: status, Stopped: true}}
			cap, svc := newProjectorPair(t, fake)
			svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
				DomainID: "rec-late-stop", State: meetingsessionwire.CaptureStateActive, Title: "live",
			})

			// The request also claims completion, but for a stale/expired result only the authoritative
			// put.Stopped may act; the request-derived terminal field must not be what ends it.
			put, err := cap.Put(ctx, "rec-late-stop", recordingwire.RecordingUpload{Complete: true})
			if err != nil {
				t.Fatal(err)
			}
			if !put.Stopped {
				t.Fatal("the Stopped result must pass through unchanged")
			}
			if _, ok := svc.CaptureOf("rec-late-stop"); ok {
				t.Fatalf("a %s Put carrying Stopped must ProjectCaptureEnd and remove the active projection", status)
			}
		})
	}

	t.Run("stale not stopped keeps active projection", func(t *testing.T) {
		t.Parallel()
		fake := &fakeCapture{putOut: recordingwire.RecordingPut{Status: recordingwire.RecordingStale, Stopped: false}}
		cap, svc := newProjectorPair(t, fake)
		svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
			DomainID: "rec-stale-live", State: meetingsessionwire.CaptureStateActive, Title: "live",
		})

		if _, err := cap.Put(ctx, "rec-stale-live", recordingwire.RecordingUpload{Complete: true}); err != nil {
			t.Fatal(err)
		}
		if _, ok := svc.CaptureOf("rec-stale-live"); !ok {
			t.Fatal("a stale Put without authoritative Stopped must leave the active projection in place")
		}
	})
}

func TestProjectCapturePutAuthoritativeAttendance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	capture := &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark}

	for _, tc := range []struct {
		name string
		raw  string
		want meetingsessionwire.AttendanceRole
	}{
		{"empty clears", "", ""},
		{"off clears", recordingwire.AttendanceOff, ""},
		{"notes clears", recordingwire.AttendanceNotes, ""},
		{"listener switches", recordingwire.AttendanceListener, meetingsessionwire.AttendanceListener},
		{"participant switches", recordingwire.AttendanceParticipant, meetingsessionwire.AttendanceParticipant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeCapture{putOut: recordingwire.RecordingPut{Status: recordingwire.RecordingStored, Attendance: tc.raw}}
			cap, svc := newProjectorPair(t, fake)
			svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
				DomainID: "rec-att", State: meetingsessionwire.CaptureStateActive,
				Attendance: meetingsessionwire.AttendanceParticipant,
			})
			if _, err := cap.Put(ctx, "rec-att", recordingwire.RecordingUpload{Capture: capture}); err != nil {
				t.Fatal(err)
			}
			got, ok := svc.CaptureOf("rec-att")
			if !ok {
				t.Fatal("a stored active Put must keep the projection")
			}
			if got.Attendance != tc.want {
				t.Fatalf("attendance = %q, want %q", got.Attendance, tc.want)
			}
		})
	}
}

func TestProjectCaptureNonPutUpdatesDoNotClearAttendance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// A LiveSnapshot carries no authoritative attendance; it must leave a projected role intact.
	fake := &fakeCapture{snap: recordingwire.CaptureLiveSnapshot{Artifacts: []recordingwire.Artifact{{N: 1}}}}
	cap, svc := newProjectorPair(t, fake)
	svc.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID: "rec-keep", State: meetingsessionwire.CaptureStateActive,
		Attendance: meetingsessionwire.AttendanceListener,
	})
	if _, err := cap.LiveSnapshot(ctx, "rec-keep"); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.CaptureOf("rec-keep")
	if got.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("LiveSnapshot must not clear attendance, got %q", got.Attendance)
	}

	// A source-scoped ActiveCaptures sync whose authoritative row omits a neutral role must also preserve it.
	fake.active = []recordingwire.ActiveCapture{{ID: "rec-keep", Capture: recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark}}}
	if _, err := cap.ActiveCaptures(ctx, recordingwire.CaptureKindLark); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.CaptureOf("rec-keep")
	if got.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("ActiveCaptures sync must not clear attendance, got %q", got.Attendance)
	}
}

func TestProjectCaptureUpsertArtifactDedupsByNumber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// Every UpsertArtifact reports material=true (a repeated material edit of the same artifact).
	fake := &fakeCapture{
		artifact:      recordingwire.Artifact{N: 1},
		artifactAdded: true,
	}
	cap, svc := newProjectorPair(t, fake)

	upsert := func() {
		t.Helper()
		art, material, err := cap.UpsertArtifact(ctx, "rec-art", recordingwire.ArtifactUpsert{})
		if err != nil || !material {
			t.Fatalf("UpsertArtifact material=%v err=%v", material, err)
		}
		if art.N != 1 {
			t.Fatalf("art.N = %d, want 1", art.N)
		}
	}
	upsert()
	upsert() // same stable number, another material update: no second count
	if got, _ := svc.CaptureOf("rec-art"); got.ArtifactCount != 1 {
		t.Fatalf("repeated material update of one artifact counted %d, want 1", got.ArtifactCount)
	}

	// A genuinely different artifact numbers 2 counts once more.
	fake.artifact = recordingwire.Artifact{N: 2}
	if _, _, err := cap.UpsertArtifact(ctx, "rec-art", recordingwire.ArtifactUpsert{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.CaptureOf("rec-art"); got.ArtifactCount != 2 {
		t.Fatalf("new artifact count = %d, want 2", got.ArtifactCount)
	}
}
