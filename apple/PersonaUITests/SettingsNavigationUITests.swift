import XCTest

final class SettingsNavigationUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    override func tearDown() {
        XCUIDevice.shared.orientation = .portrait
        super.tearDown()
    }

    /// Each hub's scripts/mock/mock_hub.py flags: the reason a missing hub skips with, and what a run that starts the
    /// mocks itself (the nightly UI run) reads. Several assistants by default; MOCK_MANAGERS=1 is the hub's own only.
    private static let hubFlags = ["PERSONA_SETTINGS_HUB": "", "PERSONA_SETTINGS_SINGLE_HUB": "MOCK_MANAGERS=1"]

    @MainActor private func launch(_ extra: [String] = [], hubKey: String = "PERSONA_SETTINGS_HUB",
                                   language: (String, String) = ("zh-Hans", "zh_CN")) throws -> XCUIApplication {
        let hub = try UITestHub.url(hubKey, flags: Self.hubFlags[hubKey] ?? "")
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-dev.openChat", "",
                               "-AppleLanguages", "(\(language.0))", "-AppleLocale", language.1] + extra
        app.launchPinned()
        return app
    }

    @MainActor private func element(_ id: String, _ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    @MainActor private func reveal(_ id: String, _ app: XCUIApplication) -> XCUIElement {
        let target = element(id, app)
        let list = app.settingsHome
        for _ in 0..<12 where !target.isHittable { list.swipeUp() }
        return target
    }

    /// The first element whose identifier starts with `prefix`.
    @MainActor private func element(prefix: String, _ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", prefix)).firstMatch
    }

    /// TEST_RUNNER_PERSONA_UI_TEXT_SIZE=<content size category> launches at that text size (the largest for screenshots).
    private static var textSize: [String] {
        guard let size = ProcessInfo.processInfo.environment["PERSONA_UI_TEXT_SIZE"], !size.isEmpty else { return [] }
        return ["-UIPreferredContentSizeCategoryName", size]
    }

    /// TEST_RUNNER_PERSONA_SHOTS=<dir> keeps a screenshot, named with TEST_RUNNER_PERSONA_SHOTS_APPEARANCE when set.
    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let device = UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "iphone"
        let look = env["PERSONA_SHOTS_APPEARANCE"].map { "-" + $0 } ?? ""
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("settings-\(device)-\(name)\(look).png"))
    }

    /// Each row of Appearance & Display that leads to a page opens it, and Back comes back (#12035). The page is the
    /// Settings home's Appearance & Navigation category (#27981). On an iPad the
    /// Settings list is a column beside the page; a page the column opened by its own selection, outside Settings' path,
    /// opened none of its rows. iPad in portrait and landscape; an iPhone in its one stack.
    @MainActor func testAppearancePagesOpenAndComeBack() throws {
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let turns: [(String, UIDeviceOrientation)] = pad ? [("portrait", .portrait), ("landscape", .landscapeLeft)] : [("portrait", .portrait)]
        // Each row, and the start of an identifier only its page has.
        let pages = [("settings-color", "color-"), ("settings-style", "style-"), ("settings-navigation", "navigation-layout-"),
                     ("settings-layout-page", "layout-agents-"), ("settings-scheme", "scheme-")]
        for (turn, orientation) in turns {
            XCUIDevice.shared.orientation = orientation
            let app = try launch(Self.textSize)
            XCTAssertTrue(app.settingsHome.waitForExistence(timeout: 30), "\(turn): no Settings:\n\(app.debugDescription)")
            let appearance = app.settingsEntry("settings-appearance")
            XCTAssertTrue(appearance.waitForExistence(timeout: 10), "\(turn): no Appearance & Display:\n\(app.debugDescription)")
            appearance.tap()
            XCTAssertTrue(element("settings-color", app).waitForExistence(timeout: 10), "\(turn): Appearance & Display did not open")
            shot(app, "\(turn)-appearance")
            for (row, mark) in pages {
                let link = element(row, app)
                XCTAssertTrue(link.waitForExistence(timeout: 10), "\(turn): no \(row) on Appearance & Display:\n\(app.debugDescription)")
                link.tap()
                let page = element(prefix: mark, app)
                XCTAssertTrue(page.waitForExistence(timeout: 10), "\(turn): \(row) did not open its page:\n\(app.debugDescription)")
                if row == "settings-layout-page" { shot(app, "\(turn)-layout") }
                let back = app.navigationBars.buttons["BackButton"].firstMatch
                XCTAssertTrue(back.waitForExistence(timeout: 5), "\(turn): no Back on the page \(row) opened:\n\(app.debugDescription)")
                back.tap()
                XCTAssertTrue(page.waitForNonExistence(timeout: 10), "\(turn): Back did not leave the page \(row) opened")
            }
            app.terminate()
        }
    }

    /// A page opened from the search results opens its own pages too (#12035).
    @MainActor func testSearchResultOpensItsPages() throws {
        let app = try launch()
        XCTAssertTrue(app.settingsHome.waitForExistence(timeout: 30))
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText("外观")
        let result = element("settings-v2-search-appearance", app)
        XCTAssertTrue(result.waitForExistence(timeout: 10), "no Appearance & Display result:\n\(app.debugDescription)")
        result.tap()
        let layout = element("settings-layout-page", app)
        XCTAssertTrue(layout.waitForExistence(timeout: 10), "the result did not open Appearance & Display")
        layout.tap()
        XCTAssertTrue(element(prefix: "layout-agents-", app).waitForExistence(timeout: 10),
                      "Agents List Layout did not open from the result's page:\n\(app.debugDescription)")
    }

    /// Settings home: the categorized one (#27981), which replaced the core rows under three scopes and Advanced (#13395).
    /// Its categories are under three groups; there is no Advanced row, and the pages Advanced held open from their
    /// categories.
    @MainActor func testThreeGroupsAndCommonContainers() throws {
        let app = try launch()
        XCTAssertTrue(app.settingsHome.waitForExistence(timeout: 30))
        XCTAssertTrue(element("settings-v2-assistant-scope", app).exists)
        let groups: [(String, [String])] = [("capabilities", ["models", "assistant", "automation", "agents", "integrations"]),
                                            ("preferences", ["appearance", "general", "notifications"]),
                                            ("system", ["devices", "labs"])]
        for (group, categories) in groups {
            XCTAssertTrue(reveal("settings-v2-group-\(group)", app).exists, "no \(group) group:\n\(app.debugDescription)")
            for category in categories {
                XCTAssertTrue(reveal("settings-v2-category-\(category)", app).exists, "no \(category) in \(group):\n\(app.debugDescription)")
            }
        }
        for gone in ["settings-advanced", "settings-more"] {
            XCTAssertFalse(element(gone, app).exists, "\(gone) is not on the categorized home")
        }
        for moved in ["settings-appearance", "settings-pairing", "settings-persona", "settings-agents"] {
            XCTAssertFalse(element(moved, app).exists, "\(moved) is in its category, not on Settings home")
        }
        XCTAssertTrue(app.settingsEntry("settings-appearance").exists)
        XCTAssertTrue(app.openSettingsCategory("devices"), "no Devices & Hub:\n\(app.debugDescription)")
        let devices = element("settings-v2-category-list-devices", app)
        XCTAssertTrue(devices.waitForExistence(timeout: 10), "Devices & Hub did not open its list:\n\(app.debugDescription)")
        XCTAssertTrue(element("settings-pairing", app).exists, "no Pairing under Devices & Hub:\n\(app.debugDescription)")
        XCTAssertTrue(element("settings.hubs", app).exists, "no Hubs under Devices & Hub:\n\(app.debugDescription)")
        XCTAssertFalse(element("settings-new-chat-check", app).exists)
        app.navigationBars.buttons["BackButton"].firstMatch.tap()
        XCTAssertTrue(app.settingsEntry("settings-persona").waitForExistence(timeout: 10), "no Avatar on the assistant profile:\n\(app.debugDescription)")
    }

    /// Screenshots for review (#27981): the Settings home at its top and its foot, and a category's list (Devices & Hub),
    /// light and dark, in English and Chinese. Only with TEST_RUNNER_PERSONA_SHOTS:
    /// `settings-<home-top|home-foot|category-devices>-<light|dark>-<language>.png`.
    @MainActor func testAdvancedShots() throws {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { throw XCTSkip("screenshots only") }
        func shot(_ app: XCUIApplication, _ name: String) {
            sleep(1) // a scroll settles
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: name + ".png"))
        }
        for language in [("en", "en_US"), ("zh-Hans", "zh_CN")] {
            for scheme in ["light", "dark"] {
                let app = try launch(["-ui.scheme", scheme], language: language)
                let tag = "\(scheme)-\(language.0)"
                XCTAssertTrue(app.settingsHome.waitForExistence(timeout: 30))
                sleep(2) // the hub's roster and machines arrive
                shot(app, "settings-home-top-\(tag)")
                XCTAssertTrue(reveal("settings-v2-category-labs", app).exists)
                shot(app, "settings-home-foot-\(tag)")
                XCTAssertTrue(app.openSettingsCategory("devices"), "no Devices & Hub:\n\(app.debugDescription)")
                XCTAssertTrue(element("settings-v2-category-list-devices", app).waitForExistence(timeout: 10))
                shot(app, "settings-category-devices-\(tag)")
                app.terminate()
            }
        }
    }

    @MainActor func testSearchAliasesOpenADevicePage() throws {
        let app = try launch()
        XCTAssertTrue(app.settingsHome.waitForExistence(timeout: 30))
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText("听写")
        let result = element("settings-v2-search-language", app)
        XCTAssertTrue(result.waitForExistence(timeout: 10))
        result.tap()
        XCTAssertTrue(element("dictation-language", app).waitForExistence(timeout: 10))
    }

    @MainActor func testSearchDeveloperAliasesAndNoResults() throws {
        let app = try launch(["-openAppearance", "search:commit"])
        XCTAssertTrue(element("settings-v2-search-about", app).waitForExistence(timeout: 30))
        element("settings-v2-search-about", app).tap()
        XCTAssertTrue(element("settings-diagnostics", app).waitForExistence(timeout: 10))
        XCTAssertFalse(app.staticTexts["构建"].exists)
        element("settings-diagnostics", app).tap()
        XCTAssertTrue(app.staticTexts["构建"].waitForExistence(timeout: 10))
    }

    @MainActor func testLegacySettingsPathsStillOpen() throws {
        let app = try launch(["-openTriageSettings", "YES"])
        XCTAssertTrue(element("triage-enabled", app).waitForExistence(timeout: 30))
    }

    @MainActor func testSettingsAssistantSwitchOpensSharedList() throws {
        let app = try launch()
        let header = element("settings-v2-assistant-scope", app)
        XCTAssertTrue(header.waitForExistence(timeout: 30), "no Settings assistant switch:\n\(app.debugDescription)")
        XCTAssertTrue(header.label.contains("的设置, "), "the full Settings title and current state: \(header.label)")
        XCTAssertFalse(header.label.contains("别的助手有事等你处理"), "Settings has no other-assistant waiting dot: \(header.label)")
        header.tap()
        XCTAssertTrue(element("assistant-switcher-list", app).waitForExistence(timeout: 10),
                      "the shared list did not open:\n\(app.debugDescription)")
        XCTAssertTrue(element("assistant-switcher-new", app).waitForExistence(timeout: 10))
        XCTAssertTrue(element("assistant-switcher-manage", app).exists)
    }

    /// One assistant: Settings has no assistant switch (#27981: the categorized home shows it only with several, as the
    /// sidebar shows a plain header then), and nothing on Settings home calls the one assistant the default or counts
    /// what waits at it.
    @MainActor func testSingleAssistantSwitchHasNoDefaultOrWaitingBadge() throws {
        let app = try launch(hubKey: "PERSONA_SETTINGS_SINGLE_HUB")
        let home = app.settingsHome
        XCTAssertTrue(home.waitForExistence(timeout: 30), "no Settings home:\n\(app.debugDescription)")
        XCTAssertTrue(element("settings-v2-hub-badge", app).waitForExistence(timeout: 30), "the hub never answered:\n\(app.debugDescription)")
        // Given the roster's time to arrive: a several-assistant hub shows the switch within it.
        XCTAssertFalse(element("settings-v2-assistant-scope", app).waitForExistence(timeout: 10),
                       "one installed assistant has no Settings switch:\n\(app.debugDescription)")
        XCTAssertFalse(element("settings-assistant-switch", app).exists, "one installed assistant has no Settings switch")
        for words in ["默认", "件等你处理"] {
            let said = home.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words))
            XCTAssertEqual(said.count, 0, "Settings home says \(words) with one assistant:\n\(app.debugDescription)")
        }
    }
}
