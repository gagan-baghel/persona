import Foundation
import SwiftUI
import Testing
@testable import Persona
import PersonaWire

/// The plugins' UI slots (docs/extensions/extensions.md「UI slots」): what the hub lists and the app keeps (entries, cards, badges),
/// the new items (chart, stat_grid), refresh_after, and the plugin_ui event.
@MainActor struct ExtensionSlotsModelTests {
    private static let all = #"""
    {"ui":[{"plugin":"example-gateway","plugin_name":"Example 网关面板","id":"usage","title":"用量","placement":"nav_page","size":"full",
            "icon":"chart","badge":{"text":"3","tone":"danger"}},
           {"plugin":"example-gateway","id":"alerts","title":"提醒","placement":"nav_page","icon":"sparkles"},
           {"plugin":"other","id":"future","title":"以后的位置","placement":"toolbar_action"},
           {"plugin":"example-gateway","id":"home","title":"概况","placement":"plugin_page"},
           {"plugin":"example-gateway","id":"today","title":"今天的用量","placement":"overview_card","size":"compact","opens":"usage"},
           {"plugin":"example-gateway","id":"plain","title":"不能点的卡片","placement":"overview_card","size":"compact"}]}
    """#

    private func slots(_ hub: FakeHub, features: Set<String> = ["plugin_ui_slots"]) -> ExtensionSlots {
        hub.on("GET", "/api/v1/plugins/-/ui") { req in
            #expect(req.query["placement"] == nil, "one list of every slot")
            return Data(Self.all.utf8)
        }
        return ExtensionSlots(deps: .init(api: { hub.client }), features: { features })
    }

    @Test func entriesCardsAndBadges() async throws {
        let hub = FakeHub()
        let s = slots(hub)
        await s.reload()
        #expect(s.pages.map(\.id) == ["usage", "alerts"], "a placement this app does not know is left out")
        #expect(s.pages[0].pluginName == "Example 网关面板" && s.pages[0].badge == ExtensionBadge(text: "3", tone: "danger"))
        #expect(s.cards.map(\.id) == ["today", "plain"])
        #expect(ExtensionSlots.icon("chart") == Theme.Icon.pluginChart && ExtensionSlots.icon("sparkles") == Theme.Icon.plugins)
        #expect(s.opened(by: s.cards[0])! == ("usage", "用量") && s.opened(by: s.cards[1]) == nil)
        #expect(s.total.count == 3 && !s.total.dot)

        // The plugin's badge changes (plugin_ui): a word only is a dot on Settings; cleared, nothing.
        s.received(plugin: "example-gateway", id: "usage", badge: ExtensionBadge(text: "新"), group: "", manager: nil)
        #expect(s.pages[0].badge?.text == "新" && s.total.count == 0 && s.total.dot)
        s.received(plugin: "example-gateway", id: "alerts", badge: ExtensionBadge(text: "2"), group: "", manager: nil)
        #expect(s.total.count == 2 && !s.total.dot, "numbers add up; words make no dot when there is a number")
        s.received(plugin: "example-gateway", id: "usage", badge: nil, group: "", manager: nil)
        s.received(plugin: "example-gateway", id: "alerts", badge: nil, group: "", manager: nil)
        s.received(plugin: "nobody", id: "usage", badge: ExtensionBadge(text: "9"), group: "", manager: nil)
        #expect(s.total.count == 0 && !s.total.dot)

        // A card's model draws compact, and is kept while the card is listed.
        let m = try #require(s.model(for: s.cards[0]))
        #expect(m.context.size == "compact" && s.model(for: s.cards[0]) === m)
    }

    @Test func slotsWithTheSameLocalIDHaveDistinctListIdentities() throws {
        let slots = try JSON.decoder.decode([ExtensionUIPlace].self, from: Data(
            #"[{"extension":"example-a","id":"status","title":"A","placement":"overview_card"},{"plugin":"example-b","id":"status","title":"B","placement":"overview_card"}]"#.utf8
        ))
        #expect(slots.map(\.id) == ["status", "status"])
        #expect(slots.map(\.scopedID) == ["example-a/status", "example-b/status"])
    }

    @Test func duplicateLocalNavPageIDsShowSelectAndOpenIndependently() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/-/ui", json: #"""
        {"ui":[
          {"extension":"example-alpha","id":"home","title":"Alpha Home","placement":"nav_page","icon":"house"},
          {"extension":"example-beta","id":"home","title":"Beta Home","placement":"nav_page","icon":"sparkles"}
        ]}
        """#)
        hub.on("POST", "/api/v1/extensions/example-alpha/-/ui/home", json: #"{"view":{"title":"Alpha View","sections":[]}}"#)
        hub.on("POST", "/api/v1/extensions/example-beta/-/ui/home", json: #"{"view":{"title":"Beta View","sections":[]}}"#)
        var api = hub.client
        api.extensionsAPI = true
        let client = api
        let s = ExtensionSlots(deps: .init(api: { client }), features: { ["extensions", "extension_ui_slots"] })
        await s.reload()

        #expect(s.pages.count == 2)
        #expect(s.pages.map(\.id) == ["home", "home"])
        #expect(s.pages.map(\.scopedID) == ["example-alpha/home", "example-beta/home"])

        let routeA = try #require(s.route(for: s.pages[0]))
        let routeB = try #require(s.route(for: s.pages[1]))
        #expect(routeA.id.contribution == "example-alpha/home" && routeB.id.contribution == "example-beta/home")
        #expect(routeA != routeB)

        let rootA = try #require(SidebarPageRoot.of(.extensionPage(routeA)))
        let rootB = try #require(SidebarPageRoot.of(.extensionPage(routeB)))
        #expect(rootA != rootB)

        var roots = SidebarPageRoots()
        let openA = roots.select(rootA, path: NavigationPath())
        #expect(openA.move == .switchRoot && openA.root == rootA)
        #expect(AssistantSidebar.isExtensionSelected(routeA, shown: openA.root.place))
        #expect(!AssistantSidebar.isExtensionSelected(routeB, shown: openA.root.place))

        let openB = roots.select(rootB, path: NavigationPath())
        #expect(openB.move == .switchRoot && openB.root == rootB)
        #expect(!AssistantSidebar.isExtensionSelected(routeA, shown: openB.root.place))
        #expect(AssistantSidebar.isExtensionSelected(routeB, shown: openB.root.place))

        let viewA = ExtensionViewModel(plugin: routeA.owner, ui: routeA.ui, deps: .init(api: { client }))
        let viewB = ExtensionViewModel(plugin: routeB.owner, ui: routeB.ui, deps: .init(api: { client }))
        await viewA.load()
        await viewB.load()
        #expect(viewA.view?.title == "Alpha View" && viewB.view?.title == "Beta View")
        #expect(hub.sent("POST", "/api/v1/extensions/example-alpha/-/ui/home").count == 1)
        #expect(hub.sent("POST", "/api/v1/extensions/example-beta/-/ui/home").count == 1)

        s.received(plugin: "example-beta", id: "home", badge: ExtensionBadge(text: "2", tone: "danger"), group: "", manager: nil)
        #expect(s.pages[0].badge == nil && s.pages[1].badge?.text == "2")
    }

    @Test func anOlderHubIsNotAsked() async throws {
        let hub = FakeHub()
        let s = slots(hub, features: ["plugins", "plugin_manager"])
        await s.reload()
        #expect(s.pages.isEmpty && s.cards.isEmpty && hub.sent("GET", "/api/v1/plugins/-/ui").isEmpty)
    }

    @MainActor private final class PendingReply {
        private var reply: CheckedContinuation<Data, Never>?
        private var started: CheckedContinuation<Void, Never>?

        func response() async -> Data {
            await withCheckedContinuation { continuation in
                reply = continuation
                started?.resume()
                started = nil
            }
        }

        func waitForRequest() async {
            if reply != nil { return }
            await withCheckedContinuation { started = $0 }
        }

        func finish(_ json: String) {
            reply?.resume(returning: Data(json.utf8))
            reply = nil
        }
    }

    @Test func theCurrentExtensionRoutesAndBadgeEvents() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/-/ui", json: Self.all.replacingOccurrences(of: "plugin", with: "extension"))
        var api = hub.client
        api.extensionsAPI = true
        let client = api
        let s = ExtensionSlots(deps: .init(api: { client }), features: { ["extensions", "extension_ui_slots"] })
        await s.reload()
        #expect(s.pages.map(\.owner) == ["example-gateway", "example-gateway"])
        #expect(s.cards.map(\.id) == ["today", "plain"])
        #expect(hub.sent("GET", "/api/v1/extensions/-/ui").count == 1)
        #expect(hub.sent("GET", "/api/v1/plugins/-/ui").isEmpty)
        let data = Data(#"{"type":"extension_ui","extension":"example-gateway","id":"usage","badge":{"text":"4","tone":"positive"}}"#.utf8)
        guard case .pluginBadge(let owner, let id, let badge, _)? = ServerEvent.decode(data) else {
            Issue.record("The extension badge event was not decoded"); return
        }
        s.received(plugin: owner, id: id, badge: badge, group: "", manager: nil)
        #expect(s.total.count == 4 && s.pages[0].badge?.tone == "positive")
        #expect(hub.sent("GET", "/api/v1/extensions/-/ui").count == 1, "a badge push does not reload the catalog")
    }

    private static let currentPath = "/api/v1/extensions/-/ui"
    private static let hubSlots = #"""
    {"ui":[{"extension":"example","id":"home","title":"First page","placement":"nav_page"},
           {"extension":"example","id":"overview","title":"First card","placement":"overview_card"},
           {"extension":"example","id":"detail","title":"First item","placement":"inbox_item","connector":"lark"}]}
    """#

    private func pairedApp(_ first: FakeHub, _ second: FakeHub) throws -> AppModel {
        let name = "extension-slots-" + UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: name))
        let folder = FileManager.default.temporaryDirectory.appending(path: name)
        let app = AppModel(stateFolder: folder, hubSelectionDefaults: defaults)
        app.linkHooksForTests = (transport: try #require(first.client.transport), socket: { SyncSocket() })
        app.registry = HubRegistry(hubs: [
            PairedHub(id: "first", config: first.client.config, group: ""),
            PairedHub(id: "second", config: second.client.config, group: "second"),
        ])
        app.buildLinks()
        for (group, hub) in [("", first), ("second", second)] {
            let link = try #require(app.link(group))
            link.transportForTests = try #require(hub.client.transport)
            link.received(HubHello(features: ["extensions", "extension_ui_slots"]))
        }
        app.rememberHubGroup("")
        return app
    }

    @Test(arguments: [true, false])
    func switchingHubsReadsTheCurrentCatalogAndPinsItsChildren(empty: Bool) async throws {
        let first = FakeHub()
        // Two groups are distinct even when the configured address is the same.
        let second = FakeHub()
        let firstList = Self.hubSlots
        let secondList = empty ? #"{"ui":[]}"# : firstList.replacingOccurrences(of: "First", with: "Second")
        first.on("GET", Self.currentPath, json: firstList)
        second.on("GET", Self.currentPath, json: secondList)
        let cardPath = "/api/v1/extensions/example/-/ui/overview"
        first.on("POST", cardPath, json: #"{"view":{"title":"First card view","sections":[]}}"#)
        second.on("POST", cardPath, json: #"{"view":{"title":"Second card view","sections":[]}}"#)
        let app = try pairedApp(first, second)
        let slots = ExtensionSlots(app: app)
        let inbox = InboxItemSlots(app: app)
        let firstSource = ExtensionSlots.source(app)
        await slots.reload(for: firstSource)
        await inbox.reload(for: firstSource)
        let firstCard = try #require(slots.cardPages.first)
        let firstPage = try #require(slots.pages.first)
        let firstRoute = try #require(slots.route(for: firstPage))
        #expect(firstPage.title == "First page" && firstCard.group == "")
        #expect(inbox.place(for: "lark")?.title == "First item")

        app.rememberHubGroup("second")
        let secondSource = ExtensionSlots.source(app)
        #expect(firstSource.scope?.hub == secondSource.scope?.hub && firstSource != secondSource)
        #expect(slots.pages.isEmpty && slots.cards.isEmpty && inbox.places == nil)
        await slots.reload(for: secondSource)
        await inbox.reload(for: secondSource)
        #expect(first.sent("GET", Self.currentPath).count == 2)
        #expect(second.sent("GET", Self.currentPath).compactMap { $0.query["placement"] } == ["inbox_item"])
        #expect(second.sent("GET", Self.currentPath).count == 2)

        await firstCard.load()
        #expect(firstCard.view?.title == "First card view", "the old model remains bound to its original Hub")
        if empty {
            #expect(slots.pages.isEmpty && slots.cards.isEmpty && slots.cardPages.isEmpty && inbox.places == [])
        } else {
            let secondPage = try #require(slots.pages.first)
            let secondRoute = try #require(slots.route(for: secondPage))
            let secondCard = try #require(slots.cardPages.first)
            #expect(secondPage.title == "Second page" && inbox.place(for: "lark")?.title == "Second item")
            #expect(firstRoute.id != secondRoute.id && secondRoute.scope.group == "second")
            #expect(secondCard !== firstCard && secondCard.group == "second")
            await secondCard.load()
            #expect(secondCard.view?.title == "Second card view")
            ExtensionUIRegistry.shared.invalidate(extension: secondCard.plugin, ui: secondCard.ui, group: "second")
            #expect(secondCard.stale && !firstCard.stale)
        }
    }

    @Test func anInboxDetailUsesItsItemsManager() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.currentPath) { req in
            #expect(req.query["placement"] == "inbox_item")
            return Data(Self.hubSlots.utf8)
        }
        let detailPath = "/api/v1/extensions/example/-/ui/detail"
        hub.on("POST", detailPath, json: #"{"view":{"title":"Item details","sections":[]}}"#)
        let app = try pairedApp(hub, FakeHub())
        app.managerRosters[""] = ManagerRoster(managers: [
            HubManager(id: "assistant", name: "Home", online: true, isDefault: true, builtin: true),
            HubManager(id: "work", name: "Work", online: true),
        ], defaultID: "assistant")
        let inbox = InboxItemSlots(app: app)
        await inbox.reload()
        let item = try JSON.decoder.decode(InboxItem.self, from: Data(#"""
        {"id":"lark:f1:1","source":"lark","kind":"group","account":"a","account_name":"a","title":"Item","preview":"","count":1,"manager":"work"}
        """#.utf8))
        let detail = InboxItemSlotModel(item: item, app: app, activeSlots: inbox)
        await detail.start()
        let page = try #require(detail.page)
        #expect(page.group == "" && page.selectedManager == "work")
        #expect(hub.sent("GET", Self.currentPath).map { $0.headers[APIClient.managerHeader] } == [nil, "work"])
        #expect(hub.sent("POST", detailPath).first?.headers[APIClient.managerHeader] == "work")

        app.rememberHubGroup("second")
        #expect(!detail.isCurrent)
    }

    @Test func aLateInboxCatalogCannotRestoreThePreviousHubsContributions() async {
        let pending = PendingReply()
        let first = FakeHub()
        first.onAsync("GET", Self.currentPath) { _ in await pending.response() }
        let second = FakeHub(url: "https://second.example")
        second.on("GET", Self.currentPath, json: #"{"ui":[]}"#)
        var current = first.client
        current.extensionsAPI = true
        let slots = InboxItemSlots(deps: .init(api: { current }), features: { ["extension_ui_slots"] })
        let reading = Task { await slots.reload() }
        await pending.waitForRequest()
        current = second.client
        current.extensionsAPI = true
        await slots.reload()
        pending.finish(Self.hubSlots)
        await reading.value
        #expect(slots.places == [] && slots.place(for: "lark") == nil)
        #expect(second.sent("GET", Self.currentPath).count == 1)
    }

    @Test func aLateReplyCannotRestoreThePreviousHubsSlots() async {
        let pending = PendingReply()
        var old = FakeHub().client
        old.transport = { _ in await pending.response() }
        let newer = FakeHub(url: "https://second.example")
        newer.on("GET", "/api/v1/plugins/-/ui", json: #"{"ui":[{"plugin":"new-owner","id":"new-page","title":"New page","placement":"nav_page"}]}"#)
        var current = old
        let s = ExtensionSlots(deps: .init(api: { current }), features: { ["extension_ui_slots"] })
        let first = Task { await s.reload() }
        await pending.waitForRequest()
        current = newer.client
        await s.reload()
        pending.finish(Self.all)
        await first.value
        #expect(s.pages.map(\.owner) == ["new-owner"] && s.cards.isEmpty)
        #expect(s.total.count == 0 && !s.total.dot)
    }

    @Test func aLateReplyCannotRestoreSlotsAfterFeatureRemoval() async {
        let pending = PendingReply()
        var api = FakeHub().client
        api.transport = { _ in await pending.response() }
        let client = api
        var features: Set<String> = ["extension_ui_slots"]
        let s = ExtensionSlots(deps: .init(api: { client }), features: { features })
        let first = Task { await s.reload() }
        await pending.waitForRequest()
        features = []
        await s.reload()
        pending.finish(Self.all)
        await first.value
        #expect(s.pages.isEmpty && s.cards.isEmpty && s.cardPages.isEmpty)
        #expect(s.total.count == 0 && !s.total.dot)
    }

    @Test func aNewerReloadWinsOnTheSameHub() async {
        let pending = PendingReply()
        var slow = FakeHub().client
        slow.transport = { _ in await pending.response() }
        let fresh = FakeHub()
        fresh.on("GET", "/api/v1/plugins/-/ui", json: #"{"ui":[]}"#)
        var current = slow
        let s = ExtensionSlots(deps: .init(api: { current }), features: { ["extension_ui_slots"] })
        let first = Task { await s.reload() }
        await pending.waitForRequest()
        current = fresh.client
        await s.reload()
        pending.finish(Self.all)
        await first.value
        #expect(s.pages.isEmpty && s.cards.isEmpty)
    }

    private static let chartView = #"""
    {"view":{"refresh_after":300,"sections":[{"items":[
      {"type":"stat_grid","stats":[{"label":"今天","value":"1.2M","detail":"+12% 比昨天","tone":"caution"},{"label":"费用","value":"¥36.20"}]},
      {"type":"chart","kind":"bar","title":"近 7 天","unit":"tokens","stacked":true,"series":[
        {"name":"输入","points":[{"label":"11-01","value":1200000,"display":"1.2M"},{"label":"11-02","value":800000}]},
        {"name":"输出","tone":"positive","points":[{"label":"11-01","value":300000},{"label":"11-02","value":250000}]}]},
      {"type":"hologram","beam":{"color":"red"}},
      {"type":"field","name":"note","label":"备注","kind":"text","value":"plugin"}]}]}}
    """#

    @Test func chartsStatsAndItemsThisAppDoesNotKnow() async throws {
        let hub = FakeHub()
        var draws = 0
        hub.on("POST", "/api/v1/plugins/example-gateway/-/ui/today") { _ in draws += 1; return Data(Self.chartView.utf8) }
        let page = ExtensionViewModel(plugin: "example-gateway", ui: "today", context: ExtensionUIContext.here(machine: "macbook", size: "compact"),
                                   deps: .init(api: { hub.client }))
        await page.load()
        let v = try #require(page.view, "an item of a kind this app does not know does not lose the view")
        let items = v.sections[0].items
        #expect(items.map(\.type) == ["stat_grid", "chart", "hologram", "field"])
        #expect(items[0].statGrid?.stats.map(\.value) == ["1.2M", "¥36.20"] && items[0].statGrid?.stats[0].tone == "caution")
        let chart = try #require(items[1].chart)
        #expect(chart.kind == "bar" && chart.stacked == true && chart.unit == "tokens" && chart.series.count == 2)
        #expect(chart.series[0].points[0].display == "1.2M" && chart.series[0].points[1].display == nil)
        #expect(chart.series[1].tone == "positive" && chart.series[1].points.map(\.value) == [300000, 250000])
        #expect(ExtensionUIStyle.series(nil) == nil && ExtensionUIStyle.series("positive") == Theme.positive)
        #expect(ExtensionUIStyle.series("bogus") == ExtensionUIStyle.series("neutral"), "a tone this app does not know is neutral")

        // The context: the machine, the card's size, the app's time zone, platform and UI version.
        let body = try JSON.decoder.decode(JSONValue.self, from: hub.sent("POST", "/api/v1/plugins/example-gateway/-/ui/today")[0].body ?? Data())
        #expect(body["context"]?["machine"] == .string("macbook") && body["context"]?["size"] == .string("compact"))
        #expect(body["context"]?["ui_version"] == .number(18), "a card is drawn by the app's renderer (cardVersion)")

        // refresh_after: due that long after it was drawn; drawn again, what the user typed stays.
        #expect(v.refreshAfter == 300)
        let due = try #require(page.refreshDue)
        #expect(abs(due.timeIntervalSince(try #require(page.drawnAt)) - 300) < 0.01)
        page.values["note"] = "typed"
        await page.refresh()
        #expect(draws == 2 && page.values["note"] == "typed")
    }

    @Test func refreshAfterHasAFloor() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/plugins/p/-/ui/u", json: #"{"view":{"refresh_after":5,"sections":[]}}"#)
        let page = ExtensionViewModel(plugin: "p", ui: "u", deps: .init(api: { hub.client }))
        await page.load()
        #expect(abs(try #require(page.refreshDue).timeIntervalSince(try #require(page.drawnAt)) - 30) < 0.01, "never sooner than 30 s")
        hub.on("POST", "/api/v1/plugins/p/-/ui/u", json: #"{"view":{"sections":[]}}"#)
        await page.load()
        #expect(page.refreshDue == nil, "no refresh_after: never by itself")
    }

    @Test func theExtensionUIEvent() throws {
        let set = ServerEvent.decode(Data(#"{"type":"plugin_ui","plugin":"example-gateway","id":"usage","badge":{"text":"3","tone":"danger"}}"#.utf8))
        guard case .pluginBadge(let plugin, let id, let badge, _)? = set else { Issue.record("not decoded"); return }
        #expect(plugin == "example-gateway" && id == "usage" && badge == ExtensionBadge(text: "3", tone: "danger"))
        let cleared = ServerEvent.decode(Data(#"{"type":"plugin_ui","plugin":"example-gateway","id":"usage","badge":null}"#.utf8))
        guard case .pluginBadge(_, _, let none, _)? = cleared else { Issue.record("not decoded"); return }
        #expect(none == nil)
    }

    @Test func compactNumbers() {
        #expect(DataChart.compact(1_200_000) == "1.2M" && DataChart.compact(17_000_000) == "17M")
        #expect(DataChart.compact(1204) == "1.2k" && DataChart.compact(36_200) == "36k" && DataChart.compact(214) == "214")
        #expect(DataChart.compact(0.62) == "0.62" && DataChart.compact(-3.5) == "-3.5" && DataChart.compact(2_500_000_000) == "2.5B")
    }

    private static let segmentedView = #"""
    {"view":{"state":"range=7d","sections":[{"items":[
      {"type":"segmented","name":"range","value":"7d","action":{"id":"range"},"choices":[{"value":"1d","title":"今天"},{"value":"7d","title":"7 天"}]},
      {"type":"field","name":"note","label":"备注","kind":"text","value":"x"}]}]}}
    """#

    @Test func segmentedSendsItsPickAtOnce() async throws {
        let hub = FakeHub()
        var bodies: [JSONValue] = []
        hub.on("POST", "/api/v1/plugins/p/-/ui/u") { req in
            let b = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            bodies.append(b)
            guard let picked = b["values"]?["range"]?.string else { return Data(Self.segmentedView.utf8) }
            return Data(Self.segmentedView.replacingOccurrences(of: #""value":"7d""#, with: #""value":"\#(picked)""#).utf8)
        }
        let page = ExtensionViewModel(plugin: "p", ui: "u", deps: .init(api: { hub.client }))
        await page.load()
        let seg = try #require(page.view?.sections[0].items[0].segmented)
        #expect(page.values["range"] == "7d")
        #expect(await page.choose(seg.name, "7d", action: seg.action) == .init() && bodies.count == 1, "the one picked already: nothing sent")
        _ = await page.choose(seg.name, "1d", action: seg.action)
        #expect(bodies.last?["action"] == .string("range") && bodies.last?["values"] == .object(["range": .string("1d")]),
                "only its own value without submit")
        #expect(bodies.last?["state"] == .string("range=7d"))
        #expect(page.values["range"] == "1d" && page.view?.sections[0].items[0].segmented?.value == "1d", "the plugin's answer is the view")
    }

    @Test func aMachineTheHubDoesNotHaveDrawsNothing() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/plugins/p/-/ui/gpu") { _ in throw APIError(status: 404, message: "没有这台机器") }
        let section = ExtensionViewModel(plugin: "p", ui: "gpu", context: ExtensionUIContext.here(machine: "gone"), deps: .init(api: { hub.client }))
        await section.load()
        #expect(section.unsupported && section.error == nil)
        let page = ExtensionViewModel(plugin: "p", ui: "gpu", deps: .init(api: { hub.client }))
        await page.load()
        #expect(!page.unsupported && page.error != nil, "elsewhere a 404 is an error to show")
    }
}
