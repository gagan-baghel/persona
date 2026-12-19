import Foundation
import SwiftUI

// Forwarding a message (#3807; docs/protocol/protocol.md "Forwarded messages", docs/apple/ios.md "Forwarding a message"):
// long-press › Forward › a target, and that chat opens with the message over its box as a card, as Telegram does. What
// goes out is the user's own message: a `<persona-context kind="forward">` block (the original and where it came from)
// before the note typed under it, sent through the chat's usual send. Nothing is written back to the original chat.

/// The forward block: what it carries and how it is written and read.
nonisolated enum ForwardMessage {
    static let kind = "forward"
    /// The most of the original a forward carries; a longer one is cut with a note saying so.
    static let limit = 20_000
    /// Several forwarded at once (#3838) share this many characters between them: each is cut at `limit(count:)`.
    static let total = 60_000
    /// The most messages one forward takes (spec/fixtures/forward/several.json `budget`).
    static let most = 30

    /// Where each of `count` messages forwarded together is cut: the smaller of `limit` and their share of `total`.
    static func limit(count: Int) -> Int { min(limit, total / max(count, 1)) }

    /// Whose message it was: the user's own, Persona's, an Agent's, or another source's (a relay, a patrol).
    enum Role: String, Sendable {
        case user, persona, agent, other
    }

    /// Where the forwarded message is and who wrote it, as the chat it was pressed in knows them.
    struct Source: Sendable, Equatable {
        var key: SessionKey
        var item: String
        var role: Role
        /// Who wrote it, by name: "Persona", the Agent's ("Claude"), a source's ("@Patrol"); unused for the user's own.
        var author: String
        /// The chat's title.
        var chat: String
        /// The Agent's project ("weather › tests"); nil for Persona's chats.
        var project: String?
        /// The computer's name; nil for Persona's chats.
        var machine: String?
        var time: Date?
        /// The original's address when it is not an Agent's or Persona's chat (a personal Agent's conversation, #23197);
        /// nil: the session's link (`url`).
        var link: String? = nil
    }

    /// The block for a message whose text, as the transcript has it, is `raw`.
    static func ref(_ raw: String, from s: Source, limit: Int = ForwardMessage.limit) -> ContextRef {
        var extra = ["role": s.role.rawValue, "author": author(s), "chat": s.chat]
        if let p = s.project, !p.isEmpty { extra["project"] = p }
        if let m = s.machine, !m.isEmpty { extra["machine"] = m }
        if let t = s.time { extra["time"] = timeFormat.string(from: t) }
        var ref = ContextRef(kind: kind, title: "", url: s.link ?? url(s.key, item: s.item), text: body(raw, machine: s.machine, limit: limit),
                             msg: s.item, extra: extra)
        ref.title = heading(ref)
        return ref
    }

    /// The name a block carries for its author: the user's own message is "Me" in the sender's language, as quotes say.
    private static func author(_ s: Source) -> String {
        s.role == .user ? String(localized: "Me") : s.author
    }

    /// What of `raw` a forward carries: the words as the chat shows them, without the hub's metadata and transport blocks;
    /// the quotes and forwards it opened with as `> ` lines led by their heading; files on its computer by name; cut at
    /// `limit`.
    static func body(_ raw: String, machine: String? = nil, limit: Int = ForwardMessage.limit) -> String {
        let parsed = ContextRef.parse(MessageSource.strippingMetadata(raw))
        var parts: [String] = []
        for r in parsed.refs where r.isQuote {
            let lines = [r.quoteHeading] + r.text.components(separatedBy: "\n")
            parts.append(lines.map { "> " + $0 }.joined(separator: "\n"))
        }
        let attached = AttachedFile.parse(parsed.rest)
        let words = UserBubble.display(attached.rest)
        if !words.isEmpty { parts.append(words) }
        for f in attached.files {
            parts.append(machine.map { String(localized: "(File on \($0): \(f.name))") } ?? String(localized: "(File: \(f.name))"))
        }
        let text = parts.joined(separator: "\n\n")
        guard text.count > limit else { return text }
        return String(text.prefix(limit)) + "\n\n" + String(localized: "(The original is longer and was cut here.)")
    }

    /// The original message's address: the session's link (as an @-quoted session's) with the item.
    static func url(_ key: SessionKey, item: String) -> String {
        var c = URLComponents()
        c.scheme = "persona"
        c.host = "session"
        c.path = "/\(key.machineID)/\(key.sessionID)"
        if !item.isEmpty { c.queryItems = [URLQueryItem(name: "at", value: item)] }
        // `#` in a Claude item id is a fragment to URLComponents' query encoder: write it escaped.
        return (c.string ?? "").replacingOccurrences(of: "#", with: "%23")
    }

    /// `refs` in the runs they are shown in, as indices: forwards next to each other whose `url` names the same session
    /// make one run (one card); every other block is a run of its own.
    static func runs(_ refs: [ContextRef]) -> [[Int]] {
        var out: [[Int]] = []
        for i in refs.indices {
            if i > 0, together(refs[i - 1], refs[i]) { out[out.count - 1].append(i) } else { out.append([i]) }
        }
        return out
    }

    /// The forwards that read as one card, as indices of `refs` (several.json `groups`): another session's forward or
    /// any other block ends a group.
    static func groups(_ refs: [ContextRef]) -> [[Int]] {
        runs(refs).filter { refs[$0[0]].isForward && origin(refs[$0[0]]) != nil }
    }

    private static func together(_ a: ContextRef, _ b: ContextRef) -> Bool {
        guard a.isForward, b.isForward, let x = origin(a), let y = origin(b) else { return false }
        return x.machine == y.machine && x.session == y.session
    }

    /// Several forwarded together, as their card's first line: "3 Forwarded Messages · Network tests".
    static func groupHeading(_ refs: [ContextRef]) -> String {
        let chat = refs.first?.extra?["chat"] ?? ""
        return chat.isEmpty ? String(localized: "\(refs.count) Forwarded Messages")
            : String(localized: "\(refs.count) Forwarded Messages · \(chat)")
    }

    /// One of several over the box, on a line: "Claude: the words".
    static func line(_ r: ContextRef) -> String {
        String(localized: "\(shownAuthor(r)): \(r.quoteSummary) [Forwarded Line]")
    }

    /// One of several in a sent card, over its words: who wrote it and when ("Claude · 10:24").
    static func byline(_ r: ContextRef, now: Date = .now) -> String {
        let when = r.extra?["time"].flatMap { timeFormat.date(from: $0) }.map { shortTime($0, now: now) }
        return [shownAuthor(r), when].compactMap { $0 }.joined(separator: " · ")
    }

    /// The session and item a forward's `url` names; nil when it names none.
    static func origin(_ ref: ContextRef) -> (machine: String, session: String, item: String?)? {
        guard let c = URLComponents(string: ref.url), HubNaming.accepts(scheme: c.scheme), c.host == "session" else { return nil }
        let parts = c.path.split(separator: "/").map(String.init)
        guard parts.count == 2 else { return nil }
        let item = c.queryItems?.first { $0.name == "at" }?.value.flatMap { $0.isEmpty ? nil : $0 }
        return (parts[0], parts[1], item ?? (ref.msg.isEmpty ? nil : ref.msg))
    }

    /// `time` as written: ISO 8601 with the sender's offset. ISO8601DateFormatter is safe to share between threads.
    nonisolated(unsafe) static let timeFormat: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        f.timeZone = .current
        return f
    }()

    /// The card's first line: "Forwarded from Claude · Network tests".
    static func heading(_ r: ContextRef) -> String {
        let who = shownAuthor(r)
        let chat = r.extra?["chat"] ?? ""
        return chat.isEmpty ? String(localized: "Forwarded from \(who)") : String(localized: "Forwarded from \(who) · \(chat)")
    }

    /// The author as this device names it: the user's own message is "Me" in this device's language.
    static func shownAuthor(_ r: ContextRef) -> String {
        if r.extra?["role"] == Role.user.rawValue { return String(localized: "Me") }
        let a = r.extra?["author"] ?? ""
        return a.isEmpty ? String(localized: "Messages [Quote Views 4da199]") : a
    }

    /// The card's second line: the computer and when ("MacBook Pro · 10:24"); nil when it knows neither.
    static func meta(_ r: ContextRef, now: Date = .now) -> String? {
        let when = r.extra?["time"].flatMap { timeFormat.date(from: $0) }.map { shortTime($0, now: now) }
        let parts = [r.extra?["machine"], when].compactMap { $0 }.filter { !$0.isEmpty }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// A time of today as the time alone, another day's with its date.
    static func shortTime(_ d: Date, now: Date = .now) -> String {
        Calendar.current.isDate(d, inSameDayAs: now)
            ? d.formatted(date: .omitted, time: .shortened)
            : d.formatted(.dateTime.month(.abbreviated).day().hour().minute())
    }

    /// The composer's line under the card: which computer it comes from and where it goes. `to`: the target's Agent
    /// ("Codex") and computer, or nil for Persona.
    static func route(from: String?, to: (agent: String, machine: String?)?) -> String {
        let from = from.flatMap { $0.isEmpty ? nil : $0 }
        guard let to else {
            return from.map { String(localized: "From \($0) · to Persona") } ?? String(localized: "To Persona")
        }
        guard let machine = to.machine, !machine.isEmpty else { return String(localized: "To \(to.agent) [Forward Route]") }
        if let from, from != machine { return String(localized: "From \(from) · to \(to.agent) on \(machine)") }
        return String(localized: "To \(to.agent) on \(machine)")
    }
}

/// Where a forward can go.
nonisolated enum ForwardTarget: Hashable, Sendable {
    /// Persona's main conversation (a new one when there is none yet).
    case persona
    /// A new Agent: New Chat with the forward as its first message's context.
    case newAgent
    /// An Agent's session or another Persona conversation.
    case session(SessionKey)
}

/// The picker's lists (`ForwardSheet`, Dev Send): which sessions a forward may go to, in what order and under which
/// headings. The order is the one the app lists them in elsewhere (#28723), so a chat is where the user knows it from:
/// Persona's chats as the sidebar lists them (`AssistantSidebarGroups.chats`), then the Agents as the Agents list lists
/// them (`AgentListSections`), a folded section's in its place. What those do not show follows: Agents the list does not
/// have (another computer of the machine menu, another hub's) by computer, in the list's order; Persona's chats past
/// Recent last, under Other Persona Chats. A search only leaves out what does not match, never moves a row, and also
/// finds ended Agents. Built from the sessions the app already has; nothing is fetched.
nonisolated enum ForwardTargets {
    /// A heading of the sidebar's or the Agents list's ("" for none) and its chats, in their order.
    struct Section: Identifiable, Equatable {
        var id: String
        var title: String
        var sessions: [Session]
    }

    /// Whether `s` can take a forward from the chat `from`: another chat on the same hub that takes messages; an Agent
    /// on an online computer, live or (`ended`) one the send resumes; never Health's conversations.
    static func takes(_ s: Session, from: SessionKey, ended: Bool, online: (MachineRef) -> Bool) -> Bool {
        guard s.key != from, s.key.group == from.group, s.canSend, !s.inSpace, s.archived != true else { return false }
        if s.assistant { return true }
        return online(s.machineRef) && (ended || s.state.isLive)
    }

    /// The second line of a session's row: who answers there and its project, and its computer where rows mix them.
    static func detail(_ s: Session, machine: String?) -> String {
        if s.assistant { return "Persona" }
        let project = s.spaceName.flatMap { $0.isEmpty ? nil : $0 } ?? s.folderName
        return [s.agentLabel, project, machine].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The sections for `query`. `persona`: the sidebar's Persona sections and `rest`, the chats past Recent; `agents`:
    /// the Agents list's sections; `machines`: the computers in the list's order with their names; `ordered`: the
    /// list's order of rows, for the Agents it does not have; `title`: a row's title as the lists name it (a
    /// direction's name). `main` has its own row above the lists.
    static func sections(_ all: [Session], from: SessionKey, main: SessionKey?, persona: [Section], rest: [Session], agents: [Section],
                         machines: [(ref: MachineRef, name: String)], query: String, online: (MachineRef) -> Bool,
                         ordered: ([Session]) -> [Session] = { $0 }, title: (Session) -> String = { $0.displayTitle }) -> [Section] {
        let latest: (Session, Session) -> Bool = { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }
        let name: (MachineRef) -> String = { ref in machines.first { $0.ref == ref }?.name ?? ref.id }
        let terms = query.lowercased().split(whereSeparator: \.isWhitespace).map(String.init)
        let searching = !terms.isEmpty
        let byKey = Dictionary(all.map { ($0.key, $0) }, uniquingKeysWith: { a, _ in a })
        func matches(_ s: Session) -> Bool {
            guard searching else { return true }
            let hay = [title(s), s.slotName ?? "", detail(s, machine: s.assistant ? nil : name(s.machineRef))].joined(separator: " ").lowercased()
            return terms.allSatisfy { hay.contains($0) }
        }
        // the chats of `list` that take the forward and match, each once, in the first place the lists have it
        var placed = Set<SessionKey>()
        func take(_ list: [Session]) -> [Session] {
            list.compactMap { x -> Session? in
                let s = byKey[x.key] ?? x
                guard !placed.contains(s.key), s.key != main, takes(s, from: from, ended: searching, online: online), matches(s) else { return nil }
                placed.insert(s.key)
                return s
            }
        }
        var out: [Section] = []
        func add(_ id: String, _ title: String, _ rows: [Session]) {
            if !rows.isEmpty { out.append(Section(id: id, title: title, sessions: rows)) }
        }
        for g in persona { add("persona:" + g.id, g.title, take(g.sessions.filter(\.assistant))) }
        for g in agents { add("agents:" + g.id, g.title, take(g.sessions.filter { !$0.assistant })) }
        let left = take(ordered(all.filter { !$0.assistant }))
        for m in machines { add("machine:" + m.ref.path, m.name, left.filter { $0.machineRef == m.ref }) }
        add("machine:", "", left.filter { s in !machines.contains { $0.ref == s.machineRef } })
        add("more", String(localized: "Other Persona Chats"), take(rest + all.filter(\.assistant).sorted(by: latest)))
        return out
    }
}

extension ForwardTargets {
    /// What a picker's lists are made from, read once as it opens (#28723): the sidebar's Persona chats, the Agents
    /// list's sections, its computers and its order of rows, and a row's title as those lists name it.
    struct Lists {
        var persona: [Section] = []
        var rest: [Session] = []
        var agents: [Section] = []
        var machines: [(ref: MachineRef, name: String)] = []
        var ordered: ([Session]) -> [Session] = { $0 }
        var title: (Session) -> String = { $0.displayTitle }
    }

    /// The lists for a forward on `group`'s hub: Persona's chats as the sidebar lists them (`AssistantSidebarGroups.chats`:
    /// Directions under their names, ordinary Pinned chats, Waiting for You, Recent, and the rest; what the attention
    /// limit folds away in its place), the Agents as the Agents list does (`AgentListSections`).
    @MainActor static func lists(_ model: AppModel, group: String) -> Lists {
        let chats = AssistantSidebarGroups.chats(model.assistantConversations, model: model,
                                                 tasks: AssistantTaskChatsStore.shared.known(on: model.api), open: true)
        let names = model.directionNames
        let order = AgentListSettings.projection(model).order
        var personaSections: [Section] = []
        if !model.conversationPinsOrthogonal {
            personaSections.append(Section(id: "directions", title: String(localized: "Directions [Conversation Pins]"), sessions: chats.directions.compactMap(\.session)))
        }
        personaSections.append(Section(id: "pinned", title: String(localized: "Pinned [Conversation Pins]"), sessions: chats.pinned))
        personaSections.append(Section(id: "waiting", title: AssistantSidebarGroups.Attention.waitingTitle, sessions: chats.sections.waiting))
        personaSections.append(Section(id: "recent", title: String(localized: "Recent"), sessions: chats.sections.recent))
        return Lists(
            persona: personaSections,
            rest: chats.rest,
            agents: AgentListSections.now(model).map { Section(id: $0.id, title: $0.title, sessions: $0.sessions) },
            // every computer of the hub: an Agent the list leaves out may run on one another assistant has
            machines: model.machines.filter { $0.group == group }.map { (ref: $0.ref, name: $0.title) },
            ordered: { order.ordered($0) },
            title: { s in s.assistant ? (names[s.sessionID].flatMap { $0.isEmpty ? nil : $0 } ?? s.displayTitle) : s.displayTitle })
    }
}

/// Forward To kept the targets forwards went to lately and listed them first (#3807) until #28723: it lists the chats in
/// the app's own order now, so nothing writes them. What an earlier version kept goes with its hub group (`forget`).
enum ForwardMemory {
    static let base = "forward.recentTargets"

    static func forget(group: String, defaults: UserDefaults = .standard) {
        defaults.removeObject(forKey: PinsStore.name(base, group))
    }
}

extension AppModel {
    /// Puts the forward over `target`'s box (with the pictures it carries) and opens that chat, focused, ready for a
    /// note. Persona with no main conversation yet: the new conversation's box. A new Agent is New Chat's, opened by
    /// the chat (`ForwardSheet`). Several forwarded together (#3838) go over the box in the chat's order, as one bar.
    func forward(_ refs: [ContextRef], images: [UIImage], to target: ForwardTarget, group: String) {
        guard let first = refs.first else { return }
        let from = first.extra?["machine"]
        switch target {
        case .newAgent:
            return
        case .persona:
            if let main = assistantMain, main.group == group {
                place(refs, images: images, on: main, route: ForwardMessage.route(from: from, to: nil))
                openAssistantConversation(main) // `open` takes a conversation it has not listed for an Agent's
            } else {
                let draft = starterDraft("")
                for ref in refs {
                    var r = ref
                    r.route = ForwardMessage.route(from: from, to: nil)
                    draft.quotes = (ContextRef.adding(r, to: draft.quotes) ?? draft.quotes)
                }
                // held to the hub's pictures, the rest as files to the assistant's computer (#12973)
                let spill = MessagePhotos.spill(into: draft.held.files, machine: hubRef(assistantConfig?.machineID ?? hubMachineID), model: self)
                for img in images { MessagePhotos.add(img, to: &draft.held.images, model: self, limits: imageLimits(), spill: spill) }
                selectedTab = .assistant
                #if os(iOS)
                if let shell = tabRouter as? ShellState {
                    shell.show(.newConversation)
                    shell.drawer.close()
                } else {
                    assistantCurrent = nil
                }
                #else
                assistantCurrent = nil
                #endif
            }
        case .session(let key):
            let s = session(key)
            let to: (agent: String, machine: String?)? = s?.assistant == true ? nil
                : (s?.agentLabel ?? "Claude", machine(key.machineRef)?.name)
            place(refs, images: images, on: key, route: ForwardMessage.route(from: from, to: to))
            if s?.assistant == true { openAssistantConversation(key) } else { open(key) }
        }
    }

    private func place(_ refs: [ContextRef], images: [UIImage], on key: SessionKey, route: String) {
        var now = composerContexts[key] ?? []
        for ref in refs {
            var r = ref
            r.route = route
            now = ContextRef.adding(r, to: now) ?? now
        }
        composerContexts[key] = now
        // the box holds them to the hub's pictures and sends the rest as files (`MessagePhotos.add`, #12973)
        if !images.isEmpty { composerInbox[key, default: []].append(contentsOf: images) }
        composerFocus = key
    }
}

/// A pressed message on its way to the picker (`MessageMenu.forwarding`): where it is and who wrote it, its text as the
/// chat holds it, how to read the whole of it when the chat holds it cut, its pictures, and the same message as a share
/// card (Share as Image, at the top of the picker).
struct ForwardDraft: Identifiable {
    /// One message of the forward: where it is and who wrote it, its text as the chat holds it, how to read the whole
    /// of it when the chat holds it cut, and its pictures (your own message's) as paths on its computer.
    struct Piece {
        var source: ForwardMessage.Source
        var raw: String
        var full: (() async throws -> String)?
        var images: [String] = []
    }

    let id = UUID()
    /// The messages, in the chat's order: one, or several picked with Select Messages (#3838).
    var pieces: [Piece]
    var loadImage: (String) async -> UIImage? = { _ in nil }
    /// The same message as a share card (Share as Image); nil for several.
    var share: ShareMessage?
    /// Forward To offers Select Messages… to pick more in its chat.
    var selects = false

    init(source: ForwardMessage.Source, raw: String, full: (() async throws -> String)? = nil, images: [String] = [],
         loadImage: @escaping (String) async -> UIImage? = { _ in nil }, share: ShareMessage?, selects: Bool = false) {
        self.init(pieces: [Piece(source: source, raw: raw, full: full, images: images)], loadImage: loadImage, share: share,
                  selects: selects)
    }

    init(pieces: [Piece], loadImage: @escaping (String) async -> UIImage? = { _ in nil }, share: ShareMessage? = nil,
         selects: Bool = false) {
        self.pieces = pieces
        self.loadImage = loadImage
        self.share = share
        self.selects = selects
    }

    /// The first message's source: the chat it is forwarded from.
    var source: ForwardMessage.Source { pieces[0].source }

    /// The forward as the chat has it now: the picker's preview (the whole text is read when it goes).
    var previews: [ContextRef] {
        let limit = ForwardMessage.limit(count: pieces.count)
        return pieces.map { ForwardMessage.ref($0.raw, from: $0.source, limit: limit) }
    }

    /// The forward with the whole text and its pictures, as it goes: several share `ForwardMessage.total`, and their
    /// pictures what a box can take, the hub's pictures and its files (#12973), the earlier messages' first.
    func complete() async throws -> (refs: [ContextRef], images: [UIImage]) {
        let limit = ForwardMessage.limit(count: pieces.count)
        var refs: [ContextRef] = []
        var pictures: [UIImage] = []
        for p in pieces {
            let text = try await p.full?() ?? p.raw
            refs.append(ForwardMessage.ref(text, from: p.source, limit: limit))
            for path in p.images where pictures.count < ImageLimits.standard.perMessage + FileAttachments.most {
                if let img = await loadImage(path) { pictures.append(img) }
            }
        }
        return (refs, pictures)
    }
}

/// What the picker leaves for the chat to do once it has gone: the chat opens the next sheet or the target.
enum ForwardOutcome {
    case share(ShareMessage)
    /// Select Messages…: the chat starts selecting with this message picked (#3838).
    case select(String)
    case newAgent([ContextRef], [UIImage])
    case target([ContextRef], [UIImage], ForwardTarget)
}

/// A forward on its way to a new Agent (New Chat with it over the first message).
struct ForwardNewAgent: Identifiable {
    let id = UUID()
    var refs: [ContextRef]
    var images: [UIImage]
}
