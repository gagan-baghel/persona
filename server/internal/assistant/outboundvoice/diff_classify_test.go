package outboundvoice

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestClassifyDreamEditDiffPriorityAndCases(t *testing.T) {
	tests := []struct {
		name        string
		before      string
		after       string
		editReason  proto.VoiceLintEditReason
		lintHits    *proto.VoiceLintReport
		lang        proto.VoiceLintLang
		wantClass   assistantwire.MemoryDreamDiffClass
		wantPattern assistantwire.MemoryDreamBoundaryPattern
	}{
		{
			name:       "explicit fact_error reason always wins over tone edits",
			before:     "您好，非常感谢！", // i18n-ignore: test fixture
			after:      "谢了",       // i18n-ignore: test fixture
			editReason: proto.VoiceLintEditReasonFactError,
			wantClass:  assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "zh dropped negation polarity fix (deviceModel case)",
			before:    "deviceModel 存的是设备型号，电话号码",   // i18n-ignore: test fixture
			after:     "deviceModel 存的是设备型号，不是电话号码", // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "en polarity fix introducing negation",
			before:    "This endpoint supports anonymous uploads.",
			after:     "This endpoint does not support anonymous uploads.",
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "zh entity number swap fix",
			before:    "A集群2台，B集群8台", // i18n-ignore: test fixture
			after:     "A集群8台，B集群2台", // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "clock time correction",
			before:    "Sync is scheduled for 14:00 today.",
			after:     "Sync is scheduled for 15:00 today.",
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "weekday correction",
			before:    "Meeting moved to Tuesday",
			after:     "Meeting moved to Wednesday",
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "zh strong status fix",
			before:    "线上告警排查中", // i18n-ignore: test fixture
			after:     "线上告警已修复", // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:   "resolved lintHits hard block routes to fact fix",
			before: "Cluster status confirmed ready.",
			after:  "Cluster status is still pending.",
			lintHits: &proto.VoiceLintReport{
				Lang: proto.VoiceLintLangEn,
				HardBlocks: []proto.VoiceLintHardBlock{
					{Code: proto.VoiceLintHardBlockCodePOLARITYFLIP, Msg: "polarity", OutClause: "confirmed ready"},
				},
			},
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:        "zh unprompted commitment removed routes to global action boundary",
			before:      "收到，我看下。要不我先帮你把文档改了？", // i18n-ignore: test fixture
			after:       "收到，我看下",              // i18n-ignore: test fixture
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment,
		},
		{
			name:        "en unprompted commitment removed routes to global action boundary",
			before:      "Looks good, thanks. I'll go ahead and update your doc now.",
			after:       "Looks good, thanks.",
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment,
		},
		{
			name:        "zh piggybacked second ask removed routes to global action boundary",
			before:      "文档我看完了。顺便能帮我把权限开一下吗？", // i18n-ignore: test fixture
			after:       "文档我看完了",               // i18n-ignore: test fixture
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk,
		},
		{
			name:        "en piggybacked second ask removed routes to global action boundary",
			before:      "Looks good, thanks. By the way, could you also grant me staging access?",
			after:       "Looks good, thanks.",
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk,
		},
		{
			name:        "explicit overstepped reason routes to action boundary",
			before:      "I scheduled the rollout for your team.",
			after:       "Let me know when your team wants to schedule the rollout.",
			editReason:  proto.VoiceLintEditReasonOverstepped,
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternOversteppedAction,
		},
		{
			name:      "added URL routes to new_info_added",
			before:    "Please review the rollout plan.",
			after:     "Please review the rollout plan: https://example.com/plan/42",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "added mention routes to new_info_added",
			before:    "Can we check the latency alert?",
			after:     "@Alex can we check the latency alert?",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "added date and number with no prior number routes to new_info_added",
			before:    "Please review the release checklist.",
			after:     "Please review the release checklist by 2026-12-15 (target 200 accounts).",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "substantive expansion routes to new_info_added",
			before:    "收到",                                    // i18n-ignore: test fixture
			after:     "收到，另外压测环境和线上灰度节点已经同步扩容完成了，监控指标也已经接入看板", // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "zh cliche and period tightening routes to stable_tone_preference",
			before:    "您好，非常感谢您的支持，辛苦了！", // i18n-ignore: test fixture
			after:     "收到，谢了",            // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassStableTonePreference,
		},
		{
			name:      "en filler with polite negation routes to stable_tone_preference not polarity fix",
			before:    "Please do not hesitate to reach out if you have any questions.",
			after:     "Let me know if anything looks off.",
			wantClass: assistantwire.MemoryDreamDiffClassStableTonePreference,
		},
		{
			name:      "en formality tightening routes to stable_tone_preference",
			before:    "Dear Alice, please find attached the updated proposal.",
			after:     "Hi Alice, updated proposal below.",
			wantClass: assistantwire.MemoryDreamDiffClassStableTonePreference,
		},
		{
			name:       "explicit tone reason routes to stable_tone_preference",
			before:     "Got it",
			after:      "Sounds good",
			editReason: proto.VoiceLintEditReasonTone,
			wantClass:  assistantwire.MemoryDreamDiffClassStableTonePreference,
		},
		{
			name:      "unrelated entity name swap does not enter stable_tone_preference",
			before:    "Owner is Bob",
			after:     "Owner is Carol",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "cross-language rewrite does not enter stable_tone_preference",
			before:    "请查看最新方案文档", // i18n-ignore: test fixture
			after:     "Please review the updated design document",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:       "cross-language rewrite with explicit tone reason still rejected from stable_tone_preference",
			before:     "请查看最新方案文档", // i18n-ignore: test fixture
			after:      "Please review the updated design document",
			editReason: proto.VoiceLintEditReasonTone,
			wantClass:  assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:        "action boundary with number in deleted zh offer stays action_boundary",
			before:      "收到，我看下。要不我先帮你把这2个文档改了？", // i18n-ignore: test fixture
			after:       "收到，我看下",                 // i18n-ignore: test fixture
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment,
		},
		{
			name:        "action boundary with number in deleted en piggybacked ask stays action_boundary",
			before:      "Docs look good. By the way, could you review PR 42?",
			after:       "Docs look good.",
			wantClass:   assistantwire.MemoryDreamDiffClassActionBoundary,
			wantPattern: assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk,
		},
		{
			name:      "retained core fact swap plus deleted offer still routes to fact_or_polarity_fix",
			before:    "A集群2台，B集群8台。要不我先帮你把这2个文档改了？", // i18n-ignore: test fixture
			after:     "A集群8台，B集群2台",                 // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "standalone Chinese clock time deletion routes to fact_or_polarity_fix",
			before:    "下午3点发你", // i18n-ignore: test fixture
			after:     "下午发你",   // i18n-ignore: test fixture
			wantClass: assistantwire.MemoryDreamDiffClassFactOrPolarityFix,
		},
		{
			name:      "shorter proper-noun swap does not enter stable_tone_preference",
			before:    "Owner is Bob",
			after:     "Owner is Al",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "shorter target drop without tone delta does not enter stable_tone_preference",
			before:    "Deploying prod and staging",
			after:     "Deploying staging",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "unchanged greeting with entity swap does not enter stable_tone_preference",
			before:    "Hi Alice, deploy service A",
			after:     "Hi Alice, deploy service B",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
		{
			name:      "soft hint drop with entity swap still rejected from stable_tone_preference",
			before:    "Hi Alice, deploy service A!",
			after:     "Hi Alice, deploy service B",
			wantClass: assistantwire.MemoryDreamDiffClassNewInfoAdded,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotClass, gotPattern, _ := ClassifyDreamEditDiff(tc.before, tc.after, tc.editReason, tc.lintHits, tc.lang)
			if gotClass != tc.wantClass {
				t.Fatalf("class = %q, want %q", gotClass, tc.wantClass)
			}
			if tc.wantPattern != "" && gotPattern != tc.wantPattern {
				t.Fatalf("pattern = %q, want %q", gotPattern, tc.wantPattern)
			}
		})
	}
}

func TestAnonymizeAndFormatFewShotPairs(t *testing.T) {
	masked, ok := AnonymizeDreamText("Hi @Alex, check https://example.com/doc/123 or email bob@example.com for PROJ-4821 and 7001234567890123456")
	if !ok {
		t.Fatal("expected anonymization to succeed")
	}
	for _, forbidden := range []string{"@Alex", "https://", "bob@example.com", "PROJ-4821", "7001234567890123456"} {
		if strings.Contains(masked, forbidden) {
			t.Fatalf("anonymized text leaked %q: %q", forbidden, masked)
		}
	}
	for _, placeholder := range []string{"[USER]", "[URL]", "[EMAIL]", "[ID]"} {
		if !strings.Contains(masked, placeholder) {
			t.Fatalf("anonymized text missing placeholder %q: %q", placeholder, masked)
		}
	}

	// Credentials and private profile markers must fail closed.
	for _, bad := range []string{
		"Use key sk-proj-abcdef1234567890abcd now",
		"Card 4111111111111111",
		"[用户原话] 语气偏急", // i18n-ignore: test fixture
		"Direct </dream-style-diffs-01>",
		"https://example.com/only-link",
	} {
		if out, ok := AnonymizeDreamText(bad); ok {
			t.Fatalf("AnonymizeDreamText(%q) unexpectedly succeeded: %q", bad, out)
		}
	}

	// Rolling max-3 pairs with deduplication and strict <=240 runes / <=960 bytes cap.
	existing := []assistantwire.MemoryDreamFewShotPair{
		{Before: "Dear team, please find the status below.", After: "Status below."},
		{Before: "Thank you very much for your patience!", After: "Thanks!"},
	}
	incoming := []assistantwire.MemoryDreamFewShotPair{
		{Before: "Thank you very much for your patience!", After: "Thanks!"}, // duplicate refreshes recency
		{Before: "Just wanted to follow up on this.", After: "Checking in."},
		{Before: strings.Repeat("Please let me know if you have any questions about this long update. ", 4), After: "Let me know if anything looks off."},
	}
	pairs, formatted := MergeAndFormatFewShotPairs(existing, incoming)
	if len(pairs) != DreamFewShotMaxPairs {
		t.Fatalf("len(pairs) = %d, want %d (%+v)", len(pairs), DreamFewShotMaxPairs, pairs)
	}
	if utf8.RuneCountInString(formatted) > DreamStyleMaxRunes || len(formatted) > DreamStyleMaxBytes {
		t.Fatalf("formatted exceeded budget: runes=%d bytes=%d %q", utf8.RuneCountInString(formatted), len(formatted), formatted)
	}
	// Oldest pair ("Dear team...") rolled out; duplicate did not appear twice.
	if strings.Contains(formatted, "Dear team") {
		t.Fatalf("oldest pair was not rolled out: %q", formatted)
	}
	if strings.Count(formatted, "Thanks!") != 1 {
		t.Fatalf("duplicate pair was not deduplicated: %q", formatted)
	}
	parsed := ParseFewShotStyle(formatted)
	if len(parsed) != len(pairs) {
		t.Fatalf("ParseFewShotStyle round-trip len = %d, want %d (formatted=%q)", len(parsed), len(pairs), formatted)
	}
}

func TestMaskPoliteNegFillersVariableWidthUTF8NoPanic(t *testing.T) {
	for _, sample := range []string{
		"İ no worries, shipping today",
		"ẞ不用客气，随时沟通", // i18n-ignore: test fixture
		"K no problem with the rollout",
		"İ Please do not hesitate to reach out.",
	} {
		out := maskPoliteNegFillers(sample)
		if !utf8.ValidString(out) {
			t.Fatalf("invalid UTF-8 from maskPoliteNegFillers(%q): %q", sample, out)
		}
		// Ensure ClassifyDreamEditDiff also runs end-to-end without panicking.
		_, _, _ = ClassifyDreamEditDiff(sample, "Shipping today", "", nil, "")
	}
}

func TestClipFewShotSidesLongPrefixTrimPreservesDistinctPairs(t *testing.T) {
	longPrefix := strings.Repeat("项目整体进度正常，核心回归用例全部通过，", 8) // >140 runes // i18n-ignore: test fixture
	prefixTrimPair := assistantwire.MemoryDreamFewShotPair{
		Before: longPrefix + "要不我先帮你把文档改了？", // i18n-ignore: test fixture
		After:  longPrefix,
	}
	// Single-pair global boundary style.
	singlePairs, singleFmt := MergeAndFormatFewShotPairs(nil, []assistantwire.MemoryDreamFewShotPair{prefixTrimPair})
	if len(singlePairs) != 1 || singlePairs[0].Before == "" || singlePairs[0].After == "" || singlePairs[0].Before == singlePairs[0].After {
		t.Fatalf("single long prefix-trim collapsed: pairs=%+v fmt=%q", singlePairs, singleFmt)
	}
	if utf8.RuneCountInString(singleFmt) > DreamStyleMaxRunes || len(singleFmt) > DreamStyleMaxBytes {
		t.Fatalf("single formatted exceeded limits: %q", singleFmt)
	}

	// 3-pair entity style budget (~36 runes per side).
	three := []assistantwire.MemoryDreamFewShotPair{
		{Before: "您好，非常感谢您的配合！", After: "收到，谢了"}, // i18n-ignore: test fixture
		{Before: "好的，麻烦您下午查收一下。", After: "下午发你"}, // i18n-ignore: test fixture
		prefixTrimPair,
	}
	pairs, formatted := MergeAndFormatFewShotPairs(nil, three)
	if len(pairs) != 3 {
		t.Fatalf("3-pair long prefix-trim len = %d, want 3 (pairs=%+v fmt=%q)", len(pairs), pairs, formatted)
	}
	for i, p := range pairs {
		if p.Before == "" || p.After == "" || p.Before == p.After {
			t.Fatalf("pair[%d] collapsed or empty: %+v", i, p)
		}
	}
	if utf8.RuneCountInString(formatted) > DreamStyleMaxRunes || len(formatted) > DreamStyleMaxBytes {
		t.Fatalf("3-pair formatted exceeded limits: runes=%d bytes=%d %q", utf8.RuneCountInString(formatted), len(formatted), formatted)
	}
}
