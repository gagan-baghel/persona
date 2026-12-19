package engine

import (
	"testing"
)

func reviewMsg(purpose IntentPurpose, ask, draft string) ReviewMessage {
	return NewReviewMessage(purpose, ask, draft)
}

func TestResolveEffectivePurposeAndGroupReviewRequired(t *testing.T) {
	pack5 := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(true), WithRecipientCount(5))
	pack4 := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(true), WithRecipientCount(4))
	pack0 := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(true), WithRecipientCount(0))
	packDM := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(false), WithRecipientCount(2))

	review := reviewMsg(PurposeReview, "", "方案写好了")
	if got := ResolveEffectivePurpose(review); got != PurposeReview {
		t.Fatalf("explicit review purpose = %q, want review", got)
	}
	if !GroupReviewRequired(review, pack5) {
		t.Fatal("expected GroupReviewRequired=true for 5-member group review")
	}
	if GroupReviewRequired(review, pack4) {
		t.Fatal("expected false for 4-member group (< 5)")
	}
	if GroupReviewRequired(review, pack0) {
		t.Fatal("expected false for unknown recipient count (0)")
	}
	if GroupReviewRequired(review, packDM) {
		t.Fatal("expected false for DM")
	}

	inform := reviewMsg(PurposeInform, "", "同步进展")
	if GroupReviewRequired(inform, pack5) {
		t.Fatal("explicit inform must not trigger GroupReviewRequired")
	}
}

func TestResolveEffectivePurposeInference(t *testing.T) {
	cases := []struct {
		name  string
		ask   string
		draft string
		want  IntentPurpose
	}{
		{"chinese review", "", "方案写好了，发群里大家看下方案，有问题随时提。", PurposeReview},
		{"english review", "", "Please review the backfill plan and confirm the chunk size.", PurposeReview},
		{"signoff", "", "发布窗口定了两种方案，请各位今天 18:00 前审批拍板。", PurposeSignoff},
		{"english signoff", "", "Need sign-off on the release checklist before Friday.", PurposeSignoff},
		{"past review status", "", "方案已评审通过，今天开始排期开发。", IntentPurpose{}},
		{"past english status", "", "The PR was reviewed and approved yesterday; merging now.", IntentPurpose{}},
		{"url fy i", "", "已同步进展，详情见 https://git.example.com/org/repo/review/42", IntentPurpose{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveEffectivePurpose(reviewMsg(IntentPurpose{}, tc.ask, tc.draft))
			if got != tc.want {
				t.Fatalf("ResolveEffectivePurpose() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveEffectivePurposeExcludesGroupPastTenseFYIs(t *testing.T) {
	group6 := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(true), WithRecipientCount(6))
	fyiDrafts := []string{
		"各位，昨天的架构方案已评审通过，今天开始研发，请知悉。",
		"大家，发布方案审批通过了，无需再审批，谢谢。",
		"已通过审批，请查收会议纪要。",
		"We finished the review yesterday, please note the rollout starts Monday.",
		"FYI everyone, the spec was approved — no need to review again.",
		"昨天已经评审完了，今天同步一下结论，不需要再拍板。",
		"Please note: the design review finished yesterday and we merged.",
	}
	for _, draft := range fyiDrafts {
		m := reviewMsg(IntentPurpose{}, "", draft)
		if p := ResolveEffectivePurpose(m); p.Valid() {
			t.Errorf("FYI %q falsely resolved purpose=%q", draft, p)
		}
		if GroupReviewRequired(m, group6) {
			t.Errorf("FYI %q falsely triggered GroupReviewRequired", draft)
		}
	}
}

func TestEvaluateGroupReviewDecisionAsk(t *testing.T) {
	group6 := BuildContextPack("draft", PrivacyExternalShared, "acct-1", nil, nil, nil, WithIsGroup(true), WithRecipientCount(6))
	review := reviewMsg(PurposeReview, "", "方案写完了请看下")

	vagueCases := []string{
		"Scheme is ready, let me know if you have any comments or questions.",
		"方案已发群里，有问题或者建议随时沟通。",
		"方案已更新，大家确认下方案。",
		"经内部对齐我们决定先延后一周，同步大家。",
	}
	for _, txt := range vagueCases {
		rep := EvaluateGroupReview(txt, review, group6)
		if !rep.MissingDecisionAsk() {
			t.Errorf("vague text %q should have MissingDecisionAsk=true, got %+v", txt, rep)
		}
	}
	concreteCases := []string{
		"Please confirm the rollback threshold before Friday 18:00.",
		"Please sign off on the 24h backfill window.",
		"请确认回滚阈值与灰度窗口，周五 18:00 前反馈。",
	}
	for _, txt := range concreteCases {
		rep := EvaluateGroupReview(txt, review, group6)
		if rep.MissingDecisionAsk() {
			t.Errorf("concrete decision text %q should have MissingDecisionAsk=false, got %+v", txt, rep)
		}
	}
}

func TestCheckEligibilityNeutralAudienceAndAcks(t *testing.T) {
	// Internal scope is not an external human audience -> ineligible.
	internal := Message{text: "Hello world", scope: PrivacyInternalWorkspace, register: RegisterEngineer}
	if ok, reason := CheckEligibility(internal, false, false); ok {
		t.Fatalf("internal scope must be ineligible, got reason=%s", reason)
	}

	external := externalMessage("SyncWorker fixed the retry boundary, please confirm.")
	if ok, reason := CheckEligibility(external, false, false); !ok {
		t.Fatalf("external technical prose should be eligible, reason=%s", reason)
	}

	// Trivial acknowledgements stay ineligible even externally.
	for _, draft := range []string{"收到，谢谢", "好的，没问题！", "OK, thanks!", "+1"} {
		m := externalMessage(draft)
		if ok, reason := CheckEligibility(m, false, false); ok || reason != "trivial_ack" {
			t.Errorf("CheckEligibility(%q) = (%v,%s), want (false,trivial_ack)", draft, ok, reason)
		}
	}

	// Glued mention prose must stay eligible.
	for _, draft := range []string{
		"收到，@Alice请帮忙把预发回滚一下。",
		"@王明 请帮我看下这个回填方案",
	} {
		m := externalMessage(draft)
		if ok, reason := CheckEligibility(m, false, false); !ok {
			t.Errorf("glued mention draft %q should stay eligible, reason=%s", draft, reason)
		}
	}
}

func TestVerbatimSignalRequiresContext(t *testing.T) {
	for _, ask := range []string{
		"keep retry cap as is",
		"check what was logged verbatim in stderr",
		"确认是否原样保留旧接口返回值",
	} {
		m := externalMessage("当前重试上限先维持现状，稍后发压测结果。")
		m.ask = ask
		if ok, reason := CheckEligibility(m, false, false); !ok {
			t.Errorf("normal ask %q falsely skipped as %s", ask, reason)
		}
	}
	for _, ask := range []string{"please send verbatim", "forward this as-is to the group", "原样发送给群里", "不要改写，按原文发"} {
		m := externalMessage("当前重试上限先维持现状。")
		m.ask = ask
		if ok, reason := CheckEligibility(m, false, false); ok || reason != "verbatim_requested" {
			t.Errorf("verbatim ask %q = (%v,%s), want (false,verbatim_requested)", ask, ok, reason)
		}
	}
}
