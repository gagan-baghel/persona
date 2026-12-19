import Foundation
import Testing

@testable import PersonaWire

@Suite struct CrossModelReviewWireTests {
    // MARK: - Feature & Tool Constants

    @Test func wireConstantsMatchProtocol() {
        #expect(CrossModelReviewWire.sessionReviewFeature == "session_review")
        #expect(CrossModelReviewWire.secondOpinionFeature == "module.second-opinion")
        #expect(CrossModelReviewWire.sessionReviewToolName == "persona_session_review")
    }

    // MARK: - Golden Hash Byte Parity with Authoritative Go Hub (secondopinionadapt/hash.go)

    @Test func planGoldenHashMatchesGoByteForByte() {
        let task = SecondOpinionDraftTask(
            title: "  Deploy <v2> & verify /api/v1  ",
            prompt: "Run rollout\nwith checks",
            machine: "m1",
            cwd: "/repo/app",
            launcher: "claude",
            model: "opus",
            effort: "high",
            permission: "default",
            readonly: false
        )
        let json = SecondOpinionHash.canonicalPlanJSON(planID: "plan-1", tasks: [task])
        #expect(json == #"{"kind":"plan","plan_id":"plan-1","tasks":[{"title":"Deploy <v2> & verify /api/v1","prompt":"Run rollout\nwith checks","machine":"m1","cwd":"/repo/app","launcher":"claude","model":"opus","effort":"high","permission":"","readonly":false}]}"#)
        #expect(!json.contains("\\u003c") && !json.contains("\\u003e") && !json.contains("\\u0026") && !json.contains("\\/"))

        let hash = SecondOpinionHash.planContentHash(planID: "plan-1", tasks: [task])
        #expect(hash == "sha256:c9b6519563c9c6b91e33b5f17034809aa53f7e93568a686e9fdd83ead39d6fd0")

        // permission "default" normalizes identically to "" and nil.
        var emptyPerm = task
        emptyPerm.permission = ""
        var nilPerm = task
        nilPerm.permission = nil
        #expect(SecondOpinionHash.planContentHash(planID: "plan-1", tasks: [emptyPerm]) == hash)
        #expect(SecondOpinionHash.planContentHash(planID: "plan-1", tasks: [nilPerm]) == hash)

        // Changing effort or prompt must invalidate the hash immediately.
        var editedEffort = task
        editedEffort.effort = "medium"
        #expect(SecondOpinionHash.planContentHash(planID: "plan-1", tasks: [editedEffort]) != hash)
    }

    @Test func emptyPlanGoldenHashKeepsEmptyArray() {
        let json = SecondOpinionHash.canonicalPlanJSON(planID: "plan-empty", tasks: [])
        #expect(json == #"{"kind":"plan","plan_id":"plan-empty","tasks":[]}"#)
        let hash = SecondOpinionHash.planContentHash(planID: "plan-empty", tasks: [])
        #expect(hash == "sha256:cecbf492f6ed80be7be30bc5d683dfdb4c956c5871a65f86fd39ee7202ea2995")
    }

    @Test func decisionGoldenHashMatchesGoByteForByte() {
        let input = SecondOpinionHash.DecisionInput(
            todoID: "todo-1",
            askedAt: "2026-12-06T20:00:00.987654321+08:00",
            title: "  Switch <DB> & migrate /prod  ",
            question: "Approve swap?",
            headline: "DB driver swap",
            detail: "Moves pool to pgx/v5",
            recommend: "Approve <now>",
            whyOwner: "irreversible",
            costOfWaiting: "Blocks release",
            options: [
                .init(label: " Approve <now> ", leadsTo: "Swap & deploy /prod"),
                .init(label: "Hold", leadsTo: "Wait"),
            ]
        )
        let json = SecondOpinionHash.canonicalDecisionJSON(input)
        #expect(json == #"{"kind":"decision","todo_id":"todo-1","asked_at":"2026-12-06T12:00:00Z","title":"Switch <DB> & migrate /prod","question":"Approve swap?","headline":"DB driver swap","detail":"Moves pool to pgx/v5","recommend":"Approve <now>","why_owner":"irreversible","cost_of_waiting":"Blocks release","options":[{"label":"Approve <now>","leads_to":"Swap & deploy /prod"},{"label":"Hold","leads_to":"Wait"}]}"#)

        let hash = SecondOpinionHash.decisionContentHash(input)
        #expect(hash == "sha256:bc43e9e3196ee30ba99ac79c474e27584c04dae6d286b52ef59427b189acbb1f")

        // Equivalent UTC whole-second timestamp produces the exact same hash.
        var utcSame = input
        utcSame.askedAt = "2026-12-06T12:00:00Z"
        #expect(SecondOpinionHash.decisionContentHash(utcSame) == hash)

        // Changing headline or detail must change the hash.
        var editedDetail = input
        editedDetail.detail = "Moves pool to pgx/v5 with fallback"
        #expect(SecondOpinionHash.decisionContentHash(editedDetail) != hash)
    }

    @Test func decisionZeroTimeAndEmptyOptionsGoldenHash() {
        let zeroInput = SecondOpinionHash.DecisionInput(
            todoID: "todo-zero",
            askedAt: "0001-01-01T00:00:00Z",
            title: "Zero time",
            question: "Q?",
            options: []
        )
        let emptyInput = SecondOpinionHash.DecisionInput(
            todoID: "todo-zero",
            askedAt: "",
            title: "Zero time",
            question: "Q?",
            options: []
        )
        let expectedJSON = #"{"kind":"decision","todo_id":"todo-zero","asked_at":"","title":"Zero time","question":"Q?","headline":"","detail":"","recommend":"","why_owner":"","cost_of_waiting":"","options":[]}"#
        #expect(SecondOpinionHash.canonicalDecisionJSON(zeroInput) == expectedJSON)
        #expect(SecondOpinionHash.canonicalDecisionJSON(emptyInput) == expectedJSON)

        let expectedHash = "sha256:c479fad3d0cf3742626e37d47e48a2d5e5ae762896780aec18e99da85f59c5f8"
        #expect(SecondOpinionHash.decisionContentHash(zeroInput) == expectedHash)
        #expect(SecondOpinionHash.decisionContentHash(emptyInput) == expectedHash)

        // Also check zero time with fractional seconds or offset, and standard SHA-256 test vector.
        #expect(SecondOpinionHash.canonicalAskedAt("0001-01-01T00:00:00.500Z") == "")
        #expect(SecondOpinionHash.canonicalAskedAt("0001-01-01T00:00:00+08:00") == "")
        #expect(SecondOpinionHash.canonicalAskedAt("2026-12-06T01:30:00.999+08:00") == "2026-12-05T17:30:00Z")
        #expect(SecondOpinionHash.sha256Hex("abc") == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
    }

    @Test func lineAndParagraphSeparatorGoldenHashesMatchGoHubByteForByte() {
        // Go's encoding/json/encode.go unconditionally escapes U+2028/U+2029 even when SetEscapeHTML(false),
        // while keeping <, >, &, / unescaped. Verify exact digests produced by Go's hash.go.
        let planTask = SecondOpinionDraftTask(
            title: "Line\u{2028}Break & Para\u{2029}End <v2>",
            prompt: "First\u{2028}Second\u{2029}Third",
            machine: "m1",
            cwd: "/repo/app",
            launcher: "claude",
            model: "opus",
            effort: "high",
            permission: "default",
            readonly: false
        )
        let planJSON = SecondOpinionHash.canonicalPlanJSON(planID: "plan-sep", tasks: [planTask])
        #expect(planJSON == #"{"kind":"plan","plan_id":"plan-sep","tasks":[{"title":"Line\u2028Break & Para\u2029End <v2>","prompt":"First\u2028Second\u2029Third","machine":"m1","cwd":"/repo/app","launcher":"claude","model":"opus","effort":"high","permission":"","readonly":false}]}"#)
        #expect(SecondOpinionHash.planContentHash(planID: "plan-sep", tasks: [planTask])
            == "sha256:671d716181f5dfb05c2f7036717cf25ad2c7c338c6a64c86acf8102a43d7b79b")

        let decInput = SecondOpinionHash.DecisionInput(
            todoID: "todo-sep",
            askedAt: "2026-12-06T12:00:00.500Z",
            title: "Ship\u{2028}Now & Verify\u{2029}Later",
            question: "Proceed\u{2028}with\u{2029}cutover?",
            headline: "Head\u{2028}line",
            detail: "Para\u{2029}detail",
            options: [.init(label: "Opt\u{2028}A", leadsTo: "Outcome\u{2029}A")]
        )
        let decJSON = SecondOpinionHash.canonicalDecisionJSON(decInput)
        #expect(decJSON == #"{"kind":"decision","todo_id":"todo-sep","asked_at":"2026-12-06T12:00:00Z","title":"Ship\u2028Now & Verify\u2029Later","question":"Proceed\u2028with\u2029cutover?","headline":"Head\u2028line","detail":"Para\u2029detail","recommend":"","why_owner":"","cost_of_waiting":"","options":[{"label":"Opt\u2028A","leads_to":"Outcome\u2029A"}]}"#)
        #expect(SecondOpinionHash.decisionContentHash(decInput)
            == "sha256:36974d5c37470c83944e86fa15ae847ff8370e8b1be12ffbe7f9f4471ff445b5")
    }

    // MARK: - #1808 Session Review DTOs & Presentation

    @Test func sessionReviewDTOsRoundTrip() throws {
        let req = SessionReviewRequest(launcher: "codex", model: "gpt-5", effort: "high")
        let reqData = try JSON.encoder.encode(req)
        let reqVal = try JSON.decoder.decode(JSONValue.self, from: reqData)
        #expect(reqVal["launcher"]?.string == "codex")
        #expect(reqVal["provider"] == nil)

        let startRaw = #"{"running":true,"reviewer_session_id":"rev-1","started_at":"2026-12-06T12:00:00Z"}"#
        let start = try JSON.decoder.decode(SessionReviewStartResponse.self, from: Data(startRaw.utf8))
        #expect(start.running && start.reviewerSessionID == "rev-1" && start.startedAt == "2026-12-06T12:00:00Z")

        let stateRaw = #"""
        {"running":false,"has_changes":true,"started_at":"","default_launcher":"claude","default_model":"opus",
         "default_effort":"high","reviewers":[{"launcher":"claude","label":"Claude Code","agent":"claude"},
         {"launcher":"codex","label":"Codex"}]}
        """#
        let state = try JSON.decoder.decode(SessionReviewStateResponse.self, from: Data(stateRaw.utf8))
        #expect(!state.running && state.hasChanges)
        #expect(state.defaultLauncher == "claude" && state.defaultModel == "opus" && state.defaultEffort == "high")
        #expect(state.reviewers?.count == 2 && state.reviewers?[1].launcher == "codex")
    }

    @Test func showReviewerPickerHandlesSoleNonDefaultAndMultipleReviewers() {
        let claude = SessionReviewOption(launcher: "claude", label: "Claude")
        let codex = SessionReviewOption(launcher: "codex", label: "Codex")

        // Nil / running / no changes / empty reviewers -> hidden.
        #expect(SessionReviewPresentation.showReviewerPicker(state: nil) == false)
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: true, hasChanges: true, defaultLauncher: "claude", reviewers: [claude, codex])) == false)
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: false, defaultLauncher: "claude", reviewers: [claude, codex])) == false)
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: true, defaultLauncher: "claude", reviewers: [])) == false)

        // Sole reviewer matching defaultLauncher -> hidden (primary action already uses default).
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: true, defaultLauncher: "claude", reviewers: [claude])) == false)

        // Sole reviewer NOT matching defaultLauncher -> MUST show picker (Web PR 1 parity!).
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: true, defaultLauncher: "claude", reviewers: [codex])) == true)
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: true, defaultLauncher: nil, reviewers: [codex])) == true)

        // Multiple reviewers -> show picker.
        #expect(SessionReviewPresentation.showReviewerPicker(state: SessionReviewStateResponse(running: false, hasChanges: true, defaultLauncher: "claude", reviewers: [claude, codex])) == true)
    }

    @Test func sessionReviewBusyLogicMatchesWeb() {
        // Idle session with only a pending review card is NOT busy (user can start another review or answer).
        #expect(SessionReviewPresentation.isSourceBusy(
            starting: false, sessionStarting: false, sessionStatusIsStarting: false,
            isWorking: false, isNeedsYou: true, totalInteractionsCount: 1,
            pendingReviewInteractionsCount: 1, sessionPendingInteractions: 1
        ) == false)

        // Needs-you with a non-review pending card IS busy.
        #expect(SessionReviewPresentation.isSourceBusy(
            starting: false, sessionStarting: false, sessionStatusIsStarting: false,
            isWorking: false, isNeedsYou: true, totalInteractionsCount: 1,
            pendingReviewInteractionsCount: 0, sessionPendingInteractions: 1
        ) == true)

        // Working or starting IS busy.
        #expect(SessionReviewPresentation.isSourceBusy(
            starting: false, sessionStarting: false, sessionStatusIsStarting: false,
            isWorking: true, isNeedsYou: false, totalInteractionsCount: 0,
            pendingReviewInteractionsCount: 0, sessionPendingInteractions: 0
        ) == true)
        #expect(SessionReviewPresentation.isSourceBusy(
            starting: false, sessionStarting: true, sessionStatusIsStarting: false,
            isWorking: false, isNeedsYou: false, totalInteractionsCount: 0,
            pendingReviewInteractionsCount: 0, sessionPendingInteractions: 0
        ) == true)
    }

    @Test func sessionReviewKickerAndOptionSplit() {
        // Summary wins over composed parts, prefixed with kindLabel for plan/decision.
        #expect(SessionReviewPresentation.kicker(
            summary: "  2 findings · codex  ", reviewKind: .code, reviewCount: 2, blockingCount: 1,
            reviewerLauncher: "codex", reviewerModel: "gpt-5", kindLabel: nil,
            findingsText: "2 findings", blockingText: "1 blocking", fallback: "Review"
        ) == "2 findings · codex")

        #expect(SessionReviewPresentation.kicker(
            summary: "Looks risky", reviewKind: .plan, reviewCount: nil, blockingCount: nil,
            reviewerLauncher: nil, reviewerModel: nil, kindLabel: "Plan second opinion",
            findingsText: nil, blockingText: nil, fallback: "Review"
        ) == "Plan second opinion · Looks risky")

        // Missing summary falls back to composed kind + findings + blocking + launcher (model).
        #expect(SessionReviewPresentation.kicker(
            summary: "  ", reviewKind: .decision, reviewCount: 3, blockingCount: 1,
            reviewerLauncher: "codex", reviewerModel: "gpt-5", kindLabel: "Decision second opinion",
            findingsText: "3 findings", blockingText: "1 blocking", fallback: "Review"
        ) == "Decision second opinion · 3 findings · 1 blocking · codex (gpt-5)")

        // Identical launcher and model collapses to one token.
        #expect(SessionReviewPresentation.reviewerLabel(launcher: "codex", model: "codex") == "codex")
        #expect(SessionReviewPresentation.reviewerLabel(launcher: "codex", model: "gpt-5") == "codex (gpt-5)")

        // Advisory only strictly for plan & decision.
        #expect(!SessionReviewPresentation.isAdvisoryOnly(reviewKind: nil))
        #expect(!SessionReviewPresentation.isAdvisoryOnly(reviewKind: .code))
        #expect(SessionReviewPresentation.isAdvisoryOnly(reviewKind: .plan))
        #expect(SessionReviewPresentation.isAdvisoryOnly(reviewKind: .decision))

        // Option split identifies defer vs send action regardless of order.
        let split1 = SessionReviewPresentation.optionSplit(actions: [nil, "defer"])
        #expect(split1?.sendIndex == 0 && split1?.dismissIndex == 1)
        let split2 = SessionReviewPresentation.optionSplit(actions: ["defer", nil])
        #expect(split2?.sendIndex == 1 && split2?.dismissIndex == 0)
        #expect(SessionReviewPresentation.optionSplit(actions: [nil]) == nil)
    }

    // MARK: - #2173 AutoReview DTOs, N+1 Tolerance & 10 Outcomes Mapping

    @Test func autoReviewDecodesAllFieldsAndToleratesUnknownFutureOutcome() throws {
        let raw = #"""
        {"id":"rv_a1b2c3","state":"blocking","count":4,"blocking":2,"findings":"## Issues\n- Race condition",
         "started_at":"2026-12-06T12:00:00Z","deadline_at":"2026-12-06T12:15:00Z","ended_at":"2026-12-06T12:04:30Z",
         "launcher":"codex","model":"gpt-5","effort":"high","outcome":"rework_cap_reached",
         "rework_round":2,"turns":6,"tool_calls":14,"dedup_joined":true,"error":"rework cap reached"}
        """#
        let review = try JSON.decoder.decode(AutoReview.self, from: Data(raw.utf8))
        #expect(review.id == "rv_a1b2c3" && review.state == "blocking")
        #expect(review.count == 4 && review.blocking == 2)
        #expect(review.findings == "## Issues\n- Race condition")
        #expect(review.startedAt != nil && review.deadlineAt != nil && review.endedAt != nil)
        #expect(review.launcher == "codex" && review.model == "gpt-5" && review.effort == "high")
        #expect(review.outcome == .reworkCapReached)
        #expect(review.reworkRound == 2 && review.turns == 6 && review.toolCalls == 14)
        #expect(review.dedupJoined == true && review.error == "rework cap reached")

        // Round-trip through JSON.encoder -> JSON.decoder.
        let again = try JSON.decoder.decode(AutoReview.self, from: JSON.encoder.encode(review))
        #expect(again == review)

        // Unknown future outcome must decode without crashing and preserve its raw string.
        let futureRaw = #"{"id":"rv_next","state":"failed","outcome":"quantum_drift"}"#
        let future = try JSON.decoder.decode(AutoReview.self, from: Data(futureRaw.utf8))
        #expect(future.outcome == .unknown("quantum_drift"))
        #expect(future.outcome?.rawValue == "quantum_drift")
        #expect(AutoReviewPresentation.semanticLevel(for: .unknown("quantum_drift")) == .neutral)
    }

    @Test func autoReviewMapsAllTenClosedOutcomes() throws {
        let expected: [(String, AutoReviewOutcome, AutoReviewPresentation.SemanticLevel)] = [
            ("clean", .clean, .positive),
            ("blocking", .blocking, .danger),
            ("rework_cap_reached", .reworkCapReached, .danger),
            ("timed_out", .timedOut, .caution),
            ("budget_exceeded", .budgetExceeded, .caution),
            ("permission_blocked", .permissionBlocked, .caution),
            ("unavailable", .unavailable, .caution),
            ("skipped", .skipped, .neutral),
            ("failed", .failed, .caution),
            ("cancelled", .cancelled, .neutral),
        ]
        #expect(AutoReviewOutcome.knownCases.count == 10)
        for (raw, outcome, level) in expected {
            let decoded = try JSON.decoder.decode(AutoReviewOutcome.self, from: Data("\"\(raw)\"".utf8))
            #expect(decoded == outcome)
            #expect(decoded.rawValue == raw)
            #expect(AutoReviewPresentation.semanticLevel(for: decoded) == level)
        }

        // Legacy review without `outcome` falls back to `state`.
        let legacy = AutoReview(id: "rv_old", state: "clean")
        #expect(AutoReviewPresentation.effectiveOutcome(for: legacy) == .clean)
        #expect(AutoReviewPresentation.isRunning(AutoReview(id: "rv_r", state: "running"), flag: nil))
        #expect(AutoReviewPresentation.isRunning(nil, flag: true))
        #expect(!AutoReviewPresentation.isRunning(legacy, flag: false))
    }

    // MARK: - PR 3 Second Opinion DTOs, Anti-Rubber-Stamp & Error Mapping

    @Test func secondOpinionAntiRubberStampAndStrictOutcomeEnum() throws {
        // Closed two-value outcome: approve / pass MUST fail decoding.
        #expect(SecondOpinionOutcome.allCases == [.blockingFound, .noBlockingFound])
        #expect((try? JSON.decoder.decode(SecondOpinionOutcome.self, from: Data("\"approve\"".utf8))) == nil)
        #expect((try? JSON.decoder.decode(SecondOpinionOutcome.self, from: Data("\"pass\"".utf8))) == nil)

        // Outcome tone for no_blocking_found is strictly neutral (never positive/green).
        #expect(SecondOpinionPresentation.outcomeTone(for: .blockingFound) == .danger)
        #expect(SecondOpinionPresentation.outcomeTone(for: .noBlockingFound) == .neutral)

        // Uncovered scope starts expanded for both outcomes.
        #expect(SecondOpinionPresentation.initialUncoveredExpanded(outcome: .noBlockingFound))
        #expect(SecondOpinionPresentation.initialUncoveredExpanded(outcome: .blockingFound))

        // Unknown severity degrades safely to `.note`; ReviewKind preserves unknown raw value.
        let sev = try JSON.decoder.decode(SecondOpinionFindingSeverity.self, from: Data("\"critical_future\"".utf8))
        #expect(sev == .note)
        let kind = try JSON.decoder.decode(ReviewKind.self, from: Data("\"architecture\"".utf8))
        #expect(kind == .unknown("architecture") && kind.rawValue == "architecture")
    }

    @Test func secondOpinionResponseStaleAndErrorClassification() throws {
        let raw = #"""
        {"opinion_id":"op-1","kind":"plan","plan_id":"plan-1","outcome":"no_blocking_found",
         "summary":"No blocking gaps found, but rollback is unverified.",
         "findings":[{"severity":"concern","title":"Missing canary","detail":"All hosts update together",
                      "evidence_ref":"Task 1","what_would_change_decision":"Add a 10% canary step"}],
         "uncovered_scope":["Runtime migrations not executed"],
         "content_hash":"sha256:aaaa","report_markdown":"### Report","provider":"launcher.reviewer",
         "model":"review-model","cached":true,"advisory_only":true,
         "context_files":[{"path":"README.md","sha256":"bbbbbbbbbbbbbbbb","bytes_read":128,"truncated":false}],
         "quota":{"direction_id":"dir-1","used":2,"limit":10,"resets_at":"2026-12-07T00:00:00Z"}}
        """#
        let res = try JSON.decoder.decode(SecondOpinionResponse.self, from: Data(raw.utf8))
        #expect(res.opinionID == "op-1" && res.kind == .plan && res.outcome == .noBlockingFound)
        #expect(res.findings.count == 1 && res.findings[0].evidenceRef == "Task 1")
        #expect(res.findings[0].whatWouldChangeDecision == "Add a 10% canary step")
        #expect(res.uncoveredScope == ["Runtime migrations not executed"])
        #expect(res.cached && res.advisoryOnly && res.quota.used == 2 && res.quota.limit == 10)
        #expect(res.contextFiles?.first?.bytesRead == 128)

        // Stale detection triggers immediately when hash diverges.
        #expect(!SecondOpinionPresentation.isStale(opinion: res, currentHash: "sha256:aaaa"))
        #expect(SecondOpinionPresentation.isStale(opinion: res, currentHash: "sha256:bbbb"))
        #expect(!SecondOpinionPresentation.isStale(opinion: res, currentHash: ""))
        #expect(!SecondOpinionPresentation.isStale(opinion: nil, currentHash: "sha256:aaaa"))

        // Error body decoding & classification.
        let quotaErrData = Data(#"{"code":"quota_exceeded","error":"limit reached","quota":{"direction_id":"dir-1","used":10,"limit":10}}"#.utf8)
        let quotaBody = SecondOpinionPresentation.decodeErrorBody(from: quotaErrData)
        #expect(SecondOpinionPresentation.classifyError(body: quotaBody, fallbackMessage: "err") == .quotaExceeded(used: 10, limit: 10))

        let notCfgBody = SecondOpinionErrorBody(code: .notConfigured, error: "not configured")
        #expect(SecondOpinionPresentation.classifyError(body: notCfgBody, fallbackMessage: "err") == .notConfigured)

        let notFoundBody = SecondOpinionErrorBody(code: .targetNotFound, error: "missing")
        #expect(SecondOpinionPresentation.classifyError(body: notFoundBody, fallbackMessage: "err") == .targetNotFound)

        let unavailBody = SecondOpinionErrorBody(code: .reviewerUnavailable, error: "502")
        #expect(SecondOpinionPresentation.classifyError(body: unavailBody, fallbackMessage: "err") == .reviewerUnavailable)

        // Unknown / generic hub codes preserve localized APIError fallbackMessage (including requestID) over raw body.error.
        let genericBody = SecondOpinionErrorBody(code: .unknown("internal"), error: "raw internal trace")
        #expect(SecondOpinionPresentation.classifyError(body: genericBody, fallbackMessage: "Service error (request req-42)") == .other("Service error (request req-42)"))
        #expect(SecondOpinionPresentation.classifyError(body: genericBody, fallbackMessage: "   ") == .other("raw internal trace"))

        let statusRaw = #"{"configured":true,"provider":"openai","model":"o3","daily_limit":10,"provider_repo_allowlist_count":2}"#
        let status = try JSON.decoder.decode(SecondOpinionStatus.self, from: Data(statusRaw.utf8))
        #expect(status.configured && status.dailyLimit == 10 && status.providerRepoAllowlistCount == 2)
    }
}
