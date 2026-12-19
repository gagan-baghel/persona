package devices

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

type shareClaimInspection struct {
	ClaimKind  string
	Snapshot   shareSnapshot
	Candidate  db.SessionShareClaimCandidate
	Credential devicewire.CredentialID
	BindingRev int64
	ID         string
}

const (
	shareClaimObjectKind      = "inspection"
	shareClaimKindCandidate   = "candidate_claim"
	shareClaimKindSingleOwner = "single_owner_self_claim"

	// Wire values for share-catalog's optional claim_kind field.
	shareCatalogClaimKindCandidate   = "candidate"
	shareCatalogClaimKindSingleOwner = "single_owner"
)

type shareClaimTarget struct {
	kind      string
	candidate *db.SessionShareClaimCandidate
	authority devicewire.ShareAuthority
}

func shareClaimActor(c devicewire.Caller) string {
	return "claim:" + shareActor(c)
}

type shareClaimInspectResponse struct {
	VerificationID      string                          `json:"verification_id"`
	VerificationVersion string                          `json:"verification_version"`
	Incarnation         string                          `json:"incarnation"`
	SourceKind          string                          `json:"source_kind"`
	Complete            bool                            `json:"complete"`
	MessageCount        int                             `json:"message_count"`
	Preview             []devicewire.PublicShareMessage `json:"preview"`
	NextCursor          *string                         `json:"next_cursor"`
	ExpiresAt           time.Time                       `json:"expires_at"`
}

type shareClaimConfirmRequest struct {
	ID        string `json:"verification_id"`
	Version   string `json:"verification_version"`
	Confirmed bool   `json:"confirmed"`
}

type shareClaimConfirmResponse struct {
	OwnerSubject  string `json:"owner_subject"`
	OwnerRevision int64  `json:"owner_revision"`
	Incarnation   string `json:"incarnation"`
	AuditID       string `json:"audit_id"`
}

type shareCatalogDeniedResponse struct {
	CanShare         bool       `json:"can_share"`
	Reason           string     `json:"reason"`
	CanIncludeFuture bool       `json:"can_include_future"`
	CanClaim         bool       `json:"can_claim,omitempty"`
	ClaimKind        string     `json:"claim_kind,omitempty"`
	Messages         []struct{} `json:"messages"`
}

func paramsHaveResume(params json.RawMessage) bool {
	fields, err := decodeUniqueFoldedObject(params)
	if err != nil {
		return true
	}
	raw, ok := jsonFieldFold(fields, "resume_session_id")
	if !ok {
		return false
	}
	var resume string
	if err := json.Unmarshal(raw, &resume); err != nil {
		return true
	}
	return resume != ""
}

func (d *Devices) canClaimSession(ctx context.Context, machine, session string) (devicewire.ShareAuthority, string, bool) {
	store := d.shareDB()
	c := devicewire.CallerOf(ctx)
	if store == nil || c.Kind != devicewire.CallerKindDevice || c.Issuer == "" || c.OwnerSubject == "" || c.BindingRevision < 1 || c.AdmissionID == "" {
		return devicewire.ShareAuthority{}, "", false
	}
	if d.isAssistantSession(machine, session) || d.isDerivedMachine(machine) {
		return devicewire.ShareAuthority{}, "", false
	}
	owner, err := store.SessionShareOwner(ctx, machine, session)
	if err != nil || owner != nil {
		return devicewire.ShareAuthority{}, "", false
	}
	cand, err := store.SessionShareClaimCandidate(ctx, machine, session)
	if err != nil {
		return devicewire.ShareAuthority{}, "", false
	}
	a, ok := d.currentShareAuthority(machine)
	if !ok || a.Issuer != c.Issuer {
		return devicewire.ShareAuthority{}, "", false
	}
	if p := devicewire.ShareAuthorityOf(ctx); p.Issuer != "" && p != a {
		return devicewire.ShareAuthority{}, "", false
	}
	if cand != nil {
		if cand.Issuer != c.Issuer || cand.CandidateSubject != c.OwnerSubject || a.Generation != cand.Generation {
			return devicewire.ShareAuthority{}, "", false
		}
		return a, shareCatalogClaimKindCandidate, true
	}
	if !c.SingleOwnerSelfClaim {
		return devicewire.ShareAuthority{}, "", false
	}
	return a, shareCatalogClaimKindSingleOwner, true
}

func (d *Devices) claimSessionContext(ctx context.Context, machine, session string) (shareClaimTarget, error) {
	c := devicewire.CallerOf(ctx)
	owner, err := d.shareDB().SessionShareOwner(ctx, machine, session)
	if err != nil {
		return shareClaimTarget{}, err
	}
	if owner != nil {
		if ownerMatches(c, *owner) {
			return shareClaimTarget{}, shareFail("ownership_conflict")
		}
		return shareClaimTarget{}, shareMissing()
	}
	cand, err := d.shareDB().SessionShareClaimCandidate(ctx, machine, session)
	if err != nil {
		return shareClaimTarget{}, err
	}
	if cand != nil {
		if cand.Issuer != c.Issuer || cand.CandidateSubject != c.OwnerSubject {
			return shareClaimTarget{}, shareMissing()
		}
		if d.isAssistantSession(machine, session) {
			return shareClaimTarget{}, shareFail("source_unsupported")
		}
		if d.isDerivedMachine(machine) {
			return shareClaimTarget{}, shareFail("mesh_machine_unsupported")
		}
		a, ok := d.currentShareAuthority(machine)
		if !ok || a.Issuer != cand.Issuer || a.Generation != cand.Generation {
			return shareClaimTarget{}, shareFail("authority_unavailable")
		}
		if p := devicewire.ShareAuthorityOf(ctx); p.Issuer != "" && p != a {
			return shareClaimTarget{}, shareFail("authority_unavailable")
		}
		return shareClaimTarget{kind: shareClaimKindCandidate, candidate: cand, authority: a}, nil
	}
	if !c.SingleOwnerSelfClaim {
		return shareClaimTarget{}, shareMissing()
	}
	if d.isAssistantSession(machine, session) {
		return shareClaimTarget{}, shareFail("source_unsupported")
	}
	if d.isDerivedMachine(machine) {
		return shareClaimTarget{}, shareFail("mesh_machine_unsupported")
	}
	a, ok := d.currentShareAuthority(machine)
	if !ok || a.Issuer != c.Issuer {
		return shareClaimTarget{}, shareFail("authority_unavailable")
	}
	if p := devicewire.ShareAuthorityOf(ctx); p.Issuer != "" && p != a {
		return shareClaimTarget{}, shareFail("authority_unavailable")
	}
	return shareClaimTarget{kind: shareClaimKindSingleOwner, authority: a}, nil
}

func claimInspectionMatches(insp shareClaimInspection, target shareClaimTarget, machine, session string, c devicewire.Caller) bool {
	if insp.ClaimKind != target.kind || insp.Snapshot.Machine != machine || insp.Snapshot.Session != session ||
		insp.Credential != c.CredentialID || insp.BindingRev != c.BindingRevision {
		return false
	}
	if target.kind == shareClaimKindCandidate {
		return target.candidate != nil && insp.Candidate == *target.candidate
	}
	return insp.Candidate == (db.SessionShareClaimCandidate{})
}

func (d *Devices) shareClaimInspect(w http.ResponseWriter, r *http.Request) error {
	c := devicewire.CallerOf(r.Context())
	machine, session := r.PathValue("mid"), r.PathValue("sid")
	target, err := d.claimSessionContext(r.Context(), machine, session)
	if err != nil {
		return err
	}
	actor := shareClaimActor(c)
	id := r.URL.Query().Get("verification_id")
	var snap shareSnapshot
	if id == "" {
		if r.URL.Query().Get("cursor") != "" {
			return shareFault{400, "invalid_request"}
		}
		var (
			o db.SessionShareOwnership
			p devicewire.ShareProjection
		)
		if target.kind == shareClaimKindCandidate {
			// Non-empty Subject forces Inspect=false in projectShare so the node
			// strictly verifies the session's current incarnation matches cand.Incarnation.
			o = db.SessionShareOwnership{
				Machine:     machine,
				SessionID:   session,
				Issuer:      target.candidate.Issuer,
				Subject:     target.candidate.CandidateSubject,
				Generation:  target.candidate.Generation,
				Incarnation: target.candidate.Incarnation,
			}
			p, err = d.projectShare(r.Context(), o, nil)
			if err != nil {
				return err
			}
			if p.Frontier.Incarnation != target.candidate.Incarnation {
				return shareFail("source_changed")
			}
		} else {
			// Empty Subject forces Inspect=true in projectShare so the node checks
			// session existence, recovers any persisted incarnation (or uses the
			// fresh one), and produces a sanitized preview — identical to Hub Admin
			// shareInspect.
			o = db.SessionShareOwnership{
				Machine:     machine,
				SessionID:   session,
				Issuer:      c.Issuer,
				Generation:  target.authority.Generation,
				Incarnation: rand.Text(),
			}
			p, err = d.projectShare(r.Context(), o, nil)
			if err != nil {
				return err
			}
			o.Incarnation = p.Frontier.Incarnation
		}
		assignShareMessageIDs(p.Messages)
		id = rand.Text()
		snap = shareSnapshot{
			Machine:    machine,
			Session:    session,
			Owner:      o,
			Authority:  target.authority,
			Projection: p,
			Expires:    time.Now().UTC().Add(5 * time.Minute),
		}
		snap.Version = shareValueHash(snap)
	}
	var resp shareClaimInspectResponse
	err = d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		if snap.Version == "" {
			var insp shareClaimInspection
			if err := t.Object(id, shareClaimObjectKind, actor, &insp); err != nil {
				return shareFail("inspection_changed")
			}
			if !claimInspectionMatches(insp, target, machine, session, c) {
				return shareFail("inspection_changed")
			}
			if insp.Snapshot.Authority != target.authority {
				return shareFail("authority_unavailable")
			}
			snap = insp.Snapshot
		} else {
			var candCopy db.SessionShareClaimCandidate
			if target.candidate != nil {
				candCopy = *target.candidate
			}
			insp := shareClaimInspection{
				ClaimKind:  target.kind,
				Snapshot:   snap,
				Candidate:  candCopy,
				Credential: c.CredentialID,
				BindingRev: c.BindingRevision,
				ID:         id,
			}
			if err := t.PutObject(id, shareClaimObjectKind, actor, snap.Expires, insp); err != nil {
				return err
			}
		}
		page, next, err := sharePage(t, r, actor, id, snap.Version, sharePublic(snap.Projection.Messages, false, id))
		if err != nil {
			return err
		}
		resp = shareClaimInspectResponse{
			VerificationID:      id,
			VerificationVersion: snap.Version,
			Incarnation:         snap.Owner.Incarnation,
			SourceKind:          snap.Projection.Frontier.Adapter,
			Complete:            true,
			MessageCount:        len(snap.Projection.Messages),
			Preview:             page,
			NextCursor:          next,
			ExpiresAt:           snap.Expires,
		}
		return nil
	})
	if err != nil {
		return err
	}
	shareReport(w, target.authority)
	return shareEncode(w, resp)
}

func mapClaimConfirmErr(err error) error {
	switch {
	case errors.Is(err, db.ErrEnrollmentConflict):
		return shareFail("ownership_conflict")
	case errors.Is(err, db.ErrClaimNotFound):
		return shareMissing()
	case errors.Is(err, db.ErrClaimChanged):
		return shareFail("inspection_changed")
	case errors.Is(err, db.ErrOwnerAdmission):
		return shareFault{403, "owner_enrollment_required"}
	default:
		return err
	}
}

func isShareFaultCode(err error, code string) bool {
	var f shareFault
	return errors.As(err, &f) && f.code == code
}

// claimBindDirect verifies node capability and live transcript continuity, then
// atomically writes session_share_ownership + session_attribution_audit via the
// existing ConfirmSessionClaim / ConfirmOwnerSelfClaim DB methods.
func (d *Devices) claimBindDirect(ctx context.Context, machine, session string, target shareClaimTarget) (db.SessionShareOwnership, error) {
	if err := d.checkShareNodeCapability(machine, session); err != nil {
		return db.SessionShareOwnership{}, err
	}
	c := devicewire.CallerOf(ctx)
	var o db.SessionShareOwnership
	if target.kind == shareClaimKindCandidate {
		o = db.SessionShareOwnership{
			Machine:     machine,
			SessionID:   session,
			Issuer:      target.candidate.Issuer,
			Subject:     target.candidate.CandidateSubject,
			Generation:  target.candidate.Generation,
			Incarnation: target.candidate.Incarnation,
		}
	} else {
		o = db.SessionShareOwnership{
			Machine:     machine,
			SessionID:   session,
			Issuer:      c.Issuer,
			Generation:  target.authority.Generation,
			Incarnation: rand.Text(),
		}
	}
	p, err := d.projectShare(ctx, o, nil)
	if err != nil {
		return db.SessionShareOwnership{}, err
	}
	if target.kind == shareClaimKindCandidate {
		if p.Frontier.Incarnation != target.candidate.Incarnation {
			return db.SessionShareOwnership{}, shareFail("source_changed")
		}
		o, err = d.shareDB().ConfirmSessionClaim(ctx, machine, session, c, target.authority, target.candidate.Incarnation, shareValueHash(p.Frontier))
	} else {
		o, err = d.shareDB().ConfirmOwnerSelfClaim(ctx, machine, session, c, target.authority, p.Frontier.Incarnation, shareValueHash(p.Frontier))
	}
	if err != nil {
		return db.SessionShareOwnership{}, mapClaimConfirmErr(err)
	}
	return o, nil
}

// autoBindSingleOwner binds an unattributed (or assistant-started candidate)
// session automatically during the share creation flow when the hub has a
// single owner. Concurrent callers serialize through the DB session advisory
// lock so ownership and audit rows are written once and all callers proceed.
func (d *Devices) autoBindSingleOwner(ctx context.Context, machine, session string) (db.SessionShareOwnership, error) {
	c := devicewire.CallerOf(ctx)
	if !c.SingleOwnerSelfClaim {
		return db.SessionShareOwnership{}, shareFail("ownership_unbound")
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, _, ok := d.canClaimSession(ctx, machine, session); !ok {
			if owned, err := d.owned(ctx, machine, session); err == nil {
				return owned, nil
			}
			return db.SessionShareOwnership{}, shareFail("ownership_unbound")
		}
		target, err := d.claimSessionContext(ctx, machine, session)
		if err != nil {
			if isShareFaultCode(err, "ownership_conflict") {
				return d.owned(ctx, machine, session)
			}
			return db.SessionShareOwnership{}, err
		}
		o, err := d.claimBindDirect(ctx, machine, session, target)
		if err == nil {
			return o, nil
		}
		if isShareFaultCode(err, "ownership_conflict") {
			return d.owned(ctx, machine, session)
		}
		if isShareFaultCode(err, "inspection_changed") && attempt == 0 {
			continue
		}
		return db.SessionShareOwnership{}, err
	}
	return db.SessionShareOwnership{}, shareFail("ownership_unbound")
}

func (d *Devices) shareClaimConfirm(w http.ResponseWriter, r *http.Request) error {
	var req shareClaimConfirmRequest
	if err := shareJSON(w, r, &req); err != nil {
		return err
	}
	if !req.Confirmed || (req.ID == "") != (req.Version == "") {
		return shareFault{400, "invalid_request"}
	}
	c := devicewire.CallerOf(r.Context())
	machine, session := r.PathValue("mid"), r.PathValue("sid")
	target, err := d.claimSessionContext(r.Context(), machine, session)
	if err != nil {
		return err
	}
	if req.ID == "" {
		o, err := d.claimBindDirect(r.Context(), machine, session, target)
		if err != nil {
			return err
		}
		shareReport(w, target.authority)
		return shareEncode(w, shareClaimConfirmResponse{
			OwnerSubject:  o.Subject,
			OwnerRevision: o.Revision,
			Incarnation:   o.Incarnation,
			AuditID:       o.AuditID,
		})
	}
	actor := shareClaimActor(c)
	var insp shareClaimInspection
	err = d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		return t.Object(req.ID, shareClaimObjectKind, actor, &insp)
	})
	if err != nil {
		return shareFail("inspection_changed")
	}
	snap := insp.Snapshot
	if snap.Version != req.Version || !claimInspectionMatches(insp, target, machine, session, c) {
		return shareFail("inspection_changed")
	}
	if snap.Authority != target.authority {
		return shareFail("authority_unavailable")
	}
	p, err := d.projectShare(r.Context(), snap.Owner, &snap.Projection.Frontier)
	if err != nil {
		var f shareFault
		if errors.As(err, &f) {
			switch f.code {
			case "source_changed", "source_unsupported", "source_incomplete", "source_limit", proto.CodeNodeOutdated, devicewire.CodeMachineOffline, "mesh_machine_unsupported", "manager_unsupported", "authority_unavailable":
				return err
			}
		}
		return shareFail("inspection_changed")
	}
	if p.Frontier.Incarnation != snap.Owner.Incarnation {
		return shareFail("source_changed")
	}
	if shareProjectionContentHash(p) != shareProjectionContentHash(snap.Projection) {
		return shareFail("inspection_changed")
	}
	var o db.SessionShareOwnership
	if target.kind == shareClaimKindCandidate {
		o, err = d.shareDB().ConfirmSessionClaim(r.Context(), machine, session, c, target.authority, target.candidate.Incarnation, shareValueHash(p.Frontier))
	} else {
		o, err = d.shareDB().ConfirmOwnerSelfClaim(r.Context(), machine, session, c, target.authority, snap.Owner.Incarnation, shareValueHash(p.Frontier))
	}
	if err != nil {
		return mapClaimConfirmErr(err)
	}
	shareReport(w, target.authority)
	return shareEncode(w, shareClaimConfirmResponse{
		OwnerSubject:  o.Subject,
		OwnerRevision: o.Revision,
		Incarnation:   o.Incarnation,
		AuditID:       o.AuditID,
	})
}
