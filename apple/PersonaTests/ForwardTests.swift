import Foundation
import PersonaModuleAPI
import Testing
@testable import Persona
import PersonaWire

/// Forwarding a message (#3807, docs/protocol/protocol.md "Forwarded messages"): the block as spec/fixtures/forward
/// writes and reads it, what of a message it carries, where it may go, and the targets remembered.
struct ForwardTests {
    @MainActor @Test func messageShortcutsRequireDeviceChoicesAndRemainEligible() {
        let menu = MessageMenu()
        menu.forward = { _ in }
        let bar = MessageBarInfo(id: "answer", text: "Example reply", isUser: false, pending: false)
        let region = MessageFooterPlacement.region
        let copy = MessageFooterPlacement.copy.id
        let forward = MessageFooterPlacement.forward.id
        let accepted = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: region.id, entries: [
            UIPlacementEntry(id: copy, binding: .init(hosts: ["ios"]), visibility: .pinned),
            UIPlacementEntry(id: forward, binding: .init(hosts: ["ios"]), visibility: .more)
        ])
        var layout = UIPlacementLayout(baseline: [accepted])
        let recommendation = UIPlacementRecommendation(baseline: [accepted])
        let initial = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: .iPhone, region: region)
        #expect(MessageActionBar.actions(for: bar, menu: menu, placement: initial, pinned: true).isEmpty)
        #expect(MessageActionBar.actions(for: bar, menu: menu, placement: initial).contains { $0.placement == .copy })

        layout.overrides = [UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: region.id, entries: [
            UIPlacementEntry(id: copy, visibility: .pinned), UIPlacementEntry(id: forward, visibility: .hidden)
        ])]
        let phone = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: .iPhone, region: region)
        let tablet = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: .iPad, region: region)
        #expect(MessageActionBar.actions(for: bar, menu: menu, placement: phone, pinned: true).map(\.placement) == [.copy])
        let more = MessageActionBar.actions(for: bar, menu: menu, placement: phone).map(\.placement)
        #expect(!more.contains(.copy) && !more.contains(.forward))
        #expect(more.contains(.shareImage))
        #expect(MessageActionBar.actions(for: bar, menu: menu, placement: tablet, pinned: true).isEmpty)
    }

    private static let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private struct Fixtures: Decodable {
        struct Block: Decodable {
            var title: String
            var url: String
            var msg: String
            var attributes: [String: String]
            var text: String
        }
        struct Expected: Decodable {
            struct Origin: Decodable { var machine: String; var session: String; var item: String? }
            var kind: String
            var title: String
            var url: String
            var msg: String
            var attributes: [String: String]
            var text: String
            var rest: String
            var origin: Origin
        }
        struct Case: Decodable {
            var name: String
            var block: Block?
            var xml: String?
            var message: String?
            var expected: Expected?
        }
        var version: Int
        var cases: [Case]
    }

    @Test func writesAndReadsTheSharedCases() throws {
        let data = try Data(contentsOf: Self.repo.appending(path: "spec/fixtures/forward/cases.json"))
        let fixtures = try JSONDecoder().decode(Fixtures.self, from: data)
        #expect(fixtures.version == 1)
        #expect(fixtures.cases.count >= 3)
        for c in fixtures.cases {
            if let b = c.block {
                let ref = ContextRef(kind: ForwardMessage.kind, title: b.title, url: b.url, text: b.text, msg: b.msg, extra: b.attributes)
                #expect(ref.xml == c.xml, "\(c.name)")
                // What it writes reads back as the same block.
                let back = ContextRef.parse(ref.xml).refs.first
                #expect(back?.extra == b.attributes && back?.url == b.url && back?.msg == b.msg, "\(c.name)")
                continue
            }
            let parsed = ContextRef.parse(c.message ?? "")
            let r = try #require(parsed.refs.first, "\(c.name)")
            let e = try #require(c.expected)
            #expect(r.kind == e.kind && r.title == e.title && r.url == e.url && r.msg == e.msg, "\(c.name)")
            #expect(r.extra == e.attributes, "\(c.name)")
            #expect(r.text == e.text && parsed.rest == e.rest, "\(c.name)")
            let o = try #require(ForwardMessage.origin(r))
            #expect(o.machine == e.origin.machine && o.session == e.origin.session && o.item == e.origin.item, "\(c.name)")
            #expect(r.isForward && r.isQuote && !r.isSession, "\(c.name): a forward is a quote card, not an @-session")
        }
    }

    private struct Several: Decodable {
        struct Budget: Decodable {
            struct Case: Decodable { var count: Int; var limit: Int }
            var each: Int
            var total: Int
            var most: Int
            var cases: [Case]
        }
        struct Write: Decodable { var name: String; var blocks: [Fixtures.Block]; var note: String; var message: String }
        struct Read: Decodable { var name: String; var message: String; var msgs: [String]; var rest: String; var groups: [[Int]] }
        var version: Int
        var budget: Budget
        var write: [Write]
        var read: [Read]
    }

    /// Several at once (#3838): one block per message, the shared budget, and which blocks read as one card.
    @Test func writesAndReadsSeveralAtOnce() throws {
        let data = try Data(contentsOf: Self.repo.appending(path: "spec/fixtures/forward/several.json"))
        let f = try JSONDecoder().decode(Several.self, from: data)
        #expect(f.version == 1)
        #expect(f.budget.each == ForwardMessage.limit && f.budget.total == ForwardMessage.total && f.budget.most == ForwardMessage.most)
        for c in f.budget.cases { #expect(ForwardMessage.limit(count: c.count) == c.limit, "budget \(c.count)") }
        for w in f.write {
            let refs = w.blocks.map { ContextRef(kind: ForwardMessage.kind, title: $0.title, url: $0.url, text: $0.text, msg: $0.msg, extra: $0.attributes) }
            #expect(ContextRef.message(refs, body: w.note) == w.message, "\(w.name)")
        }
        for r in f.read {
            let parsed = ContextRef.parse(r.message)
            #expect(parsed.refs.map(\.msg) == r.msgs && parsed.rest == r.rest, "\(r.name)")
            #expect(ForwardMessage.groups(parsed.refs) == r.groups, "\(r.name)")
        }
        // A long one among several is cut at its share, and says so.
        let long = String(repeating: "x", count: ForwardMessage.limit)
        let share = ForwardMessage.limit(count: 4)
        let cut = ForwardMessage.body(long, limit: share)
        #expect(cut.hasPrefix(String(repeating: "x", count: share)) && !cut.hasSuffix("x") && cut.count < long.count)
    }

    private static let key = SessionKey(group: "", machineID: "macbook", sessionID: "a1f3c2d4-0000-4000-8000-000000000006")

    private static func source(_ role: ForwardMessage.Role = .agent, time: Date? = nil) -> ForwardMessage.Source {
        ForwardMessage.Source(key: key, item: "e5f0#12", role: role, author: "Claude", chat: "Network tests",
                              project: "weather › tests", machine: "MacBook Pro", time: time)
    }

    @Test func aForwardCarriesItsSourceAndALinkBack() throws {
        let t = Date(timeIntervalSince1970: 1_762_827_840)
        let ref = ForwardMessage.ref("The answer", from: Self.source(time: t))
        #expect(ref.kind == "forward" && ref.text == "The answer" && ref.msg == "e5f0#12")
        #expect(ref.extra?["role"] == "agent" && ref.extra?["author"] == "Claude" && ref.extra?["chat"] == "Network tests")
        #expect(ref.extra?["project"] == "weather › tests" && ref.extra?["machine"] == "MacBook Pro")
        #expect(ref.extra?["time"].flatMap { ForwardMessage.timeFormat.date(from: $0) } == t)
        #expect(ref.title == ForwardMessage.heading(ref) && ref.title.contains("Claude") && ref.title.contains("Network tests"))
        // The link names the session and the item, `#` escaped, and reads back.
        #expect(ref.url == "persona://session/macbook/a1f3c2d4-0000-4000-8000-000000000006?at=e5f0%2312")
        let o = try #require(ForwardMessage.origin(ref))
        #expect(o.machine == "macbook" && o.session == Self.key.sessionID && o.item == "e5f0#12")
        // The user's own message is "Me", never the chat's Agent; Persona's chats have no project or computer.
        let mine = ForwardMessage.ref("Mine", from: Self.source(.user))
        #expect(mine.extra?["role"] == "user" && mine.extra?["author"] == String(localized: "Me"))
        var persona = Self.source(.persona)
        persona.project = nil
        persona.machine = nil
        let p = ForwardMessage.ref("Hi", from: persona)
        #expect(p.extra?["project"] == nil && p.extra?["machine"] == nil)
    }

    @Test func theBodyIsWhatTheChatShows() {
        // The hub's provenance metadata and the photo note go; a quote it opened with stays, as `> ` lines.
        let quote = ContextRef.quote("Earlier words", from: "Claude", msg: "q1")
        let raw = "<persona-context kind=\"message-source\" title=\"\">\n{\"author\":\"user\"}\n</persona-context>\n"
            + quote.xml + "\n\nMy words\n<attached_images>\n/Users/me/.persona/inbox/a.jpg\n</attached_images>"
        let body = ForwardMessage.body(raw)
        #expect(body == "> \(quote.quoteHeading)\n> Earlier words\n\nMy words")
        #expect(!body.contains("message-source") && !body.contains("attached_images"))
        // A very long one is cut, and says so.
        let long = String(repeating: "x", count: ForwardMessage.limit + 500)
        let cut = ForwardMessage.body(long)
        #expect(cut.hasPrefix(String(repeating: "x", count: ForwardMessage.limit)) && cut.count < long.count + 100)
        #expect(cut != long && !cut.hasSuffix("x"))
    }

    @MainActor @Test func aForwardKeepsPickedContextAndDropsRecovery() async throws {
        let quote = ContextRef(kind: "context", title: "Trip notes", url: "", text: "Confirmed dates")
        let raw = """
            <persona-context kind="compaction-recovery">
            New recovery record
            <attached_images>
            /tmp/recovery.png
            </attached_images>
            </persona-context>
            <persona-context kind="context" title="Compaction recovery" checkpoint="cp-1">Old recovery record</persona-context>
            \(quote.xml)

            What should I book?
            """
        let item = Item(id: "u1", seq: 1, ts: nil, role: "user", kind: .text, text: raw)
        let bar = try #require(ChatRow.user(item).pickBar)
        #expect(bar.pickLabel == "What should I book?")
        let folder = URL.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        let draft = ChatView.forwardDraft(bar, key: Self.key, model: model, menu: MessageMenu())
        let expected = "> \(quote.quoteHeading)\n> Confirmed dates\n\nWhat should I book?"
        #expect(draft.pieces.flatMap(\.images).isEmpty)
        #expect(draft.share?.text == expected)
        #expect(draft.previews.map(\.text) == [expected])
        let sent = try await draft.complete()
        #expect(sent.refs.map(\.text) == [expected])
    }

    @Test func theCardAndTheRouteNameTheComputers() {
        let now = Date(timeIntervalSince1970: 1_762_827_840)
        let ref = ForwardMessage.ref("x", from: Self.source(time: now.addingTimeInterval(-60)))
        let meta = ForwardMessage.meta(ref, now: now)
        #expect(meta?.hasPrefix("MacBook Pro · ") == true)
        // Today's time alone; another day's carries its date.
        let old = ForwardMessage.ref("x", from: Self.source(time: now.addingTimeInterval(-3 * 86_400)))
        #expect((ForwardMessage.meta(old, now: now)?.count ?? 0) > (meta?.count ?? 0))
        let across = ForwardMessage.route(from: "MacBook Pro", to: ("Codex", "Mac Studio"))
        #expect(across.contains("MacBook Pro") && across.contains("Mac Studio") && across.contains("Codex"))
        let same = ForwardMessage.route(from: "Mac Studio", to: ("Codex", "Mac Studio"))
        #expect(same.contains("Mac Studio") && !same.contains("MacBook Pro") && same.count < across.count)
        #expect(ForwardMessage.route(from: "MacBook Pro", to: nil).contains("Persona"))
    }

    @Test func aMessageIsForwardedOnceToTheSameBox() {
        let ref = ForwardMessage.ref("x", from: Self.source())
        let once = ContextRef.adding(ref, to: [])
        #expect(once?.count == 1)
        #expect(ContextRef.adding(ForwardMessage.ref("x", from: Self.source()), to: once ?? []) == nil)
        // A quote of the same message is another thing over the box.
        #expect(ContextRef.adding(.quote("x", from: "Claude", msg: "e5f0#12"), to: once ?? [])?.count == 2)
    }

    // MARK: - Targets

    private static func session(_ machine: String, _ id: String, state: String = "idle", updated: TimeInterval,
                                _ fields: String = "") -> Session {
        let json = """
        {"machine_id":"\(machine)","session_id":"\(id)","title":"\(id)","cwd":"/w/\(id)","status":"\(state)","state":"\(state)",
         "updated_at":"\(ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: updated)))"\(fields)}
        """
        do { return try JSON.decoder.decode(Session.self, from: Data(json.utf8)) } catch { fatalError("bad fixture: \(error)") }
    }

    private static let all = [
        session("macbook", "here", updated: 50),
        session("macbook", "tests", updated: 100, #","agent":"codex","space_name":"weather""#),
        session("studio", "photos", state: "working", updated: 200),
        session("studio", "ended", state: "offline", updated: 300),
        session("server", "notes", updated: 400, #","assistant":true"#),
        session("server", "main", updated: 500, #","assistant":true"#),
        session("server", "health", updated: 600, #","assistant":true,"space":"health""#),
        session("nas", "away", updated: 700),
    ]
    private static let machines: [(ref: MachineRef, name: String)] = [
        (MachineRef(group: "", id: "macbook"), "MacBook Pro"), (MachineRef(group: "", id: "studio"), "Mac Studio"),
        (MachineRef(group: "", id: "nas"), "NAS"),
    ]
    private static let here = SessionKey(group: "", machineID: "macbook", sessionID: "here")
    private static let main = SessionKey(group: "", machineID: "server", sessionID: "main")

    private static func at(_ id: String) -> Session { all.first { $0.sessionID == id } ?? session("gone", id, updated: 0) }

    /// The lists as Forward To makes them (#28723): Persona's sections (`persona`: id → its chats) and the rest past
    /// Recent, the Agents list's sections (`agents`), for `query`.
    private static func sections(persona: [(String, [String])] = [], rest: [String] = [], agents: [(String, [String])] = [],
                                 query: String = "", sessions: [Session] = all) -> [ForwardTargets.Section] {
        let at = { (id: String) in sessions.first { $0.sessionID == id } ?? session("gone", id, updated: 0) }
        return ForwardTargets.sections(sessions, from: here, main: main,
                                persona: persona.map { .init(id: $0.0, title: $0.0, sessions: $0.1.map(at)) }, rest: rest.map(at),
                                agents: agents.map { .init(id: $0.0, title: $0.0, sessions: $0.1.map(at)) },
                                machines: machines, query: query, online: { $0.id != "nas" },
                                ordered: { $0.sorted { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) } })
    }
    private static func ids(_ s: [ForwardTargets.Section]) -> [String] { s.flatMap(\.sessions).map(\.sessionID) }

    @Test func theListIsPersonasThenTheAgentsListsInTheirOrderUnderTheirHeadings() {
        let s = Self.sections(persona: [("Recent", ["notes", "main", "health"])], agents: [("Pinned", ["photos"]), ("MacBook Pro", ["tests", "here", "ended", "away"])])
        // Not this chat, the main chat (its own row), Health, an ended Agent or an offline computer's.
        #expect(s.map { $0.title } == ["Recent", "Pinned", "MacBook Pro"])
        #expect(Self.ids(s) == ["notes", "photos", "tests"])
    }

    @Test func whatTheListsLeaveOutFollowsByComputerThenPersonasRestLast() {
        let more = Self.all + [Self.session("studio", "later", state: "working", updated: 250), Self.session("server", "older", updated: 10, #","assistant":true"#)]
        let s = Self.sections(persona: [("Recent", ["notes"])], rest: ["older"], agents: [("Pinned", ["photos"])], sessions: more)
        #expect(s.map { $0.title } == ["Recent", "Pinned", "MacBook Pro", "Mac Studio", String(localized: "Other Persona Chats")])
        #expect(Self.ids(s) == ["notes", "photos", "tests", "later", "older"])
        // none listed by the Agents list (it was never read): every Agent by computer, in the list's order
        #expect(Self.sections().map { $0.title } == ["MacBook Pro", "Mac Studio", String(localized: "Other Persona Chats")])
    }

    @Test func aChatIsListedOnceWhereTheListsHaveItFirst() {
        let s = Self.sections(agents: [("Pinned", ["tests"]), ("MacBook Pro", ["tests", "photos"])], sessions: Self.all + [Self.at("tests")])
        #expect(Array(Self.ids(s).prefix(2)) == ["tests", "photos"])
        #expect(Self.ids(s).filter { $0 == "tests" }.count == 1)
    }

    @Test func searchOnlyLeavesOutAndFindsEndedAgentsInTheirPlace() {
        let agents = [("Mac Studio", ["ended", "photos"])]
        #expect(Self.ids(Self.sections(agents: agents)) == ["photos", "tests", "notes"])
        #expect(Self.ids(Self.sections(agents: agents, query: "mac studio")) == ["ended", "photos"], "in the list's order, the ended one too")
        #expect(Self.ids(Self.sections(query: "notes")) == ["notes"])
        #expect(Self.ids(Self.sections(query: "codex weather")) == ["tests"])
        #expect(Self.sections(query: "health").isEmpty && Self.sections(query: "main").isEmpty && Self.sections(query: "away").isEmpty)
    }

    @Test @MainActor func whatAnEarlierVersionKeptGoesWithItsHub() throws {
        let defaults = try #require(UserDefaults(suiteName: "ForwardTests-\(UUID().uuidString)"))
        let key = PinsStore.name(ForwardMemory.base, "work")
        defaults.set(["session:m/a", "persona"], forKey: key)
        ForwardMemory.forget(group: "work", defaults: defaults)
        #expect(defaults.stringArray(forKey: key) == nil)
    }

    @Test @MainActor func forwardTakesSharesPlaceInTheBar() {
        let menu = MessageMenu()
        #expect(!MessageActionBar.forwards(menu: menu, pending: false), "a chat that does not forward keeps Share")
        menu.forward = { _ in }
        #expect(MessageActionBar.forwards(menu: menu, pending: false))
        #expect(!MessageActionBar.forwards(menu: menu, pending: true), "a message not sent yet is not forwarded")
        // Same number of actions: the bar is as wide as before.
        #expect(MessageActionBar.count(id: "u1", isUser: true, menu: menu) == 5)
        #expect(MessageActionBar.count(id: "a1", isUser: false, menu: menu) == 4)
    }

    @Test func ordinaryPinnedChatsAppearAfterDirectionsAndBeforeRecentWithoutDuplication() {
        let extra = Self.all + [
            Self.session("server", "dir-1", updated: 350, #","assistant":true"#),
            Self.session("server", "pin-1", updated: 150, #","assistant":true"#),
        ]
        let s = Self.sections(
            persona: [("Directions", ["dir-1"]), ("Pinned", ["pin-1"]), ("Recent", ["notes", "pin-1"])],
            agents: [("MacBook Pro", ["tests"])],
            sessions: extra
        )
        #expect(s.map(\.title) == ["Directions", "Pinned", "Recent", "MacBook Pro", "Mac Studio"])
        #expect(Self.ids(s) == ["dir-1", "pin-1", "notes", "tests", "photos"])
        #expect(Self.ids(s).filter { $0 == "pin-1" }.count == 1)

        // Empty Pinned section is omitted.
        let withoutPins = Self.sections(
            persona: [("Directions", ["dir-1"]), ("Pinned", []), ("Recent", ["notes"])],
            sessions: extra
        )
        #expect(withoutPins.map(\.title) == ["Directions", "Recent", "MacBook Pro", "Mac Studio", String(localized: "Other Persona Chats")])
    }

    @Test func orthogonalForwardConsolidatesDirectionsIntoPinnedAndRecentWithoutDuplication() {
        let extra = Self.all + [
            Self.session("server", "dir-pin", updated: 350, #","assistant":true"#),
            Self.session("server", "pin-1", updated: 250, #","assistant":true"#),
            Self.session("server", "dir-unpinned", updated: 200, #","assistant":true"#),
        ]
        // Orthogonal mode omits the standalone Directions section; pinned direction & ordinary pin sit in Pinned,
        // and unpinned direction flows into Recent.
        let s = Self.sections(
            persona: [("Pinned", ["dir-pin", "pin-1"]), ("Recent", ["notes", "dir-unpinned", "dir-pin"])],
            agents: [("MacBook Pro", ["tests"])],
            sessions: extra
        )
        #expect(s.map(\.title) == ["Pinned", "Recent", "MacBook Pro", "Mac Studio"])
        #expect(Self.ids(s) == ["dir-pin", "pin-1", "notes", "dir-unpinned", "tests", "photos"])
        #expect(Self.ids(s).filter { $0 == "dir-pin" }.count == 1)
    }
}
