import Foundation

// Client wire projection and resolver for `proto.DriverDescriptorWire`
// (`server/internal/proto/driver.go`, `server/internal/agentexec/builtin/descriptors.go`).
//
// Compatibility (docs/protocol/rolling-upgrade-compatibility.md):
// - Every wire field is optional and additive; older hubs omit `Launcher.driver`.
// - Unknown JSON keys are ignored and malformed optional fields never fail decoding.
// - Every closed vocabulary enum decodes unrecognized newer-peer values to `.unknown(String)`
//   rather than coercing them to a known case.
// - Resolution prefers an explicit wire descriptor first, then falls back to the built-in
//   descriptor table (with alias folding) and legacy static predicates/brand tables.

// MARK: - Closed wire vocabularies

nonisolated enum DriverFamily: Hashable, Sendable, Codable {
    case claude
    case codex
    case agy
    case traex
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "claude": self = .claude
        case "codex": self = .codex
        case "agy": self = .agy
        case "traex": self = .traex
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .claude: "claude"
        case .codex: "codex"
        case .agy: "agy"
        case .traex: "traex"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverProtocol: Hashable, Sendable, Codable {
    case cli
    case appServer
    case acp
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "cli": self = .cli
        case "app-server": self = .appServer
        case "acp": self = .acp
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .cli: "cli"
        case .appServer: "app-server"
        case .acp: "acp"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverPermissionMode: Hashable, Sendable, Codable {
    case `default`
    case acceptEdits
    case plan
    case auto
    case bypassPermissions
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "default": self = .default
        case "acceptEdits": self = .acceptEdits
        case "plan": self = .plan
        case "auto": self = .auto
        case "bypassPermissions": self = .bypassPermissions
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .default: "default"
        case .acceptEdits: "acceptEdits"
        case .plan: "plan"
        case .auto: "auto"
        case .bypassPermissions: "bypassPermissions"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverEffortLevel: Hashable, Sendable, Codable {
    case minimal
    case low
    case medium
    case high
    case xhigh
    case max
    case ultra
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "minimal": self = .minimal
        case "low": self = .low
        case "medium": self = .medium
        case "high": self = .high
        case "xhigh": self = .xhigh
        case "max": self = .max
        case "ultra": self = .ultra
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .minimal: "minimal"
        case .low: "low"
        case .medium: "medium"
        case .high: "high"
        case .xhigh: "xhigh"
        case .max: "max"
        case .ultra: "ultra"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverIconKind: Hashable, Sendable, Codable {
    case builtin
    case `extension`
    case url
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "builtin": self = .builtin
        case "extension": self = .extension
        case "url": self = .url
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .builtin: "builtin"
        case .extension: "extension"
        case .url: "url"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverTakeoverKind: Hashable, Sendable, Codable {
    case claude
    case codex
    case driver
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "claude": self = .claude
        case "codex": self = .codex
        case "driver": self = .driver
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .claude: "claude"
        case .codex: "codex"
        case .driver: "driver"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverAttestation: Hashable, Sendable, Codable {
    case none
    case pidLineage
    case verifiedCompanion
    case sandboxRelay
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "none": self = .none
        case "pid-lineage": self = .pidLineage
        case "verified-companion": self = .verifiedCompanion
        case "sandbox-relay": self = .sandboxRelay
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .none: "none"
        case .pidLineage: "pid-lineage"
        case .verifiedCompanion: "verified-companion"
        case .sandboxRelay: "sandbox-relay"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverPackageKind: Hashable, Sendable, Codable {
    case builtin
    case `extension`
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "builtin": self = .builtin
        case "extension": self = .extension
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .builtin: "builtin"
        case .extension: "extension"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverEffortVia: Hashable, Sendable, Codable {
    case cliFlag
    case env
    case acpConfig
    case modelSuffix
    case none
    case param
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "cli_flag": self = .cliFlag
        case "env": self = .env
        case "acp_config": self = .acpConfig
        case "model_suffix": self = .modelSuffix
        case "none": self = .none
        case "param": self = .param
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .cliFlag: "cli_flag"
        case .env: "env"
        case .acpConfig: "acp_config"
        case .modelSuffix: "model_suffix"
        case .none: "none"
        case .param: "param"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverWireProtocol: Hashable, Sendable, Codable {
    case anthropicMessages
    case openaiResponses
    case openaiChat
    case geminiNative
    case acpNative
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "anthropic_messages": self = .anthropicMessages
        case "openai_responses": self = .openaiResponses
        case "openai_chat": self = .openaiChat
        case "gemini_native": self = .geminiNative
        case "acp_native": self = .acpNative
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .anthropicMessages: "anthropic_messages"
        case .openaiResponses: "openai_responses"
        case .openaiChat: "openai_chat"
        case .geminiNative: "gemini_native"
        case .acpNative: "acp_native"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

nonisolated enum DriverTranscriptKind: Hashable, Sendable, Codable {
    case claudeJSONL
    case codexRollout
    case codexSQLite
    case agyJSON
    case runtimeItems
    case none
    case unknown(String)

    init(wireValue: String) {
        switch wireValue {
        case "claude-jsonl": self = .claudeJSONL
        case "codex-rollout": self = .codexRollout
        case "codex-sqlite": self = .codexSQLite
        case "agy-json": self = .agyJSON
        case "runtime-items": self = .runtimeItems
        case "none": self = .none
        default: self = .unknown(wireValue)
        }
    }

    var rawValue: String {
        switch self {
        case .claudeJSONL: "claude-jsonl"
        case .codexRollout: "codex-rollout"
        case .codexSQLite: "codex-sqlite"
        case .agyJSON: "agy-json"
        case .runtimeItems: "runtime-items"
        case .none: "none"
        case .unknown(let raw): raw
        }
    }

    var isKnown: Bool {
        if case .unknown = self { return false }
        return true
    }

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(wireValue: raw)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }
}

// MARK: - Wire structs (`proto.DriverDescriptorWire`)

nonisolated struct DriverIconWire: Codable, Hashable, Sendable {
    var kind: DriverIconKind? = nil
    var key: String? = nil
    var path: String? = nil

    enum CodingKeys: String, CodingKey { case kind, key, path }

    init(kind: DriverIconKind? = nil, key: String? = nil, path: String? = nil) {
        self.kind = kind
        self.key = key
        self.path = path
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = (try? c.decodeIfPresent(DriverIconKind.self, forKey: .kind)) ?? nil
        key = (try? c.decodeIfPresent(String.self, forKey: .key)) ?? nil
        path = (try? c.decodeIfPresent(String.self, forKey: .path)) ?? nil
    }
}

nonisolated struct DriverBrandWire: Codable, Hashable, Sendable {
    var accent: String? = nil
    var glyph: String? = nil

    enum CodingKeys: String, CodingKey { case accent, glyph }

    init(accent: String? = nil, glyph: String? = nil) {
        self.accent = accent
        self.glyph = glyph
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accent = (try? c.decodeIfPresent(String.self, forKey: .accent)) ?? nil
        glyph = (try? c.decodeIfPresent(String.self, forKey: .glyph)) ?? nil
    }
}

nonisolated struct DriverModeMappingWire: Codable, Hashable, Sendable {
    var permission: [DriverPermissionMode: String]? = nil
    var effort: [DriverEffortLevel: String]? = nil

    enum CodingKeys: String, CodingKey { case permission, effort }

    init(permission: [DriverPermissionMode: String]? = nil, effort: [DriverEffortLevel: String]? = nil) {
        self.permission = permission
        self.effort = effort
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let rawPermission = (try? c.decodeIfPresent([String: String].self, forKey: .permission)) ?? nil {
            var mapped: [DriverPermissionMode: String] = [:]
            mapped.reserveCapacity(rawPermission.count)
            for (k, v) in rawPermission {
                mapped[DriverPermissionMode(wireValue: k)] = v
            }
            permission = mapped
        }
        if let rawEffort = (try? c.decodeIfPresent([String: String].self, forKey: .effort)) ?? nil {
            var mapped: [DriverEffortLevel: String] = [:]
            mapped.reserveCapacity(rawEffort.count)
            for (k, v) in rawEffort {
                mapped[DriverEffortLevel(wireValue: k)] = v
            }
            effort = mapped
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        if let permission {
            var raw: [String: String] = [:]
            raw.reserveCapacity(permission.count)
            for (k, v) in permission {
                raw[k.rawValue] = v
            }
            try c.encode(raw, forKey: .permission)
        }
        if let effort {
            var raw: [String: String] = [:]
            raw.reserveCapacity(effort.count)
            for (k, v) in effort {
                raw[k.rawValue] = v
            }
            try c.encode(raw, forKey: .effort)
        }
    }
}

nonisolated struct DriverUsesWire: Codable, Hashable, Sendable {
    var interactiveSession: Bool = false
    var hostedAssistant: Bool = false
    var modelInvocation: Bool = false
    var modelDiscovery: Bool = false
    var healthProbe: Bool = false
    var terminalPane: Bool = false
    var resumeSession: Bool = false

    enum CodingKeys: String, CodingKey {
        case interactiveSession = "interactive_session"
        case hostedAssistant = "hosted_assistant"
        case modelInvocation = "model_invocation"
        case modelDiscovery = "model_discovery"
        case healthProbe = "health_probe"
        case terminalPane = "terminal_pane"
        case resumeSession = "resume_session"
    }

    init(
        interactiveSession: Bool = false,
        hostedAssistant: Bool = false,
        modelInvocation: Bool = false,
        modelDiscovery: Bool = false,
        healthProbe: Bool = false,
        terminalPane: Bool = false,
        resumeSession: Bool = false
    ) {
        self.interactiveSession = interactiveSession
        self.hostedAssistant = hostedAssistant
        self.modelInvocation = modelInvocation
        self.modelDiscovery = modelDiscovery
        self.healthProbe = healthProbe
        self.terminalPane = terminalPane
        self.resumeSession = resumeSession
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        interactiveSession = (try? c.decodeIfPresent(Bool.self, forKey: .interactiveSession)) ?? false
        hostedAssistant = (try? c.decodeIfPresent(Bool.self, forKey: .hostedAssistant)) ?? false
        modelInvocation = (try? c.decodeIfPresent(Bool.self, forKey: .modelInvocation)) ?? false
        modelDiscovery = (try? c.decodeIfPresent(Bool.self, forKey: .modelDiscovery)) ?? false
        healthProbe = (try? c.decodeIfPresent(Bool.self, forKey: .healthProbe)) ?? false
        terminalPane = (try? c.decodeIfPresent(Bool.self, forKey: .terminalPane)) ?? false
        resumeSession = (try? c.decodeIfPresent(Bool.self, forKey: .resumeSession)) ?? false
    }
}

nonisolated struct DriverDispatchWire: Codable, Hashable, Sendable {
    var nativeInbox: Bool = false
    var nativeReview: Bool = false
    var companion: Bool = false
    var headless: Bool = false
    var needsAssistantBackend: Bool = false
    var chatModes: Bool = false

    enum CodingKeys: String, CodingKey {
        case nativeInbox = "native_inbox"
        case nativeReview = "native_review"
        case companion
        case headless
        case needsAssistantBackend = "needs_assistant_backend"
        case chatModes = "chat_modes"
    }

    init(
        nativeInbox: Bool = false,
        nativeReview: Bool = false,
        companion: Bool = false,
        headless: Bool = false,
        needsAssistantBackend: Bool = false,
        chatModes: Bool = false
    ) {
        self.nativeInbox = nativeInbox
        self.nativeReview = nativeReview
        self.companion = companion
        self.headless = headless
        self.needsAssistantBackend = needsAssistantBackend
        self.chatModes = chatModes
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nativeInbox = (try? c.decodeIfPresent(Bool.self, forKey: .nativeInbox)) ?? false
        nativeReview = (try? c.decodeIfPresent(Bool.self, forKey: .nativeReview)) ?? false
        companion = (try? c.decodeIfPresent(Bool.self, forKey: .companion)) ?? false
        headless = (try? c.decodeIfPresent(Bool.self, forKey: .headless)) ?? false
        needsAssistantBackend = (try? c.decodeIfPresent(Bool.self, forKey: .needsAssistantBackend)) ?? false
        chatModes = (try? c.decodeIfPresent(Bool.self, forKey: .chatModes)) ?? false
    }
}

nonisolated struct DriverRuntimeWire: Codable, Hashable, Sendable {
    var wireProtocols: [DriverWireProtocol]? = nil
    var effortVia: DriverEffortVia? = nil
    var liveSwitch: [String]? = nil
    var resumeAcrossChannel: Bool = false
    var modelFamilies: [String]? = nil
    var managed: Bool = false

    enum CodingKeys: String, CodingKey {
        case wireProtocols = "wire_protocols"
        case effortVia = "effort_via"
        case liveSwitch = "live_switch"
        case resumeAcrossChannel = "resume_across_channel"
        case modelFamilies = "model_families"
        case managed
    }

    init(
        wireProtocols: [DriverWireProtocol]? = nil,
        effortVia: DriverEffortVia? = nil,
        liveSwitch: [String]? = nil,
        resumeAcrossChannel: Bool = false,
        modelFamilies: [String]? = nil,
        managed: Bool = false
    ) {
        self.wireProtocols = wireProtocols
        self.effortVia = effortVia
        self.liveSwitch = liveSwitch
        self.resumeAcrossChannel = resumeAcrossChannel
        self.modelFamilies = modelFamilies
        self.managed = managed
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        wireProtocols = (try? c.decodeIfPresent([DriverWireProtocol].self, forKey: .wireProtocols)) ?? nil
        effortVia = (try? c.decodeIfPresent(DriverEffortVia.self, forKey: .effortVia)) ?? nil
        liveSwitch = (try? c.decodeIfPresent([String].self, forKey: .liveSwitch)) ?? nil
        resumeAcrossChannel = (try? c.decodeIfPresent(Bool.self, forKey: .resumeAcrossChannel)) ?? false
        modelFamilies = (try? c.decodeIfPresent([String].self, forKey: .modelFamilies)) ?? nil
        managed = (try? c.decodeIfPresent(Bool.self, forKey: .managed)) ?? false
    }
}

nonisolated struct DriverBehaviorsWire: Codable, Hashable, Sendable {
    var firstMessageDirectStart: Bool = false
    var rewind: Bool = false
    var fork: Bool = false
    var runHere: Bool = false
    var terminalClaim: Bool = false
    var transcriptKinds: [DriverTranscriptKind]? = nil
    var history: Bool = false
    var checkpoint: Bool = false
    var assistant: Bool = false
    var modelRun: Bool = false
    var modelCatalog: Bool = false
    var usageReader: Bool = false
    var hookInstall: Bool = false

    enum CodingKeys: String, CodingKey {
        case firstMessageDirectStart = "first_message_direct_start"
        case rewind
        case fork
        case runHere = "run_here"
        case terminalClaim = "terminal_claim"
        case transcriptKinds = "transcript_kinds"
        case history
        case checkpoint
        case assistant
        case modelRun = "model_run"
        case modelCatalog = "model_catalog"
        case usageReader = "usage_reader"
        case hookInstall = "hook_install"
    }

    init(
        firstMessageDirectStart: Bool = false,
        rewind: Bool = false,
        fork: Bool = false,
        runHere: Bool = false,
        terminalClaim: Bool = false,
        transcriptKinds: [DriverTranscriptKind]? = nil,
        history: Bool = false,
        checkpoint: Bool = false,
        assistant: Bool = false,
        modelRun: Bool = false,
        modelCatalog: Bool = false,
        usageReader: Bool = false,
        hookInstall: Bool = false
    ) {
        self.firstMessageDirectStart = firstMessageDirectStart
        self.rewind = rewind
        self.fork = fork
        self.runHere = runHere
        self.terminalClaim = terminalClaim
        self.transcriptKinds = transcriptKinds
        self.history = history
        self.checkpoint = checkpoint
        self.assistant = assistant
        self.modelRun = modelRun
        self.modelCatalog = modelCatalog
        self.usageReader = usageReader
        self.hookInstall = hookInstall
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        firstMessageDirectStart = (try? c.decodeIfPresent(Bool.self, forKey: .firstMessageDirectStart)) ?? false
        rewind = (try? c.decodeIfPresent(Bool.self, forKey: .rewind)) ?? false
        fork = (try? c.decodeIfPresent(Bool.self, forKey: .fork)) ?? false
        runHere = (try? c.decodeIfPresent(Bool.self, forKey: .runHere)) ?? false
        terminalClaim = (try? c.decodeIfPresent(Bool.self, forKey: .terminalClaim)) ?? false
        transcriptKinds = (try? c.decodeIfPresent([DriverTranscriptKind].self, forKey: .transcriptKinds)) ?? nil
        history = (try? c.decodeIfPresent(Bool.self, forKey: .history)) ?? false
        checkpoint = (try? c.decodeIfPresent(Bool.self, forKey: .checkpoint)) ?? false
        assistant = (try? c.decodeIfPresent(Bool.self, forKey: .assistant)) ?? false
        modelRun = (try? c.decodeIfPresent(Bool.self, forKey: .modelRun)) ?? false
        modelCatalog = (try? c.decodeIfPresent(Bool.self, forKey: .modelCatalog)) ?? false
        usageReader = (try? c.decodeIfPresent(Bool.self, forKey: .usageReader)) ?? false
        hookInstall = (try? c.decodeIfPresent(Bool.self, forKey: .hookInstall)) ?? false
    }
}

nonisolated struct DriverTakeoverWire: Codable, Hashable, Sendable {
    var supported: Bool = false
    var kind: DriverTakeoverKind? = nil

    enum CodingKeys: String, CodingKey { case supported, kind }

    init(supported: Bool = false, kind: DriverTakeoverKind? = nil) {
        self.supported = supported
        self.kind = kind
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        supported = (try? c.decodeIfPresent(Bool.self, forKey: .supported)) ?? false
        kind = (try? c.decodeIfPresent(DriverTakeoverKind.self, forKey: .kind)) ?? nil
    }
}

nonisolated struct DriverOriginWire: Codable, Hashable, Sendable {
    var inboxPolicy: Bool = false
    var attestation: DriverAttestation? = nil

    enum CodingKeys: String, CodingKey {
        case inboxPolicy = "inbox_policy"
        case attestation
    }

    init(inboxPolicy: Bool = false, attestation: DriverAttestation? = nil) {
        self.inboxPolicy = inboxPolicy
        self.attestation = attestation
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        inboxPolicy = (try? c.decodeIfPresent(Bool.self, forKey: .inboxPolicy)) ?? false
        attestation = (try? c.decodeIfPresent(DriverAttestation.self, forKey: .attestation)) ?? nil
    }
}

nonisolated struct DriverPackageWire: Codable, Hashable, Sendable {
    var kind: DriverPackageKind? = nil
    var name: String? = nil
    var version: String? = nil
    var path: String? = nil

    enum CodingKeys: String, CodingKey { case kind, name, version, path }

    init(kind: DriverPackageKind? = nil, name: String? = nil, version: String? = nil, path: String? = nil) {
        self.kind = kind
        self.name = name
        self.version = version
        self.path = path
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = (try? c.decodeIfPresent(DriverPackageKind.self, forKey: .kind)) ?? nil
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? nil
        version = (try? c.decodeIfPresent(String.self, forKey: .version)) ?? nil
        path = (try? c.decodeIfPresent(String.self, forKey: .path)) ?? nil
    }
}

/// Wire projection of `proto.DriverDescriptorWire` carried on `Launcher.driver`.
nonisolated struct DriverDescriptorWire: Codable, Hashable, Sendable {
    var version: Int? = nil
    var family: DriverFamily? = nil
    var `protocol`: DriverProtocol? = nil
    var extID: String? = nil
    var runtimeID: String? = nil

    var displayName: String? = nil
    var aliases: [String]? = nil
    var icon: DriverIconWire? = nil
    var brand: DriverBrandWire? = nil
    var searchTerms: [String]? = nil

    var permissionModes: [DriverPermissionMode]? = nil
    var refusesStartPermissionModes: Bool? = nil
    var chatPermissionModes: [DriverPermissionMode]? = nil
    var inboxPermissionModes: [DriverPermissionMode]? = nil
    var effortLevels: [DriverEffortLevel]? = nil
    var defaultEffort: DriverEffortLevel? = nil
    var allowAutoEffort: Bool? = nil
    var modeMapping: DriverModeMappingWire? = nil

    var uses: DriverUsesWire? = nil
    var dispatch: DriverDispatchWire? = nil
    var runtime: DriverRuntimeWire? = nil
    var behaviors: DriverBehaviorsWire? = nil

    var takeover: DriverTakeoverWire? = nil
    var originAttestation: DriverOriginWire? = nil
    var guestIsolation: Bool? = nil
    var package: DriverPackageWire? = nil

    enum CodingKeys: String, CodingKey {
        case version, family, `protocol`, aliases, icon, brand, uses, dispatch, runtime, behaviors, takeover, package
        case extID = "ext_id"
        case runtimeID = "runtime_id"
        case displayName = "display_name"
        case searchTerms = "search_terms"
        case permissionModes = "permission_modes"
        case refusesStartPermissionModes = "refuses_start_permission_modes"
        case chatPermissionModes = "chat_permission_modes"
        case inboxPermissionModes = "inbox_permission_modes"
        case effortLevels = "effort_levels"
        case defaultEffort = "default_effort"
        case allowAutoEffort = "allow_auto_effort"
        case modeMapping = "mode_mapping"
        case originAttestation = "origin_attestation"
        case guestIsolation = "guest_isolation"
    }

    init(
        version: Int? = nil,
        family: DriverFamily? = nil,
        protocol: DriverProtocol? = nil,
        extID: String? = nil,
        runtimeID: String? = nil,
        displayName: String? = nil,
        aliases: [String]? = nil,
        icon: DriverIconWire? = nil,
        brand: DriverBrandWire? = nil,
        searchTerms: [String]? = nil,
        permissionModes: [DriverPermissionMode]? = nil,
        refusesStartPermissionModes: Bool? = nil,
        chatPermissionModes: [DriverPermissionMode]? = nil,
        inboxPermissionModes: [DriverPermissionMode]? = nil,
        effortLevels: [DriverEffortLevel]? = nil,
        defaultEffort: DriverEffortLevel? = nil,
        allowAutoEffort: Bool? = nil,
        modeMapping: DriverModeMappingWire? = nil,
        uses: DriverUsesWire? = nil,
        dispatch: DriverDispatchWire? = nil,
        runtime: DriverRuntimeWire? = nil,
        behaviors: DriverBehaviorsWire? = nil,
        takeover: DriverTakeoverWire? = nil,
        originAttestation: DriverOriginWire? = nil,
        guestIsolation: Bool? = nil,
        package: DriverPackageWire? = nil
    ) {
        self.version = version
        self.family = family
        self.protocol = `protocol`
        self.extID = extID
        self.runtimeID = runtimeID
        self.displayName = displayName
        self.aliases = aliases
        self.icon = icon
        self.brand = brand
        self.searchTerms = searchTerms
        self.permissionModes = permissionModes
        self.refusesStartPermissionModes = refusesStartPermissionModes
        self.chatPermissionModes = chatPermissionModes
        self.inboxPermissionModes = inboxPermissionModes
        self.effortLevels = effortLevels
        self.defaultEffort = defaultEffort
        self.allowAutoEffort = allowAutoEffort
        self.modeMapping = modeMapping
        self.uses = uses
        self.dispatch = dispatch
        self.runtime = runtime
        self.behaviors = behaviors
        self.takeover = takeover
        self.originAttestation = originAttestation
        self.guestIsolation = guestIsolation
        self.package = package
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = (try? c.decodeIfPresent(Int.self, forKey: .version)) ?? nil
        family = (try? c.decodeIfPresent(DriverFamily.self, forKey: .family)) ?? nil
        `protocol` = (try? c.decodeIfPresent(DriverProtocol.self, forKey: .protocol)) ?? nil
        extID = (try? c.decodeIfPresent(String.self, forKey: .extID)) ?? nil
        runtimeID = (try? c.decodeIfPresent(String.self, forKey: .runtimeID)) ?? nil

        displayName = (try? c.decodeIfPresent(String.self, forKey: .displayName)) ?? nil
        aliases = (try? c.decodeIfPresent([String].self, forKey: .aliases)) ?? nil
        icon = (try? c.decodeIfPresent(DriverIconWire.self, forKey: .icon)) ?? nil
        brand = (try? c.decodeIfPresent(DriverBrandWire.self, forKey: .brand)) ?? nil
        searchTerms = (try? c.decodeIfPresent([String].self, forKey: .searchTerms)) ?? nil

        permissionModes = (try? c.decodeIfPresent([DriverPermissionMode].self, forKey: .permissionModes)) ?? nil
        refusesStartPermissionModes = (try? c.decodeIfPresent(Bool.self, forKey: .refusesStartPermissionModes)) ?? nil
        chatPermissionModes = (try? c.decodeIfPresent([DriverPermissionMode].self, forKey: .chatPermissionModes)) ?? nil
        inboxPermissionModes = (try? c.decodeIfPresent([DriverPermissionMode].self, forKey: .inboxPermissionModes)) ?? nil
        effortLevels = (try? c.decodeIfPresent([DriverEffortLevel].self, forKey: .effortLevels)) ?? nil
        defaultEffort = (try? c.decodeIfPresent(DriverEffortLevel.self, forKey: .defaultEffort)) ?? nil
        allowAutoEffort = (try? c.decodeIfPresent(Bool.self, forKey: .allowAutoEffort)) ?? nil
        modeMapping = (try? c.decodeIfPresent(DriverModeMappingWire.self, forKey: .modeMapping)) ?? nil

        uses = (try? c.decodeIfPresent(DriverUsesWire.self, forKey: .uses)) ?? nil
        dispatch = (try? c.decodeIfPresent(DriverDispatchWire.self, forKey: .dispatch)) ?? nil
        runtime = (try? c.decodeIfPresent(DriverRuntimeWire.self, forKey: .runtime)) ?? nil
        behaviors = (try? c.decodeIfPresent(DriverBehaviorsWire.self, forKey: .behaviors)) ?? nil

        takeover = (try? c.decodeIfPresent(DriverTakeoverWire.self, forKey: .takeover)) ?? nil
        originAttestation = (try? c.decodeIfPresent(DriverOriginWire.self, forKey: .originAttestation)) ?? nil
        guestIsolation = (try? c.decodeIfPresent(Bool.self, forKey: .guestIsolation)) ?? nil
        package = (try? c.decodeIfPresent(DriverPackageWire.self, forKey: .package)) ?? nil
    }

    /// Trimmed non-empty `displayName`, if present.
    var effectiveDisplayName: String? {
        guard let trimmed = displayName?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    /// Known start permission modes in wire order, with unrecognized newer-peer tokens filtered out.
    var knownPermissionModes: [DriverPermissionMode]? {
        permissionModes.map { Self.uniqueKnown($0, isKnown: \.isKnown) }
    }

    /// Known effort levels in wire order, with unrecognized newer-peer tokens filtered out.
    var knownEffortLevels: [DriverEffortLevel]? {
        effortLevels.map { Self.uniqueKnown($0, isKnown: \.isKnown) }
    }

    /// Reports whether `candidate` matches this descriptor's canonical family or any declared alias
    /// after case and separator folding.
    func matchesIdentity(_ candidate: String?) -> Bool {
        let want = DriverDescriptorBuiltins.normalizeID(candidate)
        guard !want.isEmpty else { return false }
        if let family, !family.rawValue.isEmpty,
           DriverDescriptorBuiltins.normalizeID(family.rawValue) == want {
            return true
        }
        if let aliases, aliases.contains(where: { DriverDescriptorBuiltins.normalizeID($0) == want }) {
            return true
        }
        return false
    }

    private static func uniqueKnown<T: Hashable>(_ values: [T], isKnown: (T) -> Bool) -> [T] {
        var seen = Set<T>()
        return values.filter { isKnown($0) && seen.insert($0).inserted }
    }
}

// MARK: - Unified per-session takeover capability (w7-f5)

/// Unified per-session takeover affordance combining the driver's takeover mechanism (`DriverTakeoverKind`)
/// with the session's live takeover state (`running`, `canResume`, `reason`).
nonisolated struct TakeoverCapability: Equatable, Hashable, Sendable {
    var kind: DriverTakeoverKind
    var running: Bool
    var canResume: Bool
    var reason: String? = nil
    var appOwned: Bool = false

    /// Whether this Apple client build implements an executable takeover route for `kind`.
    var isExecutable: Bool {
        kind == .codex || kind == .claude
    }

    /// Whether "Continue in a new session" is offered alongside takeover.
    var supportsContinuation: Bool {
        kind == .codex
    }
}

// MARK: - Built-in descriptor table (aligned with `server/internal/agentexec/builtin/descriptors.go`)

nonisolated enum DriverDescriptorBuiltins {
    static let version = 1

    private static let allPermissionModes: [DriverPermissionMode] = [
        .default, .acceptEdits, .plan, .auto, .bypassPermissions,
    ]

    private static let agentInboxPermissionModes: [DriverPermissionMode] = [
        .default, .acceptEdits, .auto, .bypassPermissions,
    ]

    private static let claudeEffortLevels: [DriverEffortLevel] = [
        .low, .medium, .high, .xhigh, .max,
    ]

    private static let codexEffortLevels: [DriverEffortLevel] = [
        .minimal, .low, .medium, .high, .xhigh, .max, .ultra,
    ]

    static let claude = DriverDescriptorWire(
        version: version,
        family: .claude,
        protocol: .cli,
        displayName: "Claude Code",
        aliases: ["claude-code", "claudecode"],
        icon: DriverIconWire(kind: .builtin, key: "claude"),
        permissionModes: allPermissionModes,
        refusesStartPermissionModes: false,
        inboxPermissionModes: agentInboxPermissionModes,
        effortLevels: claudeEffortLevels,
        allowAutoEffort: true,
        uses: DriverUsesWire(
            interactiveSession: true,
            hostedAssistant: true,
            modelInvocation: true,
            modelDiscovery: true,
            healthProbe: true,
            terminalPane: true,
            resumeSession: true
        ),
        dispatch: DriverDispatchWire(
            nativeInbox: true,
            nativeReview: true,
            headless: true
        ),
        runtime: DriverRuntimeWire(
            wireProtocols: [.anthropicMessages],
            effortVia: .cliFlag,
            liveSwitch: ["model", "effort"],
            resumeAcrossChannel: true,
            modelFamilies: ["claude"],
            managed: true
        ),
        behaviors: DriverBehaviorsWire(
            runHere: true,
            transcriptKinds: [.claudeJSONL],
            history: true,
            assistant: true,
            modelRun: true,
            modelCatalog: true
        ),
        takeover: DriverTakeoverWire(supported: true, kind: .claude)
    )

    static let codex = DriverDescriptorWire(
        version: version,
        family: .codex,
        protocol: .appServer,
        displayName: "Codex",
        aliases: ["codex-cli", "codexcli"],
        icon: DriverIconWire(kind: .builtin, key: "codex"),
        permissionModes: allPermissionModes,
        refusesStartPermissionModes: false,
        inboxPermissionModes: agentInboxPermissionModes,
        effortLevels: codexEffortLevels,
        allowAutoEffort: true,
        uses: DriverUsesWire(
            interactiveSession: true,
            hostedAssistant: true,
            modelInvocation: true,
            modelDiscovery: true,
            healthProbe: true,
            terminalPane: true,
            resumeSession: true
        ),
        dispatch: DriverDispatchWire(
            nativeInbox: true,
            nativeReview: true,
            headless: true
        ),
        runtime: DriverRuntimeWire(
            wireProtocols: [.openaiResponses],
            effortVia: .cliFlag,
            liveSwitch: ["model", "effort"],
            resumeAcrossChannel: true,
            modelFamilies: ["gpt"],
            managed: true
        ),
        behaviors: DriverBehaviorsWire(
            firstMessageDirectStart: true,
            runHere: true,
            transcriptKinds: [.codexRollout, .codexSQLite],
            history: true,
            assistant: true,
            modelRun: true,
            modelCatalog: true
        ),
        takeover: DriverTakeoverWire(supported: true, kind: .codex)
    )

    static let agy = DriverDescriptorWire(
        version: version,
        family: .agy,
        protocol: .acp,
        displayName: "Antigravity",
        aliases: ["antigravity"],
        icon: DriverIconWire(kind: .builtin, key: "agy"),
        permissionModes: allPermissionModes,
        refusesStartPermissionModes: false,
        inboxPermissionModes: [.default, .acceptEdits, .bypassPermissions],
        effortLevels: claudeEffortLevels,
        allowAutoEffort: false,
        uses: DriverUsesWire(
            interactiveSession: true,
            hostedAssistant: true,
            modelInvocation: true,
            modelDiscovery: true,
            healthProbe: true,
            terminalPane: true,
            resumeSession: true
        ),
        dispatch: DriverDispatchWire(
            companion: true,
            headless: true,
            needsAssistantBackend: true
        ),
        runtime: DriverRuntimeWire(
            wireProtocols: [.geminiNative],
            effortVia: .acpConfig,
            liveSwitch: ["model"],
            resumeAcrossChannel: true,
            modelFamilies: ["gemini"],
            managed: true
        ),
        behaviors: DriverBehaviorsWire(
            transcriptKinds: [.agyJSON],
            history: true,
            assistant: true,
            modelRun: true,
            modelCatalog: true
        )
    )

    static let traex = DriverDescriptorWire(
        version: version,
        family: .traex,
        protocol: .cli,
        displayName: "TRAE CLI",
        aliases: ["traecli", "trae-cli", "trae_cli"],
        icon: DriverIconWire(kind: .builtin, key: "traex"),
        permissionModes: nil,
        refusesStartPermissionModes: true,
        chatPermissionModes: allPermissionModes,
        inboxPermissionModes: agentInboxPermissionModes,
        effortLevels: codexEffortLevels,
        allowAutoEffort: false,
        uses: DriverUsesWire(
            interactiveSession: true,
            hostedAssistant: true,
            modelInvocation: false,
            modelDiscovery: true,
            healthProbe: true,
            terminalPane: true,
            resumeSession: true
        ),
        dispatch: DriverDispatchWire(
            nativeInbox: true,
            chatModes: true
        ),
        behaviors: DriverBehaviorsWire(
            transcriptKinds: [.codexRollout],
            history: true,
            assistant: true,
            modelRun: false,
            modelCatalog: true
        )
    )

    static let all: [DriverDescriptorWire] = [claude, codex, agy, traex]

    /// Folds case and separators (`_`, `-`, `.`, whitespace), matching `agentexec.normalizeFamilyID`.
    static func normalizeID(_ raw: String?) -> String {
        guard let raw else { return "" }
        return raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .filter { !($0.isWhitespace || $0 == "_" || $0 == "-" || $0 == ".") }
    }

    /// Looks up a built-in descriptor by canonical family.
    static func descriptor(forFamily family: DriverFamily) -> DriverDescriptorWire? {
        switch family {
        case .claude: claude
        case .codex: codex
        case .agy: agy
        case .traex: traex
        case .unknown: nil
        }
    }

    /// Resolves a canonical family ID or alias to its canonical family using case/separator folding, without
    /// materializing a descriptor (keeps hot view predicates stack-light).
    static func family(matching raw: String?) -> DriverFamily? {
        switch normalizeID(raw) {
        case "claude", "claudecode": .claude
        case "codex", "codexcli": .codex
        case "agy", "antigravity": .agy
        case "traex", "traecli": .traex
        default: nil
        }
    }

    /// Resolves a canonical family ID or alias to its built-in descriptor using case/separator folding.
    static func descriptor(matching raw: String?) -> DriverDescriptorWire? {
        guard let family = family(matching: raw) else { return nil }
        return descriptor(forFamily: family)
    }

    /// Built-in display name for a family, keeping hot view paths from building a full `ResolvedDriver`.
    static func displayName(for family: DriverFamily) -> String? {
        switch family {
        case .claude: claude.effectiveDisplayName
        case .codex: codex.effectiveDisplayName
        case .agy: agy.effectiveDisplayName
        case .traex: traex.effectiveDisplayName
        case .unknown: nil
        }
    }

    /// Built-in brand asset for a family.
    static func brandAsset(for family: DriverFamily) -> String? {
        switch family {
        case .claude: Theme.Brand.claude
        case .codex: Theme.Brand.openAI
        case .agy: Theme.Brand.agy
        case .traex: Theme.Brand.trae
        case .unknown: nil
        }
    }

    /// Built-in takeover declaration for a family.
    static func takeoverWire(for family: DriverFamily) -> DriverTakeoverWire? {
        switch family {
        case .claude: claude.takeover
        case .codex: codex.takeover
        case .agy, .traex, .unknown: nil
        }
    }

    /// Built-in rewind behavior for a family.
    static func behaviorsRewind(for family: DriverFamily) -> Bool {
        switch family {
        case .claude: claude.behaviors?.rewind ?? false
        case .codex: codex.behaviors?.rewind ?? false
        case .agy: agy.behaviors?.rewind ?? false
        case .traex: traex.behaviors?.rewind ?? false
        case .unknown: false
        }
    }

    /// Maps a built-in icon key or folded product alias to its bundled `Theme.Brand` asset name.
    /// Returns `nil` for unknown keys so callers render a letter-tile fallback.
    static func brandAsset(forIconKey key: String?) -> String? {
        guard let key else { return nil }
        let product = key.split(separator: "·", maxSplits: 1).first.map(String.init) ?? key
        switch normalizeID(product) {
        case "claude", "claudecode": return Theme.Brand.claude
        case "codex", "codexcli", "openai": return Theme.Brand.openAI
        case "trae", "traecli", "traeagent", "traex": return Theme.Brand.trae
        case "opencode": return Theme.Brand.opencode
        case "pi", "piweb": return Theme.Brand.pi
        case "gemini", "geminicli": return Theme.Brand.gemini
        case "cursor", "cursoragent": return Theme.Brand.cursor
        case "grok", "grokbuild", "grokchat", "grokcli": return Theme.Brand.grok
        case "agy", "antigravity", "antigravitycli", "antigravitydesktop", "googleantigravity": return Theme.Brand.agy
        case "dsh", "deepseekharness": return Theme.Brand.dsh
        case "kimi", "kimicli": return Theme.Brand.kimi
        case "copilot", "copilotcli", "githubcopilot", "githubcopilotcli": return Theme.Brand.copilot
        default: return nil
        }
    }

    /// Resolves a `DriverIconWire` to a bundled `Theme.Brand` asset when it names a known built-in key.
    static func brandAsset(for icon: DriverIconWire?) -> String? {
        guard let icon else { return nil }
        switch icon.kind {
        case .builtin?, nil:
            return brandAsset(forIconKey: icon.key)
        case .extension?, .url?, .unknown?:
            return nil
        }
    }
}

// MARK: - ResolvedDriver & descriptor-first resolver

/// Effective driver facts resolved with descriptor priority and built-in/legacy fallback.
nonisolated struct ResolvedDriver: Equatable, Hashable, Sendable {
    var family: DriverFamily
    var wireDescriptor: DriverDescriptorWire?
    var effectiveDescriptor: DriverDescriptorWire?
    var displayName: String?
    var icon: DriverIconWire?
    var brand: DriverBrandWire?
    var brandAsset: String?
    var permissionModes: [DriverPermissionMode]?
    var refusesStartPermissionModes: Bool
    var effortLevels: [DriverEffortLevel]?
    var allowAutoEffort: Bool
    var uses: DriverUsesWire?
    var dispatch: DriverDispatchWire?
    var runtime: DriverRuntimeWire?
    var behaviors: DriverBehaviorsWire?
    var takeover: DriverTakeoverWire?

    var isClaude: Bool { family == .claude }
    var isCodex: Bool { family == .codex }
    var isAgy: Bool { family == .agy }
    var isTraex: Bool { family == .traex }
    var isKnownFamily: Bool { family.isKnown }

    /// CLI resume command verb for terminal sessions.
    var resumeCommand: String {
        switch family {
        case .codex: "codex resume"
        case .traex: "traex resume"
        case .claude, .agy, .unknown: "claude --resume"
        }
    }
}

/// Resolves only the driver family with descriptor priority (`descriptor` first) and built-in/static fallback.
/// View predicates use this instead of building a full `ResolvedDriver`.
nonisolated func resolveDriverFamily(
    descriptor: DriverDescriptorWire? = nil,
    agent: String? = nil,
    sourceKind: String? = nil,
    defaultToClaudeWhenEmpty: Bool = false
) -> DriverFamily {
    if let wireFamily = descriptor?.family, wireFamily.isKnown || !wireFamily.rawValue.isEmpty {
        return wireFamily
    }
    if sourceKind == "codex_app_server" || sourceKind == "codex_history" {
        return .codex
    }
    if let trimmed = agent?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
        return DriverDescriptorBuiltins.family(matching: trimmed) ?? .unknown(trimmed)
    }
    return defaultToClaudeWhenEmpty ? .claude : .unknown("")
}

/// Resolves a driver with descriptor priority (`descriptor` first) and built-in/static fallback.
///
/// - Older hubs without `descriptor` behave equivalently to the legacy static predicates.
/// - Newer hubs sending an unknown family (e.g. `"future-driver"`) stay `.unknown("future-driver")`
///   while preserving known presentation/capability fields (`displayName`, `icon`, `uses`, `takeover`, etc.).
nonisolated func resolveDriver(
    descriptor: DriverDescriptorWire? = nil,
    agent: String? = nil,
    sourceKind: String? = nil,
    defaultToClaudeWhenEmpty: Bool = false
) -> ResolvedDriver {
    let family = resolveDriverFamily(
        descriptor: descriptor,
        agent: agent,
        sourceKind: sourceKind,
        defaultToClaudeWhenEmpty: defaultToClaudeWhenEmpty
    )
    let builtin = DriverDescriptorBuiltins.descriptor(forFamily: family)
    let displayName = descriptor?.effectiveDisplayName ?? builtin?.effectiveDisplayName
    let icon = descriptor?.icon ?? builtin?.icon
    let brand = descriptor?.brand ?? builtin?.brand
    let brandAsset: String? = if let wireIcon = descriptor?.icon {
        DriverDescriptorBuiltins.brandAsset(for: wireIcon)
    } else if let builtinIcon = builtin?.icon {
        DriverDescriptorBuiltins.brandAsset(for: builtinIcon)
    } else {
        nil
    }

    let refusesStartPermissionModes = descriptor?.refusesStartPermissionModes
        ?? builtin?.refusesStartPermissionModes
        ?? false
    let permissionModes: [DriverPermissionMode]? = if refusesStartPermissionModes {
        []
    } else {
        descriptor?.knownPermissionModes ?? builtin?.knownPermissionModes
    }
    let effortLevels = descriptor?.knownEffortLevels ?? builtin?.knownEffortLevels
    let allowAutoEffort = descriptor?.allowAutoEffort ?? builtin?.allowAutoEffort ?? false

    return ResolvedDriver(
        family: family,
        wireDescriptor: descriptor,
        effectiveDescriptor: descriptor ?? builtin,
        displayName: displayName,
        icon: icon,
        brand: brand,
        brandAsset: brandAsset,
        permissionModes: permissionModes,
        refusesStartPermissionModes: refusesStartPermissionModes,
        effortLevels: effortLevels,
        allowAutoEffort: allowAutoEffort,
        uses: descriptor?.uses ?? builtin?.uses,
        dispatch: descriptor?.dispatch ?? builtin?.dispatch,
        runtime: descriptor?.runtime ?? builtin?.runtime,
        behaviors: descriptor?.behaviors ?? builtin?.behaviors,
        takeover: descriptor?.takeover ?? builtin?.takeover
    )
}
