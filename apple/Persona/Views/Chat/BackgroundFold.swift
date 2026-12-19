import Foundation
import PersonaKit
import PersonaWire

/// Category of a folded background activity in the unified summary row (Web Phase 2A parity). Unknown server
/// category kinds from a newer hub fall back to `.notice`.
nonisolated enum BackgroundFoldCategory: String, CaseIterable, Hashable, Sendable {
    case supervision
    case conversation
    case patrol
    case scheduledTask = "scheduled_task"
    case internalReview = "internal_review"
    case settledApproval = "settled_approval"
    case extensionKind = "extension"
    case notice
    case autoForward = "auto_forward"
    case autoRouted = "auto_routed"
    case autoSection = "auto_section"

    init(kind: String) {
        self = BackgroundFoldCategory(rawValue: kind) ?? .notice
    }

    var title: String {
        switch self {
        case .supervision: String(localized: "Supervision [Background Fold]")
        case .conversation: String(localized: "Conversation sync [Background Fold]")
        case .patrol: String(localized: "Patrol [Background Fold]")
        case .scheduledTask: String(localized: "Scheduled task [Background Fold]")
        case .internalReview: String(localized: "Internal review [Background Fold]")
        case .settledApproval: String(localized: "Settled approval [Background Fold]")
        case .extensionKind: String(localized: "Extension [Background Fold]")
        case .notice: String(localized: "Task notice [Background Fold]")
        case .autoForward: String(localized: "Auto-forward [Background Fold]")
        case .autoRouted: String(localized: "Auto-routed [Background Fold]")
        case .autoSection: String(localized: "Auto section [Background Fold]")
        }
    }
}

/// Live pending approval/decision/plan identifiers that keep active cards fail-visible while settled approval rounds
/// collapse into the unified background summary.
nonisolated struct BackgroundFoldPending: Equatable, Sendable {
    var toolUseIDs: Set<String> = []
    var interactionIDs: Set<String> = []
    var planIDs: Set<String> = []

    static let none = BackgroundFoldPending()
}

/// Loading, failure or load-more state of one server-side background fold expanded lazily in place.
nonisolated enum BackgroundFoldNotice: Equatable, Sendable {
    case loading
    case failed(String)
    case more(nextFrom: Int)
}

/// One member of a unified background fold row: a client background round, a server `KindFold(scope="background")`
/// placeholder, or an automated background feed receipt.
enum BackgroundFoldMember {
    case round(ChatLine)
    case serverFold(Item)
    case feed(FeedItem)
}

/// Total count, category breakdown and precomputed localized title for one unified background fold row (P4: rendered
/// outside a view body).
struct BackgroundFoldSummary: Equatable {
    struct Part: Equatable {
        var category: BackgroundFoldCategory
        var count: Int
    }

    var total: Int
    var parts: [Part]
    var live: Bool
    var title: String

    static func make(members: [BackgroundFoldMember], live: Bool) -> BackgroundFoldSummary {
        var counts: [BackgroundFoldCategory: Int] = [:]
        var total = 0
        for member in members {
            switch member {
            case .round(let line):
                let category = line.backgroundCategory ?? .supervision
                counts[category, default: 0] += 1
                total += 1
            case .serverFold(let item):
                let fold = item.fold
                let rounds = fold?.roundCount ?? 1
                total += rounds
                let categories = (fold?.categories ?? []).filter { $0.count > 0 }
                if categories.isEmpty {
                    counts[.supervision, default: 0] += rounds
                } else {
                    for entry in categories {
                        counts[BackgroundFoldCategory(kind: entry.kind), default: 0] += entry.count
                    }
                }
            case .feed(let item):
                let category: BackgroundFoldCategory =
                    item.inboxForwardStatus != nil || (item.text ?? "").hasPrefix("Inbox auto-forward (")
                    ? .autoForward : .autoRouted
                counts[category, default: 0] += 1
                total += 1
            }
        }
        let parts = BackgroundFoldCategory.allCases.compactMap { category in
            counts[category].map { Part(category: category, count: $0) }
        }
        let title: String
        if live {
            title = total == 1
                ? String(localized: "Working in the background · 1 report [Background Fold]")
                : String(localized: "Working in the background · \(total) reports [Background Fold]")
        } else if total == 1, let only = parts.first {
            title = String(localized: "Background report · \(only.category.title) [Background Fold]")
        } else {
            let breakdown = parts
                .map { String(localized: "\($0.category.title) \($0.count) [Background Fold]") }
                .joined(separator: " · ")
            title = String(localized: "Background reports · \(total) (\(breakdown)) [Background Fold]")
        }
        return BackgroundFoldSummary(total: total, parts: parts, live: live, title: title)
    }
}

/// Classification and fail-visible boundaries for full background folding (Web `main-chat-fold.ts` Phase 2A).
nonisolated enum BackgroundFoldPolicy {
    struct Evaluation: Equatable {
        /// Keep the round expanded for the owner: active pending card, urgent call, owner flags, terminal error or refusal.
        var failVisible: Bool
        /// Fold even when the older visibility rule would keep a reply shown (settled approval, explicit P1 background news).
        var forceFold: Bool
        var category: BackgroundFoldCategory?
    }

    /// Tool calls the Persona assistant makes, reading through `persona_call` / `persona_tool_call` wrappers.
    private static func personaCall(_ use: Item) -> (name: String, input: JSONValue?)? {
        let folded = HubNaming.foldedPersonaTool(use.toolName, input: use.toolInput)
        guard let name = HubNaming.barePersonaTool(folded?.name ?? use.toolName) else { return nil }
        return (name, folded?.input ?? use.toolInput)
    }

    private static func isBackgroundFoldableTool(_ name: String) -> Bool {
        switch name {
        case "urgent_call", "ask_user", "task_plan", "notify_user", "supervision_finish", "task_review", "ask_escalate":
            true
        default:
            false
        }
    }

    /// A terminal model refusal, interruption or non-retrying API error notice: the round must stay visible.
    static func terminalNotice(_ item: Item) -> Bool {
        if item.modelRefusal != nil { return true }
        if isTurnInterrupt(item) { return true }
        guard item.kind == .notice, item.task == nil, item.wake != true, let raw = item.text else { return false }
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return false }
        if text == "Interrupted" || text == "中断しました" || text == "已中断" { return true } // i18n-ignore: transcript markers
        guard !text.hasSuffix("（正在重试）") else { return false } // i18n-ignore: transcript marker
        return APIErrorInfo.parse(text) != nil
    }

    /// Evaluates one completed or running round for full folding.
    static func evaluate(_ items: [Item], results: [String: Item], source: MessageSource?,
                         pending: BackgroundFoldPending? = nil) -> Evaluation {
        if items.contains(where: { $0.fold?.supervisionUser == true || $0.supervisionUser == true }) {
            return Evaluation(failVisible: true, forceFold: false, category: nil)
        }
        if source?.ownerVisible == true {
            return Evaluation(failVisible: true, forceFold: false, category: nil)
        }
        if items.contains(where: terminalNotice) {
            return Evaluation(failVisible: true, forceFold: false, category: nil)
        }
        if items.contains(where: { item in
            guard let injected = Injected.of(item), injected.isSupervision else { return false }
            return injected.level == "user"
        }) {
            return Evaluation(failVisible: true, forceFold: false, category: nil)
        }
        var settled = false
        var forceFold = false
        for use in items where use.kind == .toolUse {
            guard let call = personaCall(use), isBackgroundFoldableTool(call.name) else { continue }
            let result = use.toolUseID.flatMap { results[$0] }
            switch call.name {
            case "urgent_call":
                return Evaluation(failVisible: true, forceFold: false, category: nil)
            case "ask_user":
                if result == nil { return Evaluation(failVisible: true, forceFold: false, category: nil) }
                if let id = use.toolUseID, pending?.toolUseIDs.contains(id) == true {
                    return Evaluation(failVisible: true, forceFold: false, category: nil)
                }
                if let id = Supervision.receipt(result)?["interaction_id"]?.string, pending?.interactionIDs.contains(id) == true {
                    return Evaluation(failVisible: true, forceFold: false, category: nil)
                }
                if result?.isError != true {
                    settled = true
                    forceFold = true
                }
            case "task_plan":
                if result == nil { return Evaluation(failVisible: true, forceFold: false, category: nil) }
                let receipt = Supervision.receipt(result)
                let planID = receipt?["plan_id"]?.string ?? receipt?["id"]?.string
                if let planID, pending?.planIDs.contains(planID) == true {
                    return Evaluation(failVisible: true, forceFold: false, category: nil)
                }
                if result?.isError != true {
                    settled = true
                    forceFold = true
                }
            default:
                if result?.isError == true { continue }
                switch call.name {
                case "notify_user":
                    let p1 = call.input?["push_level"]?.string == "P1"
                    let quote = call.input?["owner_quote"]?.string?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                    if p1 && quote.isEmpty {
                        forceFold = true
                    } else {
                        return Evaluation(failVisible: true, forceFold: false, category: nil)
                    }
                case "supervision_finish":
                    let requested = call.input?["visibility"]?.string == "user"
                    let recorded = Supervision.receipt(result ?? use)?["visibility"]?.string == "user"
                    if requested || recorded {
                        return Evaluation(failVisible: true, forceFold: false, category: nil)
                    }
                case "task_review":
                    let verdict = call.input?["verdict"]?.string
                    if verdict == "needs_user" {
                        return Evaluation(failVisible: true, forceFold: false, category: nil)
                    }
                    if verdict == "accepted" {
                        let userCheck = call.input?["user_check"]?.bool == true
                        let background = Supervision.receipt(result ?? use)?["background"]?.bool == true
                        if userCheck || !background {
                            return Evaluation(failVisible: true, forceFold: false, category: nil)
                        }
                    }
                case "ask_escalate":
                    if Supervision.receipt(result)?["background"]?.bool != true {
                        return Evaluation(failVisible: true, forceFold: false, category: nil)
                    }
                default:
                    break
                }
            }
        }
        if settled {
            return Evaluation(failVisible: false, forceFold: true, category: .settledApproval)
        }
        return Evaluation(failVisible: false, forceFold: forceFold, category: category(items, source))
    }

    /// The category a foldable round collapses under; nil keeps it visible (unknown provenance or unmarked notice).
    static func category(_ items: [Item], _ source: MessageSource?) -> BackgroundFoldCategory? {
        if let source {
            switch source.kind {
            case "supervision": return .supervision
            case "conversation": return .conversation
            case "patrol", "followup": return .patrol
            case "scheduled_task": return .scheduledTask
            case "extension": return .extensionKind
            case "notice": return .notice
            default: break
            }
        }
        let injected = items.lazy.compactMap { Injected.of($0) }.first
        if let injected {
            if injected.isSupervision { return .supervision }
            switch injected.kind {
            case "extension_event": return injected.state == "info" ? .extensionKind : nil
            case "task_notice": return injected.state == "done" ? .notice : nil
            case "followup": return .patrol
            default: break
            }
        }
        return nil
    }
}

extension ChatLine {
    /// The first supervision round carried by a background group (or this line when it is one), for navigation and tests.
    var backgroundMemberRound: ChatLine? {
        switch content {
        case .supervision:
            return self
        case .backgroundGroup(_, let members, _, _):
            for member in members {
                if case .round(let round) = member { return round }
            }
            return nil
        default:
            return nil
        }
    }
}
