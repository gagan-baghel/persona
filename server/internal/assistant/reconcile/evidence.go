package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	ModeObserve = "observe"
	ModeRepair  = "repair"
	ModeAuto    = "auto"
	ModeOff     = "off"
)

// Grade is the evidence tier. PR2a deliberately acts only on A; B is reserved for separately gated owner-utterance work.
type Grade = assistantwire.ReconcileEvidenceGrade

const (
	GradeA = assistantwire.ReconcileEvidenceGradeA
	GradeB = assistantwire.ReconcileEvidenceGradeB
	GradeC = assistantwire.ReconcileEvidenceGradeC
)

// Kind names a deterministic fact, not a company-specific business system. External adapters choose their own Source.
type Kind = assistantwire.ReconcileEvidenceKind

const (
	KindPRMerged         = assistantwire.ReconcileEvidencePRMerged
	KindExternalComplete = assistantwire.ReconcileEvidenceExternalComplete
	KindRecipientInvalid = assistantwire.ReconcileEvidenceRecipientInvalid
)

func closeEvidenceKind(kind Kind) bool { return kind == KindPRMerged || kind == KindExternalComplete }

// Evidence is an alias to the contract shape; policy methods stay in this application package as free functions.
// Fingerprint deliberately excludes ObservedAt and Summary so repeated sweeps retain the same dismissal/reopen guard.
type Evidence = assistantwire.ReconcileEvidence

// ExternalAttestation requires an explicit todo binding and verifiable HTTPS proof. Adapters supply generic system names.
type ExternalAttestation = assistantwire.ReconcileAttestation

func attestationEvidence(a ExternalAttestation) Evidence {
	kind := a.Kind
	if kind == "" {
		kind = KindExternalComplete
	}
	return Evidence{Grade: a.Grade, Kind: kind, Source: a.Source, ExternalRef: a.ExternalRef,
		ProofURL: a.ProofURL, Summary: a.Summary, ObservedAt: a.ObservedAt}
}

func normalizeEvidence(e Evidence) Evidence {
	e.Source = strings.TrimSpace(e.Source)
	e.ExternalRef = strings.TrimSpace(e.ExternalRef)
	e.ProofURL = strings.TrimSpace(e.ProofURL)
	e.Summary = strings.TrimSpace(e.Summary)
	e.ObservedAt = e.ObservedAt.UTC().Round(0)
	return e
}

func evidenceFingerprint(e Evidence, todoID string) string {
	e = normalizeEvidence(e)
	h := sha256.New()
	for _, part := range []string{strings.TrimSpace(todoID), string(e.Grade), string(e.Kind), e.Source, e.ExternalRef, e.ProofURL} {
		fmt.Fprintf(h, "%d:", len(part))
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func evidenceProofRef(e Evidence) string {
	if e.ProofURL != "" {
		return e.ProofURL
	}
	return string(e.Kind) + ":" + e.Source + ":" + e.ExternalRef
}

func validHTTPSProof(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u != nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" && u.User == nil
}

func boundedText(s string, max int) bool { return s != "" && utf8.RuneCountInString(s) <= max }

// actionableEvidence applies the time and evidence gates. Every failure is C-level, never a reason to try closing anyway.
func actionableEvidence(e Evidence, row db.TodoRow, now time.Time, external bool) bool {
	e = normalizeEvidence(e)
	if row.DoneAt != nil || row.Kind == db.KindConcern || e.Grade != GradeA || !closeEvidenceKind(e.Kind) ||
		!boundedText(e.Source, 100) || !boundedText(e.ExternalRef, 512) || !boundedText(e.Summary, 2000) || e.ObservedAt.IsZero() {
		return false
	}
	if external && !validHTTPSProof(e.ProofURL) {
		return false
	}
	if len(e.ProofURL) > 2048 {
		return false
	}
	if e.ObservedAt.Before(row.CreatedAt) || e.ObservedAt.After(now.Add(5*time.Minute)) {
		return false
	}
	return row.ReopenedAt == nil || e.ObservedAt.After(*row.ReopenedAt)
}

func evidenceDoneReason(e Evidence, closedAt time.Time) string {
	e = normalizeEvidence(e)
	return fmt.Sprintf("reconcile grade=A kind=%s source=%s external_ref=%s proof=%s observed_at=%s closed_at=%s",
		e.Kind, e.Source, e.ExternalRef, evidenceProofRef(e), e.ObservedAt.Format(time.RFC3339), closedAt.UTC().Format(time.RFC3339))
}

var errInvalidAttestation = errors.New("invalid external attestation")
