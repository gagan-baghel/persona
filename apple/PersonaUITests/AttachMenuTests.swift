import XCTest

/// A tap opens the two-tab panel on iPhone. Touch and hold opens its attachment menu, which is the iPad's + menu.
final class AttachMenuTests: XCTestCase {
    private var hub = ""
    private static let tab = ["-tab", "assistant", "-app.tab", "assistant"]
    /// The main conversation, named: the Persona tab otherwise opens on whatever the last launch left (a new one).
    private static let persona = tab + ["-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001"]
    private static let new = tab + ["-newAssistant", "YES"]
    /// Health's new conversation page (#3825).
    private static let health = tab + ["-openShellPage", "health"]
    private static let agent = ["-openSession", "macbook/a1f3c2d4-0000-4000-8000-000000000002"] // weather › tests: working, Claude in herdr
    private var isPad: Bool { UIDevice.current.userInterfaceIdiom == .pad }
    private var shots: Bool { ProcessInfo.processInfo.environment["PERSONA_SHOTS"] != nil }
    /// Both looks when screenshots are kept; light alone otherwise.
    private var schemes: [String] { shots ? ["light", "dark"] : ["light"] }
    /// The default style and BeautifulUI's when screenshots are kept (its components, the same composer in the shell);
    /// otherwise the run's (`UITestStyle`).
    private var styles: [String] { shots ? ["glass", "beautiful"] : [UITestStyle.name] }

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let h = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else { throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)") }
        hub = h
    }

    /// Persona's conversation: the camera and Mention, no Quick Commands, no voice row (#9887: the composer's phone icon is
    /// the one voice entry); Mention types "@" and opens the list.
    @MainActor func testPersonaMenu() {
        for style in styles {
            for scheme in schemes {
                let app = launch(Self.persona, scheme: scheme, style: style)
                openMenu(app)
                for id in ["composer-menu-camera", "composer-menu-scan", "composer-menu-mention"] {
                    XCTAssertTrue(item(app, id).waitForExistence(timeout: 5), "no \(id) in the menu:\n\(app.debugDescription)")
                }
                XCTAssertFalse(item(app, "composer-menu-voice").exists, "Voice Chat in the menu")
                XCTAssertFalse(item(app, "composer-menu-meeting").exists, "Meeting actions belong in Meetings")
                XCTAssertFalse(item(app, "快捷指令").exists, "Quick phrases belong in the composer")
                XCTAssertTrue(addContext(app).exists, "no Add as Context in Persona's menu:\n\(app.debugDescription)")
                photosAndFiles(app)
                shot("attach-menu-persona", scheme, style)
                mention(app)
                app.terminate()
            }
        }
    }

    /// A new conversation (#3805): a conversation's menu, less Voice Chat; Mention types "@" and opens the list.
    @MainActor func testNewConversationMenu() {
        for style in styles {
            for scheme in schemes {
                let app = launch(Self.new, scheme: scheme, style: style)
                openMenu(app)
                for id in ["composer-menu-camera", "composer-menu-scan", "composer-menu-mention"] {
                    XCTAssertTrue(item(app, id).waitForExistence(timeout: 5), "no \(id) in the menu:\n\(app.debugDescription)")
                }
                XCTAssertFalse(item(app, "composer-menu-voice").exists, "Voice Chat before the conversation exists")
                XCTAssertFalse(item(app, "composer-menu-meeting").exists, "Meeting Recording outside the main conversation")
                XCTAssertFalse(item(app, "快捷指令").exists)
                photosAndFiles(app)
                shot("attach-menu-new", scheme, style)
                mention(app)
                app.terminate()
            }
        }
    }

    /// Health's new conversation (#3825): Persona's new conversation's composer and menu, less Voice Chat.
    @MainActor func testHealthMenu() {
        for style in styles {
            for scheme in schemes {
                let app = launch(Self.health, scheme: scheme, style: style)
                openMenu(app)
                for id in ["composer-menu-camera", "composer-menu-scan", "composer-menu-mention"] {
                    XCTAssertTrue(item(app, id).waitForExistence(timeout: 5), "no \(id) in Health's menu:\n\(app.debugDescription)")
                }
                XCTAssertFalse(item(app, "composer-menu-voice").exists, "Voice Chat before the health conversation exists")
                XCTAssertFalse(item(app, "composer-menu-meeting").exists, "Meeting Recording outside the main conversation")
                XCTAssertFalse(item(app, "快捷指令").exists)
                photosAndFiles(app)
                shot("attach-menu-health", scheme, style)
                app.terminate()
            }
        }
    }

    /// Health's model button (#3825): Persona's new conversation's menu, the effort and, a level down, the permission mode.
    /// As there, the button is in the box's open row: a short draft opens it, with the keyboard put away so the menu has room.
    @MainActor func testHealthModelMenu() {
        for style in styles {
            for scheme in schemes {
                let app = launch(Self.health, scheme: scheme, style: style)
                let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
                XCTAssertTrue(field.waitForExistence(timeout: 40), "no composer on Health's page:\n\(app.debugDescription)")
                sleep(2) // the page settles
                for _ in 0..<3 where !app.keyboards.firstMatch.exists {
                    field.tap()
                    _ = app.keyboards.firstMatch.waitForExistence(timeout: 4)
                }
                field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 12) + "ok")
                let hide = app.buttons["shell-composer-dismiss-keyboard"].firstMatch
                if hide.waitForExistence(timeout: 5) { hide.tap() }
                _ = app.keyboards.firstMatch.waitForNonExistence(timeout: 5)
                let modes = app.buttons["shell-composer-modes"].firstMatch
                XCTAssertTrue(modes.waitForExistence(timeout: 10), "no model button on Health's page:\n\(app.debugDescription)")
                modes.tap()
                // The mock hub's launchers, an effort level (its detail may follow in the label, as in `MenuSectionTitleTests`),
                // and the permission mode's submenu.
                for (what, format, title) in [("the launchers", "label BEGINSWITH %@", "claude"),
                                              ("the effort", "label MATCHES %@", "^中([,，\\n][\\s\\S]*)?$"),
                                              ("the permission mode", "label BEGINSWITH %@", "权限模式")] {
                    let row = app.descendants(matching: .any).matching(NSPredicate(format: format, title)).firstMatch
                    XCTAssertTrue(row.waitForExistence(timeout: 5), "no \(what) in Health's model menu:\n\(app.debugDescription)")
                }
                shot("health-model-menu", scheme, style)
                // The page keeps its draft: it goes again, or the next screenshots show it.
                app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
                for _ in 0..<3 where !app.keyboards.firstMatch.exists {
                    field.tap()
                    _ = app.keyboards.firstMatch.waitForExistence(timeout: 4)
                }
                field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 12))
                sleep(2) // drafts are saved a moment later
                app.terminate()
            }
        }
    }

    @MainActor func testAgentMenu() {
        for scheme in schemes {
            let app = launch(Self.agent, scheme: scheme)
            openMenu(app)
            XCTAssertTrue(item(app, "composer-menu-mention").waitForExistence(timeout: 5), app.debugDescription)
            XCTAssertTrue(item(app, "composer-menu-scan").exists)
            XCTAssertTrue(addContext(app).exists)
            XCTAssertFalse(item(app, "composer-menu-voice").exists)
            XCTAssertFalse(item(app, "composer-menu-meeting").exists)
            XCTAssertFalse(item(app, "快捷指令").exists)
            photosAndFiles(app)
            shot("attach-menu-agent", scheme)
            app.terminate()
        }
    }

    /// All four composers open with media first and share one context group.
    @MainActor func testATapOpensThePanel() throws {
        guard !isPad else { throw XCTSkip("the iPad's + is the menu") }
        var pages = [("persona", Self.persona, "glass"), ("agent", Self.agent, "glass"), ("new", Self.new, "glass"), ("health", Self.health, "glass")]
        if shots { pages += [("persona", Self.persona, "beautiful"), ("new", Self.new, "beautiful"), ("health", Self.health, "beautiful")] }
        for scheme in schemes {
            for (name, args, style) in pages {
                let app = launch(args, scheme: scheme, style: style)
                let plus = plusButton(app)
                sleep(2)
                plus.tap()
                let media = app.buttons["attach-tab-media"]
                let context = app.buttons["attach-tab-context"]
                XCTAssertTrue(media.waitForExistence(timeout: 5), app.debugDescription)
                XCTAssertEqual(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "attach-tab-")).count, 2)
                XCTAssertTrue(media.isSelected)
                XCTAssertTrue(app.buttons["attach-browse-files"].isHittable)
                XCTAssertTrue(app.buttons["attach-scan-document"].isHittable)
                context.tap()
                XCTAssertTrue(app.buttons["composer-menu-mention"].waitForExistence(timeout: 5), app.debugDescription)
                let inbox = app.buttons["attach-context-inbox"]
                let list = app.descendants(matching: .any)["attach-context-list"].firstMatch
                for _ in 0..<3 where !inbox.isHittable || inbox.frame.maxY > context.frame.minY { list.swipeUp() }
                XCTAssertTrue(inbox.isHittable, app.debugDescription)
                XCTAssertLessThanOrEqual(inbox.frame.maxY, context.frame.minY)
                XCTAssertFalse(app.buttons["composer-menu-meeting"].exists)
                shot("attach-panel-context-\(name)", scheme, style)
                app.terminate()
            }
        }
    }

    /// Add as Context › To-do… (#3721): the picker lists the hub's to-dos; a pick goes over the box as a quote.
    @MainActor func testAddAsContextPutsAToDoOverTheBox() throws {
        guard !isPad else { throw XCTSkip("the iPhone's panel; the iPad's menu lists the same rows") }
        for scheme in schemes {
            let app = launch(Self.persona, scheme: scheme)
            let plus = plusButton(app)
            sleep(2)
            plus.tap()
            let context = app.buttons["attach-tab-context"]
            XCTAssertTrue(context.waitForExistence(timeout: 5), "no panel:\n\(app.debugDescription)")
            context.tap()
            let todo = app.buttons["attach-context-todo"]
            // The sheet opens at half height (#4312): the row may be further down the list.
            if !todo.waitForExistence(timeout: 2) { app.descendants(matching: .any)["attach-sheet"].firstMatch.swipeUp() }
            XCTAssertTrue(todo.waitForExistence(timeout: 5), "no To-do… in Context:\n\(app.debugDescription)")
            shot("attach-panel-context-todo", scheme)
            todo.tap()
            let row = app.buttons["context-pick-row"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 10), "the picker lists no to-dos:\n\(app.debugDescription)")
            shot("context-picker-todo", scheme)
            row.tap()
            let quote = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "待办 · ")).firstMatch
            XCTAssertTrue(quote.waitForExistence(timeout: 10), "the pick is not over the box:\n\(app.debugDescription)")
            XCTAssertFalse(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "引用选中的文字")).firstMatch.exists,
                           "a to-do is quoted as a whole, not as selected text")
            shot("context-picked-todo", scheme)
            // The conversation keeps its quotes: the pick goes again, or the next tests' screenshots show it.
            app.buttons["取消引用"].firstMatch.tap()
            sleep(2) // drafts are saved a moment later
            app.terminate()
        }
    }

    /// The menu scrolls to mentions and context pickers at the largest accessibility text size.
    @MainActor func testTheMenuAtTheLargestTextSize() throws {
        guard shots else { throw XCTSkip("screenshots only") }
        let largest = ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXXXL"]
        let app = launch(Self.persona + largest, scheme: "light")
        openMenu(app)
        XCTAssertTrue(item(app, "composer-menu-camera").waitForExistence(timeout: 5), "no menu:\n\(app.debugDescription)")
        shot("attach-menu-persona-largest-text", "light")
        XCTAssertTrue(scrolledTo(app, item(app, "composer-menu-mention")), "Mention can't be scrolled to:\n\(app.debugDescription)")
        shot("attach-menu-persona-largest-text-top", "light")
        app.terminate()
        let agent = launch(Self.agent + largest, scheme: "light")
        openMenu(agent)
        XCTAssertTrue(item(agent, "composer-menu-camera").waitForExistence(timeout: 5), "no menu:\n\(agent.debugDescription)")
        let context = addContext(agent)
        XCTAssertTrue(scrolledTo(agent, context), "no Add as Context:\n\(agent.debugDescription)")
        context.tap()
        shot("attach-menu-agent-context-largest-text", "light")
        agent.terminate()
    }

    /// Photos and Files are the panel's on the iPhone, the menu's first on the iPad.
    @MainActor private func photosAndFiles(_ app: XCUIApplication) {
        if isPad {
            XCTAssertTrue(app.buttons["照片"].exists && app.buttons["文件"].exists, "the iPad's menu lost Photos or Files")
        } else {
            XCTAssertFalse(app.buttons["照片"].exists, "Photos in the touch-and-hold menu: the panel's job")
        }
    }

    /// The menu's Mention: "@" typed at the caret and the @ list open.
    @MainActor private func mention(_ app: XCUIApplication) {
        item(app, "composer-menu-mention").tap()
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        XCTAssertTrue(app.descendants(matching: .any)["mention-menu"].firstMatch.waitForExistence(timeout: 5),
                      "Mention did not open the @ list:\n\(app.debugDescription)")
        XCTAssertTrue((field.value as? String)?.hasSuffix("@") == true, "Mention did not type @: \(String(describing: field.value))")
        // The conversation keeps its draft: the "@" goes again, or the next screenshots show it. The app saves a draft
        // a second after its last change (`AppModel.drafts`), so the empty one is saved before the app is ended (#6112).
        let typed = (field.value as? String)?.count ?? 0
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: typed))
        XCTAssertFalse((field.value as? String ?? "").contains("@"), "the @ stayed: \(String(describing: field.value))")
        sleep(2)
    }

    /// Swipes the menu down until `row` is on screen. At the largest text sizes the menu scrolls: it opens upward with
    /// its first row next to the +, and a row it hasn't scrolled to is not in the accessibility tree (#6112).
    @MainActor private func scrolledTo(_ app: XCUIApplication, _ row: XCUIElement) -> Bool {
        let rows = ["语音对话", "拍照", "扫描文稿", "开始会议", "提及文件或会话", "作为上下文", "快捷指令"]
        let menu = app.collectionViews.containing(NSPredicate(format: "label IN %@", rows)).firstMatch
        for _ in 0..<5 where !(row.exists && row.isHittable) {
            menu.swipeDown()
            sleep(1)
        }
        return row.exists && row.isHittable
    }

    @MainActor private func plusButton(_ app: XCUIApplication) -> XCUIElement {
        let plus = app.descendants(matching: .any).matching(identifier: "shell-composer-add").firstMatch
        XCTAssertTrue(plus.waitForExistence(timeout: 40), "no + button:\n\(app.debugDescription)")
        return plus
    }

    /// The iPad's + opens its menu on a tap, the iPhone's on touch and hold.
    @MainActor private func openMenu(_ app: XCUIApplication) {
        let plus = plusButton(app)
        sleep(2) // the page settles
        if isPad { plus.tap() } else { plus.press(forDuration: 1.0) }
    }

    /// A menu row by its identifier, or by its title where UIKit's menu drops the identifier (zh-Hans, as the tests run).
    @MainActor private func item(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        let titles = ["composer-menu-voice": "语音对话", "composer-menu-camera": "拍照", "composer-menu-scan": "扫描文稿",
                      "composer-menu-mention": "提及文件或会话", "composer-menu-meeting": "开始会议"]
        let title = titles[id] ?? id
        return app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@ OR label BEGINSWITH %@", id, title)).firstMatch
    }

    /// The Add as Context submenu (#3721), by its title.
    @MainActor private func addContext(_ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "作为上下文")).firstMatch
    }

    /// Always with a style: the app writes the style it launched with back to its settings on a fresh install. This test
    /// names its styles itself, so not `launchPinned()`: its `-ui.style` comes later and wins, and the BeautifulUI
    /// screenshots came out in Liquid Glass.
    @MainActor private func launch(_ extra: [String], scheme: String, style: String = UITestStyle.name) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-showCameraRows", "YES", "-ui.scheme", scheme, "-ui.style", style] + extra
        app.launchPersona()
        return app
    }

    /// The whole screen: a menu is drawn in a window of its own.
    @MainActor private func shot(_ name: String, _ scheme: String, _ style: String = UITestStyle.name) {
        sleep(1)
        let s = XCUIScreen.main.screenshot()
        let file = name + (isPad ? "-ipad" : "") + (style == "glass" ? "" : "-" + style) + "-" + scheme
        let a = XCTAttachment(screenshot: s)
        a.name = file
        a.lifetime = .keepAlways
        add(a)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent(file + ".png"))
    }
}
