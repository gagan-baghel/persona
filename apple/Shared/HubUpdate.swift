import Foundation
import PersonaWire

nonisolated enum HubUpdateSource: String, Codable, Equatable, Hashable, CaseIterable, Sendable {
    case release = "release"
    case beta = "beta"
    case webDev = "web-dev"
}

/// The hub's version and its updating itself (docs/operations/hub-update.md, GET /api/v1/hub/update and the `hub_update` event).
nonisolated struct HubUpdateStatus: Codable, Equatable, Sendable {
    var version: String
    var build: Int64
    var channel: String // release | beta | docker | dev
    var canUpdate: Bool
    var whyNot: String?
    var latest: Latest?
    var state: String
    var progress: String?
    var busy: [Busy]
    var error: String?
    var auto: Bool
    var autoNotice: Bool
    var hideUpdateNotice: Bool?
    var lastCheck: Date?
    var confirmed: Bool
    var image: Image? // a Docker hub's image
    var source: String?
    var supportsPreview: Bool?
    var canCancel: Bool
    var cancelling: Bool
    var development: Development?
    var developmentProgress: DevelopmentProgress?
    var upgrade: Upgrade?
    var confirmClientCompat: String?

    var updateSource: HubUpdateSource { source.flatMap(HubUpdateSource.init(rawValue:)) ?? .release }
    var betaUpdates: Bool { updateSource == .beta }
    var isWebDevSource: Bool { updateSource == .webDev }

    /// Web development builds report `release` as their channel on the wire.
    var runningChannel: String { version.hasPrefix("web-dev-") ? "web-dev" : channel }

    /// The image a Docker hub runs: a pinned tag (a version) has to be changed in .env to get a newer one.
    nonisolated struct Image: Codable, Equatable, Sendable {
        var name: String
        var tag: String
        var pinned: Bool
    }

    nonisolated struct Latest: Codable, Equatable, Sendable {
        var version: String
        var build: Int64
        var released: Date?
        var notes: String?
        var newer: Bool
        var bad: Bool // went back before: not installed automatically
        /// Why auto-update does not install this newer one by itself: its code may not contain the hub's commit (a release
        /// published from older code than the hub was deployed from). The user can still install it.
        var held: String?
        var commit: String?
        var updatedAt: Date?
        var branch: String?
        var backupID: String?

        enum CodingKeys: String, CodingKey {
            case version, build, released, notes, newer, bad, held, commit, updatedAt = "updated_at", branch, backupID = "backup_id"
        }
    }

    nonisolated struct Development: Codable, Equatable, Sendable {
        var configured: Bool
        var why: String?
        var branch: String
        var currentCommit: String?
        var currentUpdatedAt: Date?
        var backupDirectory: String?
        var backupRetain: Int?

        enum CodingKeys: String, CodingKey {
            case configured, why, branch, currentCommit = "current_commit", currentUpdatedAt = "current_updated_at"
            case backupDirectory = "backup_directory", backupRetain = "backup_retain"
        }
    }

    nonisolated struct DevelopmentProgress: Codable, Equatable, Sendable {
        var phase: String
        var step: String
        var stepIndex: Int
        var stepTotal: Int
        var steps: [String]?
        var elapsedSeconds: Int
        var itemLabel: String?
        var itemDone: Int?
        var itemTotal: Int?
        var bytesDone: Int64?
        var bytesTotal: Int64?
        var bytesPerSecond: Int64?
        var percent: Int?

        enum CodingKeys: String, CodingKey {
            case phase, step, stepIndex = "step_index", stepTotal = "step_total", steps, elapsedSeconds = "elapsed_seconds"
            case itemLabel = "item_label", itemDone = "item_done", itemTotal = "item_total"
            case bytesDone = "bytes_done", bytesTotal = "bytes_total", bytesPerSecond = "bytes_per_second", percent
        }
    }

    /// Something the restart would interrupt.
    nonisolated struct Busy: Codable, Equatable, Sendable, Identifiable {
        var machineID: String
        var machine: String
        var sessionID: String?
        var title: String
        var id: String { machineID + "/" + (sessionID ?? title) }

        enum CodingKeys: String, CodingKey {
            case machineID = "machine_id", machine, sessionID = "session_id", title
        }
    }

    /// Two-level upgrade decision from `schema/wire/hub-upgrade.schema.json`.
    /// Unknown values preserve their raw string so older clients never drop a status from a newer Hub.
    nonisolated enum UpgradeRisk: Codable, Equatable, Hashable, Sendable {
        case clientCompatWarning
        case hardBlock
        case unknown(String)

        var rawValue: String {
            switch self {
            case .clientCompatWarning: "client_compat_warning"
            case .hardBlock: "hard_block"
            case .unknown(let raw): raw
            }
        }

        init(rawValue: String) {
            switch rawValue {
            case "client_compat_warning": self = .clientCompatWarning
            case "hard_block": self = .hardBlock
            default: self = .unknown(rawValue)
            }
        }

        init(from decoder: Decoder) throws {
            let container = try decoder.singleValueContainer()
            self.init(rawValue: try container.decode(String.self))
        }

        func encode(to encoder: Encoder) throws {
            var container = encoder.singleValueContainer()
            try container.encode(rawValue)
        }
    }

    nonisolated struct UpgradeCheck: Codable, Equatable, Hashable, Sendable {
        var category: String
        var severity: String
        var code: String
        var affected: [String]
        var nextStep: String

        enum CodingKeys: String, CodingKey {
            case category, severity, code, affected, nextStep = "next_step"
        }

        /// Whether this check flags the device currently initiating the upgrade (`initiating_client`).
        var affectsInitiatingClient: Bool {
            affected.contains("initiating_client")
        }

        init(category: String, severity: String, code: String, affected: [String] = [], nextStep: String) {
            self.category = category
            self.severity = severity
            self.code = code
            self.affected = affected
            self.nextStep = nextStep
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            category = try c.decodeIfPresent(String.self, forKey: .category) ?? ""
            severity = try c.decodeIfPresent(String.self, forKey: .severity) ?? ""
            code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
            affected = try c.decodeIfPresent([String].self, forKey: .affected) ?? []
            nextStep = try c.decodeIfPresent(String.self, forKey: .nextStep) ?? ""
        }
    }

    nonisolated struct UpgradeAttempt: Codable, Equatable, Hashable, Sendable {
        var id: String?
        var phase: String
        var percent: Int?
        var nextStep: String?

        enum CodingKeys: String, CodingKey {
            case id, phase, percent, nextStep = "next_step"
        }

        init(id: String? = nil, phase: String, percent: Int? = nil, nextStep: String? = nil) {
            self.id = id
            self.phase = phase
            self.percent = percent
            self.nextStep = nextStep
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try c.decodeIfPresent(String.self, forKey: .id)
            phase = try c.decodeIfPresent(String.self, forKey: .phase) ?? ""
            percent = try c.decodeIfPresent(Int.self, forKey: .percent)
            nextStep = try c.decodeIfPresent(String.self, forKey: .nextStep)
        }
    }

    /// One incompatible app, from a live connection or its last observation (full-access HTTP only).
    nonisolated struct AffectedClient: Codable, Equatable, Hashable, Sendable {
        var name: String?
        var platform: String?
        var version: String?
        var build: String?
        var online: Bool
        var lastSeen: Date?
        var previouslyIncompatible: Bool
        var collapsed: Bool

        enum CodingKeys: String, CodingKey {
            case name, platform, version, build, online, lastSeen = "last_seen"
            case previouslyIncompatible = "previously_incompatible", collapsed
        }

        init(name: String? = nil, platform: String? = nil, version: String? = nil, build: String? = nil,
             online: Bool = false, lastSeen: Date? = nil, previouslyIncompatible: Bool = false, collapsed: Bool = false) {
            self.name = name
            self.platform = platform
            self.version = version
            self.build = build
            self.online = online
            self.lastSeen = lastSeen
            self.previouslyIncompatible = previouslyIncompatible
            self.collapsed = collapsed
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            name = try c.decodeIfPresent(String.self, forKey: .name)
            platform = try c.decodeIfPresent(String.self, forKey: .platform)
            version = try c.decodeIfPresent(String.self, forKey: .version)
            build = try c.decodeIfPresent(String.self, forKey: .build)
            online = try c.decodeIfPresent(Bool.self, forKey: .online) ?? false
            if let raw = try c.decodeIfPresent(String.self, forKey: .lastSeen) {
                lastSeen = JSON.parseDate(raw)
            } else {
                lastSeen = nil
            }
            previouslyIncompatible = try c.decodeIfPresent(Bool.self, forKey: .previouslyIncompatible) ?? false
            collapsed = try c.decodeIfPresent(Bool.self, forKey: .collapsed) ?? false
        }

        func encode(to encoder: Encoder) throws {
            var c = encoder.container(keyedBy: CodingKeys.self)
            try c.encodeIfPresent(name, forKey: .name)
            try c.encodeIfPresent(platform, forKey: .platform)
            try c.encodeIfPresent(version, forKey: .version)
            try c.encodeIfPresent(build, forKey: .build)
            try c.encode(online, forKey: .online)
            if let lastSeen {
                try c.encode(lastSeen.ISO8601Format(), forKey: .lastSeen)
            }
            try c.encode(previouslyIncompatible, forKey: .previouslyIncompatible)
            try c.encode(collapsed, forKey: .collapsed)
        }
    }

    nonisolated struct Upgrade: Codable, Equatable, Hashable, Sendable {
        var epoch: String
        var revision: Int
        var candidateID: String?
        var risk: UpgradeRisk?
        var newlyIncompatibleCount: Int
        var previouslyIncompatibleCount: Int
        var affectedClients: [AffectedClient]
        var checks: [UpgradeCheck]
        var attempt: UpgradeAttempt?

        /// Whether any upgrade check flags the device currently initiating the upgrade (`initiating_client`).
        var affectsInitiatingClient: Bool {
            checks.contains(where: \.affectsInitiatingClient)
        }

        enum CodingKeys: String, CodingKey {
            case epoch, revision, candidateID = "candidate_id", risk
            case newlyIncompatibleCount = "newly_incompatible_count"
            case previouslyIncompatibleCount = "previously_incompatible_count"
            case affectedClients = "affected_clients", checks, attempt
        }

        init(epoch: String = "", revision: Int = 0, candidateID: String? = nil, risk: UpgradeRisk? = nil,
             newlyIncompatibleCount: Int = 0, previouslyIncompatibleCount: Int = 0,
             affectedClients: [AffectedClient] = [], checks: [UpgradeCheck] = [], attempt: UpgradeAttempt? = nil) {
            self.epoch = epoch
            self.revision = revision
            self.candidateID = candidateID
            self.risk = risk
            self.newlyIncompatibleCount = newlyIncompatibleCount
            self.previouslyIncompatibleCount = previouslyIncompatibleCount
            self.affectedClients = affectedClients
            self.checks = checks
            self.attempt = attempt
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            epoch = try c.decodeIfPresent(String.self, forKey: .epoch) ?? ""
            revision = try c.decodeIfPresent(Int.self, forKey: .revision) ?? 0
            candidateID = try c.decodeIfPresent(String.self, forKey: .candidateID)
            risk = try c.decodeIfPresent(UpgradeRisk.self, forKey: .risk)
            newlyIncompatibleCount = try c.decodeIfPresent(Int.self, forKey: .newlyIncompatibleCount) ?? 0
            previouslyIncompatibleCount = try c.decodeIfPresent(Int.self, forKey: .previouslyIncompatibleCount) ?? 0
            affectedClients = try c.decodeIfPresent([AffectedClient].self, forKey: .affectedClients) ?? []
            checks = try c.decodeIfPresent([UpgradeCheck].self, forKey: .checks) ?? []
            attempt = try c.decodeIfPresent(UpgradeAttempt.self, forKey: .attempt)
        }
    }

    enum CodingKeys: String, CodingKey {
        case version, build, channel, canUpdate = "can_update", whyNot = "why_not", latest, state, progress, busy, error, auto
        case autoNotice = "auto_notice", hideUpdateNotice = "hide_update_notice", lastCheck = "last_check", confirmed, image, source
        case supportsPreview = "supports_preview", canCancel = "can_cancel", cancelling
        case development, developmentProgress = "development_progress"
        case upgrade, confirmClientCompat = "confirm_client_compat"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? ""
        build = try c.decodeIfPresent(Int64.self, forKey: .build) ?? 0
        channel = try c.decodeIfPresent(String.self, forKey: .channel) ?? "dev"
        canUpdate = try c.decodeIfPresent(Bool.self, forKey: .canUpdate) ?? false
        whyNot = try c.decodeIfPresent(String.self, forKey: .whyNot)
        latest = try c.decodeIfPresent(Latest.self, forKey: .latest)
        state = try c.decodeIfPresent(String.self, forKey: .state) ?? "idle"
        progress = try c.decodeIfPresent(String.self, forKey: .progress)
        busy = try c.decodeIfPresent([Busy].self, forKey: .busy) ?? []
        error = try c.decodeIfPresent(String.self, forKey: .error)
        auto = try c.decodeIfPresent(Bool.self, forKey: .auto) ?? false
        autoNotice = try c.decodeIfPresent(Bool.self, forKey: .autoNotice) ?? false
        hideUpdateNotice = try c.decodeIfPresent(Bool.self, forKey: .hideUpdateNotice)
        lastCheck = try c.decodeIfPresent(Date.self, forKey: .lastCheck)
        confirmed = try c.decodeIfPresent(Bool.self, forKey: .confirmed) ?? true
        image = try c.decodeIfPresent(Image.self, forKey: .image)
        source = try c.decodeIfPresent(String.self, forKey: .source)
        supportsPreview = try c.decodeIfPresent(Bool.self, forKey: .supportsPreview)
        canCancel = try c.decodeIfPresent(Bool.self, forKey: .canCancel) ?? false
        cancelling = try c.decodeIfPresent(Bool.self, forKey: .cancelling) ?? false
        development = try c.decodeIfPresent(Development.self, forKey: .development)
        developmentProgress = try c.decodeIfPresent(DevelopmentProgress.self, forKey: .developmentProgress)
        upgrade = try c.decodeIfPresent(Upgrade.self, forKey: .upgrade)
        confirmClientCompat = try c.decodeIfPresent(String.self, forKey: .confirmClientCompat)
    }

    /// Between swapping the binary and the new version confirming: the socket going away is expected.
    var restarting: Bool { state == "restarting" || state == "confirming" }
    /// Doing something the app shows progress for.
    var working: Bool {
        ["resolving", "building", "applying_backup", "backing_up", "downloading", "waiting_idle", "installing", "restarting", "confirming"].contains(state)
    }
    /// A hard block, recovery lock, or unrecognized future risk value forbids installation and can never be confirmed away.
    var isHardBlocked: Bool {
        if upgrade?.attempt?.phase == "recovery_blocked" { return true }
        switch upgrade?.risk {
        case .hardBlock: return true
        case .unknown(let raw): return !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        case .clientCompatWarning, nil: return false
        }
    }
    /// Client compatibility warning pauses automatic installation and requires explicit manual confirmation.
    var hasClientCompatWarning: Bool {
        !isHardBlocked && upgrade?.risk == .clientCompatWarning
    }
    /// Whether upgrading the Hub will disconnect the device currently initiating the upgrade (`initiating_client`).
    var affectsInitiatingClient: Bool {
        upgrade?.affectsInitiatingClient == true
    }
    /// A newer release the user could install now.
    var installable: Bool { canUpdate && !isHardBlocked && latest?.newer == true }

    /// Applies a redacted `hub_update` broadcast while keeping matching authorized HTTP details
    /// (`affected_clients`, `confirm_client_compat`, release notes) and ignoring older revisions in the same epoch.
    func mergingRedactedEvent(_ event: HubUpdateStatus) -> HubUpdateStatus {
        if let prev = upgrade, let next = event.upgrade,
           !prev.epoch.isEmpty, prev.epoch == next.epoch, next.revision > 0, next.revision < prev.revision {
            return self
        }
        guard build == event.build, version == event.version, channel == event.channel else {
            return event
        }
        var merged = event
        if merged.hideUpdateNotice == nil {
            merged.hideUpdateNotice = hideUpdateNotice
        }
        let sameSource = (source ?? "release") == (event.source ?? "release")
        let sameCandidate = sameSource
            && latest?.version == event.latest?.version
            && latest?.build == event.latest?.build
            && latest?.commit == event.latest?.commit
            && latest?.backupID == event.latest?.backupID
            && upgrade?.candidateID == event.upgrade?.candidateID
        if sameCandidate, let prevNotes = latest?.notes, merged.latest?.notes == nil {
            merged.latest?.notes = prevNotes
        }
        if sameCandidate, let prevUpgrade = upgrade, var nextUpgrade = merged.upgrade,
           prevUpgrade.epoch == nextUpgrade.epoch,
           prevUpgrade.risk == nextUpgrade.risk,
           prevUpgrade.newlyIncompatibleCount == nextUpgrade.newlyIncompatibleCount,
           prevUpgrade.previouslyIncompatibleCount == nextUpgrade.previouslyIncompatibleCount {
            if nextUpgrade.affectedClients.isEmpty && !prevUpgrade.affectedClients.isEmpty {
                nextUpgrade.affectedClients = prevUpgrade.affectedClients
                merged.upgrade = nextUpgrade
            }
            if nextUpgrade.checks.isEmpty && !prevUpgrade.checks.isEmpty {
                nextUpgrade.checks = prevUpgrade.checks
                merged.upgrade = nextUpgrade
            }
            if merged.confirmClientCompat == nil, nextUpgrade.risk == .clientCompatWarning {
                merged.confirmClientCompat = confirmClientCompat
            }
        }
        return merged
    }

    var shouldAutoCheckAfterSourceSwitch: Bool {
        canUpdate && latest == nil && state != "checking" && !working && !(isWebDevSource && supportsPreview == false)
    }

    /// The channel, for people.
    var channelTitle: String {
        switch runningChannel {
        case "release": String(localized: "Release")
        case "beta": String(localized: "Beta (prereleases)")
        case "web-dev": String(localized: "Web development")
        case "docker": "Docker"
        default: String(localized: "Development")
        }
    }

    /// What the progress row says.
    var stateTitle: String {
        switch state {
        case "checking", "resolving": String(localized: "Checking")
        case "building": String(localized: "Building…")
        case "backing_up": String(localized: "Backing up…")
        case "applying_backup": String(localized: "Preparing backup programs…")
        case "downloading": String(localized: "Downloading")
        case "waiting_idle": busy.isEmpty ? String(localized: "Waiting for the assistant and agents to go idle") : String(localized: "Waiting for \(busy.count) busy sessions to finish")
        case "installing", "restarting": String(localized: "Restarting; you'll be disconnected briefly")
        case "confirming": String(localized: "Confirming the new version")
        case "updated": String(localized: "Updated [Hub Update 434203]")
        case "rolled_back": String(localized: "Rolled back")
        case "failed": String(localized: "Update failed")
        case "available": String(localized: "Update Available")
        default: String(localized: "Up to Date")
        }
    }
}

/// One update in the hub's history (GET /api/v1/hub/update/history).
nonisolated struct HubUpdateRecord: Codable, Equatable, Sendable, Identifiable {
    var fromVersion: String
    var toVersion: String
    var toBuild: Int64
    var started: Date?
    var ended: Date?
    var result: String // updated | rolled_back | failed | cancelled | held
    var reason: String?
    var auto: Bool
    var source: String?
    var commit: String?
    var id: String { "\(toBuild)/\(started?.timeIntervalSince1970 ?? 0)" }

    var resultTitle: String {
        switch result {
        case "updated": String(localized: "Updated [Hub Update 434203]")
        case "rolled_back": String(localized: "Rolled back")
        case "held": String(localized: "Not installed automatically")
        case "cancelled": String(localized: "Cancelled [History]")
        default: String(localized: "Update failed")
        }
    }

    enum CodingKeys: String, CodingKey {
        case fromVersion = "from_version", toVersion = "to_version", toBuild = "to_build", started, ended, result, reason, auto, source, commit
    }
}

/// One of the assistant's skills (GET /api/v1/skills): the user's own in ~/.persona/skills, built in, or from a plugin.
nonisolated struct AgentSkill: Codable, Equatable, Sendable, Identifiable {
    var name: String
    var description: String?
    var source: String // user | builtin | plugin
    var id: String { name }
}

nonisolated struct SkillsResponse: Codable, Sendable {
    var machine: String?
    var skills: [AgentSkill]
}

// What the hub said it is in its hello (its build and protocol): `HubHello` (Hubs.swift), with who the hub is.

/// Whether this app and the hub go together (docs/operations/hub-update.md「Compatibility」).
nonisolated enum HubCompat: Equatable, Hashable, Sendable {
    case ok
    case hubTooOld // its protocol is older than this app needs (a hub from before protocols says none)
    case appTooOld // the hub needs a newer client protocol or app build than this one

    /// The protocol level this client implements.
    static let clientProtocol = RequestClientMetadata.clientProtocol
    /// The oldest hub protocol this app works with (kept at 1 for N-1 Hub compatibility).
    static let minHubProtocol = RequestClientMetadata.minHubProtocol

    init?(errorCode: String?) {
        switch errorCode {
        case "app_too_old": self = .appTooOld
        case "hub_too_old": self = .hubTooOld
        default: return nil
        }
    }

    var defaultFailureMessage: String {
        switch self {
        case .ok: ""
        case .appTooOld: String(localized: "This app is too old for the Persona server. Update the app to reconnect.")
        case .hubTooOld: String(localized: "The Persona server is too old for this app. Update the Persona server to reconnect.")
        }
    }

    static func of(_ hello: HubHello?, appBuild: Int,
                   clientProtocol: Int = Self.clientProtocol,
                   minHubProtocol: Int = Self.minHubProtocol,
                   requireAppBuild: Bool = false) -> HubCompat {
        guard let hello else { return .ok } // not connected yet: nothing to say
        if let minProtocol = hello.minClientProtocol, minProtocol > 0, clientProtocol < minProtocol {
            return .appTooOld
        }
        if let min = hello.minAppBuild, min > 0, (requireAppBuild || appBuild > 0), appBuild < min {
            return .appTooOld
        }
        if (hello.protocolVersion ?? 0) < minHubProtocol { return .hubTooOld }
        return .ok
    }

    /// Classifies a 6-field WS admission rejection hello (no `hub_id`, no `features`, incompatible protocol/build).
    /// Unlike an authenticated `hello` where `appBuild == 0` stays tolerant for local/unversioned builds, a 6-field
    /// rejection hello with a positive `min_app_build` directly classifies `appBuild == 0` as `.appTooOld`.
    /// A pre-protocol hello omitting `protocol` (with no violated client floor) is not a 6-field admission rejection.
    static func diagnosticRejection(for hello: HubHello, appBuild: Int,
                                    clientProtocol: Int = Self.clientProtocol,
                                    minHubProtocol: Int = Self.minHubProtocol) -> HubCompat? {
        guard hello.hubID == nil, hello.features.isEmpty else { return nil }
        let compat = of(hello, appBuild: appBuild, clientProtocol: clientProtocol, minHubProtocol: minHubProtocol,
                        requireAppBuild: true)
        switch compat {
        case .ok: return nil
        case .appTooOld: return .appTooOld
        case .hubTooOld: return hello.protocolVersion != nil ? .hubTooOld : nil
        }
    }
}

/// The one quiet line over the Agents list about the hub (docs/operations/hub-update.md「In the App」), the most pressing first.
nonisolated enum HubNotice: Equatable, Sendable {
    case appTooOld
    case hubTooOld
    case updating(String) // what it is doing
    case rolledBack(String, build: Int64) // why, until dismissed
    case autoOn // tell once that it updates itself
    case upgradeBlocked(version: String, build: Int64)
    case clientCompatPaused(version: String, build: Int64, count: Int)
    case clientCompatWarning(version: String, build: Int64, count: Int)
    case available(version: String, build: Int64)
    case newImage(version: String) // a Docker hub: the user pulls it

    /// What closing the line remembers, so this one does not come back (nil: it cannot be closed).
    var dismissKey: String? {
        switch self {
        case .hubTooOld: "hubTooOld"
        case .rolledBack(_, let build): "rolledBack:\(build)"
        case .upgradeBlocked(let version, let build): "upgradeBlocked:\(version):\(build)"
        case .clientCompatPaused(let version, let build, let count): "clientCompatPaused:\(version):\(build):\(count)"
        case .clientCompatWarning(let version, let build, let count): "clientCompatWarning:\(version):\(build):\(count)"
        case .available(_, let build): "build:\(build)"
        case .newImage(let version): "image:" + version
        case .appTooOld, .updating, .autoOn: nil
        }
    }

    /// `dismissed`: the `dismissKey`s of the lines the user closed.
    static func of(_ status: HubUpdateStatus?, compat: HubCompat, dismissed: [String]) -> HubNotice? {
        candidates(status, compat: compat).first { n in n.dismissKey.map { !dismissed.contains($0) } ?? true }
    }

    private static func clientCompatCount(_ upgrade: HubUpdateStatus.Upgrade?) -> Int {
        guard let upgrade else { return 0 }
        if upgrade.newlyIncompatibleCount > 0 { return upgrade.newlyIncompatibleCount }
        if upgrade.previouslyIncompatibleCount > 0 { return upgrade.previouslyIncompatibleCount }
        return upgrade.affectedClients.count
    }

    private static func candidates(_ status: HubUpdateStatus?, compat: HubCompat) -> [HubNotice] {
        var out: [HubNotice] = []
        switch compat {
        case .appTooOld: return [.appTooOld]
        case .hubTooOld: out.append(.hubTooOld)
        case .ok: break
        }
        guard let s = status else { return out }
        if s.working { out.append(.updating(s.stateTitle)) }
        if s.state == "rolled_back", let e = s.error, let b = s.latest?.build { out.append(.rolledBack(e, build: b)) }
        if s.hideUpdateNotice == true { return out }
        if s.autoNotice { out.append(.autoOn) }
        if let l = s.latest, l.newer {
            if s.channel == "docker" {
                out.append(.newImage(version: l.version))
            } else if !l.bad {
                if s.isHardBlocked {
                    out.append(.upgradeBlocked(version: l.version, build: l.build))
                } else if s.installable, s.hasClientCompatWarning {
                    let count = clientCompatCount(s.upgrade)
                    if s.auto {
                        out.append(.clientCompatPaused(version: l.version, build: l.build, count: count))
                    } else {
                        out.append(.clientCompatWarning(version: l.version, build: l.build, count: count))
                    }
                } else if s.installable, !s.auto || l.held != nil { // held: auto-update will not install it by itself
                    out.append(.available(version: l.version, build: l.build))
                }
            }
        }
        return out
    }
}

/// Outcome of `POST /api/v1/hub/update`: either the update started (200) or the Hub returned HTTP 409
/// with an authoritative status (client compatibility confirmation required or hard block).
nonisolated enum HubUpdateStartResult: Equatable, Sendable {
    case started(HubUpdateStatus)
    case conflict(HubUpdateStatus)
}

extension APIClient {
    private struct StartHubUpdateBody: Encodable {
        var now: Bool?
        var target: String?
        var confirmClientCompat: String?
        enum CodingKeys: String, CodingKey {
            case now, target, confirmClientCompat = "confirm_client_compat"
        }
    }

    func hubUpdate() async throws -> HubUpdateStatus { try await get("/api/v1/hub/update") }

    private nonisolated struct PendingHubCheck: Decodable {
        var checkId: String?
        enum CodingKeys: String, CodingKey { case checkId = "check_id" }
    }

    func checkHubUpdate(preview: Bool = false) async throws -> HubUpdateStatus {
        let path = "/api/v1/hub/update/check"
        var data = try await request("POST", path, query: ["async": "1"], body: preview ? ["preview": true] : nil)
        // Older hubs ignore the opt-in and reply with the final status.
        guard let id = try JSON.decoder.decode(PendingHubCheck.self, from: data).checkId else {
            return try JSON.decoder.decode(HubUpdateStatus.self, from: data)
        }
        guard id.range(of: "^[0-9a-f]{32}$", options: .regularExpression) != nil else { throw URLError(.cannotParseResponse) }
        let clock = ContinuousClock()
        let deadline = clock.now + .seconds(13 * 60)
        while clock.now < deadline {
            try await Task.sleep(for: .seconds(2))
            data = try await request("GET", "\(path)/\(id)")
            let pending = try JSON.decoder.decode(PendingHubCheck.self, from: data).checkId
            if pending == nil { return try JSON.decoder.decode(HubUpdateStatus.self, from: data) }
            guard pending == id else { throw URLError(.cannotParseResponse) }
        }
        throw URLError(.timedOut)
    }

    /// Starts the update; `now` skips waiting for idle (the second confirmation's Update Now),
    /// and `confirmClientCompat` carries the one-time token returned by a 409 client compatibility conflict.
    func startHubUpdate(now: Bool, target: String? = nil, confirmClientCompat: String? = nil) async throws -> HubUpdateStatus {
        let body: StartHubUpdateBody = (!now && target != nil)
            ? StartHubUpdateBody(now: nil, target: target, confirmClientCompat: confirmClientCompat)
            : StartHubUpdateBody(now: now, target: nil, confirmClientCompat: confirmClientCompat)
        return try await post("/api/v1/hub/update", body: body)
    }

    /// Starts the update and decodes a 409 preflight/recovery `HubUpdateStatus` conflict without losing its
    /// affected-device list or `confirm_client_compat` token.
    func beginHubUpdate(now: Bool, target: String? = nil, confirmClientCompat: String? = nil) async throws -> HubUpdateStartResult {
        do {
            return .started(try await startHubUpdate(now: now, target: target, confirmClientCompat: confirmClientCompat))
        } catch let error as APIError where error.status == 409 {
            if error.hubCompat != nil { throw error }
            if let raw = error.rawBody, let status = try? JSON.decoder.decode(HubUpdateStatus.self, from: raw),
               status.upgrade != nil || status.confirmClientCompat != nil {
                return .conflict(status)
            }
            throw error
        }
    }

    func cancelHubUpdate() async throws -> HubUpdateStatus {
        let data = try await request("POST", "/api/v1/hub/update/cancel")
        return try JSON.decoder.decode(HubUpdateStatus.self, from: data)
    }

    func setHubUpdate(auto: Bool? = nil, noticeSeen: Bool? = nil, hideUpdateNotice: Bool? = nil, source: HubUpdateSource? = nil) async throws -> HubUpdateStatus {
        struct Body: Encodable {
            var auto: Bool?
            var autoNoticeSeen: Bool?
            var hideUpdateNotice: Bool?
            var source: HubUpdateSource?
            enum CodingKeys: String, CodingKey {
                case auto, autoNoticeSeen = "auto_notice_seen", hideUpdateNotice = "hide_update_notice", source
            }
        }
        let data = try await request("PUT", "/api/v1/hub/update/settings", body: Body(auto: auto, autoNoticeSeen: noticeSeen, hideUpdateNotice: hideUpdateNotice, source: source))
        return try JSON.decoder.decode(HubUpdateStatus.self, from: data)
    }

    func setHubUpdate(auto: Bool? = nil, noticeSeen: Bool? = nil, beta: Bool?) async throws -> HubUpdateStatus {
        try await setHubUpdate(auto: auto, noticeSeen: noticeSeen, source: beta.map { $0 ? .beta : .release })
    }

    func hubUpdateHistory() async throws -> [HubUpdateRecord] {
        struct R: Decodable { var history: [HubUpdateRecord] }
        return try await get("/api/v1/hub/update/history", as: R.self).history
    }

    func skills() async throws -> SkillsResponse { try await get("/api/v1/skills") }
}
