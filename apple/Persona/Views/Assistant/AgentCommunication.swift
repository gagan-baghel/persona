import Foundation
import Observation

// Owner-confirmed scoped Agent communication (#31885, server/internal/assistant/agent_communication.go).
// Default-off switch on /api/v1/assistant/outbound-messages and scoped active communication grants from
// /api/v1/assistant/standing-authorizations, always routed to the selected Manager.

/// Outward-message scope attached to a standing authorization (`messages` in the hub's JSON).
nonisolated struct MessageAuthorization: Decodable, Hashable, Sendable {
    var channel: String
    var target: String
    var scenario: String
    var identity: String
    var delegation: AgentCommunicationScope?

    enum CodingKeys: String, CodingKey {
        case channel, target, scenario, identity, delegation
    }

    init(channel: String = "", target: String = "", scenario: String = "", identity: String = "bot",
         delegation: AgentCommunicationScope? = nil) {
        self.channel = channel
        self.target = target
        self.scenario = scenario
        self.identity = identity
        self.delegation = delegation
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        channel = (try? c.decodeIfPresent(String.self, forKey: .channel)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        target = (try? c.decodeIfPresent(String.self, forKey: .target)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        scenario = (try? c.decodeIfPresent(String.self, forKey: .scenario)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawIdentity = (try? c.decodeIfPresent(String.self, forKey: .identity)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        identity = rawIdentity.isEmpty ? "bot" : rawIdentity
        delegation = (try? c.decodeIfPresent(AgentCommunicationScope.self, forKey: .delegation)).flatMap { $0 }
    }
}

/// Immutable scope confirmed by the owner for one exact Agent session to communicate on their behalf.
nonisolated struct AgentCommunicationScope: Decodable, Hashable, Sendable {
    var machineID: String
    var sessionID: String
    var todoID: String
    var recipients: [String]
    var topic: String
    var expiresAt: Date?
    var allowGroups: Bool
    var allowEveryone: Bool

    enum CodingKeys: String, CodingKey {
        case machineID = "machine_id"
        case sessionID = "session_id"
        case todoID = "todo_id"
        case recipients
        case topic
        case expiresAt = "expires_at"
        case allowGroups = "allow_groups"
        case allowEveryone = "allow_everyone"
    }

    init(machineID: String = "", sessionID: String = "", todoID: String = "", recipients: [String] = [],
         topic: String = "", expiresAt: Date? = nil, allowGroups: Bool = false, allowEveryone: Bool = false) {
        self.machineID = machineID
        self.sessionID = sessionID
        self.todoID = todoID
        self.recipients = recipients
        self.topic = topic
        self.expiresAt = expiresAt
        self.allowGroups = allowGroups
        self.allowEveryone = allowEveryone
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        machineID = (try? c.decodeIfPresent(String.self, forKey: .machineID)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        sessionID = (try? c.decodeIfPresent(String.self, forKey: .sessionID)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        todoID = (try? c.decodeIfPresent(String.self, forKey: .todoID)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawRecipients = (try? c.decodeIfPresent([String].self, forKey: .recipients)).flatMap { $0 } ?? []
        var seen: Set<String> = []
        recipients = rawRecipients.compactMap { entry in
            let clean = entry.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !clean.isEmpty, seen.insert(clean).inserted else { return nil }
            return clean
        }
        topic = (try? c.decodeIfPresent(String.self, forKey: .topic)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        expiresAt = (try? c.decodeIfPresent(Date.self, forKey: .expiresAt)).flatMap { $0 }
        allowGroups = (try? c.decodeIfPresent(Bool.self, forKey: .allowGroups)).flatMap { $0 } ?? false
        allowEveryone = (try? c.decodeIfPresent(Bool.self, forKey: .allowEveryone)).flatMap { $0 } ?? false
    }

    func deadlineStatus(now: Date = .now) -> AgentCommunicationDeadlineStatus {
        guard let expiresAt else { return .none }
        return expiresAt <= now ? .expired : .active
    }
}

nonisolated enum AgentCommunicationDeadlineStatus: Equatable, Sendable {
    case active
    case expired
    case none
}

/// Authoritative state returned by `GET /api/v1/assistant/outbound-messages`.
/// `agent_communication` defaults to `false` whenever omitted by the hub.
nonisolated struct OutboundMessagesState: Decodable, Equatable, Sendable {
    var identity: String
    var privacy: String?
    var agentCommunication: Bool
    var approvalID: String?

    enum CodingKeys: String, CodingKey {
        case identity
        case privacy
        case agentCommunication = "agent_communication"
        case approvalID = "approval_id"
    }

    init(identity: String = "bot", privacy: String? = nil, agentCommunication: Bool = false, approvalID: String? = nil) {
        self.identity = identity
        self.privacy = privacy
        self.agentCommunication = agentCommunication
        self.approvalID = approvalID
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let rawIdentity = (try? c.decodeIfPresent(String.self, forKey: .identity)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        identity = rawIdentity.isEmpty ? "bot" : rawIdentity
        let rawPrivacy = (try? c.decodeIfPresent(String.self, forKey: .privacy)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        privacy = rawPrivacy.isEmpty ? nil : rawPrivacy
        agentCommunication = (try? c.decodeIfPresent(Bool.self, forKey: .agentCommunication)).flatMap { $0 } ?? false
        let rawApproval = (try? c.decodeIfPresent(String.self, forKey: .approvalID)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        approvalID = rawApproval.isEmpty ? nil : rawApproval
    }
}

nonisolated enum OutboundApprovalStatus: String, Decodable, Equatable, Sendable {
    case pending
    case approved
    case declined
    case failed
    case unchanged
    case unknown

    init(from decoder: Decoder) throws {
        let raw = (try? decoder.singleValueContainer().decode(String.self))?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        self = OutboundApprovalStatus(rawValue: raw) ?? .unknown
    }
}

nonisolated struct OutboundApprovalReceipt: Decodable, Equatable, Sendable {
    var approvalID: String?
    var status: OutboundApprovalStatus

    enum CodingKeys: String, CodingKey {
        case approvalID = "approval_id"
        case status
    }

    init(approvalID: String? = nil, status: OutboundApprovalStatus) {
        self.approvalID = approvalID
        self.status = status
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let rawApproval = (try? c.decodeIfPresent(String.self, forKey: .approvalID)).flatMap { $0 }?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        approvalID = rawApproval.isEmpty ? nil : rawApproval
        status = (try? c.decodeIfPresent(OutboundApprovalStatus.self, forKey: .status)).flatMap { $0 } ?? .unknown
    }
}

/// Exact scope filter for presenting active Agent communication grants across Settings, Task Detail, and Agent Info.
nonisolated enum AgentCommunicationFilter: Equatable, Hashable, Sendable {
    /// All Agent communication grants on the selected Manager (Settings).
    case all
    /// Grants attached to one exact task (`todo_id`).
    case task(todoID: String)
    /// Grants attached to one exact `(machine_id, session_id)` Agent session.
    case agent(machineID: String, sessionID: String)

    func matches(_ grant: StandingAuthorization) -> Bool {
        guard let scope = grant.communicationScope else { return false }
        switch self {
        case .all:
            return true
        case .task(let todoID):
            let clean = todoID.trimmingCharacters(in: .whitespacesAndNewlines)
            return !clean.isEmpty && scope.todoID == clean
        case .agent(let machineID, let sessionID):
            let cleanMachine = machineID.trimmingCharacters(in: .whitespacesAndNewlines)
            let cleanSession = sessionID.trimmingCharacters(in: .whitespacesAndNewlines)
            return !cleanMachine.isEmpty && !cleanSession.isEmpty
                && scope.machineID == cleanMachine
                && scope.sessionID == cleanSession
        }
    }

    static func filter(_ grants: [StandingAuthorization], by scope: AgentCommunicationFilter) -> [StandingAuthorization] {
        grants.filter { scope.matches($0) }
    }
}

extension APIClient {
    /// Target an explicit manager when provided, otherwise freeze the currently selected assistant manager.
    func scopedToManager(_ manager: String?) -> APIClient {
        if let clean = manager?.trimmingCharacters(in: .whitespacesAndNewlines), !clean.isEmpty {
            return self.manager(clean)
        }
        return currentAssistantSettings()
    }

    /// Reads the selected manager's outward-message settings including the default-off `agent_communication` switch.
    func outboundMessagesState() async throws -> OutboundMessagesState {
        try await get("/api/v1/assistant/outbound-messages", as: OutboundMessagesState.self)
    }

    /// Requests an owner-confirmed change to `agent_communication`. Never takes effect until the owner approves the card.
    func setAgentCommunication(_ enabled: Bool) async throws -> OutboundApprovalReceipt {
        struct Payload: Encodable {
            let agentCommunication: Bool
            enum CodingKeys: String, CodingKey {
                case agentCommunication = "agent_communication"
            }
        }
        return try await post("/api/v1/assistant/outbound-messages", body: Payload(agentCommunication: enabled), as: OutboundApprovalReceipt.self)
    }

    /// Polls the status of a pending outward-message settings approval card (`pending` | `approved` | `declined` | `failed`).
    func outboundApprovalStatus(_ approvalID: String) async throws -> OutboundApprovalReceipt {
        try await get("/api/v1/assistant/outbound-messages", query: ["approval": approvalID], as: OutboundApprovalReceipt.self)
    }
}

/// Settings view model for the default-off Agent communication switch (`POST /api/v1/assistant/outbound-messages`).
/// Freezes the selected Manager when loaded and never shows the new toggle value until the owner approves the card.
@Observable @MainActor final class AgentCommunicationSwitchModel {
    typealias Deps = AssistantDeps

    enum Availability: Equatable {
        case loading
        case ready
        case unsupported
        case forbidden
        case failed(String)
    }

    enum Notice: Equatable {
        case pending
        case saved
        case declined
        case failed(String)
    }

    private(set) var availability: Availability = .loading
    private(set) var enabled = false
    private(set) var submitting = false
    private(set) var pendingApprovalID: String?
    private(set) var notice: Notice?

    var isBusy: Bool { submitting || pendingApprovalID != nil }
    var isInteractive: Bool { availability == .ready && !isBusy }

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private let managerOverride: String?
    @ObservationIgnored private let pollIntervalMilliseconds: Int
    @ObservationIgnored private let maxPollAttempts: Int
    @ObservationIgnored private var client: APIClient?
    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var reads = 0
    @ObservationIgnored var onApproved: (() -> Void)?

    init(deps: Deps = .live, manager: String? = nil, pollIntervalMilliseconds: Int = 2000, maxPollAttempts: Int = 30) {
        self.deps = deps
        self.managerOverride = manager
        self.pollIntervalMilliseconds = pollIntervalMilliseconds
        self.maxPollAttempts = maxPollAttempts
    }

    private var api: APIClient? {
        if client == nil { client = deps.api()?.scopedToManager(managerOverride) }
        return client
    }

    func stopPolling() {
        pollTask?.cancel()
        pollTask = nil
    }

    func load(preserveNotice: Bool = false) async {
        guard let api else {
            availability = .failed(String(localized: "Not connected to the hub yet"))
            return
        }
        reads += 1
        let read = reads
        do {
            let state = try await api.outboundMessagesState()
            guard read == reads else { return }
            enabled = state.agentCommunication
            availability = .ready
            if let approvalID = state.approvalID {
                pendingApprovalID = approvalID
                notice = .pending
                startPolling(approvalID)
            } else {
                stopPolling()
                pendingApprovalID = nil
                if !preserveNotice, notice == .pending {
                    notice = nil
                }
            }
        } catch {
            guard read == reads, !error.isCancellation else { return }
            if let status = (error as? APIError)?.status {
                if status == 404 || status == 405 {
                    stopPolling()
                    pendingApprovalID = nil
                    availability = .unsupported
                    return
                }
                if status == 403 {
                    stopPolling()
                    pendingApprovalID = nil
                    availability = .forbidden
                    return
                }
            }
            let text = error.shown ?? String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]")
            if availability == .ready {
                notice = .failed(text)
            } else {
                availability = .failed(text)
            }
        }
    }

    func requestToggle(_ nextEnabled: Bool) async {
        guard availability == .ready, !isBusy, nextEnabled != enabled, let api else { return }
        submitting = true
        notice = .pending
        defer { submitting = false }
        do {
            let receipt = try await api.setAgentCommunication(nextEnabled)
            switch receipt.status {
            case .pending:
                if let approvalID = receipt.approvalID {
                    pendingApprovalID = approvalID
                    notice = .pending
                    startPolling(approvalID)
                } else {
                    notice = .failed(String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]"))
                    await load(preserveNotice: true)
                }
            case .unchanged:
                notice = nil
                await load()
            case .approved:
                notice = .saved
                await load(preserveNotice: true)
                onApproved?()
            case .declined:
                notice = .declined
                await load(preserveNotice: true)
            case .failed, .unknown:
                notice = .failed(String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]"))
                await load(preserveNotice: true)
            }
        } catch {
            guard !error.isCancellation else { return }
            if (error as? APIError)?.status == 403 {
                stopPolling()
                pendingApprovalID = nil
                availability = .forbidden
                return
            }
            let text = error.shown ?? String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]")
            notice = .failed(text)
            await load(preserveNotice: true)
        }
    }

    func checkPendingApproval() async {
        guard let approvalID = pendingApprovalID else {
            await load()
            return
        }
        _ = await pollOnce(approvalID)
    }

    private func startPolling(_ approvalID: String) {
        stopPolling()
        let intervalMs = pollIntervalMilliseconds
        let maxAttempts = maxPollAttempts
        pollTask = Task { [weak self] in
            var attempts = 0
            while !Task.isCancelled, attempts < maxAttempts {
                if attempts > 0, intervalMs > 0 {
                    try? await Task.sleep(for: .milliseconds(intervalMs))
                }
                guard !Task.isCancelled, let self, self.pendingApprovalID == approvalID else { return }
                let done = await self.pollOnce(approvalID)
                if done { return }
                attempts += 1
            }
            guard !Task.isCancelled, let self, self.pendingApprovalID == approvalID else { return }
            self.notice = .pending
        }
    }

    /// Returns `true` when the approval reached a terminal state (or is no longer pending).
    @discardableResult
    func pollOnce(_ approvalID: String) async -> Bool {
        guard let api, pendingApprovalID == approvalID else { return true }
        do {
            let receipt = try await api.outboundApprovalStatus(approvalID)
            guard pendingApprovalID == approvalID else { return true }
            switch receipt.status {
            case .pending:
                return false
            case .approved:
                stopPolling()
                pendingApprovalID = nil
                notice = .saved
                await load(preserveNotice: true)
                onApproved?()
                return true
            case .declined:
                stopPolling()
                pendingApprovalID = nil
                notice = .declined
                await load(preserveNotice: true)
                return true
            case .failed, .unknown, .unchanged:
                stopPolling()
                pendingApprovalID = nil
                notice = .failed(String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]"))
                await load(preserveNotice: true)
                return true
            }
        } catch {
            guard !error.isCancellation, pendingApprovalID == approvalID else { return true }
            if let status = (error as? APIError)?.status {
                if status == 404 {
                    stopPolling()
                    pendingApprovalID = nil
                    notice = .failed(String(localized: "Could not verify the setting. Refresh before trying again. [Agent Communication]"))
                    await load(preserveNotice: true)
                    return true
                }
                if status == 403 {
                    stopPolling()
                    pendingApprovalID = nil
                    availability = .forbidden
                    return true
                }
            }
            // Transient network/hub outage: keep polling while the card remains authoritative on the hub.
            return false
        }
    }
}

/// Scoped view model for reading and revoking active Agent communication grants on Settings, Task Detail, and Agent Info.
/// Freezes the selected Manager when loaded and strictly enforces `AgentCommunicationFilter`.
@Observable @MainActor final class AgentCommunicationGrantsModel {
    typealias Deps = AssistantDeps

    enum Failure: Equatable {
        case forbidden
        case unavailable(String)
    }

    private(set) var grants: [StandingAuthorization]?
    private(set) var unavailable = false
    private(set) var failure: Failure?
    private(set) var revoking: Set<String> = []
    @ObservationIgnored private var revoked: Set<String> = []
    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var client: APIClient?
    @ObservationIgnored private var activeScope: AgentCommunicationFilter = .all
    @ObservationIgnored private var activeManager: String?
    @ObservationIgnored private var reads = 0

    init(deps: Deps = .live) {
        self.deps = deps
    }

    func load(filter: AgentCommunicationFilter, manager: String? = nil, api overrideAPI: APIClient? = nil) async {
        let scopedClient = (overrideAPI ?? deps.api())?.scopedToManager(manager)
        if activeScope != filter || activeManager != manager || !sameClient(scopedClient) {
            activeScope = filter
            activeManager = manager
            client = scopedClient
            grants = nil
            failure = nil
            unavailable = false
            revoked = []
        }
        guard let api = client else {
            failure = .unavailable(String(localized: "Not connected to the hub yet"))
            return
        }
        reads += 1
        let read = reads
        do {
            let list = try await api.standingAuthorizations()
            guard read == reads else { return }
            let matched = AgentCommunicationFilter.filter(list.authorizations, by: filter)
            grants = matched.filter { !revoking.contains($0.id) && !revoked.contains($0.id) }
            failure = nil
            unavailable = false
        } catch {
            guard read == reads, !error.isCancellation else { return }
            if let status = (error as? APIError)?.status {
                if status == 403 {
                    grants = nil
                    failure = .forbidden
                    unavailable = true
                    return
                }
                if status == 404 || status == 405 {
                    grants = []
                    failure = nil
                    unavailable = true
                    return
                }
            }
            let text = error.shown ?? String(localized: "Can't reach the hub")
            if grants != nil {
                deps.toast(Toast(String(localized: "Didn't refresh: \(text)"), style: .error))
            } else {
                failure = .unavailable(text)
            }
        }
    }

    func revoke(_ grant: StandingAuthorization) async {
        guard let api = client, var list = grants, let index = list.firstIndex(where: { $0.id == grant.id }),
              !revoking.contains(grant.id) else { return }
        list.remove(at: index)
        grants = list
        revoking.insert(grant.id)
        defer { revoking.remove(grant.id) }
        do {
            try await api.revokeStandingAuthorization(grant.id)
            revoked.insert(grant.id)
            deps.toast(Toast(String(localized: "Authorization revoked"), style: .success))
        } catch {
            if (error as? APIError)?.status == 404 {
                revoked.insert(grant.id)
                return
            }
            if var current = grants, !current.contains(where: { $0.id == grant.id }) {
                current.insert(grant, at: min(index, current.count))
                grants = current
            }
            deps.toast(Toast(String(localized: "Couldn't revoke this authorization. It's still in effect. Check the connection and try again."), style: .error))
        }
    }

    private func sameClient(_ other: APIClient?) -> Bool {
        guard let client, let other else { return client == nil && other == nil }
        return client.sameSettingsScope(as: other)
    }
}
