import Foundation
import PersonaModuleAPI
import Testing
@testable import Persona
import PersonaWire

/// #9278: the row's long press and the detail More menu are one ordered inventory,
/// not two lists that happen to look similar in one fixture.
@MainActor struct AgentActionMenuTests {
    private func session(_ state: String = "working", status: String = "working") throws -> Session {
        let json = """
        {"machine_id":"m","session_id":"s","title":"Example Agent","cwd":"/work/example",
         "status":"\(status)","state":"\(state)","agent":"codex","source_kind":"codex_history",
         "space_kind":"herdr","space_id":"space","space_name":"Example","pane_id":"w:p","tab_id":"w:t",
         "capabilities":{"read":true,"send":false,"interrupt":true,"terminal":true,"attach":true,
                         "takeover":{"running":true,"can_resume":true}},
         "subagents":[{"id":"child","session_id":"s@child","running":false}],
         "loop":{"kind":"wakeup","interval_seconds":60},
         "todo":{"id":"todo","title":"An example to-do"}}
        """ // i18n-ignore: synthetic protocol fixture
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    @Test func bothEntryPointsUseTheSameFullOrderedInventoryIncludingSubmenus() throws {
        var s = try session()
        s.repoRoot = "/work/example"
        let row = AgentActionFacts(session: s, review: true, preview: true, screen: true, todoHub: true,
                                   sideCount: 2, terminalResume: .available, phone: true, git: try gitStatus(files: 3))
        let detail = AgentActionFacts(session: s, review: true, preview: true, screen: true, todoHub: true,
                                      sideCount: 2, terminalResume: .available, phone: true, git: try gitStatus(files: 3))
        #expect(row.items == detail.items)
        let ids: [AgentActionItem.ID] = [
            .git, .files, .review, .preview, .subagents, .sideSessions, .space,
            .attach, .interrupt, .takeover, .continueInNewSession, .rename,
            .pin, .mute, .todo, .moveTodo, .unlinkTodo, .stopLoop, .handToPersona, .screen,
            .copyDirectory, .terminal, .copyResume, .resume,
            .splitPane, .splitRight, .splitDown, .nodeGit, .gitPull, .gitPush, .gitFetch, .closeTab,
            .close,
        ]
        #expect(row.items.map(\.id) == ids)
        #expect(row.items.contains { $0.id == .pin }, "detail has the row's Pin action")
        #expect(row.items.contains { $0.id == .terminal }, "the row has the detail's Terminal action")

        // A row whose tab the node didn't name has nothing for Close Tab… to close (#17056).
        s.tabID = nil
        let untabbed = AgentActionFacts(session: s, review: true, preview: true, screen: true, todoHub: true,
                                        sideCount: 2, terminalResume: .available, phone: true, git: try gitStatus(files: 3))
        #expect(untabbed.items.map(\.id) == ids.filter { $0 != .closeTab })
    }

    @Test func stateAndCapabilitiesChooseTheSameActionsInBothPlaces() throws {
        var s = try session("unread")
        s.capabilities?.terminal = false
        s.capabilities?.attach = false
        s.loop = nil
        s.todo = nil
        s.subagents = nil
        let facts = AgentActionFacts(session: s, panes: AgentMenuFacts.panes(s, git: nil), phone: true)
        #expect(facts.items.map(\.id) == [
            .files, .space, .interrupt, .markSeen, .takeover, .continueInNewSession,
            .pin, .mute, .handToPersona, .copyDirectory,
        ])
        #expect(!facts.items.contains { $0.id == .close }, "cannot close without a terminal")
        #expect(!facts.items.contains { $0.id == .delete }, "a live session is not deleted")
        #expect(!facts.items.contains { $0.id == .terminal }, "no terminal capability, no terminal")
    }

    @Test func aHeaderPlacementOnlyRemovesTheTerminalShortcut() throws {
        let s = try session()
        let normal = AgentActionFacts(session: s, terminalResume: .available)
        let hidden = AgentActionFacts(session: s, terminalResume: .available, terminalPlacement: .hidden)
        let normalIDs = normal.items.map(\.id)
        let hiddenIDs = hidden.items.map(\.id)
        let expected = normalIDs.filter { $0 != .terminal }
        #expect(hiddenIDs == expected)
        #expect(hidden.layout.more.contains { $0.id == .resume })
        #expect(hidden != normal)
    }

    @Test func rowChoicesKeepProtectedActionsAndRespectTheDeviceScope() throws {
        let session = try session()
        let region = try #require(SecondaryPlacementRegion.registrations(on: .iPhone).first { $0.id == AgentRowPlacement.region.id })
        let recommended = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: region.id, entries: [
            UIPlacementEntry(id: AgentRowPlacement.pin.id, binding: .init(hosts: ["ios"]), visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.attach.id, binding: .init(hosts: ["ios"]), visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.close.id, binding: .init(hosts: ["ios"]), visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.mute.id, binding: .init(hosts: ["ios"]), visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.copyFolder.id, binding: .init(hosts: ["ios"]), visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.copyResume.id, binding: .init(hosts: ["ios"]), visibility: .more),
        ])
        let phone = UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: region.id, entries: [
            UIPlacementEntry(id: AgentRowPlacement.pin.id, visibility: .more),
            UIPlacementEntry(id: AgentRowPlacement.attach.id, visibility: .pinned),
            UIPlacementEntry(id: AgentRowPlacement.close.id, visibility: .hidden),
            UIPlacementEntry(id: AgentRowPlacement.mute.id, visibility: .pinned),
            UIPlacementEntry(id: AgentRowPlacement.copyFolder.id, visibility: .pinned),
            UIPlacementEntry(id: AgentRowPlacement.copyResume.id, visibility: .pinned),
        ])
        let layout = UIPlacementLayout(baseline: [recommended], overrides: [phone])
        let recommendation = UIPlacementRecommendation(baseline: [recommended])
        let compact = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: .iPhone, region: region)
        let regular = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: .iPad, region: region)
        let changed = AgentActionFacts(session: session, currentPane: .files, rowProjection: compact).layout
        #expect(changed.top.map(\.id).contains(.attach))
        #expect(changed.top.map(\.id).contains(.mute))
        #expect(changed.top.map(\.id).contains(.copyDirectory))
        #expect(changed.top.map(\.id).contains(.copyResume))
        #expect(changed.more.map(\.id).contains(.pin))
        #expect(changed.top.map(\.id).contains(.backToChat))
        #expect(changed.top.map(\.id).contains(.interrupt))
        #expect(!changed.more.map(\.id).contains(.close))
        #expect(changed.last?.id != .close)
        #expect(AgentActionFacts(session: session, rowProjection: regular).layout == AgentActionFacts(session: session).layout)
    }

    @Test func conversationPlacementsHideOnlyTheRegisteredMenuActions() throws {
        let s = try session()
        let region = ConversationHeaderPlacement.region
        let placements: [ConversationHeaderPlacement] = [.files, .share, .rename, .terminal]
        let baseline = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: region.id, entries: placements.map {
            UIPlacementEntry(id: $0.id, binding: .init(hosts: ["ios"]), visibility: .more)
        })
        let hidden = UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: region.id, entries: placements.map {
            UIPlacementEntry(id: $0.id, visibility: .hidden)
        })
        let projection = UIPlacementProjection(layout: .init(baseline: [baseline], overrides: [hidden]),
                                               recommendation: .init(baseline: [baseline]), scope: .iPhone, region: region)
        let original = AgentActionFacts(session: s, terminalResume: .available, canShare: true)
        let edited = AgentActionFacts(session: s, terminalResume: .available, terminalPlacement: .hidden,
                                      headerProjection: projection, canShare: true)
        let removed: Set<AgentActionItem.ID> = [.files, .share, .rename, .terminal]
        #expect(removed.isSubset(of: Set(original.items.map(\.id))))
        #expect(edited.items.map(\.id) == original.items.map(\.id).filter { !removed.contains($0) })
    }

    @Test func shareAppearsFirstInMoreMenuForAgentSessionsOnly() throws {
        let agent = try session()
        let withShare = AgentActionFacts(session: agent, canShare: true)
        #expect(withShare.items.contains { $0.id == .share })
        #expect(!withShare.layout.top.contains { $0.id == .share })
        #expect(withShare.layout.more.first?.id == .share)

        let demo = AgentActionFacts(session: agent, canShare: false)
        #expect(!demo.items.contains { $0.id == .share })

        var assistantSession = try session()
        assistantSession.assistant = true
        let assistantFacts = AgentActionFacts(session: assistantSession, canShare: true)
        #expect(!assistantFacts.items.contains { $0.id == .share })
    }

    @Test func publicLayoutNegotiatesTheSameViewForReadsAndWrites() async throws {
        let base = UIPlacementHello.feature
        let view = UIPlacementHello.entryPresentationFeature
        for features in [[base], [base, view]] {
            let hello = UIPlacementHello(features: features, owner: nil)
            let api = APIClient(config: ServerConfig(url: URL(string: "https://hub.invalid")!, token: "t"), transport: { request in
                let expected = request.path == UIPlacementHello.path && features.contains(view) ? ["view": view] : [:]
                #expect(request.query == expected)
                #expect(request.method == (request.body == nil ? "GET" : "PATCH"))
                return Data()
            })
            for patch in [nil, UIPlacementPatch()] {
                _ = try await api.requestUIPlacements(patch, hello: hello)
                _ = try await api.requestUIPlacements(patch, hello: hello, privateManager: UIPlacementManagerID("private"))
            }
        }
    }

    @Test func placementsHelloAndInvalidationKeepThePublicOwnerIndependentOfTheShownAssistant() throws {
        let helloFrame = Data(#"{"type":"hello","features":["ui_placements_v1"],"ui_placements_owner":{"kind":"hub_public","hub_scope":"example-hub","manager_id":"layout-manager"}}"#.utf8)
        let changeFrame = Data(#"{"type":"ui_placements_changed","owner":{"kind":"hub_public","hub_scope":"example-hub","manager_id":"layout-manager"},"revision":"rev-b","scopes":["ios:compact"]}"#.utf8)
        let helloEvent = try #require(ServerEvent.decode(helloFrame))
        let changeEvent = try #require(ServerEvent.decode(changeFrame)?.stamped("other-group"))
        guard case .hello(let hello) = helloEvent, case .uiPlacementsChanged(let change) = changeEvent else {
            Issue.record("The placement socket frames did not decode")
            return
        }
        #expect(hello.features.contains(UIPlacementHello.feature))
        #expect(hello.uiPlacementsOwner == change.owner)
        #expect(change.scopes == [UIPlacementScope("ios:compact")])
        let requested = LiveConnection.queryItems(EventCursor(), uiPlacements: true)
        #expect(requested.first?.value?.split(separator: ",").contains(Substring(UIPlacementHello.feature)) == true)
    }

    /// Move To… (#11516): with the hub's `direction_sessions` and a session the owner may file, the session group
    /// gains it after the to-do's own entries, so it reads apart from Move to Another To-do…; without its choices
    /// (no feature, another manager's page, an Agent that follows its supervised task) the inventory is as before.
    @Test func moveToIsOfferedOnlyWithItsChoices() throws {
        let s = try session()
        let without = AgentActionFacts(session: s, todoHub: true)
        #expect(!without.items.contains { $0.id == .moveTo })
        let choices = [DirectionFilings.Choice(id: "lead-a", name: "Product"), DirectionFilings.Choice(id: "lead-b", name: "Ops")]
        let with = AgentActionFacts(session: s, todoHub: true, moveChoices: choices)
        let ids = with.items.map(\.id)
        #expect(ids.filter { $0 != .moveTo } == without.items.map(\.id), "nothing else moves")
        let move = try #require(ids.firstIndex(of: .moveTo))
        #expect(ids[move - 1] == .unlinkTodo && ids[move + 1] == .stopLoop)
        #expect(with.items[move].group == .session)
        #expect(with != without, "a change of the choices rebuilds the menu")
        #expect(with == AgentActionFacts(session: s, todoHub: true, moveChoices: choices))
    }

    @Test func hostedTaskKeepsOneDetailsEntryAndItsOtherTodoActions() throws {
        let s = try session()
        let hosted = AgentActionFacts(session: s, todoHub: true, showsLinkedTodo: false)
        let ids = hosted.items.map(\.id)
        #expect(!ids.contains(.todo))
        #expect(ids.contains(.moveTodo))
        #expect(ids.contains(.unlinkTodo))
        #expect(hosted != AgentActionFacts(session: s, todoHub: true))
    }

    /// The gate itself: with no feature or no tree there are no choices (`DirectionFilings.offers` reads it).
    @Test func moveToChoicesNeedTheFeatureAndTheTree() {
        let tree = DirectionTree(directions: [DirectionTree.Direction(id: "lead-a", name: "Product")])
        #expect(!DirectionFilings.shows(features: [], tree: tree, routesMissing: false))
        #expect(!DirectionFilings.shows(features: [DirectionRoutes.feature], tree: nil, routesMissing: false))
        #expect(DirectionFilings.shows(features: [DirectionRoutes.feature], tree: tree, routesMissing: false))
    }

    /// #13396: at most seven items on the menu's top level, More and the last item counted, whatever an Agent offers;
    /// every item of the inventory is drawn once, and More keeps the inventory's order.
    @Test func theTopLevelHoldsAtMostSevenAndMoreHoldsTheRestInOrder() throws {
        var cases = 0
        for state in AgentState.allCases {
            for status in ["working", "idle", "done", "offline"] {
                for pane in [SessionPane.chat, .files] {
                    for rich in [false, true] {
                        var s = try session(state.rawValue, status: status)
                        if rich { s.repoRoot = "/work/example" } else {
                            s.capabilities?.terminal = false
                            s.loop = nil
                            s.todo = nil
                            s.subagents = nil
                        }
                        let git = try rich ? gitStatus(files: 3) : nil
                        let facts = AgentActionFacts(session: s, muted: rich, currentPane: pane, review: rich, preview: rich,
                                                     screen: rich, todoHub: rich, sideCount: rich ? 2 : 0,
                                                     terminalResume: rich ? .available : .hidden, phone: rich, git: git)
                        let layout = facts.layout
                        let what = "\(state)/\(status)/\(pane)/\(rich): \(layout.top.map(\.id)) + More + \(String(describing: layout.last?.id))"
                        #expect(layout.topLevelCount <= AgentActionLayout.topLimit, "\(what)")
                        let drawn = layout.top + layout.more + (layout.last.map { [$0] } ?? [])
                        #expect(drawn.count == facts.items.count, "\(what)")
                        #expect(Set(drawn.map(\.id)) == Set(facts.items.map(\.id)), "\(what)")
                        #expect(layout.more == facts.items.filter { layout.more.contains($0) }, "\(what)")
                        #expect(layout.top == facts.items.filter { layout.top.contains($0) }, "\(what)")
                        cases += 1
                    }
                }
            }
        }
        #expect(cases == AgentState.allCases.count * 16)
    }

    /// The issue's list (#13396): Interrupt, Rename and Pin stay on the top level, with Mark as Seen and, in the chat
    /// on another pane, Back to Chat; Close Agent… is last, Delete Chat… then under More; with no Close, Delete Chat… is last.
    @Test func theFrequentActionsStayOnTopAndOneDestructiveOneIsLast() throws {
        var s = try session("unread", status: "idle")
        s.repoRoot = "/work/example"
        let open = AgentActionFacts(session: s, currentPane: .files, git: try gitStatus(files: 1)).layout
        #expect(open.top.map(\.id) == [.backToChat, .interrupt, .markSeen, .rename, .pin])
        #expect(open.topLevelCount == AgentActionLayout.topLimit)
        #expect(open.last?.id == .close)
        #expect(open.more.first?.id == .git && open.more.last?.id == .delete, "\(open.more.map(\.id))")

        let row = AgentActionFacts(session: try session()).layout
        #expect(row.top.map(\.id) == [.interrupt, .rename, .pin])
        #expect(row.last?.id == .close)
        #expect(row.more.map(\.id).starts(with: [.files, .subagents, .space, .attach]))

        let ended = AgentActionFacts(session: try session("offline", status: "offline")).layout
        #expect(!ended.top.contains { $0.id == .interrupt }, "an ended Agent has nothing to interrupt")
        #expect(ended.last?.id == .delete)
        #expect(!ended.more.contains { $0.id == .delete || $0.id == .close })
    }

    @Test func pinningTerminalUsesRoomWithoutMovingProtectedActions() throws {
        let s = try session("unread", status: "idle")
        let chat = AgentActionFacts(session: s, terminalPlacement: .pinned, autoRename: true).layout
        #expect(chat.top.contains { $0.id == .terminal })
        #expect(chat.more.contains { $0.id == .autoRename })
        #expect(chat.last?.id == .close)

        let full = AgentActionFacts(session: s, currentPane: .files, terminalPlacement: .pinned).layout
        #expect(full.top.map(\.id) == [.backToChat, .interrupt, .markSeen, .rename, .pin])
        #expect(full.more.contains { $0.id == .terminal })
        #expect(full.topLevelCount == AgentActionLayout.topLimit)
    }

    @Test func bothEntryPointsConstructTheIdenticalView() throws {
        let s = try session()
        let facts = AgentActionFacts(session: s, pinned: true)
        let handlers = AgentMenuHandlers()
        let row = AgentActionMenu(facts: facts, handlers: handlers)
        let detail = AgentActionMenu(facts: facts, handlers: handlers)
        #expect(row == detail)
        #expect(row.key == detail.key)
        #expect(facts.pinned)
        #expect(facts.items.contains { $0.id == .pin })
        #expect(String(localized: "Unpin [Personal Agent List View c92179]") == "取消置顶")
        #expect(Theme.Icon.unpin == "pin.slash")
    }

    @Test func aReplyOrWorkingTickDoesNotRebuildAnOpenMenu() throws {
        let original = try session()
        var ticked = original
        ticked.lastText = "another reply"
        ticked.rev = 100
        ticked.updatedAt = Date(timeIntervalSince1970: 100)
        #expect(AgentActionFacts(session: original) == AgentActionFacts(session: ticked))
        var changed = ticked
        changed.capabilities?.rename = false
        #expect(AgentActionFacts(session: original) != AgentActionFacts(session: changed))
    }

    @Test func aListDestinationIsConsumedOnceByItsChat() {
        let routing = AgentMenuRouting()
        let key = SessionKey(machineID: "m", sessionID: "s")
        routing.open(.pane(.files), at: key)
        #expect(routing.take(key) == .pane(.files))
        #expect(routing.take(key) == nil)
    }

    @Test func gitUsesTheSessionsRepositoryWithoutAnotherFetch() throws {
        var s = try session()
        #expect(!AgentMenuFacts.panes(s, git: nil).contains(.git))
        s.repoRoot = "/work/example"
        #expect(!AgentMenuFacts.panes(s, git: nil).contains(.git), "a repoRoot is not a loaded repository status")
        let git = try gitStatus(files: 0)
        #expect(AgentMenuFacts.panes(s, git: git).contains(.git))
    }

    @Test func productionEntryPointsAgreeWhileGitIsLoadingAndAfterChangesArrive() throws {
        var s = try session()
        s.repoRoot = "/work/example"
        let model = AppModel.shared
        let routing = AgentMenuRouting.shared
        routing.store.clear(.init(session: s.key, cwd: s.cwd))
        defer { routing.store.clear(.init(session: s.key, cwd: s.cwd)) }

        // The row and the detail both show `AgentActionMenuReader`, whose facts these are: no repository request and no
        // manually cloned facts.
        func rowFacts() -> AgentActionFacts { AgentActionMenuReader.factsForTesting(session: s, model: model) }
        func detailFacts() -> AgentActionFacts { AgentActionMenuReader.factsForTesting(session: s, model: model) }
        let unloaded = try #require(detailFacts())
        #expect(rowFacts().items.map(\.id) == unloaded.items.map(\.id))
        #expect(!unloaded.items.contains { $0.id == .git })

        let changed = try gitStatus(files: 3)
        routing.store.set(changed, for: .init(session: s.key, cwd: s.cwd))
        let loaded = try #require(detailFacts())
        #expect(rowFacts().items.map(\.id) == loaded.items.map(\.id))
        #expect(rowFacts().panes == loaded.panes)
        #expect(rowFacts().paneBadges[.git] == loaded.paneBadges[.git])
        #expect(rowFacts().paneBadges[.git] == "3")
        #expect(loaded.paneBadges[.git] == "3", "both menu labels are Git (3), not one plain Git")
    }

    private func gitStatus(files: Int) throws -> GitStatus {
        let rows = (0..<files).map { #"{"path":"file\#($0).swift","index":"M","worktree":"M","added":1,"deleted":0}"# }
        let json = #"{"is_repo":true,"ahead":0,"behind":0,"files":[\#(rows.joined(separator: ","))],"stashes":0,"commits":[]}"#
        return try JSON.decoder.decode(GitStatus.self, from: Data(json.utf8))
    }
}
