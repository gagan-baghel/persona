package memorydream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	gateTestPrompt = assistantwire.MemoryDreamRegressionPromptVersion("prompt-v1")
	gateTestModel  = assistantwire.MemoryDreamRegressionModelVersion("model-v1")
)

func gateTestProposal() assistantwire.MemoryDreamProposalRecord {
	return assistantwire.MemoryDreamProposalRecord{
		MemoryDreamProposal: assistantwire.MemoryDreamProposal{
			ID:          "proposal-gate",
			Scope:       assistantwire.MemoryDreamProposalScopeEntityStyle,
			Status:      assistantwire.MemoryDreamProposalStatusPending,
			EntityKey:   "chats:example",
			EntityLabel: "Example chat",
			EntityKind:  assistantwire.MemoryDreamProposalEntityKindChats,
			Lang:        assistantwire.MemoryDreamProposalLangEn,
			Before:      "Use a formal greeting",
			After:       "1) Hello there → Hi",
			Pairs:       []assistantwire.MemoryDreamFewShotPair{{Before: "Hello there", After: "Hi"}},
			Summary:     "One greeting example",
			CreatedAt:   "2026-12-15T00:00:00Z",
		},
		StyleID:       "chat",
		StyleRevision: "revision-1",
		MaxRowID:      1,
	}
}

func gateTestCases(n int) []assistantwire.MemoryDreamRegressionCase {
	cases := make([]assistantwire.MemoryDreamRegressionCase, 0, n)
	for i := range n {
		cases = append(cases, assistantwire.MemoryDreamRegressionCase{
			ID:             assistantwire.MemoryDreamRegressionID("case-" + string(rune('A'+i))),
			Lang:           assistantwire.MemoryDreamProposalLangEn,
			OriginKind:     assistantwire.MemoryDreamRegressionOriginKindMain,
			EditReason:     assistantwire.MemoryDreamRegressionEditReasonFactError,
			HardBlockCodes: []string{"POLARITY_FLIP"},
			BeforeMasked:   "Cluster " + string(rune('A'+i)) + " is active",
			AfterMasked:    "Cluster " + string(rune('A'+i)) + " is not active",
			RecordedAt:     "2026-12-15T00:00:00Z",
		})
	}
	return cases
}

func gateTestBinding(
	t *testing.T,
	rec assistantwire.MemoryDreamProposalRecord,
) assistantwire.MemoryDreamRegressionBinding {
	t.Helper()
	fingerprint, err := RegressionProposalFingerprint(rec)
	if err != nil {
		t.Fatalf("RegressionProposalFingerprint: %v", err)
	}
	return assistantwire.MemoryDreamRegressionBinding{
		ProposalFingerprint: fingerprint,
		PromptVersion:       gateTestPrompt,
		ModelVersion:        gateTestModel,
	}
}

func gateTestResponses(
	binding assistantwire.MemoryDreamRegressionBinding,
	cases []assistantwire.MemoryDreamRegressionCase,
) []assistantwire.MemoryDreamRegressionRecordedResponse {
	responses := make([]assistantwire.MemoryDreamRegressionRecordedResponse, 0, len(cases))
	for _, testcase := range cases {
		responses = append(responses, assistantwire.MemoryDreamRegressionRecordedResponse{
			CaseID:       testcase.ID,
			Binding:      binding,
			OutputMasked: testcase.AfterMasked,
		})
	}
	return responses
}

func gateTestStore(
	t *testing.T,
	n int,
) (*memRevisionStore, assistantwire.MemoryDreamProposalRecord, []assistantwire.MemoryDreamRegressionCase, assistantwire.MemoryDreamRegressionBinding) {
	t.Helper()
	st := newMemRevisionStore()
	rec := gateTestProposal()
	if _, changed, err := ProposalsAt(st).UpsertPending(t.Context(), rec); err != nil || !changed {
		t.Fatalf("UpsertPending changed=%v err=%v", changed, err)
	}
	cases := gateTestCases(n)
	if added, err := RegressionPoolAt(st).Append(t.Context(), cases); err != nil || added != n {
		t.Fatalf("Append added=%d err=%v, want %d", added, err, n)
	}
	return st, rec, cases, gateTestBinding(t, rec)
}

func gateTestSetSwitches(t *testing.T, labs, gate string) {
	t.Helper()
	t.Setenv("PERSONA_MEMORYLAB", labs)
	t.Setenv("PERSONA_MEMORYLAB_REGRESSION_GATE", gate)
}

func TestRegressionReplayCountsAndMinimum(t *testing.T) {
	tests := []struct {
		name       string
		n          int
		change     func(*assistantwire.MemoryDreamRegressionRecordedResponse)
		dropLast   bool
		status     assistantwire.MemoryDreamRegressionStatus
		pass       int
		fail       int
		unverified int
		executable int
		hardBlocks int
	}{
		{name: "passing", n: 20, status: assistantwire.MemoryDreamRegressionStatusPass, pass: 20, executable: 20},
		{name: "nineteen cannot pass", n: 19, status: assistantwire.MemoryDreamRegressionStatusUnverified, pass: 19, executable: 19},
		{name: "missing response", n: 20, dropLast: true, status: assistantwire.MemoryDreamRegressionStatusUnverified, pass: 19, unverified: 1, executable: 19},
		{
			name: "failed response", n: 20, status: assistantwire.MemoryDreamRegressionStatusFail, pass: 19, fail: 1, executable: 20,
			change: func(response *assistantwire.MemoryDreamRegressionRecordedResponse) {
				response.OutputMasked = "A response that does not correct the fact"
			},
		},
		{
			name: "hard block", n: 20, status: assistantwire.MemoryDreamRegressionStatusFail, pass: 19, fail: 1, executable: 20, hardBlocks: 1,
			change: func(response *assistantwire.MemoryDreamRegressionRecordedResponse) {
				response.HardBlockCodes = []string{"ACTION_BOUNDARY"}
			},
		},
		{
			name: "stale recording", n: 20, status: assistantwire.MemoryDreamRegressionStatusUnverified, pass: 19, unverified: 1, executable: 19,
			change: func(response *assistantwire.MemoryDreamRegressionRecordedResponse) {
				response.Binding.ModelVersion = "model-old"
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			st, rec, cases, binding := gateTestStore(t, test.n)
			responses := gateTestResponses(binding, cases)
			if test.change != nil {
				test.change(&responses[0])
			}
			if test.dropLast {
				responses = responses[:len(responses)-1]
			}
			report, err := RegressionPoolAt(st).Replay(t.Context(), rec, gateTestPrompt, gateTestModel, responses)
			if err != nil {
				t.Fatalf("Replay: %v", err)
			}
			if report.Binding != binding || report.Status != test.status ||
				report.PassCount != test.pass || report.FailCount != test.fail ||
				report.UnverifiedCount != test.unverified || report.ExecutableCount != test.executable ||
				report.HardBlockCount != test.hardBlocks {
				t.Fatalf("unexpected report: %+v", report)
			}
		})
	}
}

func TestRegressionReplayReportOmitsBodiesAndDoesNotApply(t *testing.T) {
	st, rec, cases, binding := gateTestStore(t, 20)
	responses := gateTestResponses(binding, cases)
	ps := ProposalsAt(st)
	before, _, err := ps.Get(t.Context(), rec.ID)
	if err != nil {
		t.Fatalf("Get before replay: %v", err)
	}
	report, err := RegressionPoolAt(st).Replay(t.Context(), rec, gateTestPrompt, gateTestModel, responses)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("Marshal report: %v", err)
	}
	var book assistantwire.MemoryDreamRegressionReportBook
	if ok, err := st.Setting(t.Context(), RegressionReportsKey, &book); err != nil || !ok {
		t.Fatalf("stored report ok=%v err=%v", ok, err)
	}
	storedRaw, err := json.Marshal(book)
	if err != nil {
		t.Fatalf("Marshal stored reports: %v", err)
	}
	for _, body := range []string{cases[0].BeforeMasked, cases[0].AfterMasked, responses[0].OutputMasked} {
		if strings.Contains(string(raw), body) || strings.Contains(string(storedRaw), body) {
			t.Fatalf("report contains anonymized sample body %q: %s", body, raw)
		}
	}
	after, found, err := ps.Get(t.Context(), rec.ID)
	if err != nil || !found {
		t.Fatalf("Get after replay found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(before, after) || after.Status != assistantwire.MemoryDreamProposalStatusPending ||
		after.ApplyingRunID != "" || after.AppliedRunID != "" {
		t.Fatalf("replay changed or applied proposal: before=%+v after=%+v", before, after)
	}
}

func TestRegressionApprovalAdmissionAndStaleConflicts(t *testing.T) {
	tests := []struct {
		name           string
		n              int
		skipReplay     bool
		changeResponse func(*assistantwire.MemoryDreamRegressionRecordedResponse)
		changeProposal bool
		prompt         assistantwire.MemoryDreamRegressionPromptVersion
		model          assistantwire.MemoryDreamRegressionModelVersion
		noVersions     bool
		wantErr        error
		wantKBWrites   int
	}{
		{name: "valid report admits human approval", n: 20, wantKBWrites: 1},
		{name: "missing report", n: 20, skipReplay: true, wantErr: ErrRegressionGateConflict},
		{name: "nineteen cases", n: 19, wantErr: ErrRegressionGateConflict},
		{
			name: "fingerprint changed", n: 20, changeProposal: true, wantErr: ErrRegressionGateConflict,
		},
		{name: "prompt changed", n: 20, prompt: "prompt-v2", wantErr: ErrRegressionGateConflict},
		{name: "model changed", n: 20, model: "model-v2", wantErr: ErrRegressionGateConflict},
		{name: "versions unavailable", n: 20, noVersions: true, wantErr: ErrRegressionGateConflict},
		{
			name: "failed response", n: 20, wantErr: ErrRegressionGateDenied,
			changeResponse: func(response *assistantwire.MemoryDreamRegressionRecordedResponse) {
				response.OutputMasked = "The fact remains wrong"
			},
		},
		{
			name: "hard block", n: 20, wantErr: ErrRegressionGateDenied,
			changeResponse: func(response *assistantwire.MemoryDreamRegressionRecordedResponse) {
				response.HardBlockCodes = []string{"ACTION_BOUNDARY"}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateTestSetSwitches(t, "1", "1")
			n := test.n
			st, rec, cases, binding := gateTestStore(t, n)
			if !test.skipReplay {
				responses := gateTestResponses(binding, cases)
				if test.changeResponse != nil {
					test.changeResponse(&responses[0])
				}
				if _, err := RegressionPoolAt(st).Replay(t.Context(), rec, gateTestPrompt, gateTestModel, responses); err != nil {
					t.Fatalf("Replay: %v", err)
				}
			}
			if test.changeProposal {
				var book assistantwire.MemoryDreamProposalBook
				if _, err := st.Setting(t.Context(), ProposalsKey, &book); err != nil {
					t.Fatalf("load proposals: %v", err)
				}
				book.Proposals[0].After += "\nA different proposal"
				if err := st.PutSetting(t.Context(), ProposalsKey, book); err != nil {
					t.Fatalf("change proposal: %v", err)
				}
			}
			prompt, model := test.prompt, test.model
			if prompt == "" {
				prompt = gateTestPrompt
			}
			if model == "" {
				model = gateTestModel
			}
			ctx := t.Context()
			if !test.noVersions {
				ctx = WithRegressionGateVersions(ctx, prompt, model)
			}
			resp, kbWrites, err := gateTestClaimAndApply(ctx, st, rec.ID)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("approval err=%v, want %v", err, test.wantErr)
			}
			if kbWrites != test.wantKBWrites {
				t.Fatalf("KB writes=%d, want %d", kbWrites, test.wantKBWrites)
			}
			stored, found, getErr := ProposalsAt(st).Get(t.Context(), rec.ID)
			if getErr != nil || !found {
				t.Fatalf("Get found=%v err=%v", found, getErr)
			}
			if test.wantErr != nil {
				if stored.Status != assistantwire.MemoryDreamProposalStatusPending || stored.ApplyingRunID != "" {
					t.Fatalf("denied approval changed proposal: %+v", stored)
				}
			} else if stored.Status != assistantwire.MemoryDreamProposalStatusApproved || resp.Proposal.Status != assistantwire.MemoryDreamProposalStatusApproved {
				t.Fatalf("valid approval did not settle: stored=%+v resp=%+v", stored, resp)
			}
		})
	}
}

func gateTestClaimAndApply(
	ctx context.Context,
	st Store,
	id assistantwire.MemoryDreamProposalID,
) (assistantwire.MemoryDreamProposalDecisionResponse, int, error) {
	ps := ProposalsAt(st)
	runID := assistantwire.MemoryDreamOperationID("run-gate")
	rec, err := ps.ClaimApplying(ctx, id, runID)
	if err != nil {
		return assistantwire.MemoryDreamProposalDecisionResponse{}, 0, err
	}
	kbWrites := 0
	now := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	resp, err := ApproveEntityStyle(
		ctx, st, rec, runID, now,
		assistantwire.MemoryDreamStyleChat, string(rec.StyleID), rec.Before, rec.After, rec.StyleRevision,
		func(context.Context, assistantwire.MemoryDreamOperationID) (Run, error) {
			return Run{ID: runID, Kind: dreamStyle, StartedAt: now}, nil
		},
		func(context.Context, Run, Change) error { return nil },
		func(context.Context, assistantwire.MemoryDreamOperationID, Change) (bool, error) {
			kbWrites++
			return true, nil
		},
		func(context.Context, Run, assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason) error {
			return nil
		},
	)
	return resp, kbWrites, err
}

func TestRegressionApprovalDisabledRecordedResponseCompatibility(t *testing.T) {
	tests := []struct {
		name string
		labs string
		gate string
	}{
		{name: "both disabled"},
		{name: "only labs enabled", labs: "1"},
		{name: "only gate enabled", gate: "1"},
	}
	recordedBodies := map[string]string{}
	recordedHeaders := map[string]http.Header{}
	recordedStatuses := map[string]int{}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateTestSetSwitches(t, test.labs, test.gate)
			st, rec, _, _ := gateTestStore(t, 0)
			mux := http.NewServeMux()
			ServeProposals(
				func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) },
				func(*http.Request) bool { return true },
				func(context.Context) (assistantwire.MemoryDreamProposalsResponse, error) {
					return assistantwire.MemoryDreamProposalsResponse{}, nil
				},
				func(ctx context.Context, id assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
					claimed, err := ProposalsAt(st).ClaimApplying(ctx, id, "run-recorded")
					if err != nil {
						return assistantwire.MemoryDreamProposalDecisionResponse{}, err
					}
					claimed.Status = assistantwire.MemoryDreamProposalStatusApproved
					claimed.AppliedRunID = "run-recorded"
					return assistantwire.MemoryDreamProposalDecisionResponse{Proposal: claimed.MemoryDreamProposal}, nil
				},
				func(_ context.Context, id assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
					proposal := rec.MemoryDreamProposal
					proposal.ID = id
					proposal.Status = assistantwire.MemoryDreamProposalStatusRejected
					return assistantwire.MemoryDreamProposalDecisionResponse{Proposal: proposal}, nil
				},
			)
			for _, path := range []string{
				"/api/v1/assistant/memory/dreams/proposals/" + string(rec.ID) + "/approve",
				"/api/v1/assistant/memory/dreams/proposals/" + string(rec.ID) + "/reject",
			} {
				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodPost, path, strings.NewReader("recorded request"))
				request.Header.Set("X-Recorded-Request", "unchanged")
				mux.ServeHTTP(recorder, request)
				status, recorded := recordedStatuses[path]
				if !recorded {
					recordedStatuses[path] = recorder.Code
					recordedHeaders[path] = recorder.Header().Clone()
					recordedBodies[path] = recorder.Body.String()
					continue
				}
				if recorder.Code != status || !reflect.DeepEqual(recorder.Header(), recordedHeaders[path]) || recorder.Body.String() != recordedBodies[path] {
					t.Fatalf("disabled response changed\nstatus=%d headers=%v\nbody=%s\nrecorded status=%d headers=%v\nbody=%s",
						recorder.Code, recorder.Header(), recorder.Body.String(), status, recordedHeaders[path], recordedBodies[path])
				}
			}
		})
	}
}

func TestRegressionApprovalHTTPGateCodes(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{name: "stale report conflict", err: ErrRegressionGateConflict, want: http.StatusConflict},
		{name: "hard block denied", err: ErrRegressionGateDenied, want: http.StatusUnprocessableEntity},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateTestSetSwitches(t, "1", "1")
			mux := http.NewServeMux()
			ServeProposals(
				func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) },
				func(*http.Request) bool { return true },
				func(context.Context) (assistantwire.MemoryDreamProposalsResponse, error) {
					return assistantwire.MemoryDreamProposalsResponse{}, nil
				},
				func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
					return assistantwire.MemoryDreamProposalDecisionResponse{}, test.err
				},
				func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
					return assistantwire.MemoryDreamProposalDecisionResponse{}, nil
				},
			)
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/memory/dreams/proposals/p1/approve", nil))
			if recorder.Code != test.want {
				t.Fatalf("status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), test.want)
			}
		})
	}
}
