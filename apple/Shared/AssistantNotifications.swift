import Foundation
import PersonaWire

/// One record returned by `GET /api/v1/assistant/notifications` (`notify_user` alert or `routine_push`).
nonisolated struct AssistantNotification: Codable, Equatable, Sendable, Identifiable {
    var id: String
    var kind: String
    var source: String?
    var title: String
    var body: String?
    var at: String
    var machineID: String?
    var sessionID: String?
    var conversationTitle: String?
    var todoID: String?
    var taskID: String?
    var taskTitle: String?
    var runID: String?
    var runStatus: String?
    var runPhase: String?
    var originMachineID: String?
    var originSessionID: String?
    var space: String?
    var held: Bool?
    var heldReason: String?

    var isHeld: Bool { held == true }

    enum CodingKeys: String, CodingKey {
        case id, kind, source, title, body, at, space, held
        case machineID = "machine_id"
        case sessionID = "session_id"
        case conversationTitle = "conversation_title"
        case todoID = "todo_id"
        case taskID = "task_id"
        case taskTitle = "task_title"
        case runID = "run_id"
        case runStatus = "run_status"
        case runPhase = "run_phase"
        case originMachineID = "origin_machine_id"
        case originSessionID = "origin_session_id"
        case heldReason = "held_reason"
    }

    init(id: String, kind: String = "notify_user", source: String? = nil, title: String = "", body: String? = nil,
         at: String = "", machineID: String? = nil, sessionID: String? = nil, conversationTitle: String? = nil,
         todoID: String? = nil, taskID: String? = nil, taskTitle: String? = nil, runID: String? = nil,
         runStatus: String? = nil, runPhase: String? = nil, originMachineID: String? = nil, originSessionID: String? = nil,
         space: String? = nil, held: Bool? = nil, heldReason: String? = nil) {
        self.id = id
        self.kind = kind
        self.source = source
        self.title = title
        self.body = body
        self.at = at
        self.machineID = machineID
        self.sessionID = sessionID
        self.conversationTitle = conversationTitle
        self.todoID = todoID
        self.taskID = taskID
        self.taskTitle = taskTitle
        self.runID = runID
        self.runStatus = runStatus
        self.runPhase = runPhase
        self.originMachineID = originMachineID
        self.originSessionID = originSessionID
        self.space = space
        self.held = held
        self.heldReason = heldReason
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? "notify_user"
        source = try? c.decodeIfPresent(String.self, forKey: .source)
        title = (try? c.decodeIfPresent(String.self, forKey: .title)) ?? ""
        body = try? c.decodeIfPresent(String.self, forKey: .body)
        at = (try? c.decodeIfPresent(String.self, forKey: .at)) ?? ""
        machineID = try? c.decodeIfPresent(String.self, forKey: .machineID)
        sessionID = try? c.decodeIfPresent(String.self, forKey: .sessionID)
        conversationTitle = try? c.decodeIfPresent(String.self, forKey: .conversationTitle)
        todoID = try? c.decodeIfPresent(String.self, forKey: .todoID)
        taskID = try? c.decodeIfPresent(String.self, forKey: .taskID)
        taskTitle = try? c.decodeIfPresent(String.self, forKey: .taskTitle)
        runID = try? c.decodeIfPresent(String.self, forKey: .runID)
        runStatus = try? c.decodeIfPresent(String.self, forKey: .runStatus)
        runPhase = try? c.decodeIfPresent(String.self, forKey: .runPhase)
        originMachineID = try? c.decodeIfPresent(String.self, forKey: .originMachineID)
        originSessionID = try? c.decodeIfPresent(String.self, forKey: .originSessionID)
        space = try? c.decodeIfPresent(String.self, forKey: .space)
        held = try? c.decodeIfPresent(Bool.self, forKey: .held)
        heldReason = try? c.decodeIfPresent(String.self, forKey: .heldReason)
    }
}

/// Answer of `GET /api/v1/assistant/notifications`. Malformed records are skipped without hiding valid siblings.
nonisolated struct AssistantNotificationsResponse: Decodable, Sendable {
    var notifications: [AssistantNotification]

    enum CodingKeys: String, CodingKey { case notifications }

    init(notifications: [AssistantNotification] = []) {
        self.notifications = notifications
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        notifications = ((try? c.decodeIfPresent([Lossy<AssistantNotification>].self, forKey: .notifications)) ?? nil)?
            .compactMap(\.value) ?? []
    }
}

/// Plain-language reason a held notification stayed silent. Maps wire `held_reason` values without exposing internal terms.
nonisolated enum AssistantNotificationHeldReason: Equatable, Hashable, Sendable, CaseIterable {
    case notOwnerAction
    case quoteUnverified
    case quoteUsed
    case briefing
    case silent
    case dedup12h
    case fragmentBatch
    case immersive
    case quiet
    case deepDeferred
    case generic

    /// Resolves a server `held` / `held_reason` pair. Non-held notifications return `nil`.
    static func resolve(held: Bool, reason: String?) -> AssistantNotificationHeldReason? {
        guard held else { return nil }
        switch reason?.trimmingCharacters(in: .whitespacesAndNewlines) {
        case "decision_gate_not_owner_action": return .notOwnerAction
        case "decision_gate_quote_unverified": return .quoteUnverified
        case "decision_gate_quote_used": return .quoteUsed
        case "ln_p1_held": return .briefing
        case "ln_p2_silent": return .silent
        case "ln_dedup_12h": return .dedup12h
        case "attn_fragment_batch": return .fragmentBatch
        case "attn_immersive_held": return .immersive
        case "attn_quiet_held": return .quiet
        case "attn_deep_deferred": return .deepDeferred
        default: return .generic
        }
    }

    var localizedResource: LocalizedStringResource {
        switch self {
        case .notOwnerAction:
            "No action needed from you, so it didn't ring [Notifications]"
        case .quoteUnverified:
            "Couldn't verify your one-time reminder request, so it didn't ring [Notifications]"
        case .quoteUsed:
            "Your one-time reminder was already used, so it didn't ring [Notifications]"
        case .briefing:
            "Held for your briefing, so it didn't ring [Notifications]"
        case .silent:
            "Kept silent [Notifications]"
        case .dedup12h:
            "A similar alert already rang in the last 12 hours [Notifications]"
        case .fragmentBatch:
            "Batched for later during short breaks [Notifications]"
        case .immersive:
            "Held while you're focused on something else [Notifications]"
        case .quiet:
            "Held for later during quiet mode [Notifications]"
        case .deepDeferred:
            "Deferred until you have time to focus [Notifications]"
        case .generic:
            "Didn't ring [Notifications]"
        }
    }
}

nonisolated enum AssistantNotificationDestination: Equatable, Sendable {
    case conversation(machineID: String, sessionID: String)
    case sourceConversation(machineID: String, sessionID: String)
    case session(group: String, machineID: String, sessionID: String)
    case todo(String)
    case url(URL)
}

/// Pre-derived row data so SwiftUI views render without sorting, filtering, or date parsing in `body`.
nonisolated struct AssistantNotificationEntry: Identifiable, Equatable, Sendable {
    var id: String
    var record: AssistantNotification?
    var intercept: PushIntercept?
    var date: Date?
    var title: String
    var summary: String?
    var extraLines: [String]
    var sourceLabel: String?
    var isRoutine: Bool
    var heldReason: AssistantNotificationHeldReason?
    var destination: AssistantNotificationDestination?

    init(id: String, record: AssistantNotification? = nil, intercept: PushIntercept? = nil, date: Date?,
         title: String, summary: String? = nil, extraLines: [String] = [], sourceLabel: String? = nil,
         isRoutine: Bool = false,
         heldReason: AssistantNotificationHeldReason? = nil, destination: AssistantNotificationDestination? = nil) {
        self.id = id
        self.record = record
        self.intercept = intercept
        self.date = date
        self.title = title
        self.summary = summary
        self.extraLines = extraLines
        self.sourceLabel = sourceLabel
        self.isRoutine = isRoutine
        self.heldReason = heldReason
        self.destination = destination
    }
}

nonisolated enum AssistantNotificationsLogic {
    /// Window for matching a hub `/api/v1/push/intercepts` entry against the same push recorded in
    /// `/api/v1/assistant/notifications` (the assistant logs milliseconds after the hub grades the push, and the hub
    /// may merge same-minute P1 conclusion pushes).
    private static let dedupeWindowSeconds: TimeInterval = 120

    private static func trimmed(_ value: String?) -> String? {
        guard let value else { return nil }
        let clean = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return clean.isEmpty ? nil : clean
    }

    private static func normalizedReason(_ value: String?) -> String {
        (value ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private static func relatedTodoID(_ relatedKey: String?) -> String? {
        guard let related = trimmed(relatedKey), related.hasPrefix("todo:") else { return nil }
        let rest = related.dropFirst("todo:".count)
        let id = rest.split(whereSeparator: { $0 == "@" || $0 == ":" }).first.map(String.init)
        return trimmed(id)
    }

    private static func interceptDestination(_ record: PushIntercept, knownTodoIDs: Set<String>) -> AssistantNotificationDestination? {
        guard let target = PushInterceptsLogic.destination(record, knownTodoIDs: knownTodoIDs) else { return nil }
        switch target {
        case .todo(let id): return .todo(id)
        case .session(let group, let machineID, let sessionID):
            return .session(group: group, machineID: machineID, sessionID: sessionID)
        case .url(let url): return .url(url)
        }
    }

    static func destination(for record: AssistantNotification, defaultMachineID: String? = nil) -> AssistantNotificationDestination? {
        if let sessionID = trimmed(record.sessionID),
           let machineID = trimmed(record.machineID) ?? trimmed(defaultMachineID) {
            return .conversation(machineID: machineID, sessionID: sessionID)
        }
        if let originSessionID = trimmed(record.originSessionID),
           let originMachineID = trimmed(record.originMachineID) {
            return .sourceConversation(machineID: originMachineID, sessionID: originSessionID)
        }
        if let todoID = trimmed(record.todoID) {
            return .todo(todoID)
        }
        return nil
    }

    static func entries(from records: [AssistantNotification], defaultMachineID: String? = nil) -> [AssistantNotificationEntry] {
        var seen: Set<String> = []
        var out: [AssistantNotificationEntry] = []
        out.reserveCapacity(records.count)
        for rec in records {
            let id = rec.id.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !id.isEmpty, seen.insert(id).inserted else { continue }
            let title = trimmed(rec.title) ?? trimmed(rec.taskTitle) ?? trimmed(rec.conversationTitle) ?? ""
            let summary = trimmed(rec.body)
            // The task's name before its conversation's title, which is the task's prompt; none when it only repeats the
            // title (the row then says what kind of notification it is).
            let source = trimmed(rec.taskTitle) ?? trimmed(rec.conversationTitle)
            let sourceLabel = source == title ? nil : source
            out.append(AssistantNotificationEntry(
                id: id,
                record: rec,
                date: JSON.parseDate(rec.at),
                title: title,
                summary: summary,
                sourceLabel: sourceLabel,
                isRoutine: rec.kind == "routine_push",
                heldReason: AssistantNotificationHeldReason.resolve(held: rec.isHeld, reason: rec.heldReason),
                destination: destination(for: rec, defaultMachineID: defaultMachineID)
            ))
        }
        return sorted(out)
    }

    /// Combines `/api/v1/assistant/notifications` with today's `/api/v1/push/intercepts` when Low-Distraction Mode is on.
    /// Hub intercepts that duplicate a held assistant notification (unhandled or already handled) are omitted so the same
    /// alert never appears twice, while hub-only intercepts (e.g. finished agents, task results, "Please verify") stay
    /// visible with their plain-language held reasons and `PushInterceptsLogic.destination` links.
    static func merge(
        notifications: [AssistantNotification],
        intercepts: [PushIntercept],
        includeIntercepts: Bool,
        now: Date = .now,
        calendar: Calendar = .current,
        defaultMachineID: String? = nil,
        knownTodoIDs: Set<String> = [],
        shownManager: String? = nil,
        defaultManager: String? = nil
    ) -> [AssistantNotificationEntry] {
        var out = entries(from: notifications, defaultMachineID: defaultMachineID)
        guard includeIntercepts, !intercepts.isEmpty else { return out }

        let heldNotifs: [(record: AssistantNotification, date: Date, reason: String, title: String, body: String)] = notifications.compactMap { rec in
            guard rec.isHeld, let date = JSON.parseDate(rec.at) else { return nil }
            return (
                record: rec,
                date: date,
                reason: normalizedReason(rec.heldReason),
                title: PushInterceptsLogic.oneLine(rec.title),
                body: PushInterceptsLogic.oneLine(rec.body)
            )
        }

        let shownMgr = trimmed(shownManager)
        let defaultMgr = trimmed(defaultManager)
        var occurrences: [String: Int] = [:]

        for rec in intercepts {
            let reason = normalizedReason(rec.reason)
            guard !reason.isEmpty,
                  rec.level.isEmpty || rec.level == "P0" || rec.level == "P1" || rec.level == "P2",
                  let date = JSON.parseDate(rec.at),
                  calendar.isDate(date, inSameDayAs: now) else { continue }

            // Multi-manager scope: when viewing a specific manager, keep global (manager-less) and that manager's intercepts.
            if let recMgr = trimmed(rec.manager), let targetMgr = shownMgr ?? defaultMgr, recMgr != targetMgr {
                continue
            }

            let primary = [rec.title, rec.summary].lazy.map(PushInterceptsLogic.oneLine).first { !$0.isEmpty } ?? ""
            let bodyText = PushInterceptsLogic.oneLine(rec.body)
            let alsoTitles = (rec.also ?? []).map(PushInterceptsLogic.oneLine).filter { !$0.isEmpty }

            let primaryCovered = isCovered(title: primary, body: bodyText, intercept: rec, date: date, reason: reason, by: heldNotifs)
            let remainingAlso = alsoTitles.filter { extra in
                !isCovered(title: extra, body: "", intercept: rec, date: date, reason: reason, by: heldNotifs)
            }

            if primaryCovered && remainingAlso.isEmpty {
                continue
            }

            let displayTitle: String
            let displaySummary: String?
            let extraLines: [String]
            if primaryCovered {
                displayTitle = remainingAlso.first ?? ""
                displaySummary = nil
                extraLines = Array(remainingAlso.dropFirst())
            } else if !primary.isEmpty {
                displayTitle = primary
                displaySummary = (!bodyText.isEmpty && bodyText != primary) ? bodyText : nil
                extraLines = remainingAlso
            } else {
                displayTitle = bodyText
                displaySummary = nil
                extraLines = remainingAlso
            }

            let base = [rec.at, rec.level, rec.reason, rec.relatedKey ?? "", rec.manager ?? ""].joined(separator: "\u{1e}")
            let occurrence = occurrences[base] ?? 0
            occurrences[base] = occurrence + 1
            let rowID = occurrence == 0 ? "intercept:\(base)" : "intercept:\(base)#\(occurrence)"

            out.append(AssistantNotificationEntry(
                id: rowID,
                record: nil,
                intercept: rec,
                date: date,
                title: displayTitle,
                summary: displaySummary,
                extraLines: extraLines,
                sourceLabel: nil,
                isRoutine: false,
                heldReason: AssistantNotificationHeldReason.resolve(held: true, reason: rec.reason),
                destination: interceptDestination(rec, knownTodoIDs: knownTodoIDs)
            ))
        }

        return sorted(out)
    }

    private static func isCovered(
        title: String,
        body: String,
        intercept: PushIntercept,
        date: Date,
        reason: String,
        by heldNotifs: [(record: AssistantNotification, date: Date, reason: String, title: String, body: String)]
    ) -> Bool {
        let recSession = trimmed(intercept.sessionID)
        let recMachine = trimmed(intercept.machineID)
        let recTodo = trimmed(intercept.todoID) ?? relatedTodoID(intercept.relatedKey)

        for notif in heldNotifs {
            guard abs(notif.date.timeIntervalSince(date)) <= dedupeWindowSeconds else { continue }
            if !notif.reason.isEmpty && notif.reason != reason { continue }

            let notifSession = trimmed(notif.record.sessionID)
            let notifMachine = trimmed(notif.record.machineID)
            let notifTodo = trimmed(notif.record.todoID)

            // Reject if both records name conflicting sessions or conflicting to-dos.
            if let rs = recSession, let ns = notifSession {
                if rs != ns { continue }
                if let rm = recMachine, let nm = notifMachine, rm != nm { continue }
            }
            if let rt = recTodo, let nt = notifTodo, rt != nt { continue }

            let sameSession = recSession != nil && recSession == notifSession
                && (recMachine == nil || notifMachine == nil || recMachine == notifMachine)
            let sameTodo = recTodo != nil && recTodo == notifTodo
            let sameTarget = sameSession || sameTodo

            if !title.isEmpty && !notif.title.isEmpty && title == notif.title {
                return true
            }
            if sameTarget && !body.isEmpty && !notif.body.isEmpty {
                if body == notif.body { return true }
                if body.hasSuffix("…") && notif.body.hasPrefix(String(body.dropLast())) { return true }
            }
        }
        return false
    }

    private static func sorted(_ entries: [AssistantNotificationEntry]) -> [AssistantNotificationEntry] {
        entries.sorted { a, b in
            let ta = a.date ?? .distantPast
            let tb = b.date ?? .distantPast
            if ta != tb { return ta > tb }
            return a.id > b.id
        }
    }
}

extension APIClient {
    func assistantNotifications(limit: Int = 150) async throws -> AssistantNotificationsResponse {
        try await getDecodedOffMain("/api/v1/assistant/notifications", query: ["limit": "\(limit)"])
    }
}
