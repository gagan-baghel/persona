import Foundation
import PersonaWire

// The To-dos page's sections (#3206, docs/assistant/todo-status-sop.md): each to-do's place comes from real signals only —
// its agents' sessions (alive, running, asking), its PR / delivery state, the latest task_review verdict and when it last
// moved — never from what an agent says about itself. The rules are the SOP's decision table, in its order; the first that
// holds wins. Mirrors web/src/lib/todo-triage.ts (and Android's TodoTriage.kt): a change to the rules changes all three.

/// The cases are in the page's order (#5707): what the owner has to act on, the unfinished work, what just finished, what
/// finished and was seen but nobody closed (#19378), then the folded ones, Done last. A merged row is led by its member in
/// the first of these.
nonisolated enum TodoSection: String, CaseIterable, Sendable {
    /// Something only the owner can move: an answer, an approval, a decision, a retry.
    case waiting
    /// An agent is running on it now.
    case working
    /// Its work stopped at a pull request that is still open and nothing runs.
    case pr
    /// Open, recently active, none of the above.
    case other
    /// Fresh closed or accepted results, delivered work still waiting to be seen or accepted; unaccepted live has no timeout.
    case justDone = "just_done"
    /// An unsupervised finished turn the owner has seen since it moved, on a to-do nobody closed: open, drawn with the
    /// ordinary empty tick for the owner to check and close (rule 9a, #19378).
    case check
    /// A task with no activity for 48 hours and nothing running: titled Inactive, as on the web (#21668).
    case shelved
    /// Closed, accepted or superseded immediately; nothing open (a seen finished turn is in Check and Close, #19378).
    case done
    /// Cancelled, with its reason; never mixed into Done (#5732).
    case cancelled

    /// Shelved, Done and Cancelled start folded; unfinished to-dos stay open (#5707, #5732).
    var startsFolded: Bool { self == .shelved || self == .done || self == .cancelled }

    /// The section's header (the web's `todos.section_*`).
    var title: String {
        switch self {
        case .waiting: StateName.needsYou.text
        case .working: StateName.working.text
        case .justDone: StateName.justFinished.text
        case .check: String(localized: "Check and Close [To-do Sections]")
        case .pr: String(localized: "PR to Merge")
        case .other: String(localized: "Other Open")
        case .shelved: StateName.todoInactive
        case .done: String(localized: "Done [To-do Sections]")
        case .cancelled: String(localized: "Canceled")
        }
    }
    /// Closed concerns and mixed sections keep the ordinary Just finished wording; only unaccepted deliveries awaiting
    /// review use the more specific title, matching Android and the web (#5732).
    func title(rules: [TodoTriageRule]) -> String {
        if self == .justDone, !rules.isEmpty, rules.allSatisfy({ $0 == .finishedUnseen }) {
            return String(localized: "Delivered · Awaiting Review [To-do Sections]")
        }
        return title
    }
}

/// Open counts, shelved folds (no activity for 48 h, nothing running), closed is finished (`TodoTriageLogic.bucket`).
nonisolated enum TodoBucket: String, Sendable {
    case open, shelved, closed
}

/// Which SOP rule placed a to-do; the section follows from it.
nonisolated enum TodoTriageRule: String, Sendable {
    case failedStart = "failed_start", cancelled, superseded, agentAsks = "agent_asks", ownerDecides = "owner_decides", agentRunning = "agent_running"
    case closed, accepted, deployed, finishedUnseen = "finished_unseen", prOpen = "pr_open", seen, stale, rest
}

nonisolated struct TodoTriage: Equatable, Sendable {
    var section: TodoSection
    var rule: TodoTriageRule
    /// The last moment anything of it moved (distantPast when nothing says).
    var last: Date
}

/// The active or finished to-do covering a superseded failed start (#21809).
nonisolated struct TodoSupersededTarget: Equatable, Hashable, Sendable {
    var id: String
    var title: String
}

/// Calm status text and optional navigable target for a superseded failed start (#21809).
nonisolated struct TodoSupersededInfo: Equatable, Sendable {
    var todoID: String?
    var todoTitle: String?
    var text: String
}

/// One row of the list: related to-dos merged, led by the most urgent member.
nonisolated struct TodoTriageGroup: Identifiable, Sendable {
    /// The lead's id: stable while the lead stays.
    var key: String
    var section: TodoSection
    var lead: TodoItem
    /// Every member, the lead first, then by section and recency.
    var members: [TodoItem]
    /// Each member's triage, by id.
    var triage: [String: TodoTriage]
    var last: Date

    var id: String { key }
    /// The others under the lead ("N related").
    var related: [TodoItem] { Array(members.dropFirst()) }
}

nonisolated struct TodoTriageResult: Sendable {
    var sections: [TodoSection: [TodoTriageGroup]]
    /// To-dos (not rows) per section.
    var todoCounts: [TodoSection: Int]
    /// What the header calls open (`countsAsOpen`), shelved, and finished (closed, accepted or deployed).
    var open: Int
    var shelved: Int
    var finished: Int
    /// Cancelled to-dos, separate from completed (#5732).
    var cancelled: Int

    func groups(_ section: TodoSection) -> [TodoTriageGroup] { sections[section] ?? [] }
    var isEmpty: Bool { sections.values.allSatisfy(\.isEmpty) }
}

nonisolated enum TodoTriageLogic {
    /// Legacy raw sealed-compaction detection shared with the app and watch, which do not link PersonaKit.
    private static func unrecoverableLegacy(_ text: String?) -> Bool {
        let s = (text ?? "").lowercased()
        return s.contains("compacted natively") && s.contains("compaction is sealed") && s.contains("to that account")
    }

    /// No activity for this long, nothing of it running: shelved.
    static let shelveAfter: TimeInterval = 48 * 3600

    /// The Assistant Finished projection's recency window. Concern visibility uses justDoneAfter instead.
    static let justDone: TimeInterval = 24 * 3600

    /// A fresh closed concern stays visible for this long unless its report has been seen.
    static let justDoneAfter: TimeInterval = 24 * 3600

    /// How a to-do's linked agents stand, the way the web's `todoStatus` reads them: an open ask does not count here
    /// (rules 3 and 8 read it), unlike `TaskState(todo:agents:)`.
    enum AgentsStatus: Equatable, Sendable {
        case failed, done, notStarted, needsYou, interrupted, usageLimit, unread, working, waiting, followUp
    }

    static func agentsStatus(_ todo: TodoItem, lookup: TodosLogic.SessionLookup?, view: TodoSummary? = nil) -> AgentsStatus {
        if todo.failedToStart { return .failed }
        if todo.doneAt != nil { return .done }
        let active = todo.activeAgents
        if active.isEmpty {
            if !todo.isCancelled, let step = view?.activeStepTaskState {
                return step == .working ? .working : .waiting
            }
            return .notStarted
        }
        var interrupted = false, limit = false, unread = false, working = false, waiting = false
        for a in active {
            if let e = a.startError, !e.isEmpty { continue } // a failed start counts as stopped
            let s = lookup?(a.machineID, a.sessionID)
            let st = s?.state ?? .offline
            if st == .needsYou || s?.status == .blocked || (s?.pendingInteractions ?? 0) > 0 { return .needsYou }
            let stoppedWithError = (st == .unread || st == .idle) && !(s?.turnError ?? "").isEmpty
            let interruptingError = stoppedWithError && s?.work?.deferred != true
            if stoppedWithError, s?.turnErrorKind == "usage_limit" { limit = true }
            else if interruptingError, (s?.turnErrorKind == "unrecoverable" || s?.turnErrorCode == "compaction_sealed" ||
                unrecoverableLegacy(s?.turnError)) {
                interrupted = true
            }
            else if st == .working || s?.starting == true { working = true }
            else if active.count > 1, st != .working, s?.waitsToBeWoken == true { waiting = true }
            else if st != .needsYou, st != .unread, s?.work?.phase == "blocked", ["agent", "external", "transient"].contains(s?.work?.on ?? "") {
                waiting = true
            }
            else if interruptingError { interrupted = true }
            else if st == .unread { unread = true }
        }
        if interrupted, !working, !waiting, todo.supervision?.state != "parked" { return .interrupted }
        if limit { return .usageLimit }
        if unread { return .unread }
        if working { return .working }
        if waiting { return .waiting }
        return .followUp
    }

    /// The last moment the to-do or any of its agents moved: its own times, its supervision's (reviews, reports), its
    /// delivery and ask, and each linked agent's session. A restore from Shelved counts as a move.
    static func lastActivity(_ todo: TodoItem, lookup: TodosLogic.SessionLookup?, restoredAt: Date? = nil) -> Date {
        let sup = todo.supervision
        var times: [Date?] = [todo.updatedAt, todo.createdAt, todo.reopenedAt, todo.doneAt, sup?.updatedAt, sup?.progress?.at,
                              sup?.latestReview?.at, todo.delivery?.at, todo.ask.flatMap { JSON.parseDate($0.askedAt) }, restoredAt]
        for a in todo.agents where a.releasedAt == nil {
            if let s = lookup?(a.machineID, a.sessionID) { times += [s.updatedAt, s.stateSince] }
        }
        return times.compactMap { $0 }.max() ?? .distantPast
    }

    /// How long hub-read PR facts remain authoritative for triage, matching the web and Android.
    private static let prStatusFresh: TimeInterval = 15 * 60

    private static func normalizedPR(_ url: String?) -> String {
        (url ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "[#?].*$", with: "", options: .regularExpression)
            .replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
            .lowercased()
    }

    /// This task's PRs whose fresh facts say open and non-draft: the current URL first, then earlier PRs (#7935).
    static func openMergePRs(_ todo: TodoItem, now: Date) -> [TodoPRStatus] {
        func fresh(_ facts: TodoPRStatus) -> Bool {
            guard let checked = JSON.parseDate(facts.checkedAt ?? "") else { return false }
            let age = now.timeIntervalSince(checked)
            return age >= 0 && age <= prStatusFresh && facts.state == "open" && !facts.draft
        }
        var out: [TodoPRStatus] = []
        if let current = todo.prStatus, let prURL = todo.prURL,
           normalizedPR(prURL) == normalizedPR(current.url), fresh(current) {
            out.append(current)
        }
        for facts in todo.otherPRs ?? [] where normalizedPR(facts.url) != normalizedPR(todo.prURL) && fresh(facts) {
            out.append(facts)
        }
        return out
    }

    static func hasOpenPR(_ todo: TodoItem, now: Date) -> Bool {
        !openMergePRs(todo, now: now).isEmpty
    }

    /// A task (an agent was linked, or a conversation handed it out) with no due date ahead. The user's own to-dos
    /// without agents — reminders, errands — never shelve themselves. An open concern never shelves (#3582).
    static func shelvable(_ todo: TodoItem, now: Date, calendar: Calendar = .current) -> Bool {
        if todo.isConcern { return false }
        if let due = TodosLogic.dueBy(todo, calendar: calendar), due >= now { return false }
        return !todo.agents.isEmpty || !(todo.origin ?? "").isEmpty
    }

    /// The open ask, as the web reads it (`openAsk`): one with a verdict and a time.
    private static func openAsk(_ todo: TodoItem) -> TodoAsk? {
        guard let a = todo.ask, !(a.verdict ?? "").isEmpty, !a.askedAt.isEmpty else { return nil }
        return a
    }

    /// Got It files a finished turn only when no acceptance is still required. An open concern goes to Other open rather
    /// than Done after Seen and bypasses only the ordinary live-delivery restriction, never review or supervision (#5732, #3582).
    static func seenCanFile(_ todo: TodoItem) -> Bool {
        (todo.isConcern || todo.delivery?.state != "live") && todo.reviewState != .pendingReview && (todo.supervision?.supervisor ?? "").isEmpty
    }

    /// A to-do's section by the SOP's decision table, first match wins:
    ///
    ///  1. failedStart    the task's agent never started                    → Waiting on you, Done after 48 h;
    ///     superseded     … and a related to-do (its row) really finished   → Done immediately (#3713)
    ///  2. agentAsks      an agent asks (question, approval) or was cut off → Waiting on you
    ///  3. ownerDecides   review says needs_user, or an undismissed decision / "cannot" ask → Waiting on you
    ///  4. agentRunning   an agent is working or starting                   → Working
    ///  5. closed         done_at set                                       → Just finished for a fresh unseen report, Done otherwise
    ///  6. accepted       the latest review accepted it (even reopened)     → Done immediately
    ///  7. finishedUnseen its delivery is live, not accepted                → Delivered · awaiting review, no timeout
    ///  8. finishedUnseen an agent finished unseen, awaits review, or a done ask → Delivered · awaiting review
    ///  9. prOpen         its PR is open, nothing running                   → PR to merge (however old)
    /// 10. stale          a task with no activity for 48 h                  → Shelved (before 9a)
    ///  9a. seen          rule 8 without supervision, seen since it last moved, no PR open → Check and Close, open (#19378)
    /// 11. rest           anything else                                     → Other open
    ///
    /// Seen (#5707) files only an unsupervised finished turn, and never in Done: nobody closed it, so the owner checks and
    /// ticks it (#19378). A supervised task or an unaccepted live delivery remains awaiting review even after the owner
    /// opens it (#5732).
    static func triage(_ todo: TodoItem, lookup: TodosLogic.SessionLookup?, now: Date, restoredAt: Date? = nil,
                       superseded: Bool = false, calendar: Calendar = .current, view: TodoSummary? = nil) -> TodoTriage {
        let last = lastActivity(todo, lookup: lookup, restoredAt: restoredAt)
        let status = agentsStatus(todo, lookup: lookup, view: view)
        // Seen files an unsupervised finished turn (#5707), never a task that still needs acceptance (#5732).
        // Acceptance and ordinary closure are already Done; a fresh reported concern leaves Just finished once seen.
        let seen = { (at: Date) in todo.seenAt.map { $0 >= at } ?? false }
        let fresh = { (at: Date) in now.timeIntervalSince(at) < justDoneAfter && !seen(at) }
        let ask = openAsk(todo)
        let review = todo.reviewState
        // An open concern closes only with its report: nothing else files it with the finished ones (#3582).
        let concern = todo.isConcern && todo.doneAt == nil
        func at(_ s: TodoSection, _ r: TodoTriageRule) -> TodoTriage { TodoTriage(section: s, rule: r, last: last) }

        if todo.isCancelled { return at(.cancelled, .cancelled) }
        if status == .failed || view?.isSuperseded == true {
            // the same piece of work is covered by a related active or finished to-do (`supersededFailedStarts`): history, nothing to retry
            if superseded || view?.isSuperseded == true { return at(.done, .superseded) }
            if now.timeIntervalSince(last) < shelveAfter { return at(.waiting, .failedStart) }
            return concern ? at(.other, .rest) : at(.done, .failedStart)
        }
        if status == .needsYou || status == .interrupted { return at(.waiting, .agentAsks) }
        let ownerDelivery = todo.delivery?.waitsForOwner == true
        let ownerReview = review == .userCheck || !todo.decisionDismissed &&
            (review == .needsUser || ask?.outcome == "decide" || ask?.outcome == "cannot")
        if todo.doneAt == nil, ownerDelivery || ownerReview {
            return at(.waiting, .ownerDecides)
        }
        if status == .working || status == .waiting { return at(.working, .agentRunning) }
        if let doneAt = todo.doneAt {
            // A concern's unseen report stays in Just finished for 24 h; its rule remains Closed, not FinishedUnseen.
            return at(todo.isConcern && fresh(doneAt) ? .justDone : .done, .closed)
        }
        if !concern, todo.acceptanceStands {
            return at(.done, .accepted)
        }
        // Live is delivery, not acceptance: an unreviewed live task stays open and awaiting review, however old (#5732).
        // An open concern still waits for its own report instead (#3582).
        if !concern, todo.delivery?.state == "live" { return at(.justDone, .finishedUnseen) }
        let finished = status == .unread || review == .pendingReview || (ask != nil && (ask?.outcome ?? "").isEmpty)
            || ask?.outcome == "done"
        let acceptanceRequired = !seenCanFile(todo)
        // Parked open-PR work is not awaiting acceptance; keep it in PR to Merge, matching Android and the web (#5732).
        if finished, (!seen(last) || acceptanceRequired), todo.supervision?.state != "parked" { return at(.justDone, .finishedUnseen) }
        if hasOpenPR(todo, now: now) { return at(.pr, .prOpen) }
        // rule 10 before 9a: a seen finished turn nobody closed shelves after 48 h without a move, as any task does
        if shelvable(todo, now: now, calendar: calendar), now.timeIntervalSince(last) >= shelveAfter { return at(.shelved, .stale) }
        // 9a: seen since it last moved, no PR waits on the owner, and nobody closed it: open, for the owner to check and
        // tick (#19378); a concern is never filed with the finished ones while open
        if finished, !concern { return at(.check, .seen) }
        return at(.other, .rest)
    }

    /// When a to-do the triage filed with the finished ones (Just Finished or Done) finished: the moment its rule reads
    /// above — its close, its accepting review, its deploy — else its last move.
    /// The Assistant's Finished entry lists what finished less than `justDone` ago, seen or not (#10922; the web's
    /// `finishedAt`). `distantPast` when nothing says.
    static func finishedAt(_ todo: TodoItem, _ t: TodoTriage) -> Date {
        switch t.rule {
        case .closed: todo.doneAt ?? .distantPast
        case .accepted: todo.supervision?.latestReview?.at ?? .distantPast
        case .deployed: todo.delivery?.at ?? t.last
        case .finishedUnseen: todo.delivery?.state == "live" ? (todo.delivery?.at ?? t.last) : t.last
        case .superseded: todo.doneAt ?? t.last
        default: t.last
        }
    }

    /// Whether a to-do counts toward the header's open count: not closed, accepted or shelved. An unaccepted delivery
    /// still counts after being seen; only an unsupervised finished turn can be filed by Seen (#5707, #5732).
    static func countsAsOpen(_ todo: TodoItem, _ t: TodoTriage) -> Bool {
        // a failed start has done_at too (the hub ends it), yet while it waits on the owner it is theirs to retry: open
        if t.rule == .failedStart { return t.section == .waiting }
        if todo.doneAt != nil || t.section == .cancelled || t.section == .shelved || t.section == .done { return false }
        return t.rule != .accepted && t.rule != .deployed
    }

    /// Whether a to-do's checkbox shows it open (the web's `checksAsOpen`): not closed, or a failed start still waiting
    /// on the owner (rule 1), which the hub closed itself and the page counts as open (#3713). Ticking an open one closes
    /// it (done: for a failed start the hub clears its start error, so it moves to Just finished); unticking a closed
    /// one reopens it.
    static func checksAsOpen(_ todo: TodoItem, _ t: TodoTriage?, view: TodoSummary? = nil) -> Bool {
        if view?.isSuperseded == true { return false }
        if todo.failedToStart, t?.section == .done { return false }
        if todo.doneAt == nil { return true }
        return todo.failedToStart && t?.rule == .failedStart && t?.section == .waiting
    }

    /// `checksAsOpen` for a checkbox drawn outside the To-dos list (a meeting's action item, #6563), with the triage the
    /// list gives the to-do. Only a failed start needs it, so only then are `all` (whose active or finished work may
    /// have superseded it) and `lookup` read.
    static func checksAsOpen(_ todo: TodoItem, among all: () -> [TodoItem], lookup: () -> TodosLogic.SessionLookup?,
                             now: Date, calendar: Calendar = .current, views: [String: TodoSummary] = [:]) -> Bool {
        if views[todo.id]?.isSuperseded == true { return false }
        guard todo.failedToStart else { return todo.doneAt == nil }
        let t = triage(todo, lookup: lookup(), now: now,
                       superseded: supersededFailedStarts(all(), now: now, views: views).contains(todo.id),
                       calendar: calendar, view: views[todo.id])
        return checksAsOpen(todo, t, view: views[todo.id])
    }

    /// Where a to-do stands for every count of open work (#3331): the To-dos page's "Not done" and the assistant's
    /// Progress entry read this one rule, so the two numbers agree (the web's `todoBucket`).
    static func bucket(_ todo: TodoItem, lookup: TodosLogic.SessionLookup?, now: Date, restoredAt: Date? = nil,
                       superseded: Bool = false) -> TodoBucket {
        bucket(todo, triage(todo, lookup: lookup, now: now, restoredAt: restoredAt, superseded: superseded))
    }

    /// `bucket` from a triage already worked out (the assistant's trays need its section too: Just Finished, #8237).
    static func bucket(_ todo: TodoItem, _ t: TodoTriage) -> TodoBucket {
        if countsAsOpen(todo, t) { return .open }
        return t.section == .shelved ? .shelved : .closed
    }

    // MARK: Related to-dos

    /// The first issue number in a title, as the web's `/#(\d{2,7})\b/` finds it: "#" then 2–7 ASCII digits not followed
    /// by another word character.
    static func issueNumber(_ title: String) -> String? {
        let c = Array(title.unicodeScalars)
        let isDigit = { (u: Unicode.Scalar) in u >= "0" && u <= "9" }
        let isWord = { (u: Unicode.Scalar) in isDigit(u) || (u >= "a" && u <= "z") || (u >= "A" && u <= "Z") || u == "_" }
        var i = 0
        while i < c.count {
            if c[i] == "#" {
                var j = i + 1
                while j < c.count, isDigit(c[j]) { j += 1 }
                let n = j - i - 1
                if n >= 2, n <= 7, j == c.count || !isWord(c[j]) {
                    var out = String.UnicodeScalarView()
                    out.append(contentsOf: c[(i + 1)..<j])
                    return String(out)
                }
            }
            i += 1
        }
        return nil
    }

    /// Keys that identify the same piece of work across plans: the same PR, the same issue number in the title, or the
    /// same normalized title (six Unicode scalars or more). Unlike `relatedKeys`, this omits `plan_id` so an active
    /// sibling in a multi-task plan never masks an unrelated failed task in the same plan (#21809).
    static func workIdentityKeys(_ todo: TodoItem) -> [String] {
        var keys: [String] = []
        var pr = (todo.prURL ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if let cut = pr.firstIndex(where: { $0 == "#" || $0 == "?" }) { pr = String(pr[..<cut]) }
        while pr.hasSuffix("/") { pr.removeLast() }
        if !pr.isEmpty { keys.append("pr:" + pr.lowercased()) }
        if let issue = issueNumber(todo.title) { keys.append("issue:" + issue) }
        let drop = CharacterSet.whitespacesAndNewlines.union(.punctuationCharacters).union(.symbols)
        var scalars = String.UnicodeScalarView()
        scalars.append(contentsOf: todo.title.lowercased().unicodeScalars.filter { !drop.contains($0) })
        // long enough that two short generic titles ("test it") do not merge
        if scalars.count >= 6 { keys.append("title:" + String(scalars)) }
        return keys
    }

    /// The keys that make two to-dos the same piece of work: the same PR, the same issue number in the title, the same
    /// title once case, spaces and punctuation are dropped (six characters or more), or the same plan.
    static func relatedKeys(_ todo: TodoItem) -> [String] {
        var keys = workIdentityKeys(todo)
        if let plan = todo.planID, !plan.isEmpty { keys.append("plan:" + plan) }
        return keys
    }

    /// The row each to-do is in: the root of its related to-dos (union of shared keys), open and closed kept apart.
    /// An unsuperseded waiting failed start stays separate from closed/superseded rows (mirroring web's `relatedRoots`).
    static func relatedRoots(_ list: [TodoItem], placed: [String: TodoTriage]? = nil) -> [String: String] {
        var parent: [String: String] = Dictionary(list.map { ($0.id, $0.id) }, uniquingKeysWith: { a, _ in a })
        func find(_ id: String) -> String {
            var r = id
            while let p = parent[r], p != r { r = p }
            parent[id] = r
            return r
        }
        var owner: [String: String] = [:]
        for td in list {
            // An open concern has its own row and cannot join, directly or through another to-do (#3582).
            if td.isConcern && td.doneAt == nil { continue }
            let side: String
            if td.isCancelled {
                side = "x"
            } else if td.failedToStart {
                if let tr = placed?[td.id] {
                    side = countsAsOpen(td, tr) ? "f" : "c"
                } else {
                    side = td.doneAt != nil ? "c" : "f"
                }
            } else {
                side = td.doneAt != nil ? "c" : "o"
            }
            for k in relatedKeys(td) {
                let key = side + "|" + k
                if let other = owner[key] {
                    let a = find(td.id), b = find(other)
                    parent[a] = b
                } else {
                    owner[key] = td.id
                }
            }
        }
        var roots: [String: String] = [:]
        for td in list { roots[td.id] = find(td.id) }
        return roots
    }

    private static func isCancelledForSupersede(_ td: TodoItem, view: TodoSummary?) -> Bool {
        td.isCancelled || view?.reason == .canceled
    }

    private static func isFailedStartForSupersede(_ td: TodoItem, view: TodoSummary?) -> Bool {
        td.failedToStart || view?.reason == .failedStart || view?.isSuperseded == true
    }

    private static func isFinishedReplacement(_ td: TodoItem, view: TodoSummary?) -> Bool {
        !isCancelledForSupersede(td, view: view)
            && !isFailedStartForSupersede(td, view: view)
            && (td.doneAt != nil || view?.phase == .done)
    }

    private static func isSomedayForSupersede(_ td: TodoItem, view: TodoSummary?, now: Date?) -> Bool {
        if view?.section == .someday { return true }
        guard let until = td.somedayUntil else { return false }
        guard let now else { return true }
        return now < until
    }

    private static func isOpenReplacement(_ td: TodoItem, view: TodoSummary?, now: Date?) -> Bool {
        if isCancelledForSupersede(td, view: view)
            || isFailedStartForSupersede(td, view: view)
            || td.isConcern
            || isSomedayForSupersede(td, view: view, now: now) {
            return false
        }
        return td.doneAt == nil && view?.phase != .done
    }

    private static func betterSuperseding(_ a: TodoItem, _ b: TodoItem, views: [String: TodoSummary]) -> Bool {
        let ua = a.updatedAt ?? .distantPast
        let ub = b.updatedAt ?? .distantPast
        if ua != ub { return ua > ub }
        let aDone = isFinishedReplacement(a, view: views[a.id])
        let bDone = isFinishedReplacement(b, view: views[b.id])
        if aDone != bDone { return aDone }
        return a.id < b.id
    }

    /// Maps each superseded failed start's ID to its covering to-do's `(id, title)` (mirroring server
    /// `projection.SupersededTargetsAt` and web `supersededFailedStartTargets`, #3713, #21809):
    ///  1. a related non-cancelled, non-failed-start, non-someday to-do (active/open or finished, never an open concern)
    ///     matches on work identity (`pr:`, `issue:`, or normalized `title:`, omitting `plan_id` so an active sibling
    ///     in a multi-task plan never masks an unrelated failed sibling), or
    ///  2. a closed, non-cancelled, non-failed-start to-do matches on `relatedKeys` (including `plan_id`) in the closed
    ///     side.
    static func supersededFailedStartTargets(_ todos: [TodoItem], now: Date? = nil,
                                             views: [String: TodoSummary] = [:]) -> [String: TodoSupersededTarget] {
        func buildUnion(keysOf: (TodoItem) -> [String], include: (TodoItem) -> Bool) -> [String: String] {
            var parent = Dictionary(todos.map { ($0.id, $0.id) }, uniquingKeysWith: { a, _ in a })
            func find(_ id: String) -> String {
                var r = id
                while let p = parent[r], p != r { r = p }
                parent[id] = r
                return r
            }
            var owner: [String: String] = [:]
            for td in todos where include(td) {
                for k in keysOf(td) {
                    if let other = owner[k] {
                        let a = find(td.id), b = find(other)
                        parent[a] = b
                    } else {
                        owner[k] = td.id
                    }
                }
            }
            var roots: [String: String] = [:]
            for td in todos { roots[td.id] = find(td.id) }
            return roots
        }
        func bestByRoot(_ roots: [String: String], qualifies: (TodoItem) -> Bool) -> [String: TodoItem] {
            var best: [String: TodoItem] = [:]
            for td in todos where qualifies(td) {
                let root = roots[td.id] ?? td.id
                if let prev = best[root] {
                    if betterSuperseding(td, prev, views: views) { best[root] = td }
                } else {
                    best[root] = td
                }
            }
            return best
        }

        // Pass 1: work-identity keys across open and finished replacements (omits plan_id and non-failed someday rows).
        let workRoots = buildUnion(keysOf: workIdentityKeys) { td in
            let view = views[td.id]
            return !isCancelledForSupersede(td, view: view)
                && !(td.doneAt == nil && td.isConcern)
                && (isFailedStartForSupersede(td, view: view) || !isSomedayForSupersede(td, view: view, now: now))
        }
        let workCover = bestByRoot(workRoots) { td in
            let view = views[td.id]
            return isOpenReplacement(td, view: view, now: now) || isFinishedReplacement(td, view: view)
        }

        // Pass 2: closed-side relatedKeys (including plan_id) against finished replacements.
        let closedRoots = buildUnion(keysOf: relatedKeys) { td in
            let view = views[td.id]
            return !isCancelledForSupersede(td, view: view)
                && (td.doneAt != nil || isFinishedReplacement(td, view: view))
        }
        let closedCover = bestByRoot(closedRoots) { td in
            isFinishedReplacement(td, view: views[td.id])
        }

        var out: [String: TodoSupersededTarget] = [:]
        for td in todos {
            let view = views[td.id]
            guard isFailedStartForSupersede(td, view: view), !isCancelledForSupersede(td, view: view) else { continue }
            if let work = workCover[workRoots[td.id] ?? td.id] {
                out[td.id] = TodoSupersededTarget(id: work.id, title: work.title)
                continue
            }
            if td.doneAt != nil, let closed = closedCover[closedRoots[td.id] ?? td.id] {
                out[td.id] = TodoSupersededTarget(id: closed.id, title: closed.title)
            }
        }
        return out
    }

    /// Failed starts (rule 1) whose work is covered by a related active or finished to-do (`supersededFailedStartTargets`),
    /// or that the hub's view already marked `.superseded` even when the covering to-do sits outside the loaded window
    /// (#3713, #21809).
    static func supersededFailedStarts(_ todos: [TodoItem], now: Date? = nil,
                                       views: [String: TodoSummary] = [:]) -> Set<String> {
        var out = Set(supersededFailedStartTargets(todos, now: now, views: views).keys)
        for td in todos where !isCancelledForSupersede(td, view: views[td.id]) && views[td.id]?.isSuperseded == true {
            out.insert(td.id)
        }
        return out
    }

    /// Calm status text and optional navigable covering target for a superseded failed start (#21809).
    /// Reads `view.line` (`key == "superseded"`, `args["todo_id"]` / `args["todo_title"]`) first, falling back to
    /// `titleOf` when only `todo_id` was sent, or to a locally matched replacement on older hubs. Never leaks raw IDs.
    static func supersededSummary(
        view: TodoSummary?,
        superseded: Bool = false,
        target: TodoSupersededTarget? = nil,
        titleOf: ((String) -> String?)? = nil,
        format: (_ title: String?) -> String = { title in
            if let title {
                return String(localized: "Covered by “\(title)” [To-dos Line]")
            }
            return String(localized: "Covered by another task [To-dos Line]")
        }
    ) -> TodoSupersededInfo? {
        let line = view?.line?.key == TodoLineKey.superseded.rawValue ? view?.line : nil
        guard line != nil || view?.reason == .superseded || superseded || target != nil else { return nil }
        let rawLineID = line?.args?["todo_id"]?.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawTargetID = target?.id.trimmingCharacters(in: .whitespacesAndNewlines)
        let todoID = (rawLineID?.isEmpty == false ? rawLineID : nil)
            ?? (rawTargetID?.isEmpty == false ? rawTargetID : nil)
        let rawLineTitle = line?.args?["todo_title"]?.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawLookupTitle = todoID.flatMap { titleOf?($0)?.trimmingCharacters(in: .whitespacesAndNewlines) }
        let rawTargetTitle = target?.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let todoTitle = (rawLineTitle?.isEmpty == false ? rawLineTitle : nil)
            ?? (rawLookupTitle?.isEmpty == false ? rawLookupTitle : nil)
            ?? (rawTargetTitle?.isEmpty == false ? rawTargetTitle : nil)
        return TodoSupersededInfo(todoID: todoID, todoTitle: todoTitle, text: format(todoTitle))
    }

    /// Every to-do placed in its section, related ones merged into one row (union of shared keys). Closed to-dos are
    /// not merged into open ones' rows. A row takes its most urgent member's section (a superseded failed start never
    /// leads); rows in a section go most recently active first. `quiet: false` leaves quiet tasks (#1731) out, as
    /// badges do; the page lists them. A caller that narrows the list (search, a filter) passes `superseded` decided on
    /// every to-do, so a failed start whose finished work is left out does not wait again.
    static func triageTodos(_ todos: [TodoItem], lookup: TodosLogic.SessionLookup?, now: Date,
                            restored: [String: Date] = [:], quiet: Bool = true, superseded known: Set<String>? = nil,
                            calendar: Calendar = .current, views: [String: TodoSummary] = [:],
                            allTodos: [TodoItem]? = nil) -> TodoTriageResult {
        let list = quiet ? todos : todos.filter { !$0.quiet }
        let superseded: Set<String>
        if let known {
            var merged = known
            for td in list where !isCancelledForSupersede(td, view: views[td.id]) && views[td.id]?.isSuperseded == true {
                merged.insert(td.id)
            }
            superseded = merged
        } else {
            superseded = supersededFailedStarts(list, now: now, views: views)
        }
        var placed: [String: TodoTriage] = [:]
        for td in list {
            placed[td.id] = triage(td, lookup: lookup, now: now, restoredAt: restored[td.id], superseded: superseded.contains(td.id),
                                   calendar: calendar, view: views[td.id])
        }
        // Roll up active (working or waiting) direct `part_of` subtasks onto open idle parents so they move into Working
        // even without a server view or when a search/filter hides the child row.
        let idleParentIDs = Set(list.compactMap { td -> String? in
            guard !td.isDone, !td.isCancelled, let own = placed[td.id],
                  (own.section == .other && own.rule == .rest) || (own.section == .shelved && own.rule == .stale) else { return nil }
            return td.id
        })
        if !idleParentIDs.isEmpty {
            let source = allTodos ?? list
            var activeChildLast: [String: Date] = [:]
            for td in source {
                guard let parentID = td.partOf?.trimmingCharacters(in: .whitespacesAndNewlines),
                      idleParentIDs.contains(parentID), parentID != td.id,
                      !td.isDone, !td.isCancelled, !td.id.hasPrefix("todo_od_") else { continue }
                let tr = placed[td.id] ?? triage(td, lookup: lookup, now: now, restoredAt: restored[td.id],
                                                 superseded: superseded.contains(td.id), calendar: calendar, view: views[td.id])
                if tr.section == .working || (td.wait != nil && tr.section != .waiting) {
                    activeChildLast[parentID] = max(activeChildLast[parentID] ?? .distantPast, tr.last)
                }
            }
            for td in list where idleParentIDs.contains(td.id) {
                guard let childLast = activeChildLast[td.id], let own = placed[td.id] else { continue }
                placed[td.id] = TodoTriage(section: .working, rule: .agentRunning, last: max(own.last, childLast))
            }
        }
        let roots = relatedRoots(list, placed: placed)
        var byRoot: [String: [TodoItem]] = [:]
        var rootOrder: [String] = []
        for td in list {
            let r = roots[td.id] ?? td.id
            if byRoot[r] == nil { rootOrder.append(r) }
            byRoot[r, default: []].append(td)
        }

        var counts = Dictionary(uniqueKeysWithValues: TodoSection.allCases.map { ($0, 0) })
        var open = 0
        for td in list {
            let t = placed[td.id]!
            counts[t.section, default: 0] += 1
            if countsAsOpen(td, t) { open += 1 }
        }
        let shelved = counts[.shelved] ?? 0
        let cancelled = counts[.cancelled] ?? 0
        let order = Dictionary(uniqueKeysWithValues: TodoSection.allCases.enumerated().map { ($0.element, $0.offset) })
        var sections = Dictionary(uniqueKeysWithValues: TodoSection.allCases.map { ($0, [TodoTriageGroup]()) })
        for r in rootOrder {
            let members = byRoot[r]!.sorted { a, b in
                let ta = placed[a.id]!, tb = placed[b.id]!
                if ta.section != tb.section { return order[ta.section]! < order[tb.section]! }
                if (ta.rule == .superseded) != (tb.rule == .superseded) { return tb.rule == .superseded }
                if ta.last != tb.last { return ta.last > tb.last }
                return a.id < b.id
            }
            let lead = members[0]
            let lt = placed[lead.id]!
            var triageOf: [String: TodoTriage] = [:]
            for m in members { triageOf[m.id] = placed[m.id]! }
            let last = members.map { placed[$0.id]!.last }.max() ?? lt.last
            sections[lt.section]!.append(TodoTriageGroup(key: lead.id, section: lt.section, lead: lead, members: members,
                                                         triage: triageOf, last: last))
        }
        for s in TodoSection.allCases {
            sections[s]!.sort { a, b in a.last != b.last ? a.last > b.last : a.key < b.key }
        }
        return TodoTriageResult(sections: sections, todoCounts: counts, open: open, shelved: shelved,
                                finished: list.count - open - shelved - cancelled, cancelled: cancelled)
    }
}

/// Seen marks (#5707, docs/assistant/todo-status-sop.md "Seen"): the hub keeps when the owner last looked at a Just
/// finished to-do (`TodoItem.seenAt`); the pages offer Got It, and count opening one as seeing it, only when it lists this.
nonisolated enum TodoSeen {
    static let feature = "todo_seen"
}

/// Restores from Shelved (#3206): a restore counts as activity now, kept on this device only (as the web keeps it per
/// browser): another device still shows the to-do shelved until it moves. Entries older than the shelving window are
/// dropped, they no longer change anything.
nonisolated enum TodoRestores {
    static let key = "todos.restored"

    static func load(_ defaults: UserDefaults = .standard, now: Date = .now) -> [String: Date] {
        guard let raw = defaults.dictionary(forKey: key) as? [String: Double] else { return [:] }
        var out: [String: Date] = [:]
        for (id, t) in raw where now.timeIntervalSince1970 - t < TodoTriageLogic.shelveAfter { out[id] = Date(timeIntervalSince1970: t) }
        return out
    }

    @discardableResult
    static func restore(_ ids: [String], _ defaults: UserDefaults = .standard, now: Date = .now) -> [String: Date] {
        var all = load(defaults, now: now)
        for id in ids { all[id] = now }
        defaults.set(all.mapValues(\.timeIntervalSince1970), forKey: key)
        return all
    }
}
