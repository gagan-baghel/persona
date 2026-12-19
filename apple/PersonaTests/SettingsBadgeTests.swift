import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Settings badges follow the catalog of the assistant currently shown.
@MainActor
struct SettingsBadgeTests {
    private static let slots = #"""
    {"ui":[{"extension":"example-gateway","id":"usage","title":"Usage","placement":"nav_page","icon":"chart","badge":{"text":"3","tone":"danger"}},
           {"extension":"example-gateway","id":"overview","title":"Overview","placement":"overview_card"}]}
    """#

    @Test func assistantSwitchScopesCatalogRoutesAndBadges() async throws {
        let hub = FakeHub()
        let path = "/api/v1/extensions/-/ui"
        let cardPath = "/api/v1/extensions/example-gateway/-/ui/overview"
        hub.on("POST", cardPath, json: #"{"view":{"title":"Overview","sections":[]}}"#)
        hub.on("GET", path) { req in
            let work = req.headers[APIClient.managerHeader] == "work"
            return Data((work ? Self.slots.replacingOccurrences(of: #""3""#, with: #""5""#) : Self.slots).utf8)
        }

        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "settings-badge-" + UUID().uuidString))
        model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        model.connectOnly(.demo)
        let link = try #require(model.hub)
        link.received(HubHello(features: ["extensions", "extension_ui_slots"]))
        model.managerRosters[link.group] = ManagerRoster(managers: [
            HubManager(id: "assistant", name: "Home", online: true, isDefault: true, builtin: true),
            HubManager(id: "work", name: "Work", online: true),
        ], defaultID: "assistant")
        let entries = ExtensionSlots(app: model)
        let home = ExtensionSlots.source(model)
        await entries.reload(for: home)
        #expect(entries.settingsTotal(model).count == 3)
        let homeCard = try #require(entries.cardPages.first)
        let homePlace = try #require(entries.pages.first)
        let homeRoute = try #require(entries.route(for: homePlace))

        model.selectAssistantManager("work")
        let work = ExtensionSlots.source(model)
        #expect(work != home && work.scope?.manager == "work")
        #expect(entries.pages.isEmpty && entries.settingsTotal(model).count == 0)
        await entries.reload(for: home)
        #expect(hub.sent("GET", path).count == 1, "a queued reload for the previous assistant is ignored")
        await entries.reload(for: work)
        #expect(entries.settingsTotal(model).count == 5)
        let workCard = try #require(entries.cardPages.first)
        #expect(workCard !== homeCard && workCard.selectedManager == "work")
        await workCard.load()
        #expect(workCard.view?.title == "Overview")
        #expect(hub.sent("POST", cardPath).first?.headers[APIClient.managerHeader] == "work")
        let workPlace = try #require(entries.pages.first)
        let workRoute = try #require(entries.route(for: workPlace))
        #expect(homeRoute.id.contribution == workRoute.id.contribution && homeRoute.id != workRoute.id)
        #expect(!AssistantSidebar.isExtensionSelected(workRoute, shown: .extensionPage(homeRoute)))
        #expect(hub.sent("GET", path).map { $0.headers[APIClient.managerHeader] } == [nil, "work"])

        let badge = ExtensionBadge(text: "9")
        entries.received(plugin: workPlace.owner, id: workPlace.id, badge: badge, group: "different", manager: "work")
        entries.received(plugin: workPlace.owner, id: workPlace.id, badge: badge, group: link.group, manager: nil)
        #expect(entries.settingsTotal(model).count == 5)
        entries.received(plugin: workPlace.owner, id: workPlace.id, badge: badge, group: link.group, manager: "work")
        #expect(entries.settingsTotal(model).count == 9)

        model.selectAssistantManager(nil)
        #expect(entries.settingsTotal(model).count == 0)
        await entries.reload(for: home)
        #expect(entries.settingsTotal(model).count == 3)
    }
}
