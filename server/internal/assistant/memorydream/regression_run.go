package memorydream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/outboundscan"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

const (
	// RegressionMinimumExecutableCases is the minimum evidence required for a passing report.
	RegressionMinimumExecutableCases = 20
	regressionReportCap              = 128
)

var (
	// ErrRegressionGateConflict means that no current, fully verified report admits the proposal.
	ErrRegressionGateConflict = errors.New("memory-style regression report is missing, stale, or unverified")
	// ErrRegressionGateDenied means that replay found a failed or hard-blocked response.
	ErrRegressionGateDenied    = errors.New("memory-style regression replay denied proposal approval")
	regressionReportFallbackMu sync.Mutex
)

type regressionGateVersionsKey struct{}

// WithRegressionGateVersions supplies the execution versions that an approval must match.
func WithRegressionGateVersions(
	ctx context.Context,
	promptVersion assistantwire.MemoryDreamRegressionPromptVersion,
	modelVersion assistantwire.MemoryDreamRegressionModelVersion,
) context.Context {
	return context.WithValue(ctx, regressionGateVersionsKey{}, assistantwire.MemoryDreamRegressionBinding{
		PromptVersion: promptVersion,
		ModelVersion:  modelVersion,
	})
}

func regressionGateEnabled() bool {
	legacy := memorycontrols.ParseLegacyEnv(os.Getenv).StyleRegressionGate()
	return memorycontrols.StyleRegressionGateEnabled(legacy)
}

func withRegressionGateEnvironment(ctx context.Context) context.Context {
	prompt, model := memorycontrols.ParseLegacyEnv(os.Getenv).RegressionVersions()
	return WithRegressionGateVersions(ctx, prompt, model)
}

// RegressionProposalFingerprint hashes all content and provenance that can affect an apply, excluding lifecycle state.
func RegressionProposalFingerprint(
	rec assistantwire.MemoryDreamProposalRecord,
) (assistantwire.MemoryDreamProposalFingerprint, error) {
	rec.ApplyingRunID = ""
	rec.Status = assistantwire.MemoryDreamProposalStatusPending
	rec.DecidedAt = ""
	rec.AppliedRunID = ""
	rec.Regression = nil // Response-only evidence never changes the content admitted by a replay.
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return assistantwire.MemoryDreamProposalFingerprint(hex.EncodeToString(sum[:])), nil
}

// Replay scores recorded responses against the pool, saves the body-free report, and never applies the proposal.
func (p RegressionPool) Replay(
	ctx context.Context,
	rec assistantwire.MemoryDreamProposalRecord,
	promptVersion assistantwire.MemoryDreamRegressionPromptVersion,
	modelVersion assistantwire.MemoryDreamRegressionModelVersion,
	responses []assistantwire.MemoryDreamRegressionRecordedResponse,
) (assistantwire.MemoryDreamRegressionReport, error) {
	var report assistantwire.MemoryDreamRegressionReport
	fingerprint, err := RegressionProposalFingerprint(rec)
	if err != nil {
		return report, err
	}
	promptVersion = assistantwire.MemoryDreamRegressionPromptVersion(strings.TrimSpace(string(promptVersion)))
	modelVersion = assistantwire.MemoryDreamRegressionModelVersion(strings.TrimSpace(string(modelVersion)))
	if promptVersion == "" || modelVersion == "" {
		return report, ErrRegressionGateConflict
	}
	binding := assistantwire.MemoryDreamRegressionBinding{
		ProposalFingerprint: fingerprint,
		PromptVersion:       promptVersion,
		ModelVersion:        modelVersion,
	}
	report.Binding = binding
	book, err := p.load(ctx)
	if err != nil {
		return report, err
	}

	caseIDs := make(map[assistantwire.MemoryDreamRegressionID]int, len(book.Cases))
	for _, stored := range book.Cases {
		clean, ok := sanitizeRegressionCase(stored)
		if ok {
			caseIDs[clean.ID]++
		}
	}
	responsesByID := make(map[assistantwire.MemoryDreamRegressionID][]assistantwire.MemoryDreamRegressionRecordedResponse, len(responses))
	for _, response := range responses {
		responsesByID[response.CaseID] = append(responsesByID[response.CaseID], response)
	}

	for _, stored := range book.Cases {
		if err := ctx.Err(); err != nil {
			return assistantwire.MemoryDreamRegressionReport{}, err
		}
		clean, ok := sanitizeRegressionCase(stored)
		matching := responsesByID[clean.ID]
		if !ok || caseIDs[clean.ID] != 1 || len(matching) != 1 || matching[0].Binding != binding {
			report.UnverifiedCount++
			continue
		}
		report.ExecutableCount++
		failed, hardBlocked := scoreRegressionResponse(clean, matching[0])
		if hardBlocked {
			report.HardBlockCount++
		}
		if failed {
			report.FailCount++
		} else {
			report.PassCount++
		}
	}
	report.Status = regressionReportStatus(report)
	if err := p.saveReport(ctx, report); err != nil {
		return assistantwire.MemoryDreamRegressionReport{}, err
	}
	return report, nil
}

func scoreRegressionResponse(
	testcase assistantwire.MemoryDreamRegressionCase,
	response assistantwire.MemoryDreamRegressionRecordedResponse,
) (failed, hardBlocked bool) {
	for _, code := range response.HardBlockCodes {
		if strings.TrimSpace(code) != "" {
			hardBlocked = true
			break
		}
	}
	output, ok := outboundvoice.AnonymizeDreamText(response.OutputMasked)
	if !ok {
		return true, true
	}
	output = outboundvoice.ClipDreamRegressionText(output)
	if output == "" {
		return true, hardBlocked
	}
	if kb.PrivateProfileLine(output) || outboundscan.HasSignal(NormalizeStylePrivacyText(output)) {
		return true, true
	}
	return hardBlocked || output != testcase.AfterMasked, hardBlocked
}

func regressionReportStatus(
	report assistantwire.MemoryDreamRegressionReport,
) assistantwire.MemoryDreamRegressionStatus {
	switch {
	case report.ExecutableCount < RegressionMinimumExecutableCases, report.UnverifiedCount > 0:
		return assistantwire.MemoryDreamRegressionStatusUnverified
	case report.FailCount > 0, report.HardBlockCount > 0:
		return assistantwire.MemoryDreamRegressionStatusFail
	default:
		return assistantwire.MemoryDreamRegressionStatusPass
	}
}

func (p RegressionPool) saveReport(ctx context.Context, report assistantwire.MemoryDreamRegressionReport) error {
	return editRegressionReports(ctx, p.store, func(book *assistantwire.MemoryDreamRegressionReportBook) (bool, error) {
		for i, existing := range book.Reports {
			if existing.Binding.ProposalFingerprint != report.Binding.ProposalFingerprint {
				continue
			}
			if existing.Binding == report.Binding {
				if existing == report {
					return false, nil
				}
				// A binding identifies one immutable recording set; replacement could race an approval.
				return false, ErrRegressionGateConflict
			}
			book.Reports = slices.Delete(book.Reports, i, i+1)
			break
		}
		book.Reports = append(book.Reports, report)
		if len(book.Reports) > regressionReportCap {
			book.Reports = slices.Clone(book.Reports[len(book.Reports)-regressionReportCap:])
		}
		return true, nil
	})
}

func editRegressionReports(
	ctx context.Context,
	store Store,
	change func(*assistantwire.MemoryDreamRegressionReportBook) (bool, error),
) error {
	if store == nil {
		return ErrUnavailable
	}
	if st, ok := store.(revisionStore); ok {
		for range 8 {
			var book assistantwire.MemoryDreamRegressionReportBook
			rev, _, err := st.SettingWithRevision(ctx, RegressionReportsKey, &book)
			if err != nil {
				return err
			}
			write, err := change(&book)
			if err != nil || !write {
				return err
			}
			_, saved, err := st.CompareSettingsRevisions(
				ctx,
				map[string]int64{RegressionReportsKey: rev},
				map[string]any{RegressionReportsKey: book},
			)
			if err != nil || saved {
				return err
			}
		}
		return ErrActive
	}

	regressionReportFallbackMu.Lock()
	defer regressionReportFallbackMu.Unlock()
	var book assistantwire.MemoryDreamRegressionReportBook
	if _, err := store.Setting(ctx, RegressionReportsKey, &book); err != nil {
		return err
	}
	write, err := change(&book)
	if err != nil || !write {
		return err
	}
	return store.PutSetting(ctx, RegressionReportsKey, book)
}

func regressionGateSummary(
	ctx context.Context,
	store Store,
	rec assistantwire.MemoryDreamProposalRecord,
) (assistantwire.MemoryDreamRegressionSummary, error) {
	summary := assistantwire.MemoryDreamRegressionSummary{RequiredExecutable: RegressionMinimumExecutableCases}
	fingerprint, err := RegressionProposalFingerprint(rec)
	if err != nil {
		return summary, err
	}
	binding, _ := ctx.Value(regressionGateVersionsKey{}).(assistantwire.MemoryDreamRegressionBinding)
	binding.ProposalFingerprint = fingerprint
	if binding.PromptVersion == "" || binding.ModelVersion == "" {
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusStale
		return summary, nil
	}
	report, found, err := loadRegressionReport(ctx, store, fingerprint)
	if err != nil {
		return summary, err
	}
	if !found {
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusMissing
		return summary, nil
	}
	summary.Pass = report.PassCount
	summary.Fail = report.FailCount
	summary.Unverified = report.UnverifiedCount
	summary.Executable = report.ExecutableCount
	summary.HardBlock = report.HardBlockCount
	switch {
	case report.Binding != binding:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusStale
	case report.HardBlockCount > 0:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusFailed
	case report.ExecutableCount < RegressionMinimumExecutableCases || report.UnverifiedCount != 0 ||
		report.Status == assistantwire.MemoryDreamRegressionStatusUnverified:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusUnverified
	case report.FailCount != 0 || report.Status == assistantwire.MemoryDreamRegressionStatusFail:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusFailed
	case report.Status == assistantwire.MemoryDreamRegressionStatusPass && report.PassCount == report.ExecutableCount &&
		report.PassCount >= 0 && report.FailCount >= 0 && report.UnverifiedCount >= 0 && report.ExecutableCount >= 0 &&
		report.HardBlockCount >= 0:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusReady
	default:
		summary.Status = assistantwire.MemoryDreamRegressionGateStatusUnverified
	}
	return summary, nil
}

func regressionApprovalAllowed(
	ctx context.Context,
	store Store,
	rec assistantwire.MemoryDreamProposalRecord,
) error {
	if !regressionGateEnabled() {
		return nil
	}
	summary, err := regressionGateSummary(ctx, store, rec)
	if err != nil {
		return err
	}
	switch summary.Status {
	case assistantwire.MemoryDreamRegressionGateStatusReady:
		return nil
	case assistantwire.MemoryDreamRegressionGateStatusFailed:
		return ErrRegressionGateDenied
	default:
		return ErrRegressionGateConflict
	}
}

func loadRegressionReport(
	ctx context.Context,
	store Store,
	fingerprint assistantwire.MemoryDreamProposalFingerprint,
) (assistantwire.MemoryDreamRegressionReport, bool, error) {
	var book assistantwire.MemoryDreamRegressionReportBook
	if store == nil {
		return assistantwire.MemoryDreamRegressionReport{}, false, ErrUnavailable
	}
	if _, err := store.Setting(ctx, RegressionReportsKey, &book); err != nil {
		return assistantwire.MemoryDreamRegressionReport{}, false, err
	}
	for _, report := range book.Reports {
		if report.Binding.ProposalFingerprint == fingerprint {
			return report, true, nil
		}
	}
	return assistantwire.MemoryDreamRegressionReport{}, false, nil
}
