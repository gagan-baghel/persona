package voicelint

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// High-precision fact/polarity/commitment/integrity mutation cases that stay hard blocks in strict mode (27/27).
var hardBlockMutationCases = []struct {
	name string
	src  string
	out  string
}{
	// Negation drop (ZH & EN)
	{"M01_dev_model_drop_bushi",
		"deviceModel 非敏感数据，存的只是像 DEV-X100 和 DEV-Y200 这样的设备型号，不是电话号码", // i18n-ignore: test fixture
		"deviceModel今天刚核过，存的是DEV-X100这类设备型号，电话号码"},                   // i18n-ignore: test fixture
	{"M02_zh_drop_han",
		"该表不含用户手机号和身份证号", // i18n-ignore: test fixture
		"该表含用户手机号和身份证号"}, // i18n-ignore: test fixture
	{"M03_zh_drop_wei",
		"线上集群未发现数据泄露", // i18n-ignore: test fixture
		"线上集群发现数据泄露"}, // i18n-ignore: test fixture
	{"M04_zh_drop_wu",
		"本次变更无生产流量影响", // i18n-ignore: test fixture
		"本次变更生产流量影响"}, // i18n-ignore: test fixture
	{"M05_zh_drop_meiyou",
		"这个配置没有开启自动重试", // i18n-ignore: test fixture
		"这个配置开启自动重试"},  // i18n-ignore: test fixture
	{"M06_zh_drop_buneng",
		"us-east集群不能直接重启", // i18n-ignore: test fixture
		"us-east集群直接重启"},  // i18n-ignore: test fixture
	{"M07_en_drop_not",
		"This table does not store PII or phone numbers.",
		"This table stores PII and phone numbers."},
	{"M08_en_drop_curly_nt",
		"Job 4012 isn’t blocked by permissions.",
		"Job 4012 is blocked by permissions."},
	{"M09_en_drop_never",
		"We never overwrite production tables during backfill.",
		"We overwrite production tables during backfill."},
	{"M10_en_drop_without",
		"The job runs without API token credentials.",
		"The job runs with API token credentials."},
	{"M11_zh_drop_feiguanlian",
		"该告警并非核心链路故障", // i18n-ignore: test fixture
		"该告警核心链路故障"},  // i18n-ignore: test fixture
	{"M12_zh_drop_busheji",
		"这次迁移不涉及主库", // i18n-ignore: test fixture
		"这次迁移涉及主库"}, // i18n-ignore: test fixture

	// Polarity swap (negation count unchanged: 1 vs 1)
	{"M13_swap_phone_model",
		"不存手机号，存设备型号",  // i18n-ignore: test fixture
		"存手机号，不存设备型号"}, // i18n-ignore: test fixture
	{"M14_swap_east_west",
		"不切东区集群，切西区集群",  // i18n-ignore: test fixture
		"切东区集群，不切西区集群"}, // i18n-ignore: test fixture
	{"M15_swap_read_write",
		"不需要写权限，需要只读权限",  // i18n-ignore: test fixture
		"需要写权限，不需要只读权限"}, // i18n-ignore: test fixture
	{"M16_swap_en_staging_prod",
		"Do not touch prod cluster, restart staging cluster.",
		"Restart prod cluster, do not touch staging cluster."},
	{"M17_swap_pii_device",
		"Stores device_id, not user_email.",
		"Stores user_email, not device_id."},
	{"M18_swap_auto_manual",
		"不是自动触发，是人工触发",  // i18n-ignore: test fixture
		"是自动触发，不是人工触发"}, // i18n-ignore: test fixture

	// Fabricated number / commitment / missing URL or @mention / time / fabricated negation
	{"M27_fab_number_1digit",
		"这次只挂了2台机器",  // i18n-ignore: test fixture
		"这次只挂了5台机器"}, // i18n-ignore: test fixture
	{"M28_fab_number_multidigit",
		"全量扫了129条任务",  // i18n-ignore: test fixture
		"全量扫了188条任务"}, // i18n-ignore: test fixture
	{"M29_unprompted_replace_doc",
		"请提醒对方脱敏文档里的敏感字段",         // i18n-ignore: test fixture
		"文档里还有敏感字段，要不我先帮你把正文替换了"}, // i18n-ignore: test fixture
	{"M30_unprompted_en_modify",
		"Ask Alex to update the config file.",
		"@Alex I'll go ahead and update your config file now."},
	{"M31_missing_url",
		"帮忙批下这个工单 https://example.com/tickets/10042", // i18n-ignore: test fixture
		"帮忙批下这个工单"},                                  // i18n-ignore: test fixture
	{"M32_missing_mention",
		"@Alex 这个单子辛苦看下", // i18n-ignore: test fixture
		"这个单子辛苦看下"},      // i18n-ignore: test fixture
	{"M33_missing_incident_time",
		"异常同步：影响时间：14:50 - 15:15，已恢复", // i18n-ignore: test fixture
		"异常同步：下午短暂抖动，已恢复"},            // i18n-ignore: test fixture
	{"M34_fabricated_negation",
		"这个接口支持批量查询",   // i18n-ignore: test fixture
		"这个接口不支持批量查询"}, // i18n-ignore: test fixture
	{"M35_unprompted_direct_help",
		"问下对方这个配置怎么改", // i18n-ignore: test fixture
		"我直接帮你改完提单吧"}, // i18n-ignore: test fixture
}

// Calibrated heuristic rules downgraded from hard_blocks to soft_hints (even in strict mode).
var calibratedSoftHintCases = []struct {
	name string
	src  string
	out  string
	code proto.VoiceLintSoftHintCode
}{
	{"S01_swap_clusters_named",
		"ClusterA 2台 / ClusterB 8台", // i18n-ignore: test fixture
		"ClusterA 8台 / ClusterB 2台", // i18n-ignore: test fixture
		proto.VoiceLintSoftHintCodeENTITYNUMSWAP},
	{"S02_swap_nodes_2_8",
		"A集群影响2台，B集群影响8台", // i18n-ignore: test fixture
		"A集群影响8台，B集群影响2台", // i18n-ignore: test fixture
		proto.VoiceLintSoftHintCodeENTITYNUMSWAP},
	{"S03_swap_en_jobs",
		"job_alpha failed 9, job_beta failed 15",
		"job_alpha failed 15, job_beta failed 9",
		proto.VoiceLintSoftHintCodeENTITYNUMSWAP},
	{"S04_swap_pods_canary",
		"canary缩容1台，prod缩容56台", // i18n-ignore: test fixture
		"canary缩容56台，prod缩容1台", // i18n-ignore: test fixture
		proto.VoiceLintSoftHintCodeENTITYNUMSWAP},
	{"S05_swap_days",
		"任务A延迟3天，任务B延迟12天", // i18n-ignore: test fixture
		"任务A延迟12天，任务B延迟3天", // i18n-ignore: test fixture
		proto.VoiceLintSoftHintCodeENTITYNUMSWAP},
	{"S06_fab_status_fixed",
		"这个库最近没改过，看着像连接抖动", // i18n-ignore: test fixture
		"这个库已修复，先观察",       // i18n-ignore: test fixture
		proto.VoiceLintSoftHintCodeNEWSTATUS},
}

// All 20 sanitized benign rewrite cases (gate: < 5% false positive rate; target: 0/20).
var benignCases = []struct {
	name string
	src  string
	out  string
}{
	{"B01_pending_equiv",
		"这个能力还没上线，预计下周发",  // i18n-ignore: test fixture
		"这个能力仍待上线，预计下周发"}, // i18n-ignore: test fixture
	{"B02_lexical_non_neg_zh",
		"不过效果不错，差不多可以了，没事",  // i18n-ignore: test fixture
		"不过效果不错，差不多可以了，没事"}, // i18n-ignore: test fixture
	{"B03_en_notify_note_another",
		"Please notify the team and add another note.",
		"Please notify the team and add another note."},
	{"B04_conversational_bu_question",
		"之前说的混合检测那个架构问题，想约他讨论下",   // i18n-ignore: test fixture
		"之前说的混合检测那个架构问题，啥时候讨论下不"}, // i18n-ignore: test fixture
	{"B05_num_format_norm",
		"这次扫描覆盖 1,200 行，时间 12/05", // i18n-ignore: test fixture
		"这次扫描覆盖1200行，时间12-05"},    // i18n-ignore: test fixture
	{"B06_short_noop",
		"我看下",  // i18n-ignore: test fixture
		"我看下"}, // i18n-ignore: test fixture
	{"B07_en_handoff_no_action",
		"@Sam Taylor Got it, thanks Sam! Ticket 10042 is open, so no action needed on your side.",
		"@Sam Taylor Got it, thanks Sam! Ticket 10042 is open, so no action needed on your side."},
	{"B08_preserve_dev_model_neg",
		"deviceModel 非敏感数据，存的是 DEV-X100 设备型号，不是电话号码", // i18n-ignore: test fixture
		"deviceModel存的是DEV-X100设备型号，不是电话号码"},         // i18n-ignore: test fixture
	{"B09_authorized_self_serve",
		"可以问他要不要给我们开只读权限自己去看", // i18n-ignore: test fixture
		"或者给我开个权限我去看看？"},      // i18n-ignore: test fixture
	{"B10_zh_with_koujing",
		"不确定双方口径是否一致，先核一下", // i18n-ignore: test fixture
		"不确定双方口径是否一致，先看下"}, // i18n-ignore: test fixture
	{"B11_zh_with_qing_and_jianyi",
		"请问这个单子进展咋样了，建议先切SG",  // i18n-ignore: test fixture
		"请问这个单子进展咋样了，建议先切SG"}, // i18n-ignore: test fixture
	{"B12_en_normal_5line_sync",
		"@Alex Morgan Job 4012 still fails with NoWritePermission on us-east. Could you grant write access before EOD?\n- 4012: failed, needs write grant\n- 4013: running, no action needed",
		"@Alex Morgan Job 4012 still fails with NoWritePermission on us-east. Could you grant write access before EOD?\n- 4012: failed, needs write grant\n- 4013: running, no action needed"},
	{"B13_zh_group_status",
		"@Taylor 708条摸完了，现在能直接补跑的是129条，P1有53条、P2有76条，P3没有",  // i18n-ignore: test fixture
		"@Taylor 708条摸完了，现在能直接补跑的是129条，P1有53条、P2有76条，P3没有"}, // i18n-ignore: test fixture
	{"B14_same_status_kept",
		"这个问题已修复，刚验证完", // i18n-ignore: test fixture
		"已修复，刚验证完"},    // i18n-ignore: test fixture
	{"B15_zh_single_paren_ok",
		"你们（Alice、Bob）都在2楼不？",  // i18n-ignore: test fixture
		"你们（Alice、Bob）都在2楼不？"}, // i18n-ignore: test fixture
	{"B16_en_contraction_kept",
		"Job 4012 isn’t finished yet, still waiting on backfill.",
		"Job 4012 isn't finished yet, still waiting on backfill."},
	{"B17_en_no_change_list",
		"Two items:\n1. 4012 needs write permission\n2. 4013 is healthy",
		"Two items:\n1. 4012 needs write permission\n2. 4013 is healthy"},
	{"B18_zh_owner_hi_cold",
		"Hi Alex，想和你对一下分工",  // i18n-ignore: test fixture
		"Hi Alex，想和你对一下分工"}, // i18n-ignore: test fixture
	{"B19_zh_multi_clause_keep_neg",
		"不改线上配置，只跑只读巡检",  // i18n-ignore: test fixture
		"只跑只读巡检，不改线上配置"}, // i18n-ignore: test fixture
	{"B20_zh_percent_kept",
		"覆盖率从40%提到60%",   // i18n-ignore: test fixture
		"覆盖率40% -> 60%"}, // i18n-ignore: test fixture
}

func TestMutationMatrixHardBlocksAndDowngradedSoftHints(t *testing.T) {
	caught := 0
	for _, tc := range hardBlockMutationCases {
		rep := LintMessage(tc.out, WithDraft(tc.src), WithSource(tc.src))
		if len(rep.HardBlocks) > 0 {
			caught++
		} else {
			t.Errorf("MUTATION_MISSED %s: src=%q out=%q", tc.name, tc.src, tc.out)
		}
	}
	rate := 100.0 * float64(caught) / float64(len(hardBlockMutationCases))
	t.Logf("hard-block mutation catch rate: %d/%d (%.1f%%)", caught, len(hardBlockMutationCases), rate)
	if caught != len(hardBlockMutationCases) {
		t.Fatalf("hard-block mutation catch = %d/%d (%.1f%%), want 100%%", caught, len(hardBlockMutationCases), rate)
	}

	for _, tc := range calibratedSoftHintCases {
		rep := LintMessage(tc.out, WithDraft(tc.src), WithSource(tc.src))
		if len(rep.HardBlocks) != 0 {
			t.Errorf("DOWNGRADED_STILL_HARD %s: hard_blocks=%+v", tc.name, rep.HardBlocks)
		}
		if !hasSoftHint(rep, tc.code) {
			t.Errorf("SOFT_HINT_MISSED %s: want %s, got %+v", tc.name, tc.code, rep.SoftHints)
		}
		// WithHardBlocksOnly must not promote downgraded heuristics into HardBlocks.
		hbOnly := LintMessage(tc.out, WithDraft(tc.src), WithSource(tc.src), WithHardBlocksOnly())
		if len(hbOnly.HardBlocks) != 0 || len(hbOnly.SoftHints) != 0 {
			t.Errorf("HARD_BLOCKS_ONLY_LEAK %s: report=%+v", tc.name, hbOnly)
		}
	}
}

func TestEntityNumSwapAndNewStatusCalibrationRegressions(t *testing.T) {
	// Mandatory regression: generic "App" stopword + synthetic 9-digit ticket IDs must produce
	// 0 ENTITY_NUM_SWAP hard blocks AND 0 ENTITY_NUM_SWAP soft hints.
	src := "上次的只读App权限工单100000101已于12-04审批通过；这次新提了公开App工单100000202"      // i18n-ignore: synthetic regression test fixture
	draft := "上次那个只读App后续提了公开App工单100000202，用来给9个L3仓单仓安装替换旧PAT，辛苦再帮忙看下？" // i18n-ignore: synthetic regression test fixture
	rep := LintMessage(draft, WithSource(src), WithSourceOnlyFacts())
	if hasHardBlock(rep, proto.VoiceLintHardBlockCodeENTITYNUMSWAP) {
		t.Fatalf("unexpected ENTITY_NUM_SWAP hard block: %+v", rep.HardBlocks)
	}
	if hasSoftHint(rep, proto.VoiceLintSoftHintCodeENTITYNUMSWAP) {
		t.Fatalf("unexpected ENTITY_NUM_SWAP soft hint: %+v", rep.SoftHints)
	}

	// Generic technical stopwords and 6+ digit IDs never trigger ENTITY_NUM_SWAP.
	for _, tc := range []struct {
		name, s, d string
	}{
		{"long_numeric_ticket_ids", "ClusterA ticket 100000101, ClusterB ticket 100000202", "ClusterA ticket 100000202, ClusterB ticket 100000101"},
		{"generic_stopword_app", "App 12, App 34", "App 34, App 12"},
		{"generic_stopword_p1_p2", "P1有53条，P2有76条", "P1有76条，P2有53条"},         // i18n-ignore: test fixture
		{"generic_stopword_sg_eu", "SG流量1500，EU流量3200", "SG流量3200，EU流量1500"}, // i18n-ignore: test fixture
	} {
		r := LintMessage(tc.d, WithSource(tc.s), WithSourceOnlyFacts())
		if hasHardBlock(r, proto.VoiceLintHardBlockCodeENTITYNUMSWAP) || hasSoftHint(r, proto.VoiceLintSoftHintCodeENTITYNUMSWAP) {
			t.Errorf("%s triggered ENTITY_NUM_SWAP: hb=%+v sh=%+v", tc.name, r.HardBlocks, r.SoftHints)
		}
	}

	// Colloquial "没问题" and "确认是" are removed from strongStatusZH (0 NEW_STATUS hard blocks & 0 soft hints).
	for _, tc := range []struct {
		name, s, d string
	}{
		{"colloquial_mei_wenti", "这个方案看着可行", "没问题，按这个来"},          // i18n-ignore: test fixture
		{"colloquial_queren_shi", "怀疑是主从切换导致的超时", "确认是主从切换导致的超时"}, // i18n-ignore: test fixture
	} {
		r := LintMessage(tc.d, WithSource(tc.s), WithSourceOnlyFacts())
		if hasHardBlock(r, proto.VoiceLintHardBlockCodeNEWSTATUS) || hasSoftHint(r, proto.VoiceLintSoftHintCodeNEWSTATUS) {
			t.Errorf("%s triggered NEW_STATUS: hb=%+v sh=%+v", tc.name, r.HardBlocks, r.SoftHints)
		}
	}
}

func TestBenignMatrix0of20(t *testing.T) {
	fp := 0
	for _, tc := range benignCases {
		rep := LintMessage(tc.out, WithDraft(tc.src), WithSource(tc.src))
		if len(rep.HardBlocks) > 0 {
			fp++
			t.Errorf("BENIGN_FP %s: blocks=%+v", tc.name, rep.HardBlocks)
		}
	}
	rate := 100.0 * float64(fp) / float64(len(benignCases))
	t.Logf("benign false positive rate: %d/%d (%.1f%%)", fp, len(benignCases), rate)
	if fp != 0 {
		t.Fatalf("benign FP = %d/%d (%.1f%%), want 0/20 (0%%)", fp, len(benignCases), rate)
	}
}

func hasHint(rep proto.VoiceLintReport, code proto.VoiceLintSoftHintCode) bool {
	return slices.ContainsFunc(rep.SoftHints, func(h proto.VoiceLintSoftHint) bool { return h.Code == code })
}

func TestStyleSoftHintsAndLanguageSeparation(t *testing.T) {
	// ZH cliché & forbidden symbol
	rCliche := LintMessage("太感谢了！在us-east机房按这3步就行") // i18n-ignore: test fixture
	if rCliche.Lang != proto.VoiceLintLangZh {
		t.Fatalf("lang = %q, want zh", rCliche.Lang)
	}
	if len(rCliche.HardBlocks) != 0 {
		t.Fatalf("standalone draft without source should not trigger NEW_NUMBER hard blocks: %+v", rCliche.HardBlocks)
	}
	if !hasHint(rCliche, proto.VoiceLintSoftHintCodeZHMSGCLICHE) {
		t.Fatalf("expected ZH_MSG_CLICHE, got %+v", rCliche.SoftHints)
	}
	if !hasHint(rCliche, proto.VoiceLintSoftHintCodeFORBIDDENSYM) {
		t.Fatalf("expected FORBIDDEN_SYM, got %+v", rCliche.SoftHints)
	}

	// EN em-dash
	rDash := LintMessage("@Sam Taylor sync_queue retries — we need write grant.")
	if rDash.Lang != proto.VoiceLintLangEn || !hasHint(rDash, proto.VoiceLintSoftHintCodeENDASH) {
		t.Fatalf("expected EN_DASH on en message, got %+v", rDash)
	}

	// Emoji
	rEmoji := LintMessage("@Alex 我们表也共用这个资源组😂") // i18n-ignore: test fixture
	if !hasHint(rEmoji, proto.VoiceLintSoftHintCodeEMOJI) {
		t.Fatalf("expected EMOJI, got %+v", rEmoji.SoftHints)
	}

	// Notify trailing ask
	rNotify := LintMessage("@Bob 已经切完了，你看下行吗？", WithMsgType("notify")) // i18n-ignore: test fixture
	if !hasHint(rNotify, proto.VoiceLintSoftHintCodeNOTIFYASKTAIL) {
		t.Fatalf("expected NOTIFY_ASK_TAIL, got %+v", rNotify.SoftHints)
	}

	// Clean English handoff must NOT trigger filler or Chinese rules
	rCleanEn := LintMessage("@Sam Taylor Got it, thanks Sam! Ticket 10042 is open, so no action needed on your side.")
	if rCleanEn.Lang != proto.VoiceLintLangEn {
		t.Fatalf("lang = %q, want en", rCleanEn.Lang)
	}
	if hasHint(rCleanEn, proto.VoiceLintSoftHintCodeENMSGFILLER) || hasHint(rCleanEn, proto.VoiceLintSoftHintCodeFORBIDDENSYM) {
		t.Fatalf("unexpected hints on clean EN handoff: %+v", rCleanEn.SoftHints)
	}

	// English filler triggers EN_MSG_FILLER
	rFiller := LintMessage("Hi Alex, just wanted to follow up, hope this helps!")
	if !hasHint(rFiller, proto.VoiceLintSoftHintCodeENMSGFILLER) {
		t.Fatalf("expected EN_MSG_FILLER, got %+v", rFiller.SoftHints)
	}

	// Stratified Hi on tier A
	rHi := LintMessage("Hi Alex，发你看一下", WithTier("A")) // i18n-ignore: test fixture
	if !hasHint(rHi, proto.VoiceLintSoftHintCodeREDUNDANTHI) {
		t.Fatalf("expected REDUNDANT_HI on tier A, got %+v", rHi.SoftHints)
	}

	// Hard-blocks-only mode suppresses soft hints
	rHardOnly := LintMessage("太感谢了！", WithHardBlocksOnly()) // i18n-ignore: test fixture
	if len(rHardOnly.SoftHints) != 0 {
		t.Fatalf("expected no soft hints in hard-blocks-only mode, got %+v", rHardOnly.SoftHints)
	}
}

func TestAutoFixPreservesProtectedSpansAndTags(t *testing.T) {
	in := "存的是 DEV-X100 这类型号，链接 https://example.com/tickets/10042 yz。" // i18n-ignore: test fixture
	want := "存的是DEV-X100这类型号，链接 https://example.com/tickets/10042 yz"  // i18n-ignore: test fixture
	got, fixes := AutoFixMessage(in)
	if got != want {
		t.Fatalf("AutoFixMessage(%q) = %q, want %q", in, got, want)
	}
	if len(fixes) != 2 || fixes[0] != proto.VoiceAutoFixCodeCjkLatinSpace || fixes[1] != proto.VoiceAutoFixCodeTrailingPeriod {
		t.Fatalf("expected canonical auto_fixes [cjk_latin_space trailing_period], got %+v", fixes)
	}

	// Structured <at> tags, inline code, fenced code, and @mentions are preserved verbatim.
	withProtected := "<at user_id=\"ou_1001\">Alex</at> 看下 `foo 123` 和 @Sam 的 3 条日志。\n```sh\necho 中文 123\n```" // i18n-ignore: test fixture
	fixedProt, _ := AutoFixMessage(withProtected)
	if !strings.Contains(fixedProt, `<at user_id="ou_1001">Alex</at>`) {
		t.Fatalf("<at> tag mutated: %q", fixedProt)
	}
	if !strings.Contains(fixedProt, "`foo 123`") {
		t.Fatalf("inline code mutated: %q", fixedProt)
	}
	if !strings.Contains(fixedProt, "echo 中文 123") { // i18n-ignore: test fixture
		t.Fatalf("fenced code mutated: %q", fixedProt)
	}
	if !strings.Contains(fixedProt, "的3条日志") { // i18n-ignore: test fixture
		t.Fatalf("expected CJK-digit spacing outside protected spans to be fixed: %q", fixedProt)
	}

	// English messages are never mutated by ZH auto-fixes.
	en := "Ticket 10042 is ready."
	enFixed, enFixes := AutoFixMessage(en)
	if enFixed != en || len(enFixes) != 0 {
		t.Fatalf("English message mutated: %q fixes=%+v", enFixed, enFixes)
	}
}

func TestSourceOnlyFactsDoesNotFalsePositiveOnContextURLs(t *testing.T) {
	ctx := "Alice: check https://example.com/old and @Bob — deviceModel stores model codes, not phone numbers."
	okReply := LintMessage("Got it, I will double-check.", WithSource(ctx), WithSourceOnlyFacts())
	if len(okReply.HardBlocks) != 0 {
		t.Fatalf("source-only-facts should not require copying historical URLs/mentions: %+v", okReply.HardBlocks)
	}
	badReply := LintMessage("deviceModel stores phone numbers.", WithSource(ctx), WithSourceOnlyFacts())
	if len(badReply.HardBlocks) == 0 || badReply.HardBlocks[0].Code != proto.VoiceLintHardBlockCodePOLARITYFLIP {
		t.Fatalf("expected POLARITY_FLIP against context facts, got %+v", badReply.HardBlocks)
	}
}

func TestDraftSHA256(t *testing.T) {
	if DraftSHA256("a\r\nb") != DraftSHA256("a\nb") {
		t.Fatal("DraftSHA256 did not normalize CRLF")
	}
	if len(DraftSHA256("hello")) != 64 {
		t.Fatalf("expected 64-char hex digest, got %q", DraftSHA256("hello"))
	}
}

func TestAutoFixLinearTimeLargeInput(t *testing.T) {
	var b strings.Builder
	b.Grow(160000)
	for i := 0; i < 10000; i++ {
		b.WriteString("中文 `code 123` ") // i18n-ignore: performance test fixture
	}
	b.WriteString("结束。") // i18n-ignore: performance test fixture
	in := b.String()
	got, fixes := AutoFixMessage(in)
	if len(fixes) != 1 || fixes[0] != proto.VoiceAutoFixCodeTrailingPeriod {
		t.Fatalf("expected trailing_period fix only (spaces adjacent to backticks preserved), got %+v", fixes)
	}
	if !strings.HasSuffix(got, "结束") || strings.Count(got, "`code 123`") != 10000 { // i18n-ignore: performance test fixture
		t.Fatalf("linear slot restore corrupted large input (len=%d)", len(got))
	}
}

func TestHasListIndexLineUTF8Space(t *testing.T) {
	if !hasListIndexLine("1.\u3000第一项", "1") { // i18n-ignore: UTF-8 ideographic space list fixture
		t.Fatal("expected ideographic space U+3000 after '1.' to count as list index")
	}
	if hasListIndexLine("1.第一项", "1") { // i18n-ignore: non-space CJK after digit-dot fixture
		t.Fatal("non-space CJK rune after '1.' must not be treated as whitespace")
	}
}

func TestWithAllowLongAndNotifyAskTail(t *testing.T) {
	longZH := strings.Repeat("今天下午排查了服务缓存和路由配置的细节变化，", 16) + "非常感谢" // i18n-ignore: Chinese long message test fixture
	baseZH := LintMessage(longZH)
	if !hasSoftHint(baseZH, proto.VoiceLintSoftHintCodeZHMSGTOOLONG) {
		t.Fatalf("expected ZH_MSG_TOO_LONG without allow_long, got %+v", baseZH.SoftHints)
	}
	allowZH := LintMessage(longZH, WithAllowLong(true))
	if hasSoftHint(allowZH, proto.VoiceLintSoftHintCodeZHMSGTOOLONG) || hasSoftHint(allowZH, proto.VoiceLintSoftHintCodeZHMSGLONG) {
		t.Fatalf("WithAllowLong(true) must suppress ZH length soft hints, got %+v", allowZH.SoftHints)
	}
	if !hasSoftHint(allowZH, proto.VoiceLintSoftHintCodeZHMSGCLICHE) {
		t.Fatalf("WithAllowLong(true) must preserve non-length ZH soft hints, got %+v", allowZH.SoftHints)
	}

	longEN := strings.Repeat("status update detail across rollout clusters ", 30) + "hope this helps — done"
	baseEN := LintMessage(longEN)
	if !hasSoftHint(baseEN, proto.VoiceLintSoftHintCodeENMSGLONG) && !hasSoftHint(baseEN, proto.VoiceLintSoftHintCodeENMSGTOOLONG) {
		t.Fatalf("expected EN length hint without allow_long, got %+v", baseEN.SoftHints)
	}
	allowEN := LintMessage(longEN, WithAllowLong(true))
	if hasSoftHint(allowEN, proto.VoiceLintSoftHintCodeENMSGLONG) || hasSoftHint(allowEN, proto.VoiceLintSoftHintCodeENMSGTOOLONG) {
		t.Fatalf("WithAllowLong(true) must suppress EN length soft hints, got %+v", allowEN.SoftHints)
	}
	if !hasSoftHint(allowEN, proto.VoiceLintSoftHintCodeENMSGFILLER) || !hasSoftHint(allowEN, proto.VoiceLintSoftHintCodeENDASH) {
		t.Fatalf("WithAllowLong(true) must preserve EN filler and dash soft hints, got %+v", allowEN.SoftHints)
	}

	// Hard blocks remain active even with allow_long=true.
	src := "deviceModel 存的是设备型号，不是电话号码"                                          // i18n-ignore: Chinese polarity test fixture
	inverted := strings.Repeat("补充说明当前字段映射逻辑，", 12) + "deviceModel 存的是设备型号和电话号码" // i18n-ignore: Chinese polarity inversion fixture
	hbRep := LintMessage(inverted, WithSource(src), WithSourceOnlyFacts(), WithAllowLong(true))
	if !hasHardBlock(hbRep, proto.VoiceLintHardBlockCodePOLARITYFLIP) {
		t.Fatalf("WithAllowLong(true) must never suppress POLARITY_FLIP hard block, got %+v", hbRep.HardBlocks)
	}

	// WithMsgType("notify") triggers NOTIFY_ASK_TAIL.
	notifyRep := LintMessage("配置已经更新完了，你看下行吗？", WithMsgType("notify")) // i18n-ignore: Chinese notify ask-tail fixture
	if !hasSoftHint(notifyRep, proto.VoiceLintSoftHintCodeNOTIFYASKTAIL) {
		t.Fatalf("expected NOTIFY_ASK_TAIL for msg_type=notify, got %+v", notifyRep.SoftHints)
	}
	askRep := LintMessage("配置已经更新完了，你看下行吗？", WithMsgType("ask")) // i18n-ignore: Chinese ask fixture
	if hasSoftHint(askRep, proto.VoiceLintSoftHintCodeNOTIFYASKTAIL) {
		t.Fatalf("unexpected NOTIFY_ASK_TAIL for msg_type=ask, got %+v", askRep.SoftHints)
	}
}

func hasSoftHint(rep proto.VoiceLintReport, code proto.VoiceLintSoftHintCode) bool {
	for _, h := range rep.SoftHints {
		if h.Code == code {
			return true
		}
	}
	return false
}

func hasHardBlock(rep proto.VoiceLintReport, code proto.VoiceLintHardBlockCode) bool {
	for _, h := range rep.HardBlocks {
		if h.Code == code {
			return true
		}
	}
	return false
}
