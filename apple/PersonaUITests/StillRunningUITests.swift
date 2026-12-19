import XCTest

/// The owner's Done or Pass closes a task at once (#25811; the hub's #25875, the web's #25895): no "Mark it done and
/// stop?" first, and when its Agent still runs something the toast says what, with View (that Agent's background tasks)
/// and Undo. Against scripts/mock/mock_hub.py with MOCK_STILL_RUNNING=1: the To-dos list on MOCK_TODO_VIEW=1
/// (PERSONA_STILL_RUNNING_TODOS_HUB), where the Login fix Agent of T04 keeps a monitor and a wake; the main chat's facts
/// card on MOCK_TASKS=1 MOCK_MANAGERS=0 MOCK_TASKS_NO_ASKS=1 (PERSONA_STILL_RUNNING_HUB), whose release notes Agent does.
/// `testShots` asserts nothing, so it also takes the "before" pictures on a build from before #25811; each look in
/// PERSONA_LOOKS (`light,dark` by default) is shot, and PERSONA_SHOTS=<dir> keeps `still-running-<shot>-<look>.png`.
final class StillRunningUITests: XCTestCase {
    private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment
    private let main = "server/b2e4d6f8-0000-4000-8000-000000000001"

    override func setUpWithError() throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone only") }
    }

    override func tearDown() {
        app?.terminate()
        XCUIDevice.shared.appearance = .light
        super.tearDown()
    }

    /// The To-dos list: a to-do Persona works on (Release Weather App 1.3, its steps' Agents at work), then one whose Agent
    /// still runs something, then View; and a Pass on the
    /// main chat's facts card.
    @MainActor func testShots() throws {
        continueAfterFailure = true
        let looks = env["PERSONA_LOOKS"] ?? "light,dark"
        for look in looks.split(separator: ",").map(String.init) {
            if let hub = env["PERSONA_STILL_RUNNING_TODOS_HUB"] {
                reset(hub)
                launchTodos(hub, look)
                let working = tick("t02")
                XCTAssertTrue(working.waitForExistence(timeout: 30), "\(look): no T02:\n\(app.debugDescription)")
                sleep(2)
                working.tap()
                sleep(1)
                shot("working-\(look)") // before: "Mark it done and stop?"; now: ticked, Done · Undo
                let cancel = app.buttons["取消"].firstMatch
                if cancel.exists && cancel.isHittable { cancel.tap() }
                let undo = app.buttons["toast-action"]
                if undo.exists && undo.isHittable { undo.tap() }
                sleep(1)
                let agent = tick("t04")
                bringUp(agent)
                agent.tap()
                _ = notice("Login fix").waitForExistence(timeout: 20)
                sleep(2) // the tick's own Done · Undo gives way to it
                shot("agent-\(look)") // now: what Login fix still runs, View and Undo
                let view = app.buttons["toast-secondary"]
                if view.exists && view.isHittable {
                    view.tap()
                    _ = app.staticTexts["后台任务"].waitForExistence(timeout: 15)
                    sleep(2)
                    shot("view-\(look)")
                }
            }
            if let hub = env["PERSONA_STILL_RUNNING_HUB"] {
                reset(hub)
                launchMain(hub, look)
                let pass = passButton()
                if pass.exists {
                    pass.tap()
                    _ = notice("整理发布说明").waitForExistence(timeout: 20)
                    sleep(2)
                    shot("pass-\(look)")
                }
            }
        }
    }

    /// Ticking a to-do Persona works on closes it with no question first; ticking one whose Agent still runs something
    /// says what, and View opens that Agent's background tasks.
    @MainActor func testATickClosesAtOnceAndSaysWhatStillRuns() throws {
        let hub = try UITestHub.url("PERSONA_STILL_RUNNING_TODOS_HUB", flags: "MOCK_TODO_VIEW=1 MOCK_STILL_RUNNING=1")
        continueAfterFailure = false
        reset(hub)
        defer { reset(hub) }
        launchTodos(hub, "light")
        let working = tick("t02")
        XCTAssertTrue(working.waitForExistence(timeout: 30), "no T02:\n\(app.debugDescription)")
        working.tap()
        XCTAssertTrue(app.buttons["toast-action"].waitForExistence(timeout: 3), "Done · Undo:\n\(app.debugDescription)")
        XCTAssertFalse(app.buttons["todos.stop.confirm"].exists, "asked first")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS '标为完成并停下'")).firstMatch.exists, "asked first")
        app.buttons["toast-action"].tap()

        let agent = tick("t04")
        bringUp(agent)
        agent.tap()
        let said = notice("Login fix")
        XCTAssertTrue(said.waitForExistence(timeout: 20), "nothing said of what still runs:\n\(app.debugDescription)")
        sleep(2) // the tick's own Done · Undo gives way to it
        XCTAssertTrue(said.label.contains("Fix login crash for SSO users") && said.label.contains("监听"), said.label)
        XCTAssertTrue(app.buttons["toast-action"].exists, "no Undo")
        let view = app.buttons["toast-secondary"]
        XCTAssertTrue(view.exists, "no View")
        XCTAssertEqual(view.label, "查看")
        view.tap()
        let section = app.staticTexts["后台任务"]
        XCTAssertTrue(section.waitForExistence(timeout: 15), "View did not open its background tasks:\n\(app.debugDescription)")
        sleep(2)
        XCTAssertTrue(section.isHittable && app.windows.firstMatch.frame.contains(section.frame),
                      "the overview is not on its background tasks: \(section.frame)")
    }

    /// Passing a finished task whose Agent still runs something says so, as passed; Undo opens it again.
    @MainActor func testAPassSaysWhatStillRunsAndUndoReopens() throws {
        let hub = try UITestHub.url("PERSONA_STILL_RUNNING_HUB",
                                    flags: "MOCK_TASKS=1 MOCK_MANAGERS=0 MOCK_TASKS_NO_ASKS=1 MOCK_STILL_RUNNING=1")
        continueAfterFailure = false
        reset(hub)
        defer { reset(hub) }
        launchMain(hub, "light")
        let pass = passButton()
        XCTAssertTrue(pass.exists, "no Pass on the release notes:\n\(app.debugDescription)")
        pass.tap()
        let said = notice("整理发布说明")
        XCTAssertTrue(said.waitForExistence(timeout: 20), "nothing said of what still runs:\n\(app.debugDescription)")
        XCTAssertTrue(said.label.hasPrefix("已通过") && said.label.contains("它的 Agent"), said.label)
        let undo = app.buttons["toast-action"]
        XCTAssertTrue(undo.exists, "no Undo")
        undo.tap()
        XCTAssertTrue(app.staticTexts["任务已重新打开"].waitForExistence(timeout: 10), "Undo did not reopen it:\n\(app.debugDescription)")
    }

    // MARK: -

    @MainActor private func element(_ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }

    /// Row `id`'s tick: by its identifier, else the row's first button. After a relaunch iOS 27 sometimes lists the tick
    /// under its glyph's name ("circle") without the identifier or label the app gives it, on main's build too.
    @MainActor private func tick(_ id: String) -> XCUIElement {
        let tick = element("todos.tick." + id), row = element("todos.row." + id)
        _ = row.waitForExistence(timeout: 10)
        return tick.exists ? tick : row.buttons.firstMatch
    }

    /// The toast's words, found by a part of them.
    @MainActor private func notice(_ words: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@ AND label CONTAINS %@", words, "还在")).firstMatch
    }

    private func reset(_ hub: String) {
        guard let url = URL(string: hub + "/mock/reset") else { return }
        let done = expectation(description: "reset")
        URLSession.shared.dataTask(with: url) { _, _, _ in done.fulfill() }.resume()
        wait(for: [done], timeout: 20)
    }

    @MainActor private func launch(_ hub: String, _ look: String, _ extra: [String]) {
        app?.terminate()
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // `-ui.scheme system`: the app follows the simulator's look and keeps its icon, so no icon notice comes over it.
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-app.tab", "assistant", "-ui.scheme", "system",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"] + extra
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
    }

    /// The V1 To-dos list. The page picks V1 or today's list once, as it is made, by whether the hub's hello has come:
    /// opened at launch it can be made first, so when today's list came up the page is opened again from the drawer,
    /// by way of the Inbox, as `TodosV1ListTests` does.
    @MainActor private func launchTodos(_ hub: String, _ look: String) {
        launch(hub, look, ["-openShellPage", "todos", "-app.navigation", "sidebar", "-showTodosV1", "YES"])
        let v1 = element("todos.v1")
        for place in ["sidebar-inbox", "sidebar-todos"] where !v1.waitForExistence(timeout: 10) {
            // ☰: the drawer's button in this layout (the Separate layout's is `shell-place-sidebar`)
            let drawer = element("sidebar-drawer-button"), row = element(place)
            let menu = drawer.waitForExistence(timeout: 10) ? drawer : element("shell-place-sidebar")
            guard menu.exists else { break }
            for _ in 0..<3 where !row.exists {
                if menu.isHittable { menu.tap() }
                _ = row.waitForExistence(timeout: 5)
            }
            if row.exists { row.tap() }
            sleep(2)
        }
        XCTAssertTrue(v1.waitForExistence(timeout: 20), "no V1 list:\n\(app.debugDescription)")
    }

    @MainActor private func launchMain(_ hub: String, _ look: String) {
        launch(hub, look, ["-openAssistant", main])
    }

    /// The list moved up until `element` sits clear of the bars, in the upper half, where its toast leaves it in sight.
    @MainActor private func bringUp(_ element: XCUIElement) {
        let window = app.windows.firstMatch.frame
        let band = (window.minY + window.height * 0.2)...(window.minY + window.height * 0.6)
        let middle = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.6))
        for _ in 0..<10 where !(element.exists && band.contains(element.frame.midY) && element.isHittable) {
            let up = !element.exists || element.frame.midY > band.upperBound
            middle.press(forDuration: 0.05, thenDragTo: middle.withOffset(CGVector(dx: 0, dy: up ? -140 : 140)), withVelocity: .slow,
                         thenHoldForDuration: 0.3)
            sleep(1)
        }
    }

    /// The facts card's Pass on the release notes, its past rows unfolded and the button brought into sight.
    @MainActor private func passButton() -> XCUIElement {
        let card = element("brief.card")
        _ = card.waitForExistence(timeout: 30)
        let past = app.buttons["brief.past"]
        if past.waitForExistence(timeout: 10), past.value as? String == "已收起" {
            bringUp(past)
            past.tap()
        }
        let pass = app.buttons["brief.accept.todo_task_release"]
        _ = pass.waitForExistence(timeout: 10)
        bringUp(pass)
        return pass
    }

    @MainActor private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = env["PERSONA_SHOTS"] {
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("still-running-\(name).png"))
        }
    }
}
