import Foundation
import SwiftUI
import XCTest
@testable import Persona
import PersonaWire

@MainActor final class ExtensionComposeHandoffTests: XCTestCase {
    private let text = "Plan the next step."
    private let pagePath = "/api/v1/plugins/example/-/ui/dashboard"
    private let roster = #"{"default":"assistant","managers":[{"id":"assistant","name":"Default","online":true,"default":true},{"id":"work","name":"Work","online":true}]}"#

    func testComposeIsAllowedOnAnyExtensionPageIncludingTheLegacyScheme() throws {
        for scheme in ["persona", LegacyNames.urlScheme] {
            let url = try XCTUnwrap(URL(string: "\(scheme)://compose?prompt=plan&text=Plan+the+next+step."))
            XCTAssertTrue(ExtensionViewModel.opens(url, item: nil, owner: "example"))
            XCTAssertTrue(ExtensionViewModel.opens(url, item: "item-1", owner: "another-extension"))
            XCTAssertFalse(ExtensionViewModel.opens(url, item: nil))
        }
    }

    func testActionOpensOwnersNewConversationWithoutReadingOrOverwritingMainOrSending() async throws {
        let hub = FakeHub()
        let link = "\(LegacyNames.urlScheme)://compose?text=Plan+the+next+step.&prompt=plan"
        hub.on("POST", pagePath) { request in
            XCTAssertEqual(request.query["manager"], "work")
            return Data(#"{"open_url":"\#(link)"}"#.utf8)
        }
        let app = try makeApp(hub)
        let router = Router()
        app.tabRouter = router
        app.assistantPicks[""] = "work"
        var state = APIClient.AssistantState(machineID: "new-node", launcher: "codex", cwd: "/work", conversations: [])
        state.manager = "work"
        state.main = "work-main"
        state.mainMachineID = "main-node"
        app.assistantSettingsSaved(state)
        let defaultKey = SessionKey(group: "", machineID: "main-node", sessionID: "default-main")
        let workKey = try XCTUnwrap(app.assistantMain)
        app.drafts[defaultKey] = "Default draft"
        app.drafts[workKey] = "Old work draft"
        let drafts = app.drafts
        app.assistantCurrent = workKey
        app.selectedTab = .settings
        app.shellSettings = true
        app.extensionOpen = ExtensionSystemOpen(link: .init(owner: "example", ui: "dashboard", group: ""))

        let page = ExtensionViewModel(plugin: "example", ui: "dashboard", deps: .init(api: { hub.client }), manager: "work")
        let outcome = await page.perform(ExtensionAction(id: "compose"))
        XCTAssertEqual(outcome.url?.absoluteString, link)
        XCTAssertEqual(outcome.settingsOwner, .page("work"))
        var shownLink: LinkTarget?
        let binding = Binding(get: { shownLink }, set: { shownLink = $0 })
        let refreshStartedAt = app.assistantNewChat
        ExtensionOutcome.show(outcome, app: app, link: binding)
        for _ in 0..<100 where app.assistantReveal == 0 { try await Task.sleep(for: .milliseconds(10)) }
        app.selectAssistantMain(after: refreshStartedAt)

        XCTAssertNil(shownLink)
        XCTAssertNil(app.extensionOpen)
        XCTAssertFalse(app.shellSettings)
        XCTAssertEqual(app.selectedTab, .assistant)
        XCTAssertEqual(router.shown, [.newConversation])
        XCTAssertNil(app.assistantCurrent)
        XCTAssertEqual(app.assistantManagerID, "work")
        XCTAssertEqual(app.starterDraft("").text, text)
        XCTAssertEqual(app.drafts, drafts)
        XCTAssertTrue(hub.sent("GET", "/api/v1/assistant").isEmpty)
        XCTAssertEqual(hub.requests.filter { $0.method == "POST" }.map(\.path), [pagePath])
    }

    func testRepeatedComposeReplacesTheSameStarterWithoutLookingUpMainOrSending() async throws {
        let hub = FakeHub()
        let app = try makeApp(hub)
        app.managerRosters[""] = nil
        let router = Router()
        app.tabRouter = router
        let main = SessionKey(group: "", machineID: "node", sessionID: "default-main")
        app.drafts[main] = "Unsent"
        app.assistantCurrent = main

        await app.openExtensionCompose(text, manager: nil, group: "")
        let starter = app.starterDraft("")
        XCTAssertEqual(starter.text, text)
        XCTAssertNil(app.assistantCurrent)
        starter.text = "Edited locally"
        await app.openExtensionCompose("Another prompt", manager: "", group: "")

        XCTAssertTrue(app.starterDraft("") === starter)
        XCTAssertEqual(starter.text, "Another prompt")
        XCTAssertEqual(app.drafts[main], "Unsent")
        XCTAssertNil(app.assistantCurrent)
        XCTAssertEqual(router.shown, [.newConversation, .newConversation])
        XCTAssertEqual(app.assistantReveal, 2)
        XCTAssertTrue(hub.requests.isEmpty)
    }

    func testSwitchingOwnersKeepsTheirStartersSeparate() async throws {
        let hub = FakeHub()
        let app = try makeApp(hub)
        let defaultStarter = app.starterDraft("")
        defaultStarter.text = "Default starter"

        await app.openExtensionCompose(text, manager: "work", group: "")
        XCTAssertEqual(app.assistantManagerID, "work")
        let workStarter = app.starterDraft("")
        XCTAssertEqual(workStarter.text, text)
        XCTAssertEqual(defaultStarter.text, "Default starter")

        await app.openExtensionCompose("For the default", manager: "assistant", group: "")
        XCTAssertNil(app.assistantManagerID)
        XCTAssertTrue(app.starterDraft("") === defaultStarter)
        XCTAssertEqual(defaultStarter.text, "For the default")
        XCTAssertEqual(workStarter.text, text)
        XCTAssertNil(app.assistantCurrent)
        XCTAssertFalse(hub.requests.contains { $0.method == "POST" })
    }

    func testStreamOwnersCanOpenTheirStarterBeforeTheRosterIsLoaded() async throws {
        for owner in ["assistant", "work"] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/managers", json: roster)
            let app = try makeApp(hub)
            app.managerRosters[""] = nil
            let router = Router()
            app.tabRouter = router

            await app.openExtensionCompose(text, manager: owner, group: "")

            XCTAssertEqual(app.assistantManagerID, owner == "assistant" ? nil : owner)
            XCTAssertNil(app.assistantCurrent)
            XCTAssertEqual(router.shown, [.newConversation])
            XCTAssertEqual(app.starterDraft("").text, text)
            XCTAssertEqual(hub.sent("GET", "/api/v1/managers").count, 1)
            XCTAssertTrue(hub.requests.allSatisfy { $0.method == "GET" })
        }
    }

    func testUnavailableOwnerOrDisconnectedHubDoesNotOpenOrChangeTheDefaultStarter() async throws {
        for (group, owner) in [("", "missing"), ("disconnected", "work")] {
            let hub = FakeHub()
            let app = try makeApp(hub)
            let router = Router()
            app.tabRouter = router
            let main = SessionKey(group: "", machineID: "node", sessionID: "default-main")
            app.assistantCurrent = main
            app.starterDraft("").text = "Keep this"
            app.shellSettings = true
            app.extensionOpen = ExtensionSystemOpen(link: .init(owner: "example", ui: "dashboard", group: group))

            await app.openExtensionCompose(text, manager: owner, group: group)

            XCTAssertEqual(app.toast?.style, .error)
            XCTAssertNotNil(app.extensionOpen)
            XCTAssertTrue(app.shellSettings)
            XCTAssertTrue(router.shown.isEmpty)
            XCTAssertEqual(app.assistantCurrent, main)
            XCTAssertNil(app.assistantManagerID)
            XCTAssertEqual(app.starterDraft("").text, "Keep this")
            XCTAssertTrue(hub.requests.isEmpty)
        }
    }

    func testMalformedWireLinkCannotBecomeValidThroughURLRepair() async {
        let hub = FakeHub()
        hub.on("POST", pagePath, json: #"{"open_url":"persona://compose?prompt=plan&text=bad%escape"}"#)
        let page = ExtensionViewModel(plugin: "example", ui: "dashboard", deps: .init(api: { hub.client }))

        let outcome = await page.perform(ExtensionAction(id: "compose"))

        XCTAssertNil(outcome.url)
        XCTAssertNil(outcome.error)
    }

    private func makeApp(_ hub: FakeHub) throws -> AppModel {
        let folder = FileManager.default.temporaryDirectory.appending(path: "extension-compose-" + UUID().uuidString)
        let savedCurrent = UserDefaults.standard.string(forKey: "assistant.current")
        let savedTab = UserDefaults.standard.string(forKey: "app.tab")
        addTeardownBlock {
            UserDefaults.standard.set(savedCurrent, forKey: "assistant.current")
            UserDefaults.standard.set(savedTab, forKey: "app.tab")
            try? FileManager.default.removeItem(at: folder)
        }
        let app = AppModel(stateFolder: folder)
        app.linkHooksForTests = (transport: try XCTUnwrap(hub.client.transport), socket: { SyncSocket() })
        app.connectOnly(.demo)
        app.managerRosters[""] = ManagerRoster(try JSON.decoder.decode(APIClient.ManagerList.self, from: Data(roster.utf8)))
        return app
    }

    private final class Router: TabRouter {
        var shown: [ShellPage] = []
        func route(_ tab: AppTab, in model: AppModel) {}
        func show(_ page: ShellPage) { shown.append(page) }
    }
}
