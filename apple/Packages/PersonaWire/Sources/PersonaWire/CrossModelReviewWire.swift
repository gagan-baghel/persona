import CryptoKit
import Foundation

// MARK: - Feature & Tool Constants

/// Wire constants shared by Session Review (#1808), AutoReview (#2173), and Second Opinion (RFC #24087).
public nonisolated enum CrossModelReviewWire {
    public static let sessionReviewFeature = "session_review"
    public static let secondOpinionFeature = "module.second-opinion"
    public static let sessionReviewToolName = "persona_session_review"
}

// MARK: - #1808 Session Review DTOs

/// Request body for `POST /api/v1/sessions/{mid}/{sid}/review`.
/// Both `provider` ("launcher.<name>") and `launcher` ("<name>") are accepted by the hub; an empty body keeps default resolution.
public nonisolated struct SessionReviewRequest: Codable, Hashable, Sendable {
    public var provider: String?
    public var launcher: String?
    public var model: String?
    public var effort: String?

    public init(provider: String? = nil, launcher: String? = nil, model: String? = nil, effort: String? = nil) {
        self.provider = provider
        self.launcher = launcher
        self.model = model
        self.effort = effort
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(provider, forKey: .provider)
        try c.encodeIfPresent(launcher, forKey: .launcher)
        try c.encodeIfPresent(model, forKey: .model)
        try c.encodeIfPresent(effort, forKey: .effort)
    }

    enum CodingKeys: String, CodingKey {
        case provider, launcher, model, effort
    }
}

/// One read-only-capable reviewer launcher offered for a session's explicit review menu.
public nonisolated struct SessionReviewOption: Codable, Hashable, Identifiable, Sendable {
    public var launcher: String
    public var label: String
    public var agent: String?

    public var id: String { launcher }

    public init(launcher: String, label: String, agent: String? = nil) {
        self.launcher = launcher
        self.label = label
        self.agent = agent
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        launcher = try c.decodeIfPresent(String.self, forKey: .launcher) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? launcher
        agent = try c.decodeIfPresent(String.self, forKey: .agent)
    }
}

/// Response body for `POST /api/v1/sessions/{mid}/{sid}/review`.
public nonisolated struct SessionReviewStartResponse: Codable, Hashable, Sendable {
    public var running: Bool
    public var reviewerSessionID: String
    public var startedAt: String

    enum CodingKeys: String, CodingKey {
        case running
        case reviewerSessionID = "reviewer_session_id"
        case startedAt = "started_at"
    }

    public init(running: Bool, reviewerSessionID: String, startedAt: String) {
        self.running = running
        self.reviewerSessionID = reviewerSessionID
        self.startedAt = startedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        running = (try? c.decodeIfPresent(Bool.self, forKey: .running)) ?? false
        reviewerSessionID = (try? c.decodeIfPresent(String.self, forKey: .reviewerSessionID)) ?? ""
        startedAt = (try? c.decodeIfPresent(String.self, forKey: .startedAt)) ?? ""
    }
}

/// Response body for `GET /api/v1/sessions/{mid}/{sid}/review`.
public nonisolated struct SessionReviewStateResponse: Codable, Hashable, Sendable {
    public var running: Bool
    public var hasChanges: Bool
    public var startedAt: String?
    public var defaultLauncher: String?
    public var defaultModel: String?
    public var defaultEffort: String?
    public var reviewers: [SessionReviewOption]?

    enum CodingKeys: String, CodingKey {
        case running
        case hasChanges = "has_changes"
        case startedAt = "started_at"
        case defaultLauncher = "default_launcher"
        case defaultModel = "default_model"
        case defaultEffort = "default_effort"
        case reviewers
    }

    public init(running: Bool, hasChanges: Bool, startedAt: String? = nil, defaultLauncher: String? = nil,
                defaultModel: String? = nil, defaultEffort: String? = nil, reviewers: [SessionReviewOption]? = nil) {
        self.running = running
        self.hasChanges = hasChanges
        self.startedAt = startedAt
        self.defaultLauncher = defaultLauncher
        self.defaultModel = defaultModel
        self.defaultEffort = defaultEffort
        self.reviewers = reviewers
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        running = (try? c.decodeIfPresent(Bool.self, forKey: .running)) ?? false
        hasChanges = (try? c.decodeIfPresent(Bool.self, forKey: .hasChanges)) ?? false
        startedAt = try? c.decodeIfPresent(String.self, forKey: .startedAt)
        defaultLauncher = try? c.decodeIfPresent(String.self, forKey: .defaultLauncher)
        defaultModel = try? c.decodeIfPresent(String.self, forKey: .defaultModel)
        defaultEffort = try? c.decodeIfPresent(String.self, forKey: .defaultEffort)
        reviewers = try? c.decodeIfPresent([SessionReviewOption].self, forKey: .reviewers)
    }
}

// MARK: - #2173 AutoReview DTOs

/// Explicit final disposition of an automatic review run (closed 10-value contract with N+1 unknown preservation).
public nonisolated enum AutoReviewOutcome: Codable, Hashable, Sendable {
    case clean
    case blocking
    case reworkCapReached
    case timedOut
    case budgetExceeded
    case permissionBlocked
    case unavailable
    case skipped
    case failed
    case cancelled
    /// Any future hub outcome string, preserved losslessly without failing decoding.
    case unknown(String)

    public static let knownCases: [AutoReviewOutcome] = [
        .clean, .blocking, .reworkCapReached, .timedOut, .budgetExceeded,
        .permissionBlocked, .unavailable, .skipped, .failed, .cancelled,
    ]

    public init(rawValue: String) {
        switch rawValue {
        case "clean": self = .clean
        case "blocking": self = .blocking
        case "rework_cap_reached": self = .reworkCapReached
        case "timed_out": self = .timedOut
        case "budget_exceeded": self = .budgetExceeded
        case "permission_blocked": self = .permissionBlocked
        case "unavailable": self = .unavailable
        case "skipped": self = .skipped
        case "failed": self = .failed
        case "cancelled": self = .cancelled
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .clean: "clean"
        case .blocking: "blocking"
        case .reworkCapReached: "rework_cap_reached"
        case .timedOut: "timed_out"
        case .budgetExceeded: "budget_exceeded"
        case .permissionBlocked: "permission_blocked"
        case .unavailable: "unavailable"
        case .skipped: "skipped"
        case .failed: "failed"
        case .cancelled: "cancelled"
        case .unknown(let raw): raw
        }
    }

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(rawValue: raw)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

/// One independent automatic code review run attached to `TaskSupervision.auto_review`.
public nonisolated struct AutoReview: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var state: String
    public var count: Int?
    public var blocking: Int?
    public var findings: String?
    public var startedAt: Date?
    public var deadlineAt: Date?
    public var endedAt: Date?
    public var launcher: String?
    public var model: String?
    public var effort: String?
    public var outcome: AutoReviewOutcome?
    public var reworkRound: Int?
    public var turns: Int?
    public var toolCalls: Int?
    public var dedupJoined: Bool?
    public var error: String?

    public var isRunning: Bool { state == "running" }

    enum CodingKeys: String, CodingKey {
        case id, state, count, blocking, findings, launcher, model, effort, outcome, turns, error
        case startedAt = "started_at"
        case deadlineAt = "deadline_at"
        case endedAt = "ended_at"
        case reworkRound = "rework_round"
        case toolCalls = "tool_calls"
        case dedupJoined = "dedup_joined"
    }

    public init(id: String, state: String, count: Int? = nil, blocking: Int? = nil, findings: String? = nil,
                startedAt: Date? = nil, deadlineAt: Date? = nil, endedAt: Date? = nil, launcher: String? = nil,
                model: String? = nil, effort: String? = nil, outcome: AutoReviewOutcome? = nil, reworkRound: Int? = nil,
                turns: Int? = nil, toolCalls: Int? = nil, dedupJoined: Bool? = nil, error: String? = nil) {
        self.id = id
        self.state = state
        self.count = count
        self.blocking = blocking
        self.findings = findings
        self.startedAt = startedAt
        self.deadlineAt = deadlineAt
        self.endedAt = endedAt
        self.launcher = launcher
        self.model = model
        self.effort = effort
        self.outcome = outcome
        self.reworkRound = reworkRound
        self.turns = turns
        self.toolCalls = toolCalls
        self.dedupJoined = dedupJoined
        self.error = error
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? ""
        state = (try? c.decodeIfPresent(String.self, forKey: .state)) ?? ""
        count = try? c.decodeIfPresent(Int.self, forKey: .count)
        blocking = try? c.decodeIfPresent(Int.self, forKey: .blocking)
        findings = try? c.decodeIfPresent(String.self, forKey: .findings)
        startedAt = Self.decodeFlexibleDate(in: c, forKey: .startedAt)
        deadlineAt = Self.decodeFlexibleDate(in: c, forKey: .deadlineAt)
        endedAt = Self.decodeFlexibleDate(in: c, forKey: .endedAt)
        launcher = try? c.decodeIfPresent(String.self, forKey: .launcher)
        model = try? c.decodeIfPresent(String.self, forKey: .model)
        effort = try? c.decodeIfPresent(String.self, forKey: .effort)
        if let rawOutcome = try? c.decodeIfPresent(String.self, forKey: .outcome), !rawOutcome.isEmpty {
            outcome = AutoReviewOutcome(rawValue: rawOutcome)
        } else {
            outcome = nil
        }
        reworkRound = try? c.decodeIfPresent(Int.self, forKey: .reworkRound)
        turns = try? c.decodeIfPresent(Int.self, forKey: .turns)
        toolCalls = try? c.decodeIfPresent(Int.self, forKey: .toolCalls)
        dedupJoined = try? c.decodeIfPresent(Bool.self, forKey: .dedupJoined)
        error = try? c.decodeIfPresent(String.self, forKey: .error)
    }

    private static func decodeFlexibleDate(in c: KeyedDecodingContainer<CodingKeys>, forKey key: CodingKeys) -> Date? {
        if let raw = try? c.decodeIfPresent(String.self, forKey: key) {
            guard !raw.isEmpty else { return nil }
            return JSON.parseDate(raw)
        }
        return try? c.decodeIfPresent(Date.self, forKey: key)
    }
}

// MARK: - PR 3 Second Opinion DTOs

/// Review domain carried on `Interaction.review_kind` (code | plan | decision, with N+1 unknown tolerance).
public nonisolated enum ReviewKind: Codable, Hashable, Sendable {
    case code
    case plan
    case decision
    case unknown(String)

    public init(rawValue: String) {
        switch rawValue {
        case "code": self = .code
        case "plan": self = .plan
        case "decision": self = .decision
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .code: "code"
        case .plan: "plan"
        case .decision: "decision"
        case .unknown(let raw): raw
        }
    }

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(rawValue: raw)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

/// Strictly `plan` or `decision` (never `diff_summary`).
public nonisolated enum SecondOpinionKind: String, Codable, Hashable, Sendable, CaseIterable {
    case plan = "plan"
    case decision = "decision"
}

/// Strictly closed two-value outcome to prevent rubber-stamp approvals (`approve` and `pass` are intentionally absent).
public nonisolated enum SecondOpinionOutcome: String, Codable, Hashable, Sendable, CaseIterable {
    case blockingFound = "blocking_found"
    case noBlockingFound = "no_blocking_found"
}

/// Finding severity within a second opinion. Unknown future values degrade conservatively to `.note`.
public nonisolated enum SecondOpinionFindingSeverity: String, Codable, Hashable, Sendable, CaseIterable {
    case blocking = "blocking"
    case concern = "concern"
    case note = "note"

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = Self(rawValue: raw) ?? .note
    }
}

/// One actionable finding returned by an independent second-opinion reviewer.
public nonisolated struct SecondOpinionFinding: Codable, Hashable, Sendable {
    public var severity: SecondOpinionFindingSeverity
    public var title: String
    public var detail: String
    public var evidenceRef: String
    public var whatWouldChangeDecision: String

    enum CodingKeys: String, CodingKey {
        case severity, title, detail
        case evidenceRef = "evidence_ref"
        case whatWouldChangeDecision = "what_would_change_decision"
    }

    public init(severity: SecondOpinionFindingSeverity, title: String, detail: String,
                evidenceRef: String = "", whatWouldChangeDecision: String = "") {
        self.severity = severity
        self.title = title
        self.detail = detail
        self.evidenceRef = evidenceRef
        self.whatWouldChangeDecision = whatWouldChangeDecision
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        severity = (try? c.decodeIfPresent(SecondOpinionFindingSeverity.self, forKey: .severity)) ?? .note
        title = (try? c.decodeIfPresent(String.self, forKey: .title)) ?? ""
        detail = (try? c.decodeIfPresent(String.self, forKey: .detail)) ?? ""
        evidenceRef = (try? c.decodeIfPresent(String.self, forKey: .evidenceRef)) ?? ""
        whatWouldChangeDecision = (try? c.decodeIfPresent(String.self, forKey: .whatWouldChangeDecision)) ?? ""
    }
}

/// Receipt for one git-tracked worktree file sent to the reviewer.
public nonisolated struct SecondOpinionFileReceipt: Codable, Hashable, Identifiable, Sendable {
    public var path: String
    public var sha256: String
    public var bytesRead: Int
    public var truncated: Bool?

    public var id: String { path }

    enum CodingKeys: String, CodingKey {
        case path, sha256, truncated
        case bytesRead = "bytes_read"
    }

    public init(path: String, sha256: String, bytesRead: Int, truncated: Bool? = nil) {
        self.path = path
        self.sha256 = sha256
        self.bytesRead = bytesRead
        self.truncated = truncated
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = (try? c.decodeIfPresent(String.self, forKey: .path)) ?? ""
        sha256 = (try? c.decodeIfPresent(String.self, forKey: .sha256)) ?? ""
        bytesRead = (try? c.decodeIfPresent(Int.self, forKey: .bytesRead)) ?? 0
        truncated = try? c.decodeIfPresent(Bool.self, forKey: .truncated)
    }
}

/// Daily quota usage for one direction bucket.
public nonisolated struct SecondOpinionQuota: Codable, Hashable, Sendable {
    public var directionID: String
    public var used: Int
    public var limit: Int
    public var resetsAt: String?

    enum CodingKeys: String, CodingKey {
        case used, limit
        case directionID = "direction_id"
        case resetsAt = "resets_at"
    }

    public init(directionID: String = "", used: Int = 0, limit: Int = 0, resetsAt: String? = nil) {
        self.directionID = directionID
        self.used = used
        self.limit = limit
        self.resetsAt = resetsAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        directionID = (try? c.decodeIfPresent(String.self, forKey: .directionID)) ?? ""
        used = (try? c.decodeIfPresent(Int.self, forKey: .used)) ?? 0
        limit = (try? c.decodeIfPresent(Int.self, forKey: .limit)) ?? 0
        resetsAt = try? c.decodeIfPresent(String.self, forKey: .resetsAt)
    }
}

/// Editable task fields from an uncommitted plan draft sent to `POST /api/v1/modules/second-opinion/review`.
public nonisolated struct SecondOpinionDraftTask: Codable, Hashable, Sendable {
    public var title: String?
    public var prompt: String?
    public var machine: String?
    public var cwd: String?
    public var launcher: String?
    public var model: String?
    public var effort: String?
    public var permission: String?
    public var readonly: Bool?

    public init(title: String? = nil, prompt: String? = nil, machine: String? = nil, cwd: String? = nil,
                launcher: String? = nil, model: String? = nil, effort: String? = nil,
                permission: String? = nil, readonly: Bool? = nil) {
        self.title = title
        self.prompt = prompt
        self.machine = machine
        self.cwd = cwd
        self.launcher = launcher
        self.model = model
        self.effort = effort
        self.permission = permission
        self.readonly = readonly
    }
}

/// Request body for `POST /api/v1/modules/second-opinion/review`.
public nonisolated struct SecondOpinionRequest: Codable, Hashable, Sendable {
    public var kind: SecondOpinionKind
    public var planID: String?
    public var todoID: String?
    public var draftTasks: [SecondOpinionDraftTask]?
    public var focus: String?
    public var contextFiles: [String]?
    public var forceRefresh: Bool?
    public var lang: String?

    enum CodingKeys: String, CodingKey {
        case kind, focus, lang
        case planID = "plan_id"
        case todoID = "todo_id"
        case draftTasks = "draft_tasks"
        case contextFiles = "context_files"
        case forceRefresh = "force_refresh"
    }

    public init(kind: SecondOpinionKind, planID: String? = nil, todoID: String? = nil,
                draftTasks: [SecondOpinionDraftTask]? = nil, focus: String? = nil,
                contextFiles: [String]? = nil, forceRefresh: Bool? = nil, lang: String? = nil) {
        self.kind = kind
        self.planID = planID
        self.todoID = todoID
        self.draftTasks = draftTasks
        self.focus = focus
        self.contextFiles = contextFiles
        self.forceRefresh = forceRefresh
        self.lang = lang
    }
}

/// Structured advisory review returned by `POST /api/v1/modules/second-opinion/review`.
public nonisolated struct SecondOpinionResponse: Codable, Hashable, Identifiable, Sendable {
    public var opinionID: String
    public var kind: SecondOpinionKind
    public var planID: String?
    public var todoID: String?
    public var outcome: SecondOpinionOutcome
    public var summary: String
    public var findings: [SecondOpinionFinding]
    public var uncoveredScope: [String]
    public var contentHash: String
    public var reportMarkdown: String
    public var provider: String
    public var model: String
    public var cached: Bool
    public var advisoryOnly: Bool
    public var contextFiles: [SecondOpinionFileReceipt]?
    public var quota: SecondOpinionQuota

    public var id: String { opinionID }

    enum CodingKeys: String, CodingKey {
        case kind, outcome, summary, findings, provider, model, cached, quota
        case opinionID = "opinion_id"
        case planID = "plan_id"
        case todoID = "todo_id"
        case uncoveredScope = "uncovered_scope"
        case contentHash = "content_hash"
        case reportMarkdown = "report_markdown"
        case advisoryOnly = "advisory_only"
        case contextFiles = "context_files"
    }

    public init(opinionID: String, kind: SecondOpinionKind, planID: String? = nil, todoID: String? = nil,
                outcome: SecondOpinionOutcome, summary: String, findings: [SecondOpinionFinding] = [],
                uncoveredScope: [String] = [], contentHash: String, reportMarkdown: String = "",
                provider: String = "", model: String = "", cached: Bool = false, advisoryOnly: Bool = true,
                contextFiles: [SecondOpinionFileReceipt]? = nil, quota: SecondOpinionQuota = SecondOpinionQuota()) {
        self.opinionID = opinionID
        self.kind = kind
        self.planID = planID
        self.todoID = todoID
        self.outcome = outcome
        self.summary = summary
        self.findings = findings
        self.uncoveredScope = uncoveredScope
        self.contentHash = contentHash
        self.reportMarkdown = reportMarkdown
        self.provider = provider
        self.model = model
        self.cached = cached
        self.advisoryOnly = advisoryOnly
        self.contextFiles = contextFiles
        self.quota = quota
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        opinionID = try c.decode(String.self, forKey: .opinionID)
        kind = try c.decode(SecondOpinionKind.self, forKey: .kind)
        planID = try c.decodeIfPresent(String.self, forKey: .planID)
        todoID = try c.decodeIfPresent(String.self, forKey: .todoID)
        outcome = try c.decode(SecondOpinionOutcome.self, forKey: .outcome)
        summary = (try? c.decodeIfPresent(String.self, forKey: .summary)) ?? ""
        findings = (try? c.decodeIfPresent([SecondOpinionFinding].self, forKey: .findings)) ?? []
        uncoveredScope = (try? c.decodeIfPresent([String].self, forKey: .uncoveredScope)) ?? []
        contentHash = (try? c.decodeIfPresent(String.self, forKey: .contentHash)) ?? ""
        reportMarkdown = (try? c.decodeIfPresent(String.self, forKey: .reportMarkdown)) ?? ""
        provider = (try? c.decodeIfPresent(String.self, forKey: .provider)) ?? ""
        model = (try? c.decodeIfPresent(String.self, forKey: .model)) ?? ""
        cached = (try? c.decodeIfPresent(Bool.self, forKey: .cached)) ?? false
        advisoryOnly = (try? c.decodeIfPresent(Bool.self, forKey: .advisoryOnly)) ?? true
        contextFiles = try? c.decodeIfPresent([SecondOpinionFileReceipt].self, forKey: .contextFiles)
        quota = (try? c.decodeIfPresent(SecondOpinionQuota.self, forKey: .quota)) ?? SecondOpinionQuota()
    }
}

/// Response body for `GET /api/v1/modules/second-opinion/status`.
public nonisolated struct SecondOpinionStatus: Codable, Hashable, Sendable {
    public var configured: Bool
    public var provider: String?
    public var model: String?
    public var dailyLimit: Int
    public var providerRepoAllowlistCount: Int

    enum CodingKeys: String, CodingKey {
        case configured, provider, model
        case dailyLimit = "daily_limit"
        case providerRepoAllowlistCount = "provider_repo_allowlist_count"
    }

    public init(configured: Bool, provider: String? = nil, model: String? = nil,
                dailyLimit: Int = 0, providerRepoAllowlistCount: Int = 0) {
        self.configured = configured
        self.provider = provider
        self.model = model
        self.dailyLimit = dailyLimit
        self.providerRepoAllowlistCount = providerRepoAllowlistCount
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        configured = (try? c.decodeIfPresent(Bool.self, forKey: .configured)) ?? false
        provider = try? c.decodeIfPresent(String.self, forKey: .provider)
        model = try? c.decodeIfPresent(String.self, forKey: .model)
        dailyLimit = (try? c.decodeIfPresent(Int.self, forKey: .dailyLimit)) ?? 0
        providerRepoAllowlistCount = (try? c.decodeIfPresent(Int.self, forKey: .providerRepoAllowlistCount)) ?? 0
    }
}

/// Typed error code from `SecondOpinionPort` with N+1 unknown tolerance.
public nonisolated enum SecondOpinionErrorCode: Codable, Hashable, Sendable {
    case notConfigured
    case invalidRequest
    case targetNotFound
    case worktreeRequired
    case providerRepoNotAllowed
    case contextFileDenied
    case quotaExceeded
    case reviewerUnavailable
    case unknown(String)

    public init(rawValue: String) {
        switch rawValue {
        case "not_configured": self = .notConfigured
        case "invalid_request": self = .invalidRequest
        case "target_not_found": self = .targetNotFound
        case "worktree_required": self = .worktreeRequired
        case "provider_repo_not_allowed": self = .providerRepoNotAllowed
        case "context_file_denied": self = .contextFileDenied
        case "quota_exceeded": self = .quotaExceeded
        case "reviewer_unavailable": self = .reviewerUnavailable
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .notConfigured: "not_configured"
        case .invalidRequest: "invalid_request"
        case .targetNotFound: "target_not_found"
        case .worktreeRequired: "worktree_required"
        case .providerRepoNotAllowed: "provider_repo_not_allowed"
        case .contextFileDenied: "context_file_denied"
        case .quotaExceeded: "quota_exceeded"
        case .reviewerUnavailable: "reviewer_unavailable"
        case .unknown(let raw): raw
        }
    }

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(rawValue: raw)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

/// Structured HTTP error envelope returned by the second-opinion endpoints.
public nonisolated struct SecondOpinionErrorBody: Codable, Hashable, Sendable {
    public var code: SecondOpinionErrorCode
    public var error: String
    public var quota: SecondOpinionQuota?

    public init(code: SecondOpinionErrorCode, error: String, quota: SecondOpinionQuota? = nil) {
        self.code = code
        self.error = error
        self.quota = quota
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let rawCode = (try? c.decodeIfPresent(String.self, forKey: .code)) ?? ""
        code = SecondOpinionErrorCode(rawValue: rawCode)
        error = (try? c.decodeIfPresent(String.self, forKey: .error)) ?? ""
        quota = try? c.decodeIfPresent(SecondOpinionQuota.self, forKey: .quota)
    }
}

// MARK: - Deterministic Content Hash (byte-identical to authoritative Go hub hash.go)

/// Deterministic SHA-256 content hashing for task plans and owner decisions.
/// Serializes canonical JSON with fixed field order, keeping empty strings and empty arrays,
/// matching the authoritative Go hub (`server/internal/assistant/secondopinionadapt/hash.go`) byte-for-byte:
/// `<`, `>`, `&`, and `/` remain unescaped (`SetEscapeHTML(false)`), while Go's `encoding/json` still
/// unconditionally escapes `U+2028` and `U+2029` as `\u2028` / `\u2029` (`encoding/json/encode.go`).
public nonisolated enum SecondOpinionHash {
    public nonisolated struct DecisionOptionInput: Hashable, Sendable {
        public var label: String
        public var leadsTo: String

        public init(label: String, leadsTo: String = "") {
            self.label = label
            self.leadsTo = leadsTo
        }
    }

    public nonisolated struct DecisionInput: Hashable, Sendable {
        public var todoID: String
        public var askedAt: String?
        public var title: String
        public var question: String?
        public var headline: String?
        public var detail: String?
        public var recommend: String?
        public var whyOwner: String?
        public var costOfWaiting: String?
        public var options: [DecisionOptionInput]

        public init(todoID: String, askedAt: String? = nil, title: String, question: String? = nil,
                    headline: String? = nil, detail: String? = nil, recommend: String? = nil,
                    whyOwner: String? = nil, costOfWaiting: String? = nil, options: [DecisionOptionInput] = []) {
            self.todoID = todoID
            self.askedAt = askedAt
            self.title = title
            self.question = question
            self.headline = headline
            self.detail = detail
            self.recommend = recommend
            self.whyOwner = whyOwner
            self.costOfWaiting = costOfWaiting
            self.options = options
        }
    }

    /// Normalizes editable draft task fields to match server-side `PlanContentHash`.
    public static func planDraftTasks(_ tasks: [SecondOpinionDraftTask]) -> [SecondOpinionDraftTask] {
        tasks.map { task in
            let rawPerm = trim(task.permission)
            return SecondOpinionDraftTask(
                title: trim(task.title),
                prompt: trim(task.prompt),
                machine: trim(task.machine),
                cwd: trim(task.cwd),
                launcher: trim(task.launcher),
                model: trim(task.model),
                effort: trim(task.effort),
                permission: rawPerm == "default" ? "" : rawPerm,
                readonly: task.readonly ?? false
            )
        }
    }

    /// Canonical JSON bytes for a task plan, matching Go `canonicalPlanHashPayload` field order verbatim.
    public static func canonicalPlanJSON(planID: String, tasks: [SecondOpinionDraftTask]) -> String {
        let normalized = planDraftTasks(tasks)
        var out = "{\"kind\":\(jsonString(SecondOpinionKind.plan.rawValue)),\"plan_id\":\(jsonString(planID)),\"tasks\":["
        for (idx, t) in normalized.enumerated() {
            if idx > 0 { out.append(",") }
            out.append("{\"title\":\(jsonString(t.title ?? ""))")
            out.append(",\"prompt\":\(jsonString(t.prompt ?? ""))")
            out.append(",\"machine\":\(jsonString(t.machine ?? ""))")
            out.append(",\"cwd\":\(jsonString(t.cwd ?? ""))")
            out.append(",\"launcher\":\(jsonString(t.launcher ?? ""))")
            out.append(",\"model\":\(jsonString(t.model ?? ""))")
            out.append(",\"effort\":\(jsonString(t.effort ?? ""))")
            out.append(",\"permission\":\(jsonString(t.permission ?? ""))")
            out.append(",\"readonly\":\((t.readonly ?? false) ? "true" : "false")}")
        }
        out.append("]}")
        return out
    }

    /// Deterministic `sha256:<64hex>` content hash for a task plan.
    public static func planContentHash(planID: String, tasks: [SecondOpinionDraftTask]) -> String {
        sha256Prefixed(canonicalPlanJSON(planID: planID, tasks: tasks))
    }

    /// Normalizes an RFC3339 `asked_at` string to whole-second UTC RFC3339 (truncating fractional seconds toward zero).
    /// Go zero time (`year <= 1`) and empty strings normalize to `""`.
    public static func canonicalAskedAt(_ raw: String?) -> String {
        let s = trim(raw)
        guard !s.isEmpty else { return "" }
        if let epochSeconds = parseRFC3339WholeSeconds(s) {
            return formatCanonicalUTC(epochSeconds: epochSeconds)
        }
        if let date = JSON.parseDate(s) {
            let epochSeconds = Int64(floor(date.timeIntervalSince1970))
            return formatCanonicalUTC(epochSeconds: epochSeconds)
        }
        return s
    }

    /// Canonical JSON bytes for an owner decision, matching Go `canonicalDecisionHashPayload` field order verbatim.
    public static func canonicalDecisionJSON(_ input: DecisionInput) -> String {
        var out = "{\"kind\":\(jsonString(SecondOpinionKind.decision.rawValue))"
        out.append(",\"todo_id\":\(jsonString(input.todoID))")
        out.append(",\"asked_at\":\(jsonString(canonicalAskedAt(input.askedAt)))")
        out.append(",\"title\":\(jsonString(trim(input.title)))")
        out.append(",\"question\":\(jsonString(trim(input.question)))")
        out.append(",\"headline\":\(jsonString(trim(input.headline)))")
        out.append(",\"detail\":\(jsonString(trim(input.detail)))")
        out.append(",\"recommend\":\(jsonString(trim(input.recommend)))")
        out.append(",\"why_owner\":\(jsonString(trim(input.whyOwner)))")
        out.append(",\"cost_of_waiting\":\(jsonString(trim(input.costOfWaiting)))")
        out.append(",\"options\":[")
        for (idx, opt) in input.options.enumerated() {
            if idx > 0 { out.append(",") }
            out.append("{\"label\":\(jsonString(trim(opt.label))),\"leads_to\":\(jsonString(trim(opt.leadsTo)))}")
        }
        out.append("]}")
        return out
    }

    /// Deterministic `sha256:<64hex>` content hash for an owner decision.
    public static func decisionContentHash(_ input: DecisionInput) -> String {
        sha256Prefixed(canonicalDecisionJSON(input))
    }

    /// Lowercase 64-character hex SHA-256 digest of the UTF-8 encoding of `input`.
    public static func sha256Hex(_ input: String) -> String {
        let digest = SHA256.hash(data: Data(input.utf8))
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    /// Prefixed `sha256:<64hex>` digest of the UTF-8 encoding of `input`.
    public static func sha256Prefixed(_ input: String) -> String {
        "sha256:" + sha256Hex(input)
    }

    // MARK: Private canonical serialization & date helpers

    private static func trim(_ value: String?) -> String {
        (value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Encodes one JSON string value matching Go `json.Encoder` with `SetEscapeHTML(false)`
    /// (`server/internal/assistant/secondopinionadapt/hash.go`): `<`, `>`, `&`, `/` are emitted raw, while
    /// Go's `encoding/json/encode.go` still unconditionally escapes `U+2028` and `U+2029` as `\u2028`/`\u2029`.
    private static func jsonString(_ value: String) -> String {
        var out = "\""
        for scalar in value.unicodeScalars {
            switch scalar.value {
            case 0x22: out.append("\\\"")
            case 0x5C: out.append("\\\\")
            case 0x0A: out.append("\\n")
            case 0x0D: out.append("\\r")
            case 0x09: out.append("\\t")
            case 0x00..<0x20:
                out.append(String(format: "\\u%04x", scalar.value))
            case 0x2028:
                // Go's encoding/json/encode.go unconditionally escapes U+2028 even with SetEscapeHTML(false).
                out.append("\\u2028")
            case 0x2029:
                // Go's encoding/json/encode.go unconditionally escapes U+2029 even with SetEscapeHTML(false).
                out.append("\\u2029")
            default:
                out.unicodeScalars.append(scalar)
            }
        }
        out.append("\"")
        return out
    }

    /// Parses RFC 3339 (`YYYY-MM-DD[T|t| ]HH:MM:SS[.frac](Z|z|±HH:MM)`) in the proleptic Gregorian calendar,
    /// discarding any fractional seconds (truncating toward zero) and returning UTC seconds since Unix epoch.
    private static func parseRFC3339WholeSeconds(_ s: String) -> Int64? {
        let bytes = Array(s.utf8)
        let n = bytes.count
        guard n >= 20 else { return nil }
        func digits(_ at: Int, _ count: Int) -> Int? {
            guard at + count <= n else { return nil }
            var v = 0
            for i in at..<(at + count) {
                let d = bytes[i] &- 0x30
                guard d < 10 else { return nil }
                v = v * 10 + Int(d)
            }
            return v
        }
        let dash = UInt8(ascii: "-")
        let colon = UInt8(ascii: ":")
        let sep = bytes[10]
        guard sep == UInt8(ascii: "T") || sep == UInt8(ascii: "t") || sep == UInt8(ascii: " "),
              bytes[4] == dash, bytes[7] == dash, bytes[13] == colon, bytes[16] == colon,
              let year = digits(0, 4), let month = digits(5, 2), let day = digits(8, 2),
              let hour = digits(11, 2), let minute = digits(14, 2), let second = digits(17, 2)
        else { return nil }
        guard (1...12).contains(month), day >= 1, day <= daysInMonth(month, year: year),
              hour < 24, minute < 60, second < 60
        else { return nil }

        var i = 19
        if i < n, bytes[i] == UInt8(ascii: ".") {
            i += 1
            let start = i
            while i < n, bytes[i] &- 0x30 < 10 { i += 1 }
            guard i > start else { return nil }
        }
        guard i < n else { return nil }

        let offset: Int64
        switch bytes[i] {
        case UInt8(ascii: "Z"), UInt8(ascii: "z"):
            offset = 0
            i += 1
        case UInt8(ascii: "+"), dash:
            guard n - i == 6, bytes[i + 3] == colon,
                  let oh = digits(i + 1, 2), let om = digits(i + 4, 2),
                  oh < 24, om < 60 else { return nil }
            let sign: Int64 = bytes[i] == dash ? -1 : 1
            offset = sign * Int64(oh * 3600 + om * 60)
            i += 6
        default:
            return nil
        }
        guard i == n else { return nil }

        let days = daysFromCivil(year: Int64(year), month: Int64(month), day: Int64(day))
        return days * 86_400 + Int64(hour * 3600 + minute * 60 + second) - offset
    }

    private static func formatCanonicalUTC(epochSeconds: Int64) -> String {
        var dayCount = epochSeconds / 86_400
        var rem = epochSeconds % 86_400
        if rem < 0 {
            rem += 86_400
            dayCount -= 1
        }
        let (year, month, day) = civilFromDays(dayCount)
        if year <= 1 { return "" }
        let hour = Int(rem / 3600)
        let minute = Int((rem % 3600) / 60)
        let second = Int(rem % 60)
        return String(format: "%04lld-%02d-%02dT%02d:%02d:%02dZ", year, month, day, hour, minute, second)
    }

    private static func daysInMonth(_ month: Int, year: Int) -> Int {
        switch month {
        case 2: (year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)) ? 29 : 28
        case 4, 6, 9, 11: 30
        default: 31
        }
    }

    /// Howard Hinnant's proleptic Gregorian `days_from_civil`.
    private static func daysFromCivil(year: Int64, month: Int64, day: Int64) -> Int64 {
        let y = month <= 2 ? year - 1 : year
        let era = (y >= 0 ? y : y - 399) / 400
        let yoe = y - era * 400
        let doy = (153 * (month > 2 ? month - 3 : month + 9) + 2) / 5 + day - 1
        let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
        return era * 146_097 + doe - 719_468
    }

    /// Howard Hinnant's proleptic Gregorian `civil_from_days`.
    private static func civilFromDays(_ z: Int64) -> (year: Int64, month: Int, day: Int) {
        let shifted = z + 719_468
        let era = (shifted >= 0 ? shifted : shifted - 146_096) / 146_097
        let doe = shifted - era * 146_097
        let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146_096) / 365
        let y = yoe + era * 400
        let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
        let mp = (5 * doy + 2) / 153
        let d = doy - (153 * mp + 2) / 5 + 1
        let m = mp < 10 ? mp + 3 : mp - 9
        let year = y + (m <= 2 ? 1 : 0)
        return (year, Int(m), Int(d))
    }
}

// MARK: - Pure Presentation & State Models

/// Pure presentation & menu logic for `#1808` explicit session reviews and `SessionReviewCard`.
public nonisolated enum SessionReviewPresentation {
    /// Whether the "Review with…" heterogeneous reviewer picker should be offered.
    /// Shows when multiple reviewers exist OR when the sole available reviewer differs from `defaultLauncher`.
    public static func showReviewerPicker(state: SessionReviewStateResponse?) -> Bool {
        guard let state, !state.running, state.hasChanges else { return false }
        let reviewers = state.reviewers ?? []
        guard !reviewers.isEmpty else { return false }
        let defaultInReviewers = reviewers.contains { $0.launcher == state.defaultLauncher }
        if reviewers.count == 1 && defaultInReviewers { return false }
        return true
    }

    /// Formats `"launcher (model)"` when both differ, else whichever is non-empty.
    public static func reviewerLabel(launcher: String?, model: String?) -> String? {
        let l = (launcher ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let m = (model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !l.isEmpty && !m.isEmpty && m != l { return "\(l) (\(m))" }
        let single = !l.isEmpty ? l : m
        return single.isEmpty ? nil : single
    }

    /// Builds the review card kicker: prefers `summary?.trim()`, otherwise joins `review_kind`, count/blocking, and reviewer.
    public static func kicker(summary: String?, reviewKind: ReviewKind?, reviewCount: Int?, blockingCount: Int?,
                              reviewerLauncher: String?, reviewerModel: String?, kindLabel: String?,
                              findingsText: String?, blockingText: String?, fallback: String) -> String {
        let trimmedKind = (kindLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedSummary = (summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedSummary.isEmpty {
            if !trimmedKind.isEmpty && !trimmedSummary.hasPrefix(trimmedKind) {
                return "\(trimmedKind) · \(trimmedSummary)"
            }
            return trimmedSummary
        }
        var parts: [String] = []
        if !trimmedKind.isEmpty {
            parts.append(trimmedKind)
        }
        if reviewCount != nil, let findingsText, !findingsText.isEmpty {
            parts.append(findingsText)
        }
        if let blockingCount, blockingCount > 0, let blockingText, !blockingText.isEmpty {
            parts.append(blockingText)
        }
        if let reviewer = reviewerLabel(launcher: reviewerLauncher, model: reviewerModel) {
            parts.append(reviewer)
        }
        return parts.isEmpty ? fallback : parts.joined(separator: " · ")
    }

    /// First non-empty line of the question prompt, falling back to header and generic title.
    public static func titleLine(question: String, header: String?, fallback: String) -> String {
        let firstLine = question.split(whereSeparator: \.isNewline).first.map(String.init)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !firstLine.isEmpty { return firstLine }
        let trimmedHeader = (header ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmedHeader.isEmpty ? fallback : trimmedHeader
    }

    /// Plan and decision review cards are strictly advisory and never auto-approve.
    public static func isAdvisoryOnly(reviewKind: ReviewKind?) -> Bool {
        reviewKind == .plan || reviewKind == .decision
    }

    /// Mirrors Web `SessionReviewMenuItem`: source session is busy when starting, working, or waiting on a non-review answer.
    public static func isSourceBusy(starting: Bool, sessionStarting: Bool, sessionStatusIsStarting: Bool,
                                    isWorking: Bool, isNeedsYou: Bool, totalInteractionsCount: Int,
                                    pendingReviewInteractionsCount: Int, sessionPendingInteractions: Int) -> Bool {
        let otherPending = max(0, totalInteractionsCount - pendingReviewInteractionsCount)
        let unlistedOther = max(0, sessionPendingInteractions - totalInteractionsCount)
        return starting || sessionStarting || sessionStatusIsStarting || isWorking
            || otherPending > 0 || unlistedOther > 0
            || (isNeedsYou && pendingReviewInteractionsCount == 0)
    }

    /// Splits a 2-option session review question into `(sendIndex, dismissIndex)` (`action == "defer"` is dismiss).
    public static func optionSplit(actions: [String?]) -> (sendIndex: Int, dismissIndex: Int)? {
        guard actions.count == 2 else { return nil }
        let sendIndex = actions.firstIndex { $0 != "defer" } ?? 0
        let dismissIndex = actions.firstIndex { $0 == "defer" }
            ?? actions.indices.first { $0 != sendIndex }
        guard let dismissIndex, dismissIndex != sendIndex else { return nil }
        return (sendIndex, dismissIndex)
    }
}

/// Pure presentation model for `#2173` AutoReview runs in task details.
public nonisolated enum AutoReviewPresentation {
    public nonisolated enum SemanticLevel: String, Hashable, Sendable {
        case positive
        case caution
        case danger
        case neutral
    }

    public static func isRunning(_ review: AutoReview?, flag: Bool?) -> Bool {
        flag == true || review?.isRunning == true
    }

    /// Explicit `outcome` when reported by the hub, else inferred from legacy `state`.
    public static func effectiveOutcome(for review: AutoReview) -> AutoReviewOutcome? {
        if let outcome = review.outcome { return outcome }
        switch review.state {
        case "clean": return .clean
        case "blocking": return .blocking
        case "skipped": return .skipped
        case "failed": return .failed
        case "cancelled": return .cancelled
        default: return nil
        }
    }

    public static func semanticLevel(for outcome: AutoReviewOutcome) -> SemanticLevel {
        switch outcome {
        case .clean: .positive
        case .blocking, .reworkCapReached: .danger
        case .timedOut, .budgetExceeded, .permissionBlocked, .unavailable, .failed: .caution
        case .skipped, .cancelled, .unknown: .neutral
        }
    }

    public static func reviewerLabel(for review: AutoReview) -> String? {
        SessionReviewPresentation.reviewerLabel(launcher: review.launcher, model: review.model)
    }
}

/// Pure anti-rubber-stamp presentation logic for Second Opinion panels.
public nonisolated enum SecondOpinionPresentation {
    /// Deliberately excludes `.positive` / green: `no_blocking_found` MUST render neutral gray.
    public nonisolated enum OutcomeTone: String, Hashable, Sendable {
        case danger
        case neutral
    }

    public nonisolated enum SeverityTone: String, Hashable, Sendable {
        case danger
        case caution
        case neutral
    }

    public nonisolated enum ErrorKind: Hashable, Sendable {
        case notConfigured
        case quotaExceeded(used: Int, limit: Int)
        case targetNotFound
        case reviewerUnavailable
        case other(String)
    }

    public static func outcomeTone(for outcome: SecondOpinionOutcome) -> OutcomeTone {
        switch outcome {
        case .blockingFound: .danger
        case .noBlockingFound: .neutral
        }
    }

    public static func severityTone(for severity: SecondOpinionFindingSeverity) -> SeverityTone {
        switch severity {
        case .blocking: .danger
        case .concern: .caution
        case .note: .neutral
        }
    }

    /// True once an opinion exists and the live target hash diverges from `opinion.contentHash`.
    public static func isStale(opinion: SecondOpinionResponse?, currentHash: String) -> Bool {
        guard let opinion, !currentHash.isEmpty else { return false }
        return opinion.contentHash != currentHash
    }

    /// Uncovered scope and assumptions are expanded by default to deter rubber-stamp approvals.
    public static func initialUncoveredExpanded(outcome: SecondOpinionOutcome) -> Bool {
        switch outcome {
        case .blockingFound, .noBlockingFound: true
        }
    }

    public static func decodeErrorBody(from data: Data?) -> SecondOpinionErrorBody? {
        guard let data, !data.isEmpty else { return nil }
        return try? JSON.decoder.decode(SecondOpinionErrorBody.self, from: data)
    }

    public static func classifyError(body: SecondOpinionErrorBody?, fallbackMessage: String) -> ErrorKind {
        if let body {
            switch body.code {
            case .notConfigured:
                return .notConfigured
            case .quotaExceeded:
                return .quotaExceeded(used: body.quota?.used ?? 0, limit: body.quota?.limit ?? 10)
            case .targetNotFound:
                return .targetNotFound
            case .reviewerUnavailable:
                return .reviewerUnavailable
            case .invalidRequest, .worktreeRequired, .providerRepoNotAllowed, .contextFileDenied:
                let msg = body.error.trimmingCharacters(in: .whitespacesAndNewlines)
                return .other(msg.isEmpty ? fallbackMessage : msg)
            case .unknown:
                let fallback = fallbackMessage.trimmingCharacters(in: .whitespacesAndNewlines)
                if !fallback.isEmpty { return .other(fallback) }
                return .other(body.error.trimmingCharacters(in: .whitespacesAndNewlines))
            }
        }
        return .other(fallbackMessage)
    }
}
