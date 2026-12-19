package uiplacementsadapt

import (
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/uiplacements"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/settingshape"
)

// Record contains either a candidate setting and receipt, or a rejection. The caller publishes the receipt
// only after committing the candidate setting.
type Record struct {
	EntryPresentation bool
	Stored            json.RawMessage
	Receipt           *assistantwire.UIPlacementReceipt
	Rejection         *assistantwire.UIPlacementRejection
}

// Initialize takes the initial baseline supplied by the owner when the row is absent. Call from the owner's
// locked first-write transaction so a second initializer observes the accepted row.
func Initialize(current Record, owner assistantwire.UIPlacementOwnerRef, revision assistantwire.UIPlacementRevision, baseline []assistantwire.UIPlacementBucket) (Record, error) {
	if len(current.Stored) != 0 {
		return Record{Stored: current.Stored}, nil
	}
	layout := assistantwire.UIPlacementLayout{Owner: owner, Revision: revision, Baseline: baseline, Overrides: []assistantwire.UIPlacementBucket{}}
	if layout.Baseline == nil {
		layout.Baseline = []assistantwire.UIPlacementBucket{}
	}
	if _, err := restore(layout); err != nil {
		return Record{}, err
	}
	stored, err := json.Marshal(storedLayout{}.merge(layout))
	return Record{Stored: stored}, err
}

// Patch evaluates a batch on the row read inside a transaction, returning a replacement only on success.
// Unknown members in the row stay attached to their original region and entry IDs.
func Patch(current Record, recommendation assistantwire.UIPlacementRecommendation, request assistantwire.UIPlacementPatch, next assistantwire.UIPlacementRevision) (Record, error) {
	row, layout, err := decodeRow(current)
	if err != nil {
		return Record{}, err
	}
	rec, err := readRecommendation(recommendation)
	if err != nil {
		return Record{}, err
	}
	fresh, failure := outcome.Unpack(uiplacements.ParseRevision(next.String()))
	if failure != nil {
		return Record{}, failureError("next revision", failure)
	}
	d := decoder{}
	batch := d.batch(request)
	if d.err != nil {
		return Record{Rejection: &assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeInvalidOperation}}, nil
	}
	if current.EntryPresentation {
		layout, err = row.Value().prepareMoves(layout, rec, request.Operations)
		if err != nil {
			return Record{}, err
		}
	}
	result, failure := outcome.Unpack(uiplacements.Decide(layout, rec, batch, fresh))
	if failure != nil {
		return Record{Rejection: rejection(failure)}, nil
	}
	wire := layoutWire{value: assistantwire.UIPlacementLayout{Owner: row.Value().Owner.Value()}}
	result.Accept(&wire)
	var stored storedLayout
	if current.EntryPresentation {
		stored = row.Value().mergeComposer(wire.value)
	} else {
		stored = row.Value().merge(wire.value)
	}
	encoded, err := json.Marshal(row.With(stored))
	if err != nil {
		return Record{}, err
	}
	return Record{EntryPresentation: current.EntryPresentation, Stored: encoded,
		Receipt: &assistantwire.UIPlacementReceipt{Layout: stored.receipt(current.EntryPresentation)}}, nil
}

// Project returns the effective view for the requested scope using the current recommendation.
func Project(current Record, recommendation assistantwire.UIPlacementRecommendation, scope assistantwire.UIPlacementScope) ([]assistantwire.UIPlacementBucket, error) {
	row, layout, err := decodeRow(current)
	if err != nil {
		return nil, err
	}
	rec, err := readRecommendation(recommendation)
	if err != nil {
		return nil, err
	}
	view, failure := outcome.Unpack(uiplacements.Project(layout, rec, uiplacements.ParseScope(scope.String())))
	if failure != nil {
		return nil, failureError("projection", failure)
	}
	buckets := sheetToWire(view)
	row.Value().effectiveComposer(buckets, current.EntryPresentation)
	return buckets, nil
}

func decodeRow(current Record) (settingshape.Preserving[storedLayout], uiplacements.Layout, error) {
	var row settingshape.Preserving[storedLayout]
	var layout uiplacements.Layout
	if err := json.Unmarshal(current.Stored, &row); err != nil {
		return row, layout, err
	}
	layout, err := restore(row.Value().layout(current.EntryPresentation))
	return row, layout, err
}

func failureError(where string, failure uiplacements.Fail) error {
	return fmt.Errorf("UI placements %s: %s", where, rejection(failure).Code)
}

func rejection(failure uiplacements.Fail) *assistantwire.UIPlacementRejection {
	answer := rejectVisitor{}
	failure.Accept(&answer)
	return &answer.value
}

type rejectVisitor struct {
	value assistantwire.UIPlacementRejection
}

func (v *rejectVisitor) VisitInvalid(code fail.Code, _ fail.Part) { v.set(code, false) }
func (v *rejectVisitor) VisitRefused(code fail.Code)              { v.set(code, false) }
func (v *rejectVisitor) VisitMissing(code fail.Code)              { v.set(code, false) }
func (v *rejectVisitor) VisitConflict(code fail.Code)             { v.set(code, true) }

func (v *rejectVisitor) set(code fail.Code, reread bool) {
	v.value = assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCode(code.Wire()), Reread: reread}
}
