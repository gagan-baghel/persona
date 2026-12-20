import SwiftUI
#if canImport(UIKit)
import UIKit
#endif
#if os(iOS)
import GameController
#endif

// The composer's @ list (#2319, workspaces #2599), the web's (web/src/lib/mentions.ts,
// web/src/views/shell/chat/ComposerPanel.tsx): files this chat's tools read or wrote and the session's folder (picking one
// types `@path `, which Claude Code and Codex read as that file; a query with a slash browses that folder on the
// session's computer, and picking a folder keeps browsing), then the hub's workspaces in Persona's conversations and
// its new conversation, then other agents' sessions. A direction, workspace or session goes as a <persona-context> before the
// message. Drawn in the composer's stack where the "/" list sits (`SlashMenu`), by an agent's or Persona's chat
// (`Composer`) and a new conversation (`StarterComposer`). BeautifulUI's prompt bar keeps its own @ menu
// (`PromptComposer`). In Persona's conversations the conversation's tasks lead the same list (`MentionRows.taskRows`):
// one compact list anchored to the composer, as on Android, never a second panel over it.

/// The `@word` being typed just before the caret (the web's `mentionAt`): at the start or after whitespace, so an
/// e-mail address is not one. Offsets count UTF-16, as `PathInsert` and `TextSelection.cursor(utf16:in:)` do.
nonisolated struct MentionToken: Equatable, Sendable {
    /// The `@`.
    var start: Int
    /// Just past the query: the caret.
    var end: Int
    var query: String

    static func at(_ text: String, caret: Int) -> MentionToken? {
        let units = text.utf16
        guard caret >= 0, caret <= units.count,
              let end = units.index(units.startIndex, offsetBy: caret).samePosition(in: text) else { return nil }
        let before = text[..<end]
        guard let at = before.lastIndex(of: "@") else { return nil }
        let query = before[before.index(after: at)...]
        guard !query.contains(where: \.isWhitespace) else { return nil }
        if at > before.startIndex, !before[before.index(before: at)].isWhitespace { return nil }
        return MentionToken(start: at.utf16Offset(in: text), end: caret, query: String(query))
    }

    /// The token a composer's selection is in: an insertion point (a selected range is not typing), or the draft's end
    /// while the field has reported none.
    static func at(_ text: String, selection: TextSelection?) -> MentionToken? {
        guard let range = PathInsert.range(selection, in: text) else { return at(text, caret: text.utf16.count) }
        return range.isEmpty ? at(text, caret: range.lowerBound) : nil
    }

    /// The draft with the token replaced by `insert`, and the caret after it. A picked file ends in a space: one already
    /// after the token is not doubled.
    func replacing(in text: String, with insert: String) -> (text: String, caret: Int) {
        let units = Array(text.utf16)
        let lo = min(start, units.count), hi = min(max(end, lo), units.count)
        let before = String(decoding: units[..<lo], as: UTF16.self)
        var after = String(decoding: units[hi...], as: UTF16.self)
        if insert.hasSuffix(" "), after.hasPrefix(" ") { after.removeFirst() }
        return (before + insert + after, before.utf16.count + insert.utf16.count)
    }

    /// The + menu's Mention (the web's @ button): `@` at the caret, set off from a word before it, so its list opens.
    static func typing(in text: String, caret: Int) -> (text: String, caret: Int) {
        let units = Array(text.utf16)
        let at = max(0, min(caret, units.count))
        let before = String(decoding: units[..<at], as: UTF16.self)
        let after = String(decoding: units[at...], as: UTF16.self)
        let insert = before.last.map { !$0.isWhitespace } == true ? " @" : "@"
        return (before + insert + after, before.utf16.count + insert.utf16.count)
    }
}

/// A row of the @ list.
nonisolated struct MentionRow: Identifiable, Equatable, Sendable {
    enum Kind: Equatable, Sendable {
        /// Typed in the token's place: `@path ` for a file, `@dir/` for a folder (the list then browses it).
        case file(insert: String, folder: Bool)
        /// Typed in the token's place for Persona to resolve when the message is sent.
        case role(handle: String)
        /// Sent with the message as the place Persona should work (`ContextRef`, kind "workspace").
        case workspace(HostWorkspace)
        /// Quoted with the message (`PromptItems.quote`).
        case session(SessionKey)
        /// A reference to an Assistant direction, including one backed by an outside Agent.
        case direction(DirectionMention)
        /// One of Persona's conversation's tasks: the next message goes straight to it (`TasksStore.routes`).
        case task(id: String)
    }

    var id: String
    var name: String
    var detail: String
    var kind: Kind
    /// A task row's state, drawn as its dot (`TaskMark`); nil for the other rows.
    var state: TaskState? = nil

    var isWorkspace: Bool { if case .workspace = kind { true } else { false } }
    var isSession: Bool { if case .session = kind { true } else { false } }
    var isDirection: Bool { if case .direction = kind { true } else { false } }
    var isRole: Bool { if case .role = kind { true } else { false } }
    var isTask: Bool { if case .task = kind { true } else { false } }
    var isContext: Bool { isWorkspace || isSession || isDirection }
    /// The groups a hairline separates.
    var group: Int {
        switch kind {
        case .task: -2
        case .role: -1
        case .file: 0
        case .workspace: 1
        case .session: 2
        case .direction: 3
        }
    }
}

/// A direction and its link have independent identities, even when the link points at a listed Agent.
nonisolated struct DirectionMention: Equatable, Sendable {
    let id: String
    let name: String
    let title: String
    let target: SessionKey
    let conversationID: String?
    let manager: String?
    let lastText: String?

    var row: MentionRow {
        MentionRow(id: "direction:\(id)", name: name, detail: title == name ? "" : title, kind: .direction(self))
    }

    func context(lastText: String?) -> ContextRef {
        var attrs = ["direction_id": id, "session_id": target.sessionID, "machine_id": target.machineID]
        attrs["conversation_id"] = conversationID
        if let manager, !manager.isEmpty { attrs["manager"] = manager }
        var text = String(localized: "Direction: \(name) [Mention Menu]")
        if let last = lastText?.trimmingCharacters(in: .whitespacesAndNewlines), !last.isEmpty {
            let excerpt = String(String.UnicodeScalarView(last.unicodeScalars.prefix(600)))
            text += "\n" + String(localized: "Last said: \(excerpt) [Mention Menu]")
        }
        return ContextRef(kind: "context", title: name, url: ForwardMessage.url(target, item: ""), text: text, extra: attrs)
    }
}

/// The sidebar's already-loaded direction inputs. Project targets only while the Assistant's picker is open.
nonisolated struct DirectionMentionCatalog: Equatable {
    let group: String
    let manager: String?
    let main: SessionKey?
    let background: String?
    let current: SessionKey?
    let leaders: [String]
    let conversations: [Session]
    let outside: [String: DirectionTree.Direction]
    let names: [String: String]

    func targets() -> [DirectionMention] {
        let open = conversations.filter { $0.archived != true && $0.deleted != true }
        let directions = AssistantSidebarGroups.directions(open, leaders: leaders, main: main, outside: outside)
        var seen: Set<String> = []
        return directions.compactMap { entry in
            guard !entry.id.isEmpty, entry.id != background, seen.insert(entry.id).inserted,
                  var target = entry.session?.key ?? entry.target,
                  !target.machineID.isEmpty, !target.sessionID.isEmpty else { return nil }
            target.group = group
            guard target != current else { return nil }
            let title = entry.session?.title.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let shownTitle = title == "Claude Code" || title == "assistant" ? "" : title
            let name = names[entry.id] ?? entry.outside?.name ?? shownTitle
            return DirectionMention(id: entry.id, name: name.isEmpty ? Self.untitled : name, title: title, target: target,
                                    conversationID: entry.session?.sessionID, manager: manager, lastText: entry.session?.lastText)
        }
    }

    private static let untitled = String(localized: "New Chat [Quick Actions ea4b29]")
}

/// One of Persona's conversation's tasks as the @ list ranks it (`MentionRows.taskRows`): its title, where it runs (the
/// row's second label), the other words it is found by, its state and when it last moved.
nonisolated struct TaskMentionCandidate: Equatable, Sendable {
    var id: String
    var title: String
    /// Computer · folder (`TaskPlace.line`).
    var place: String
    /// Its computer, its folder, its Agent's name and session title.
    var names: [String] = []
    var state: TaskState
    /// Its own last update, its creation or its lead Agent's last move, whichever is latest; nil sorts last.
    var recent: Date?
}

/// The task rows the @ list shows for a query, and how many it leaves out: its row after them says so, in words that
/// depend on whether a word was typed (`filtered`).
nonisolated struct TaskMentionPage: Equatable, Sendable {
    var rows: [MentionRow]
    var more: Int
    var filtered = false

    static let none = TaskMentionPage(rows: [], more: 0)
}

/// What the @ list offers for a query, as the web's `useMentionRows`.
nonisolated enum MentionRows {
    static let limit = 40
    /// Tasks listed while nothing is typed after the @; the rest are counted in the list's last task row.
    static let taskLimit = 8
    /// Tasks listed for a typed word.
    static let taskMatchLimit = 20

    /// A word as matched: case, width (full-width Latin, half-width kana) and accents ignored.
    static func folded(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .widthInsensitive, .diacriticInsensitive], locale: nil)
    }

    /// Finished tasks (done, or never started) stay out of the list until a typed word matches them.
    static func isFinished(_ state: TaskState) -> Bool { state == .done || state == .failed }

    /// How near the top a task's state puts it, the tiers the web's @ list ranks its Agents by: what waits for the
    /// user, then what runs, waits or is still starting (as the dock and the board put them, `TaskState.priority`),
    /// then the rest.
    static func taskTier(_ state: TaskState) -> Int {
        switch state {
        case .needsYou: 0
        case .working, .waiting, .notStarted: 1
        default: 2
        }
    }

    /// The conversation's tasks for the @ list. With nothing typed: the open ones, those that wait for the user first,
    /// then those running, waiting or starting, then the rest, each most recently active first; finished ones are left
    /// out. A typed word narrows by title, place and names (case- and width-insensitively) and also finds finished ones:
    /// titles that start with it first, finished ones last. At most `taskLimit` (nothing typed) or `taskMatchLimit`
    /// rows; `more` counts the rest. Each candidate's words are folded once.
    static func taskRows(_ tasks: [TaskMentionCandidate], query: String) -> TaskMentionPage {
        let q = folded(query.trimmingCharacters(in: .whitespacesAndNewlines))
        struct Ranked { var task: TaskMentionCandidate; var key: [Int]; var recent: Date; var offset: Int }
        var hits: [Ranked] = []
        for (offset, t) in tasks.enumerated() {
            let finished = isFinished(t.state)
            var prefix = 0
            if q.isEmpty {
                if finished { continue }
            } else {
                let title = folded(t.title)
                guard title.contains(q) || ([t.place] + t.names).contains(where: { folded($0).contains(q) }) else { continue }
                prefix = title.hasPrefix(q) ? 0 : 1
            }
            hits.append(Ranked(task: t, key: [finished ? 1 : 0, prefix, taskTier(t.state)], recent: t.recent ?? .distantPast,
                               offset: offset))
        }
        hits.sort { a, b in
            if a.key != b.key { return a.key.lexicographicallyPrecedes(b.key) }
            if a.recent != b.recent { return a.recent > b.recent }
            return a.offset < b.offset
        }
        let rows = hits.prefix(q.isEmpty ? taskLimit : taskMatchLimit).map { row($0.task) }
        return TaskMentionPage(rows: Array(rows), more: hits.count - rows.count, filtered: !q.isEmpty)
    }

    static func row(_ t: TaskMentionCandidate) -> MentionRow {
        MentionRow(id: "task:\(t.id)", name: t.title, detail: t.place, kind: .task(id: t.id), state: t.state)
    }

    /// A page as ranked for the word still typed, with what changed in its tasks since: each keeps its place, with its
    /// title, place and state now, and one that is gone leaves. Rows do not move under a finger or the arrows while the
    /// list is open; a typed word ranks them again (`taskRows`).
    static func refreshed(_ page: TaskMentionPage, with tasks: [TaskMentionCandidate]) -> TaskMentionPage {
        let byID = Dictionary(tasks.map { ("task:\($0.id)", $0) }, uniquingKeysWith: { a, _ in a })
        var next = page
        next.rows = page.rows.compactMap { old in byID[old.id].map(row) ?? (old.isTask ? nil : old) }
        return next
    }
    /// Handle matches come first, followed by matches in the role's purpose.
    /// The model is a label fallback when the role has no purpose.
    static func roles(_ roles: [String: ModelRole], query: String) -> [MentionRow] {
        let query = query.lowercased()
        var prefixes: [MentionRow] = []
        var handles: [MentionRow] = []
        var descriptions: [MentionRow] = []
        for (handle, role) in roles.sorted(by: { $0.key < $1.key }) where !role.isSystem(id: handle) {
            let purpose = role.description.trimmingCharacters(in: .whitespacesAndNewlines)
            let resolved = role.effectiveResolved
            let detail = [purpose, resolved?.modelName, resolved?.model, role.model, resolved?.providerName]
                .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .first { !$0.isEmpty } ?? ""
            let row = MentionRow(id: "role:\(handle)", name: "@\(handle)", detail: detail, kind: .role(handle: handle))
            if query.isEmpty || handle.hasPrefix(query) {
                prefixes.append(row)
            } else if handle.contains(query) {
                handles.append(row)
            } else if purpose.lowercased().contains(query) {
                descriptions.append(row)
            }
        }
        return prefixes + handles + descriptions
    }

    /// Paths the chat's tools read or wrote, newest first, at most `limit` (absolute, as the tools give them).
    static func usedPaths(_ items: [Item], limit: Int = 12) -> [String] {
        var seen = Set<String>()
        var out: [String] = []
        for it in items.reversed() where it.kind == .toolUse {
            guard let path = it.toolInput?["file_path"]?.string ?? it.toolInput?["notebook_path"]?.string,
                  !path.isEmpty, seen.insert(path).inserted else { continue }
            out.append(path)
            if out.count == limit { break }
        }
        return out
    }

    /// A path as typed after @: relative to the session's folder when inside it.
    static func relPath(_ path: String, cwd: String?) -> String {
        guard let cwd, !cwd.isEmpty else { return path }
        let base = withoutTrailingSlashes(cwd)
        return path.hasPrefix(base + "/") ? String(path.dropFirst(base.count + 1)) : path
    }

    private static func withoutTrailingSlashes(_ path: String) -> String {
        var path = path
        while path.hasSuffix("/") { path.removeLast() }
        return path
    }

    /// Where a query with a slash browses: the folder (under the session's, absolute, or under ~), what stays typed in
    /// front of a picked name, and the rest, which filters. Nil without a slash, or for a relative path with no folder
    /// to start from.
    static func browseTarget(_ query: String, cwd: String?) -> (dir: String, typed: String, filter: String)? {
        guard let slash = query.lastIndex(of: "/") else { return nil }
        let typed = String(query[...slash])
        let filter = String(query[query.index(after: slash)...])
        let part = withoutTrailingSlashes(typed)
        if typed.hasPrefix("/") { return (part.isEmpty ? "/" : part, typed, filter) }
        if typed.hasPrefix("~") { return (part.isEmpty ? "~" : part, typed, filter) }
        guard let cwd, !cwd.isEmpty else { return nil }
        return (withoutTrailingSlashes(cwd) + "/" + part, typed, filter)
    }

    /// The folder the list reads for a query: the one it browses, else the session's.
    static func folder(for query: String, cwd: String?) -> String? {
        if let target = browseTarget(query, cwd: cwd) { return target.dir }
        return cwd.flatMap { $0.isEmpty ? nil : $0 }
    }

    /// A name matches what is typed anywhere in it, ignoring case; hidden ones only when the filter starts with ".".
    static func nameMatches(_ name: String, _ filter: String) -> Bool {
        if name.hasPrefix("."), !filter.hasPrefix(".") { return false }
        return filter.isEmpty || name.lowercased().contains(filter.lowercased())
    }

    /// Names that start with the filter first, then the rest, each keeping its order.
    static func byPrefix<T>(_ rows: [T], name: (T) -> String, filter: String) -> [T] {
        let f = filter.lowercased()
        guard !f.isEmpty else { return rows }
        return rows.filter { name($0).lowercased().hasPrefix(f) } + rows.filter { !name($0).lowercased().hasPrefix(f) }
    }

    static func directionRows(_ directions: [DirectionMention], query: String) -> [MentionRow] {
        let query = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !query.isEmpty else { return directions.prefix(8).map(\.row) }
        let hits = directions.filter { direction in
            [direction.name, direction.title, direction.id, direction.target.sessionID]
                .contains { $0.lowercased().contains(query) }
        }
        return byPrefix(hits, name: \.name, filter: query).prefix(8).map(\.row)
    }

    /// The second line of a session's row: optional differing CLI title (when herdr tab name is promoted), who answers
    /// there, and its folder.
    static func sessionDetail(_ s: Session, preferHerdrTabName: Bool = false) -> String {
        [s.displayTitleDetail(preferTab: preferHerdrTabName), s.agentLabel, s.folderName]
            .compactMap { $0 }
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
    }

    /// Other agents' sessions matching the query by title, herdr tab name, or by agent and folder, most recently active first.
    static func sessions(_ all: [Session], except: SessionKey?, query: String, limit: Int = 8) -> [Session] {
        let q = query.lowercased()
        return all.filter { $0.key != except && !$0.assistant }
            .filter { q.isEmpty || $0.displayTitle.lowercased().contains(q) || ($0.slotName?.lowercased().contains(q) == true) || sessionDetail($0).lowercased().contains(q) }
            .sorted { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }
            .prefix(limit)
            .map { $0 }
    }

    /// A workspace's name: the host's title, else its folder's (the web's `workspaceTitle`).
    static func workspaceTitle(_ w: HostWorkspace) -> String {
        let title = w.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty { return title }
        let path = withoutTrailingSlashes(w.cwd)
        let folder = (path as NSString).lastPathComponent
        return folder.isEmpty ? w.cwd : folder
    }

    /// The web's display-only home-folder shortening; matching and the sent context keep the raw folder.
    private static let homePathRe = try! NSRegularExpression(pattern: #"^/(Users|home|data\d*/home)/[^/]+"#)
    static func shortPath(_ path: String) -> String {
        let ns = path as NSString
        guard let match = homePathRe.firstMatch(in: path, range: NSRange(location: 0, length: ns.length)) else { return path }
        return "~" + ns.substring(from: NSMaxRange(match.range))
    }

    /// The second line of a workspace's row: computer · folder (· branch).
    static func workspaceDetail(_ w: HostWorkspace, machineName: (MachineRef) -> String) -> String {
        [machineName(w.machineRef), shortPath(w.cwd), w.branch].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// Workspaces matching the query, as the web's `workspaceMatches`: the first row for a computer and folder wins
    /// before matching, title prefixes rank first, then available rows, each stable in the hub's order; at most eight.
    static func workspaceRows(_ all: [HostWorkspace], query: String,
                              machineName: (MachineRef) -> String, limit: Int = 8) -> [MentionRow] {
        let q = query.lowercased()
        var seen = Set<String>()
        let hits = all.filter { w in
            guard !w.cwd.isEmpty else { return false }
            let key = w.machineRef.path + "\n" + withoutTrailingSlashes(w.cwd)
            guard seen.insert(key).inserted else { return false }
            return q.isEmpty || [workspaceTitle(w), w.cwd, machineName(w.machineRef), w.branch]
                .contains { $0.lowercased().contains(q) }
        }
        let ranked = byPrefix(hits, name: workspaceTitle, filter: q)
        return (ranked.filter(\.available) + ranked.filter { !$0.available }).prefix(limit).map { w in
            let place = withoutTrailingSlashes(w.cwd)
            return MentionRow(id: "workspace:\(w.key):\(place)", name: workspaceTitle(w),
                              detail: workspaceDetail(w, machineName: machineName), kind: .workspace(w))
        }
    }

    /// The context for a picked workspace. The manager expands its raw machine and folder, as it does the web's.
    static func workspaceContext(_ w: HostWorkspace, machineName: (MachineRef) -> String) -> ContextRef {
        let title = workspaceTitle(w)
        var lines = [String(localized: "Workspace: \(title)"),
                     String(localized: "Computer: \(machineName(w.machineRef))"),
                     String(localized: "Folder: \(w.cwd)")]
        var extra = ["machine": w.machineID, "cwd": w.cwd]
        if !w.branch.isEmpty {
            lines.append(String(localized: "Branch: \(w.branch)"))
            extra["branch"] = w.branch
        }
        return ContextRef(kind: "workspace", title: title, url: "", text: lines.joined(separator: "\n"), extra: extra)
    }

    /// The rows for a query. `listing` is the folder `folder(for:cwd:)` names, nil until it is read: browsing shows that
    /// folder's entries alone; otherwise the chat's files, the session folder's entries, directions, workspaces, then sessions.
    static func rows(query: String, cwd: String?, used: [String], listing: [FileEntry]?, sessions all: [Session],
                     except: SessionKey?, workspaces workspaceRows: [MentionRow] = [],
                     roles: [String: ModelRole] = [:],
                     directions: [DirectionMention] = [], includeFiles: Bool = true,
                     preferHerdrTabName: (Session) -> Bool = { _ in false }) -> [MentionRow] {
        let entries = listing ?? []
        if includeFiles, let target = browseTarget(query, cwd: cwd) {
            let hits = entries.filter { nameMatches($0.name, target.filter) }
            let ordered = byPrefix(hits.filter(\.dir), name: \.name, filter: target.filter)
                + byPrefix(hits.filter { !$0.dir }, name: \.name, filter: target.filter)
            return ordered.prefix(limit).map { e in
                MentionRow(id: "fs:\(target.typed)\(e.name)", name: e.dir ? e.name + "/" : e.name, detail: target.typed,
                           kind: .file(insert: "@\(target.typed)\(e.name)\(e.dir ? "/" : " ")", folder: e.dir))
            }
        }
        let q = query.lowercased()
        var out = Self.roles(roles, query: q)
        var listed = Set<String>()
        for path in used {
            let rel = relPath(path, cwd: cwd)
            if !q.isEmpty, !rel.lowercased().contains(q) { continue }
            listed.insert(rel)
            let name = (rel as NSString).lastPathComponent
            let dir = (rel as NSString).deletingLastPathComponent
            out.append(MentionRow(id: "used:\(path)", name: name,
                                  detail: dir.isEmpty || dir == "/" ? String(localized: "Used in this session") : dir,
                                  kind: .file(insert: "@\(rel) ", folder: false)))
        }
        let top = entries.filter { nameMatches($0.name, q) && !listed.contains($0.name) }
        let ordered = byPrefix(top.filter(\.dir), name: \.name, filter: q) + byPrefix(top.filter { !$0.dir }, name: \.name, filter: q)
        for e in ordered.prefix(12) {
            out.append(MentionRow(id: "top:\(e.name)", name: e.dir ? e.name + "/" : e.name,
                                  detail: e.dir ? String(localized: "Folder") : String(localized: "Session folder"),
                                  kind: .file(insert: "@\(e.name)\(e.dir ? "/" : " ")", folder: e.dir)))
        }
        let directionIndex = out.count
        out.append(contentsOf: workspaceRows)
        for s in sessions(all, except: except, query: q) {
            let prefer = preferHerdrTabName(s)
            out.append(MentionRow(id: "session:\(s.key.path)", name: s.displayTitle(preferTab: prefer),
                                  detail: sessionDetail(s, preferHerdrTabName: prefer), kind: .session(s.key)))
        }
        var rows = Array(out.prefix(limit))
        // Give the directions their own allowance so a populated group keeps the existing Agent and workspace rows.
        rows.insert(contentsOf: directionRows(directions, query: query), at: min(directionIndex, rows.count))
        return rows
    }
}

/// Where a composer's @ list reads from.
struct MentionSource {
    /// A nil manager in an enabled scope means the hub's default Assistant.
    struct Directions {
        var manager: String?
    }

    /// The computer whose folders it lists: the session's, or the assistant's for a new conversation.
    var machine: MachineRef
    /// The session's folder: the first listing and relative paths start there. Nil: only a typed absolute or ~ path is
    /// listed (a new conversation, as on the web).
    var cwd: String?
    /// Absolute paths the chat's tools read or wrote, newest first (read when the list opens).
    var files: () -> [String] = { [] }
    /// This chat, left out of the sessions.
    var except: SessionKey?
    /// Offer the hub's workspaces: only Persona's conversations and its ordinary new conversation, never an Agent's.
    var workspaces = false
    var roles = false
    /// The original composer on Mac and visionOS keeps its existing @ behavior when Labs is off.
    var rolesOnly = false
    var directions: Directions?

    enum Filter: Equatable { case files, sessions }
    var filter: Filter?
    /// Persona's conversation whose tasks lead the list (`MentionRows.taskRows`); a pick sends the next message straight
    /// to that task (`TasksStore.routes`). Nil: no task rows (an Agent's chat, a new conversation).
    var tasks: String? = nil
}

extension AppModel {
    func mentionDirectionCatalog(for source: MentionSource) -> DirectionMentionCatalog? {
        guard let scope = source.directions, source.machine.group == hub?.group,
              let config = assistantConfig, config.leaders?.isEmpty == false else { return nil }
        let defaultManager = managerRoster?.defaultID ?? ManagerRoster.assistant
        let current = scope.manager.flatMap { $0.isEmpty ? nil : $0 } ?? defaultManager
        let loaded = config.manager.flatMap { $0.isEmpty ? nil : $0 } ?? defaultManager
        guard current == loaded else { return nil }
        return DirectionMentionCatalog(group: source.machine.group, manager: config.manager, main: assistantMain,
                                       background: config.backgroundSupervisor, current: source.except, leaders: assistantLeaders,
                                       conversations: assistantConversations, outside: outsideDirections, names: directionNames)
    }

    /// A linked chat can belong to another assistant even while the sidebar selection stays put.
    func collaborationRolesEnabled(for key: SessionKey) -> Bool {
        guard collaborationRolesEnabled, key.group == hub?.group else { return false }
        let owner = session(key)?.manager ?? assistantItemManagers[key] ?? namedMachine(key.machineRef)?.manager
        return collaborationRolesEnabled(in: key.group, manager: owner)
    }

    func collaborationRolesEnabled(in group: String, manager: String?) -> Bool {
        guard group == hub?.group, let confirmed = collaborationRolesManager else { return false }
        let owner = manager.flatMap { $0.isEmpty ? nil : $0 } ?? managerRoster?.defaultID ?? ManagerRoster.assistant
        return owner == confirmed
    }
}

/// The @ list is open over a composer: the new conversation page makes room for it, Needs You stepping aside until it
/// closes (with the keyboard up, the list, those rows and the composer did not fit, and the composer went under the keyboard).
struct MentionMenuOpen: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

/// The page the @ list opens over, as its composer's page measures it: the list takes no more than
/// `MentionMenu.roomShare` of it, nor more than the page leaves besides everything else over the composer.
@MainActor protocol MentionRoom: AnyObject {
    /// The page's height now, the keyboard's room taken off; 0 until measured.
    var mentionPage: CGFloat { get }
    /// What the page keeps besides its footer: the header over it and the least of the page it shows.
    var mentionReserved: CGFloat { get }
    /// The footer's height as drawn (the list, the composer and what is between them); 0 until measured.
    var mentionFooter: CGFloat { get }
}

/// A conversation's page (`ChatView`): its header and the conversation's floor are kept.
extension FooterRoom: MentionRoom {
    var mentionPage: CGFloat { height }
    var mentionReserved: CGFloat { header + listFloor }
    var mentionFooter: CGFloat { footer }
}

/// The new conversation's page (`ShellHome`): its height, its top bar and the footer over its bottom edge.
@MainActor @Observable
final class PageMentionRoom: MentionRoom {
    var mentionPage: CGFloat = 0
    var mentionReserved: CGFloat = 0
    var mentionFooter: CGFloat = 0
}

extension EnvironmentValues {
    /// The page the @ list opens over (`MentionRoom`); nil: only its row cap holds.
    @Entry var mentionRoom: (any MentionRoom)? = nil
}

/// What a hardware key does to an open @ list, with no view: the composer's keys go through `key(_:modifiers:composing:)`
/// and `step(_:highlight:count:)`, and `MentionMenuKeys` only applies the outcome. ↑ and ↓ move along the rows, wrapping
/// at either end (from none, ↓ goes to the second row, since the first is the one marked; ↑ to the last); Return and Tab
/// pick the row the arrows are on, the first while none is; Escape puts the list away. A list with no rows leaves ↑ ↓
/// Return and Tab to the field. A keyboard still composing (marked text: Pinyin, kana) and Shift-, Option- or ⌘- keys
/// keep their own meaning.
nonisolated enum MentionKeyStep {
    enum Key: Equatable, Sendable { case up, down, pick, escape }

    enum Outcome: Equatable, Sendable {
        /// Not the list's: the field keeps the key.
        case ignored
        /// The arrows are on this row now.
        case move(to: Int)
        /// This row is picked.
        case pick(Int)
        /// The list goes until its @word does.
        case dismiss
    }

    /// The list's key for a press, or nil when the press is not one: Return and Tab with no modifier (Caps Lock and the
    /// keypad's Enter count as none), the arrows with none, Escape; nothing while the keyboard is composing.
    static func key(_ key: KeyEquivalent, modifiers: EventModifiers, composing: Bool) -> Key? {
        guard !composing, modifiers.subtracting([.capsLock, .numericPad]).isEmpty else { return nil }
        switch key {
        case .upArrow: return .up
        case .downArrow: return .down
        case .return, .tab: return .pick
        case .escape: return .escape
        default: return nil
        }
    }

    /// What `key` does to a list of `count` rows whose arrows are on `highlight` (nil: none pressed yet).
    static func step(_ key: Key, highlight: Int?, count: Int) -> Outcome {
        if key == .escape { return .dismiss }
        guard count > 0 else { return .ignored }
        let current = highlight.map { min(max($0, 0), count - 1) } ?? 0
        switch key {
        case .down: return .move(to: (current + 1) % count)
        case .up: return .move(to: (current - 1 + count) % count)
        case .pick: return .pick(current)
        case .escape: return .dismiss
        }
    }

    /// Where a hardware Return or Tab that never reached the field's key handler landed in the draft: `new` is `old`
    /// with one line break or tab typed into it and nothing else changed (`ReturnSends.breakTyped`'s rule); the offset
    /// (UTF-16) of the caret before it. Nil for any other edit. The composer reads it off the draft as `ReturnSends`
    /// does, and picks instead (`MentionMenuKeys.takesTypedPick`).
    static func pickTyped(from old: String, to new: String) -> Int? {
        let o = Array(old.utf16), n = Array(new.utf16)
        guard n.count == o.count + 1 else { return nil }
        var i = 0
        while i < o.count, o[i] == n[i] { i += 1 }
        guard n[i] == UInt16(UInt8(ascii: "\n")) || n[i] == UInt16(UInt8(ascii: "\t")) else { return nil }
        return n[(i + 1)...].elementsEqual(o[i...]) ? i : nil
    }
}

/// An open @ list's hardware keys as the composer and the list share them (an iPad's, a Mac's), applying
/// `MentionKeyStep`'s outcomes: the row the arrows are on (kept by its id, so rows that arrive later do not move it), a
/// pick asked for, and the @word whose list Escape or a swipe down put away. The composer owns it and hands the field's
/// keys to it (`EnvironmentValues.composerListKeys`); the list reads it and gives it its rows.
@MainActor @Observable
final class MentionMenuKeys {
    typealias Key = MentionKeyStep.Key

    /// The row the arrows are on; nil until one is pressed.
    private(set) var highlightID: String?
    /// The row Return asked the list to pick; the list takes it (`takePick()`) and picks it.
    private(set) var pendingPick: String?
    /// The @word (its `@`'s offset) whose list was put away: it stays away until that @word goes.
    private(set) var dismissed: Int?
    /// The list's rows, by id, as it last showed them (`rows(_:)`).
    @ObservationIgnored private(set) var ids: [String] = []

    var count: Int { ids.count }
    /// The arrows' row as an index into `ids`.
    var highlight: Int? { highlightID.flatMap { ids.firstIndex(of: $0) } }
    /// The row Return picks: the one the arrows are on, else the first.
    var target: Int { highlight ?? 0 }

    /// The list shows for this @word: it was not put away.
    func shows(_ token: MentionToken) -> Bool { dismissed != token.start }

    /// Escape or a swipe down: the list goes until the @word does.
    func dismiss(_ token: MentionToken) {
        dismissed = token.start
        if highlightID != nil { highlightID = nil }
    }

    /// The @word changed (another one, or none, its `@`'s offset): a list put away for an earlier one opens again, and
    /// the arrows and the rows start over (a list opening next gives its own, `rows(_:)`).
    func follow(_ start: Int?) {
        if dismissed != nil, dismissed != start { dismissed = nil }
        if highlightID != nil { highlightID = nil }
        if pendingPick != nil { pendingPick = nil }
        ids = []
    }

    /// The list's rows now. The arrows stay on the row they were on while the list still has it.
    func rows(_ ids: [String]) {
        self.ids = ids
        if let highlightID, !ids.contains(highlightID) { self.highlightID = nil }
    }

    /// Applies what `key` does to the list open for `token` (`MentionKeyStep.step`); false: the key is not the list's
    /// and the field keeps it.
    func press(_ key: Key, token: MentionToken) -> Bool {
        switch MentionKeyStep.step(key, highlight: highlight, count: count) {
        case .ignored:
            return false
        case .move(let row):
            highlightID = ids[row]
        case .pick(let row):
            pendingPick = ids[row]
        case .dismiss:
            dismiss(token)
        }
        return true
    }

    /// The row a pick asked for, once.
    func takePick() -> String? {
        defer { pendingPick = nil }
        return pendingPick
    }

    /// The field's key press, as the composer hands it over while the list is open (`composerListKeys`).
    func handle(_ press: KeyPress, token: MentionToken) -> KeyPress.Result {
        guard let key = MentionKeyStep.key(press.key, modifiers: press.modifiers, composing: TypedText.composingFocused)
        else { return .ignored }
        // Held, only the arrows repeat; a held Return or Tab picked once already.
        if press.phase == .repeat, key != .up, key != .down { return .ignored }
        return self.press(key, token: token) ? .handled : .ignored
    }

    /// The fallback when a hardware Return or Tab reached the draft instead of the field's key handler (as
    /// `ReturnSends` reads it off the draft): the edit from `old` to `new` that typed it right after the open list's
    /// @word picks the row instead, and the draft keeps `old`. True when it did; the composer then leaves the edit out.
    /// Only with a hardware keyboard (`hardware`), with no Shift or Option held, and never while composing: the
    /// software keyboard's Return stays a new line, or Return Key Sends' send.
    func takesTypedPick(from old: String, to new: String, hardware: Bool, composing: Bool, keyHeld: Bool) -> Bool {
        guard let caret = MentionKeyStep.pickTyped(from: old, to: new), hardware, !composing, !keyHeld,
              let token = MentionToken.at(old, caret: caret), token.end == caret, shows(token), count > 0
        else { return false }
        pendingPick = ids[target]
        return true
    }

    /// The row drawn as the arrows' before any is pressed: the first, while a hardware keyboard is attached (Return
    /// would pick it); none on a touch screen alone.
    var shownHighlight: Int? {
        if let highlight { return highlight }
        return MentionMenuKeys.hardwareKeyboard && count > 0 ? 0 : nil
    }

    /// A hardware keyboard is attached.
    static var hardwareKeyboard: Bool {
        #if os(iOS)
        GCKeyboard.coalesced != nil
        #else
        false
        #endif
    }

    /// Shift or Option is held on a hardware keyboard: Return makes a new line (`ReturnSends.lineBreakKeyHeld`).
    static var lineBreakKeyHeld: Bool {
        #if os(iOS)
        guard let keys = GCKeyboard.coalesced?.keyboardInput else { return false }
        return ReturnSends.lineBreakKeyHeld { keys.button(forKeyCode: $0)?.isPressed == true }
        #else
        false
        #endif
    }
}

/// The field after a typed pick (`MentionMenuKeys.takesTypedPick`): the composer keeps its draft, and the field, which
/// already shows the line break or tab, shows the draft again with the caret back after the @word (as `ReturnSends`
/// takes a sending Return's line break back out of the field).
enum MentionTypedPick {
    @MainActor static func restoreField(_ old: String, over new: String) {
        #if canImport(UIKit)
        guard let caret = MentionKeyStep.pickTyped(from: old, to: new),
              let view = FirstResponder.current as? UITextView, view.text == new else { return }
        view.text = old
        view.selectedRange = NSRange(location: caret, length: 0)
        #endif
    }
}

/// An open composer suggestion list's hold on the field's hardware keys (`EnvironmentValues.composerListKeys`):
/// either the `@` mention list (↑ ↓ Return, Tab, Escape) or the `/` slash list (Escape). Equal while it holds
/// the same list for the same token/dismiss key, so the field is not redrawn on unrelated composer updates.
nonisolated struct ComposerListKeys: Equatable {
    let keys: MentionMenuKeys?
    let token: MentionToken?
    let dismissID: String?
    let onEscape: (@MainActor () -> Void)?

    init(keys: MentionMenuKeys, token: MentionToken) {
        self.keys = keys
        self.token = token
        self.dismissID = nil
        self.onEscape = nil
    }

    init(dismissID: String, onEscape: @escaping @MainActor () -> Void) {
        self.keys = nil
        self.token = nil
        self.dismissID = dismissID
        self.onEscape = onEscape
    }

    static func == (a: Self, b: Self) -> Bool {
        a.keys === b.keys && a.token == b.token && a.dismissID == b.dismissID
    }

    @MainActor func press(_ key: MentionKeyStep.Key) -> Bool {
        if let keys, let token { return keys.press(key, token: token) }
        guard key == .escape, let onEscape else { return false }
        onEscape()
        return true
    }

    @MainActor func handleEscape() -> Bool {
        press(.escape)
    }

    @MainActor func handle(_ press: KeyPress) -> KeyPress.Result {
        if let keys, let token { return keys.handle(press, token: token) }
        guard let key = MentionKeyStep.key(press.key, modifiers: press.modifiers, composing: TypedText.composingFocused),
              key == .escape, press.phase != .repeat
        else { return .ignored }
        return self.press(.escape) ? .handled : .ignored
    }
}

/// The conversation's tasks for an open @ list, read outside any `body`: once when the list opens and again whenever
/// something they were read from changes (the store's tasks, their Agents' states), through `withObservationTracking`.
/// Only the open list holds one (docs/apple/performance.md P4).
@MainActor @Observable
final class MentionTaskFeed {
    private(set) var candidates: [TaskMentionCandidate] = []
    @ObservationIgnored private var conversation: String?
    @ObservationIgnored private var generation = 0

    /// Reads `conversation`'s tasks (nil: none) and follows them until `stop()` or another conversation.
    func follow(_ conversation: String?) {
        guard conversation != self.conversation || generation == 0 else { return }
        self.conversation = conversation
        generation &+= 1
        read()
    }

    func stop() {
        conversation = nil
        generation &+= 1
    }

    private func read() {
        let current = generation
        guard let conversation else {
            if !candidates.isEmpty { candidates = [] }
            return
        }
        let next = withObservationTracking {
            TasksStore.shared.mentionCandidates(of: conversation)
        } onChange: { [weak self] in
            Task { @MainActor in
                guard let self, self.generation == current else { return }
                self.read()
            }
        }
        if next != candidates { candidates = next }
    }
}

/// The folders the @ list read while it was open (`listDir`, the web's `/fs`), each once.
@MainActor @Observable
final class MentionFolders {
    private var listings: [String: [FileEntry]] = [:]
    private(set) var revision: UInt64 = 0

    /// A folder's entries; nil until read (one that could not be read has none).
    func entries(in dir: String) -> [FileEntry]? { listings[dir] }

    private func publish(_ entries: [FileEntry], in dir: String) {
        listings[dir] = entries
        revision &+= 1
    }

    /// Reads dir unless it was read, after a short pause: typing through a path asks only for where it stops.
    func load(_ dir: String, cwd: String, machine: MachineRef, api: APIClient?) async {
        guard listings[dir] == nil else { return }
        guard let api else { publish([], in: dir); return }
        try? await Task.sleep(for: .milliseconds(120))
        guard !Task.isCancelled else { return }
        do {
            let entries = try await api.listDir(machine: machine.id, path: dir, cwd: cwd).entries
            guard !Task.isCancelled else { return }
            publish(entries, in: dir)
        } catch {
            if !Task.isCancelled { publish([], in: dir) } // not a folder, or unreadable: no rows from it
        }
    }
}

/// One active `HubLink` owns one of these: its last successful workspace snapshot, in memory only. A replacement does
/// not accumulate history, and removing the group drops the link and this snapshot with it (performance P2 / P11).
@MainActor
final class MentionWorkspaceCache {
    private(set) var workspaces: [HostWorkspace] = []
    func replace(_ workspaces: [HostWorkspace]) { self.workspaces = workspaces }
}

/// The hub's workspaces for one opening of the @ list. The last good snapshot projects synchronously on a later opening;
/// the catalog and current inputs are unobserved and only changed rows publish. Query changes and a late response always
/// meet at the latest projection.
@MainActor @Observable
final class MentionWorkspaces {
    @ObservationIgnored private var all: [HostWorkspace] = []
    @ObservationIgnored private var query = ""
    @ObservationIgnored private var machines: [Machine] = []
    @ObservationIgnored private var cache: MentionWorkspaceCache?
    @ObservationIgnored private var started = false
    private(set) var rows: [MentionRow] = []

    func update(query: String, machines: [Machine], cache: MentionWorkspaceCache?) {
        if !started, self.cache !== cache {
            self.cache = cache
            all = cache?.workspaces ?? []
        }
        self.query = query
        self.machines = machines
        project()
    }

    /// Reads once while this menu is open. A response replaces the hub's last good snapshot; a failed read keeps it.
    func load(api: APIClient?, group: String) async {
        guard !started else { return }
        started = true
        guard let api else { return }
        do {
            var fetched = try await api.workspaces()
            guard !Task.isCancelled else { return }
            for i in fetched.indices { fetched[i].group = group }
            cache?.replace(fetched)
            all = fetched
            project()
        } catch {
            // An old hub or an unavailable manager leaves the cached rows, if this hub has answered before, in place.
        }
    }

    private func project() {
        let names = Dictionary(machines.map { ($0.ref.path, $0.title) }, uniquingKeysWith: { a, _ in a })
        let next = MentionRows.workspaceRows(all, query: query) { names[$0.path] ?? $0.id }
        if next != rows { rows = next }
    }
}

private struct MentionProjection: Equatable {
    var directory: String?
    var rows: [MentionRow] = []
    var empty: MentionMenu.Empty = .noMatch
    /// Tasks left out of `rows` (`TaskMentionPage.more`), and whether a typed word narrowed them.
    var moreTasks = 0
    var moreFiltered = false
}

/// The @ list for the token being typed: a later opening projects its hub's last good workspaces at once, then reads
/// the folder and workspaces once per opening. A file/folder pick types in the token's place; a workspace/session pick
/// adds context and takes the token out. All row projection lives here, outside `body` (performance P4).
struct ComposerMentionMenu: View {
    @Environment(AppModel.self) private var model
    var token: MentionToken
    @Binding var text: String
    @Binding var selection: TextSelection?
    var source: MentionSource
    /// The composer's hardware keys over the list and the swipe that puts it away (`MentionMenuKeys`); nil: neither.
    var keys: MentionMenuKeys? = nil
    /// A workspace or session picked: its context goes with the message.
    var quote: (ContextRef) -> Void
    @State private var folders = MentionFolders()
    @State private var workspaces = MentionWorkspaces()
    /// The chat's files as the list opened (the web's: the chat may grow meanwhile, the rows stay put).
    @State private var used: [String]?
    @State private var directions: [DirectionMention] = []
    /// The conversation's tasks (`MentionSource.tasks`), read outside `body` while the list is open.
    @State private var tasks = MentionTaskFeed()
    /// The task rows as ranked for the word typed, kept in that order while the word stays (`MentionRows.refreshed`).
    @State private var ranked: (query: String, page: TaskMentionPage)?
    @State private var projection = MentionProjection()

    private var cwd: String? { source.cwd.flatMap { $0.isEmpty ? nil : $0 } }
    private var roles: [String: ModelRole] { source.roles ? model.modelRoles.catalog?.roles ?? [:] : [:] }
    private var taskConversation: String? { source.filter == nil ? source.tasks : nil }

    var body: some View {
        MentionMenu(rows: projection.rows, empty: projection.empty, offersWorkspaces: source.workspaces, offersRoles: source.roles,
                    rolesOnly: source.rolesOnly, moreTasks: projection.moreTasks, moreFiltered: projection.moreFiltered,
                    highlighted: keys?.shownHighlight,
                    dismiss: keys.map { k in { withAnimation(Theme.Motion.standard) { k.dismiss(token) } } },
                    pick: pick)
            .onChange(of: tasks.candidates) { _, _ in rebuild() }
            .onChange(of: taskConversation) { _, conversation in tasks.follow(conversation) }
            .onChange(of: keys?.pendingPick) { _, _ in pickPending() }
            .onAppear {
                if used == nil, source.filter != .sessions { used = source.files() }
                tasks.follow(taskConversation)
                rebuild()
                // This list's rows, even when they equal the default projection (an empty list): a list before it may
                // have left its own count behind.
                keys?.rows(projection.rows.map(\.id))
            }
            .onDisappear { tasks.stop() }
            .onChange(of: token.query, initial: true) { _, query in
                if source.workspaces {
                    workspaces.update(query: query, machines: model.namedMachines,
                                      cache: model.link(source.machine.group)?.workspaceMentions)
                }
                rebuild()
            }
            .onChange(of: source.cwd ?? "") { _, _ in rebuild() }
            .onChange(of: source.filter) { _, _ in
                if used == nil, source.filter != .sessions { used = source.files() }
                rebuild()
            }
            .onChange(of: folders.revision) { _, _ in rebuild() }
            .onChange(of: workspaces.rows) { _, _ in rebuild() }
            .onChange(of: roles) { _, _ in rebuild() }
            .onChange(of: model.mentionDirectionCatalog(for: source), initial: true) { _, catalog in
                directions = catalog?.targets() ?? []
                rebuild()
            }
            .onChange(of: model.herdrTabNameGroups) { _, _ in rebuild() }
            // Agent menus do not observe machine-name changes or project an empty workspace catalog (performance P5).
            .onChange(of: source.workspaces ? model.machineChoices : []) { _, _ in
                workspaces.update(query: token.query, machines: model.namedMachines,
                                  cache: model.link(source.machine.group)?.workspaceMentions)
                rebuild()
            }
            .task(id: projection.directory) {
                guard let dir = projection.directory else { return }
                await folders.load(dir, cwd: cwd ?? "", machine: source.machine, api: model.api(source.machine.group))
            }
            .task {
                guard source.workspaces else { return }
                await workspaces.load(api: model.api(source.machine.group), group: source.machine.group)
            }
            .task(id: source.roles ? AssistantSettingsRequestScope(model) : nil) {
                guard source.roles else { return }
                await model.modelRoles.load()
            }
    }

    private func rebuild() {
        if source.rolesOnly {
            publish(MentionProjection(rows: MentionRows.roles(roles, query: token.query)))
            return
        }
        let includeFiles = source.filter != .sessions
        let dir = includeFiles ? MentionRows.folder(for: token.query, cwd: cwd) : nil
        let listing = dir.flatMap { folders.entries(in: $0) }
        let browsing = includeFiles && MentionRows.browseTarget(token.query, cwd: cwd) != nil
        let rows = MentionRows.rows(query: token.query, cwd: cwd, used: includeFiles ? used ?? [] : [], listing: listing,
                                    sessions: source.filter == .files ? [] : model.sessionsNow, except: source.except,
                                    workspaces: source.workspaces ? workspaces.rows : [], roles: roles,
                                    directions: source.filter == nil ? directions : [], includeFiles: includeFiles,
                                    preferHerdrTabName: { model.prefersHerdrTabName(for: $0) })
        // The conversation's tasks first, unless a slash browses a folder (that lists the folder alone). Ranked when the
        // word changes; in between their states update in place, so a row never moves under a finger.
        let page: TaskMentionPage
        if browsing {
            page = .none
        } else if let ranked, ranked.query == token.query {
            page = MentionRows.refreshed(ranked.page, with: tasks.candidates)
        } else {
            page = MentionRows.taskRows(tasks.candidates, query: token.query)
            ranked = (token.query, page)
        }
        if page.rows.isEmpty, !tasks.candidates.isEmpty, ranked?.page.rows.isEmpty == true, ranked?.query == token.query {
            // The first read came after the list opened with nothing: rank what it brought.
            let fresh = MentionRows.taskRows(tasks.candidates, query: token.query)
            ranked = (token.query, fresh)
            return publishTasks(fresh, rows: rows, dir: dir, listing: listing, browsing: browsing)
        }
        publishTasks(page, rows: rows, dir: dir, listing: listing, browsing: browsing)
    }

    private func publishTasks(_ page: TaskMentionPage, rows: [MentionRow], dir: String?, listing: [FileEntry]?, browsing: Bool) {
        let empty: MentionMenu.Empty = dir != nil && listing == nil ? .reading : browsing ? .noMatchInFolder : .noMatch
        publish(MentionProjection(directory: dir, rows: page.rows + rows, empty: empty, moreTasks: page.more,
                                  moreFiltered: page.filtered))
    }

    /// The row a key or a typed Return asked for, once the list has it.
    private func pickPending() {
        guard let id = keys?.pendingPick, let row = projection.rows.first(where: { $0.id == id }) else { return }
        _ = keys?.takePick()
        pick(row)
    }

    /// Only a changed projection is drawn; the hardware keys then move along the new rows, the arrows staying on theirs.
    private func publish(_ next: MentionProjection) {
        guard next != projection else { return }
        projection = next
        keys?.rows(next.rows.map(\.id))
        if keys?.pendingPick != nil { pickPending() }
    }

    private func pick(_ row: MentionRow) {
        #if os(iOS) || os(visionOS)
        // A keyboard that keeps its composition out of the draft (#2203): confirmed first, and the list follows the
        // text that leaves. A pick now would write over the words still marked.
        if TypedText.composingFocused {
            TypedText.commitFocused(into: $text)
            return
        }
        #endif
        let insert: String
        switch row.kind {
        case .file(let typed, _):
            insert = typed
        case .role(let handle):
            guard source.roles, roles[handle] != nil else { return }
            insert = "@\(handle) "
        case .workspace(let workspace):
            quote(MentionRows.workspaceContext(workspace) { model.namedMachine($0)?.title ?? $0.id })
            insert = ""
        case .direction(let direction):
            let last = model.latest(direction.target).map(\.lastText) ?? direction.lastText
            quote(direction.context(lastText: last))
            insert = ""
        case .session(let key):
            guard let s = model.sessionsNow.first(where: { $0.key == key }) else { return }
            quote(PromptItems.quote(s))
            insert = ""
        case .task(let id):
            // The task's route chip over the composer (`ComposerTopSlot`, `RouteChip`) says where the message goes.
            guard let conversation = source.tasks else { return }
            withAnimation(Theme.Motion.state) { TasksStore.shared.routes[conversation] = id }
            insert = ""
        }
        let r = token.replacing(in: text, with: insert)
        text = r.text
        selection = .cursor(utf16: r.caret, in: text)
    }
}

/// The @ list over the composer: a tap types the row (a file or a folder), quotes it (a session) or sends the next message
/// straight to it (a task). A compact list anchored to the composer, moving with the keyboard: past five and a half rows
/// it scrolls, the half row saying so, as the "/" list (`SlashMenu`), and it never takes more than `roomShare` of the page
/// above the keyboard, nor more than the page leaves besides the rest of the footer, so the header stays clear
/// (`MentionMenu.cap`). A swipe down that starts at its top, or Escape, puts it away (`dismiss`); a hardware keyboard's
/// ↑ ↓ Return and Tab move along and pick (`highlighted`, `MentionMenuKeys`).
struct MentionMenu: View {
    /// What the list says while it has no rows.
    enum Empty: Equatable { case reading, noMatchInFolder, noMatch, noTasks, noMatchingTasks }

    var rows: [MentionRow]
    var empty: Empty
    var offersWorkspaces = false
    var offersRoles = false
    var rolesOnly = false
    /// Tasks the list leaves out (`TaskMentionPage.more`): a row after the tasks says how many, and that typing finds them.
    var moreTasks = 0
    /// A typed word narrowed the tasks: the count row says to keep typing.
    var moreFiltered = false
    /// The list holds only tasks (visionOS's panel): VoiceOver names it so.
    var tasksOnly = false
    /// The row a hardware keyboard's arrows are on, drawn selected; nil: none.
    var highlighted: Int? = nil
    /// Puts the list away (a swipe down at its top, VoiceOver's escape); nil: it goes only with its @word.
    var dismiss: (() -> Void)? = nil
    var pick: (MentionRow) -> Void
    @Environment(\.mentionRoom) private var room
    /// One row's height, as drawn (it follows the text size), and the list's own height as drawn.
    @State private var rowHeight: CGFloat = 0
    @State private var ownHeight: CGFloat = 0
    /// Scrolled to its top: a swipe down there puts the list away; further in it only scrolls back up.
    @State private var atTop = true
    /// Whether the swipe going on started at the top.
    @State private var swipeFromTop: Bool?
    private static let visibleRows: CGFloat = 5.5
    /// The most of the page above the keyboard the list takes.
    static let roomShare: CGFloat = 0.4
    /// The list's own id in its scroll view, to scroll back to its top.
    private static let top = "mention-menu.top"

    /// The list's tallest for its page as measured now (`cap(row:page:reserved:footer:own:)`).
    private var cap: CGFloat {
        Self.cap(row: rowHeight > 0 ? rowHeight : Theme.Size.tapTarget, page: room?.mentionPage ?? 0,
                 reserved: room?.mentionReserved ?? 0, footer: room?.mentionFooter ?? 0, own: ownHeight)
    }

    /// The list's tallest: five and a half rows (`row` tall); no more than `roomShare` of the `page` above the keyboard;
    /// and no more than the page leaves besides what it keeps (`reserved`: its header and the least of the conversation)
    /// and the rest of the footer (`footer` with the list's `own` height taken off: the row of entries, the composer). But
    /// always one row. With no page measured, only the rows count.
    static func cap(row: CGFloat, page: CGFloat, reserved: CGFloat, footer: CGFloat, own: CGFloat) -> CGFloat {
        var cap = row * visibleRows
        guard page > 0 else { return cap }
        cap = min(cap, page * roomShare)
        if footer > 0 { cap = min(cap, page - reserved - max(footer - own, 0)) }
        return max(row, cap)
    }

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                list.id(Self.top)
            }
            .scrollBounceBehavior(.basedOnSize)
            .onScrollGeometryChange(for: Bool.self) { g in
                g.contentOffset.y <= 1 - g.contentInsets.top
            } action: { _, top in
                if atTop != top { atTop = top }
            }
            .onChange(of: highlighted) { _, i in
                guard let i, rows.indices.contains(i) else { return }
                withAnimation(Theme.Motion.state) { proxy.scrollTo(rows[i].id) }
            }
            // Other rows (a word typed): from their top again, not where the longer list was scrolled to.
            .onChange(of: rows.first?.id) { _, _ in proxy.scrollTo(Self.top, anchor: .top) }
        }
        // As tall as its rows up to the cap: the scroll view's ideal height is its content's.
        .frame(maxHeight: cap)
        .fixedSize(horizontal: false, vertical: true)
        .padding(.vertical, Theme.Space.xs)
        .surface(in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
            if abs(ownHeight - h) >= 0.5 { ownHeight = h }
        }
        .simultaneousGesture(swipeDown)
        // A hardware keyboard's Escape also as a key command (as `DecisionReply`'s): the field's text view, or an input
        // method composing in it, can take the key before `onKeyPress` sees it. Outside the rows, no element of the list.
        .background {
            if let dismiss {
                Button(action: dismiss) { Color.clear.frame(width: Theme.Size.hairline, height: Theme.Size.hairline) }
                    .buttonStyle(.plain).keyboardShortcut(.cancelAction).accessibilityHidden(true)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(menuLabel)
        .accessibilityAction(.escape) { dismiss?() } // VoiceOver's scrub, as on a sheet
        .accessibilityIdentifier("mention-menu")
    }

    /// A swipe down that starts at the list's top puts it away; one further in scrolls back up and leaves it open. Where
    /// it started is read when the finger lands, before the list has scrolled under it.
    private var swipeDown: some Gesture {
        DragGesture(minimumDistance: 0)
            .onChanged { _ in
                if swipeFromTop == nil { swipeFromTop = atTop }
            }
            .onEnded { value in
                let fromTop = swipeFromTop == true
                swipeFromTop = nil
                guard let dismiss, fromTop, value.translation.height > Theme.Size.tapTarget,
                      value.translation.height > abs(value.translation.width) else { return }
                dismiss()
            }
    }

    private var menuLabel: String {
        if tasksOnly { return String(localized: "Message a Task") }
        let label = listLabel
        // Persona's conversation: its tasks lead the list.
        return rows.contains(where: \.isTask) ? [String(localized: "Message a Task"), label].joined(separator: ", ") : label
    }

    private var listLabel: String {
        if rolesOnly { return String(localized: "Mention a role") }
        if offersRoles { return String(localized: "Mention a role or add context") }
        return offersWorkspaces ? String(localized: "Mention a file, workspace, or session") : String(localized: "Mention a file or session")
    }

    private var list: some View {
        VStack(spacing: 0) {
            if rows.isEmpty { emptyRow }
            ForEach(Array(rows.enumerated()), id: \.element.id) { i, row in
                // The tasks' and the directions' headings, and the existing boundaries between resource groups.
                if i > 0, row.group != rows[i - 1].group {
                    Divider().padding(.horizontal, Theme.Space.m)
                }
                if row.isTask, i == 0 || !rows[i - 1].isTask {
                    heading("Message a Task", id: "mention-menu.tasks")
                }
                if row.isDirection, i == 0 || !rows[i - 1].isDirection {
                    heading("Directions [Mention Menu]", id: "mention-menu.directions")
                }
                Button { pick(row) } label: { label(row, highlighted: highlighted == i) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(accessibilityName(row))
                    .accessibilityHint(row.isContext ? [row.detail, String(localized: "As context")].joined(separator: ", ") : row.detail)
                    .accessibilityAddTraits(highlighted == i ? AccessibilityTraits.isSelected : [])
                    .accessibilityIdentifier("mention-menu.\(row.id)")
                    .id(row.id)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                        if i == 0, abs(rowHeight - h) >= 0.5 { rowHeight = h }
                    }
                if row.isTask, moreTasks > 0, i == rows.count - 1 || !rows[i + 1].isTask {
                    moreRow
                }
            }
        }
    }

    private func heading(_ title: LocalizedStringKey, id: String) -> some View {
        Text(title)
            .font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Theme.Space.m).padding(.vertical, Theme.Space.xs)
            .accessibilityAddTraits(.isHeader)
            .accessibilityIdentifier(id)
    }

    /// After the tasks while some are left out: how many, and that a word typed after the @ finds them.
    private var moreRow: some View {
        (moreFiltered ? Text("\(moreTasks) more, keep typing to narrow [Mention Menu]")
                      : Text("\(moreTasks) more, type to filter [Mention Menu]"))
            .font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Theme.Space.m).padding(.vertical, Theme.Space.s)
            .accessibilityIdentifier("mention-menu.more")
    }

    /// A task says its state after its title (its dot is not read out).
    private func accessibilityName(_ row: MentionRow) -> String {
        guard let state = row.state else { return row.name }
        return [row.name, state.label].joined(separator: ", ")
    }

    private func label(_ row: MentionRow, highlighted: Bool) -> some View {
        HStack(spacing: Theme.Space.s) {
            if let state = row.state {
                TaskMark(state: state).scaledFrame(width: Theme.Size.iconS)
            } else {
                ThemedIcon(symbol(row)).font(Theme.Font.secondary).foregroundStyle(.secondary).scaledFrame(width: Theme.Size.iconS)
            }
            Text(row.name).font(Theme.Font.secondaryStrong).foregroundStyle(.primary)
                .truncationMode(row.isTask ? .tail : .middle)
                .layoutPriority(1)
            if row.isTask {
                // Where a task runs keeps its room beside a long title, which gives way first.
                Text(row.detail).font(Theme.Font.caption).foregroundStyle(.secondary)
                    .truncationMode(.tail)
                    .scaledWidthCap(Theme.Size.box120)
                    .layoutPriority(2)
            } else {
                Text(row.detail).font(Theme.Font.caption).foregroundStyle(.secondary)
                    .truncationMode(row.isContext || row.isRole ? .tail : .head)
            }
            Spacer(minLength: Theme.Space.s)
            if row.isContext {
                Text("As context").font(Theme.Font.caption).foregroundStyle(.tertiary).fixedSize()
            }
        }
        .lineLimit(1)
        .padding(.horizontal, Theme.Space.m)
        .scaledFrame(minHeight: Theme.Size.tapTarget)
        .background {
            if highlighted {
                RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous)
                    .fill(Theme.Fill.chip)
                    .padding(.horizontal, Theme.Space.xs)
            }
        }
        .contentShape(.rect)
    }

    private func symbol(_ row: MentionRow) -> String {
        switch row.kind {
        case .role: Theme.Icon.mention
        case .session, .direction: Theme.Icon.agentChat
        case .workspace: Theme.Icon.folder
        case .file(_, let folder): folder ? Theme.Icon.folder : Theme.Icon.document
        case .task: Theme.Icon.routeToTask
        }
    }

    private var emptyRow: some View {
        HStack(spacing: Theme.Space.s) {
            if empty == .reading { ProgressView().controlSize(.small) }
            switch empty {
            case .reading: Text("Reading folder…")
            case .noMatchInFolder: Text("Nothing matches in this folder")
            case .noTasks: Text("No tasks in this chat yet")
            case .noMatchingTasks: Text("No matching tasks")
            case .noMatch:
                if rolesOnly {
                    Text("No matching roles")
                } else if offersRoles {
                    Text("No matching roles or context")
                } else if offersWorkspaces {
                    Text("No matching files, workspaces, or sessions")
                } else {
                    Text("No matching files or sessions")
                }
            }
            Spacer(minLength: 0)
        }
        .font(Theme.Font.secondary)
        .foregroundStyle(.secondary)
        .lineLimit(1)
        .padding(.horizontal, Theme.Space.m)
        .scaledFrame(minHeight: Theme.Size.tapTarget)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("mention-menu.empty")
    }
}
