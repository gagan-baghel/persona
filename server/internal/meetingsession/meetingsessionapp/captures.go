package meetingsessionapp

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The capture projection is the one-way in-memory hot read model of the server-internal capture sources. It is never
// persisted: the capture port's authoritative ActiveCaptures list and lifecycle events rebuild and align it, so a
// restart starts empty and SyncActiveCaptures restores the active set. Every command is idempotent and keeps the
// four live counters once a lifecycle event has projected them; an empty field on a partial upsert never erases a
// value an earlier event set.

// ProjectCaptureUpsert creates the projection for DomainID or merges a partial observation into it. Non-zero fields
// of in overwrite the stored ones; zero fields are left untouched so a Put that carries identity and attendance
// cannot wipe the live counters an AppendLive or LiveSnapshot projected. The projection revision advances.
func (s *Service) ProjectCaptureUpsert(in meetingsessionwire.CaptureProjection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.captures[in.DomainID]
	if p == nil {
		p = &meetingsessionwire.CaptureProjection{DomainID: in.DomainID}
		s.captures[in.DomainID] = p
	}
	mergeCaptureIdentity(p, in)
	if p.State == "" {
		p.State = meetingsessionwire.CaptureStateActive
	}
	if in.LiveLineCount > 0 {
		p.LiveLineCount = in.LiveLineCount
	}
	if in.TopicCount > 0 {
		p.TopicCount = in.TopicCount
	}
	if in.HighlightCount > 0 {
		p.HighlightCount = in.HighlightCount
	}
	if in.ArtifactCount > 0 {
		p.ArtifactCount = in.ArtifactCount
	}
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureAttendance updates the projected attendance role. An invalid role is ignored: the closed neutral
// set has no value for "off" or a room-only notes role. A projection that does not exist yet is created active so a
// role event is never lost behind an ordering gap.
func (s *Service) ProjectCaptureAttendance(domainID meetingsessionwire.DomainID, role meetingsessionwire.AttendanceRole) {
	if !role.Valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.captures[domainID]
	if p == nil {
		p = &meetingsessionwire.CaptureProjection{DomainID: domainID, State: meetingsessionwire.CaptureStateActive}
		s.captures[domainID] = p
	}
	p.Attendance = role
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureLive advances the projected live-line position. The value is monotonic: an older position never moves
// the counter backwards.
func (s *Service) ProjectCaptureLive(domainID meetingsessionwire.DomainID, liveLineCount int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.captures[domainID]
	if p == nil {
		p = &meetingsessionwire.CaptureProjection{DomainID: domainID, State: meetingsessionwire.CaptureStateActive}
		s.captures[domainID] = p
	}
	if liveLineCount > p.LiveLineCount {
		p.LiveLineCount = liveLineCount
	}
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureSnapshot refreshes the counted collections from an authoritative LiveSnapshot. artifactNs are the
// stable numbers of the snapshot's artifacts; they both set the artifact count and realign the seen set so a later
// material update of an already-listed artifact is not counted again (including after a restart). When ended is true
// the capture has finished and leaves the active set; otherwise the counts are set to the snapshot's real values.
// LiveLineCount is owned by the AppendLive path and is not part of this command.
func (s *Service) ProjectCaptureSnapshot(domainID meetingsessionwire.DomainID, topics, highlights int, artifactNs []int, ended bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ended {
		if _, ok := s.captures[domainID]; ok {
			delete(s.captures, domainID)
			s.captureRev++
		}
		delete(s.captureArtifacts, domainID)
		return
	}
	p := s.captures[domainID]
	if p == nil {
		p = &meetingsessionwire.CaptureProjection{DomainID: domainID, State: meetingsessionwire.CaptureStateActive}
		s.captures[domainID] = p
	}
	p.TopicCount = topics
	p.HighlightCount = highlights
	p.ArtifactCount = len(artifactNs)
	seen := make(map[int]struct{}, len(artifactNs))
	for _, n := range artifactNs {
		seen[n] = struct{}{}
	}
	s.captureArtifacts[domainID] = seen
	p.State = meetingsessionwire.CaptureStateActive
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureArtifact records one UpsertArtifact outcome by the artifact's stable number n (Artifact.N, never
// reused within a recording). The count advances only the first time n is seen for the domain: UpsertArtifact's bool
// is a material-change flag that is also true for an edit of an existing artifact's title, URL or content, so a
// repeated material update must not inflate ArtifactCount.
func (s *Service) ProjectCaptureArtifact(domainID meetingsessionwire.DomainID, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.captureArtifacts[domainID]
	if seen == nil {
		seen = make(map[int]struct{})
		s.captureArtifacts[domainID] = seen
	}
	if _, ok := seen[n]; ok {
		return
	}
	seen[n] = struct{}{}
	p := s.captures[domainID]
	if p == nil {
		p = &meetingsessionwire.CaptureProjection{DomainID: domainID, State: meetingsessionwire.CaptureStateActive}
		s.captures[domainID] = p
	}
	p.ArtifactCount++
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureAttendanceAuthority sets the projected role from the store's authoritative post-Put attendance.
// Unlike ProjectCaptureAttendance, an empty or non-neutral value ("", "off", "notes") clears a previously projected
// participant/listener: a later room upload that omits Room turns the room role off. It does not create a projection,
// so a sparse capture-less upload for an unknown domain never materializes one.
func (s *Service) ProjectCaptureAttendanceAuthority(domainID meetingsessionwire.DomainID, raw string) {
	role, _ := meetingsessionwire.ParseAttendanceRole(raw) // zero value for off/notes/empty
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.captures[domainID]
	if p == nil || p.Attendance == role {
		return
	}
	p.Attendance = role
	s.bumpCaptureRevisionLocked(p)
}

// ProjectCaptureEnd removes domainID from the active projection set and drops its artifact dedup set. It is
// idempotent: an unknown domain is a no-op.
func (s *Service) ProjectCaptureEnd(domainID meetingsessionwire.DomainID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.captures[domainID]; !ok {
		delete(s.captureArtifacts, domainID)
		return
	}
	delete(s.captures, domainID)
	delete(s.captureArtifacts, domainID)
	s.captureRev++
}

// SyncActiveCaptures aligns the projection set with the capture port's authoritative ActiveCaptures list. With a
// non-empty source only that source's entries are reconciled (other sources are untouched); with an empty source the
// full active set is aligned. Entries missing from the authoritative list are removed. Existing entries keep the
// live counters the lifecycle hooks projected, while their identity fields are refreshed from the authoritative
// list. New entries are inserted from the list.
func (s *Service) SyncActiveCaptures(source meetingsessionwire.CaptureSource, active []meetingsessionwire.CaptureProjection) {
	s.mu.Lock()
	defer s.mu.Unlock()

	authoritative := make(map[meetingsessionwire.DomainID]meetingsessionwire.CaptureProjection, len(active))
	for _, in := range active {
		if source != "" && in.Source != source {
			continue
		}
		authoritative[in.DomainID] = in
	}

	for id, p := range s.captures {
		if source != "" && p.Source != source {
			continue
		}
		if _, ok := authoritative[id]; !ok {
			delete(s.captures, id)
			delete(s.captureArtifacts, id)
			s.captureRev++
		}
	}

	for id, in := range authoritative {
		p := s.captures[id]
		if p == nil {
			cp := in
			if !cp.State.Valid() {
				cp.State = meetingsessionwire.CaptureStateActive
			}
			s.captures[id] = &cp
			s.bumpCaptureRevisionLocked(&cp)
			continue
		}
		// mergeCaptureIdentity touches only identity/role fields, so the live counters stay as projected.
		mergeCaptureIdentity(p, in)
		p.State = meetingsessionwire.CaptureStateActive
		s.bumpCaptureRevisionLocked(p)
	}
}

// CaptureOf returns a value copy of one domain's active projection.
func (s *Service) CaptureOf(domainID meetingsessionwire.DomainID) (meetingsessionwire.CaptureProjection, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.captures[domainID]
	if !ok {
		return meetingsessionwire.CaptureProjection{}, false
	}
	return *p, true
}

// ActiveCaptures returns value copies of the active projections, stably sorted by DomainID. A non-empty source
// filters to that source; an empty source returns every source.
func (s *Service) ActiveCaptures(source meetingsessionwire.CaptureSource) []meetingsessionwire.CaptureProjection {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]meetingsessionwire.CaptureProjection, 0, len(s.captures))
	for _, p := range s.captures {
		if source != "" && p.Source != source {
			continue
		}
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b meetingsessionwire.CaptureProjection) int {
		switch {
		case a.DomainID < b.DomainID:
			return -1
		case a.DomainID > b.DomainID:
			return 1
		default:
			return 0
		}
	})
	return out
}

// Snapshot aggregates one session's turn, Just-me mark, meeting room and active capture into the complete hot read
// model. The DomainID binding comes from the attending turn first and otherwise from the meeting room (subject to the
// host same-machine rule); when an active projection exists for it, its value copy, attendance and revision fill the
// capture fields. The books are loaded with the service's bounded read as every other read does.
func (s *Service) Snapshot(ctx context.Context, machine, session string) (meetingsessionwire.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadTurnsLocked(ctx); err != nil {
		return meetingsessionwire.Snapshot{}, err
	}
	if err := s.loadJustMeLocked(ctx); err != nil {
		return meetingsessionwire.Snapshot{}, err
	}
	if err := s.loadGuestsLocked(ctx); err != nil {
		return meetingsessionwire.Snapshot{}, err
	}

	snap := meetingsessionwire.Snapshot{
		Key:   meetingsessionwire.SessionKey{Machine: wireids.MachineID(machine), Session: wireids.SessionID(session)},
		Phase: meetingsessionwire.PhaseIdle,
	}
	key := s.machineKey(machine, session)

	if rec := s.turns[key]; rec != nil {
		mark := turnMarkFromRecord(rec)
		snap.Turn = &mark
		snap.Phase = phaseFromTurnRecord(rec)
		snap.DomainID = rec.DomainID
	}
	if rec := s.justMe[key]; rec != nil {
		mark := justMeMarkFromRecord(rec)
		snap.JustMe = &mark
	}
	if guest := s.guests[session]; guest != nil && guest.Kind == meetingsessionwire.GuestKindMeeting {
		snap.Room = &meetingsessionwire.RoomBinding{
			Key:      meetingsessionwire.SessionKey{Machine: guest.MachineID, Session: wireids.SessionID(session)},
			DomainID: guest.DomainID,
			Tools:    slices.Clone(guest.Tools),
			Kind:     meetingsessionwire.RoomKind(guest.Kind),
		}
		if snap.DomainID == "" && s.sameMachine(string(guest.MachineID), machine) {
			snap.DomainID = guest.DomainID
		}
	}

	if snap.DomainID != "" {
		if capture, ok := s.captures[snap.DomainID]; ok {
			cp := *capture
			snap.Capture = &cp
			snap.Attendance = cp.Attendance
			if cp.Revision > snap.Revision {
				snap.Revision = cp.Revision
			}
		}
	}
	return snap, nil
}

// mergeCaptureIdentity overlays the non-zero identity and role fields of in onto dst without touching the live
// counters. A zero field in in leaves dst's value.
func mergeCaptureIdentity(dst *meetingsessionwire.CaptureProjection, in meetingsessionwire.CaptureProjection) {
	if in.Source != "" {
		dst.Source = in.Source
	}
	if in.ExternalID != "" {
		dst.ExternalID = in.ExternalID
	}
	if in.Title != "" {
		dst.Title = in.Title
	}
	if in.Attendance.Valid() {
		dst.Attendance = in.Attendance
	}
	if in.State.Valid() {
		dst.State = in.State
	}
}

// bumpCaptureRevisionLocked advances the monotonic revision and stamps the projection with it and the clock time.
// The mutex is held.
func (s *Service) bumpCaptureRevisionLocked(p *meetingsessionwire.CaptureProjection) {
	s.captureRev++
	p.Revision = s.captureRev
	p.UpdatedAt = s.clock.Now().UTC()
}

// phaseFromTurnRecord derives the wire phase from a persisted turn row.
func phaseFromTurnRecord(rec *meetingsessionwire.TurnRecord) meetingsessionwire.Phase {
	switch {
	case !rec.EndedAt.IsZero():
		return meetingsessionwire.PhaseEnded
	case rec.Started:
		return meetingsessionwire.PhaseRunning
	default:
		return meetingsessionwire.PhaseSending
	}
}

// turnMarkFromRecord projects a persisted turn row to its wire mark.
func turnMarkFromRecord(rec *meetingsessionwire.TurnRecord) meetingsessionwire.TurnMark {
	return meetingsessionwire.TurnMark{
		Key:      meetingsessionwire.SessionKey{Machine: rec.MachineID, Session: rec.SessionID},
		DomainID: rec.DomainID,
		SentAt:   rec.SentAt,
		Started:  rec.Started,
		EndedAt:  rec.EndedAt,
		Persona:  rec.Persona,
	}
}

// justMeMarkFromRecord projects a persisted Just-me row to its wire mark.
func justMeMarkFromRecord(rec *meetingsessionwire.JustMeRecord) meetingsessionwire.JustMeMark {
	return meetingsessionwire.JustMeMark{
		Key:     meetingsessionwire.SessionKey{Machine: rec.MachineID, Session: rec.SessionID},
		SentAt:  rec.SentAt,
		Started: rec.Started,
		EndedAt: rec.EndedAt,
		Held:    rec.Held,
	}
}
