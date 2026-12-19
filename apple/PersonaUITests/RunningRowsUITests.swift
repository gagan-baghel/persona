import XCTest

/// In Progress rows say their step and open in place onto it (#25668, the card audit's I4 batch 3; the web's #24591,
/// #24769, #25173), against scripts/mock/mock_hub.py with MOCK_TASKS=1 MOCK_TASKS_NO_ASKS=1 MOCK_ROW_STEPS=1
/// (PERSONA_ROW_STEPS_HUB). `testShots` only opens the tray (and, where they exist, the rows), so it also takes the
/// "before" pictures on a build from before #25668; each look in PERSONA_LOOKS (`light,dark` by default) is shot, and
/// PERSONA_SHOTS=<dir> keeps `running-<shot>-<look>.png`.
final class RunningRowsUITests: XCTestCase {
    private var app: XCUIApplication!
    private var hub = ""

    private static let widget = "修小组件横屏崩溃"
    private static let tests = "补齐网络层的单元测试"
    private static let cache = "选缓存方案"
    private static let subtasks = ["请求重试和超时", "错误码映射", "本地假服务器", "录制假响应"]

    override func setUpWithError() throws {
        guard let h = ProcessInfo.processInfo.environment["PERSONA_ROW_STEPS_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_TASKS=1 MOCK_TASKS_NO_ASKS=1 MOCK_ROW_STEPS=1 (PERSONA_ROW_STEPS_HUB)")
        }
        hub = h
        continueAfterFailure = true
    }

    override func tearDown() {
        app?.terminate()
        XCUIDevice.shared.appearance = .light
        super.tearDown()
    }

    @MainActor func testShots() {
        let looks = ProcessInfo.processInfo.environment["PERSONA_LOOKS"] ?? "light,dark"
        for look in looks.split(separator: ",").map(String.init) {
            launch(look)
            let widget = row(Self.widget)
            XCTAssertTrue(widget.waitForExistence(timeout: 60), "\(look): no widget row:\n\(app.debugDescription)")
            sleep(2)
            shot("tray-\(look)")
            for (title, name) in [(Self.widget, "widget"), (Self.tests, "subtasks"), (Self.cache, "checklist")] {
                let r = row(title)
                guard r.exists, r.identifier == "action-tray.row" else { continue } // before #25668 a tap leaves the tray
                reveal(r)
                r.tap()
                sleep(1)
                reveal(app.buttons["action-tray.open-task"].firstMatch)
                shot("\(name)-\(look)")
                r.tap() // folds it again
                sleep(1)
            }
        }
    }

    /// The rows: the count leads each line, the step in the owner's words after it; subtasks fold into their parent's
    /// row, which opens onto them; the checklist and the original open the others; Open Task opens the task; the entry
    /// still counts every task (until the hub says how many groups there are).
    @MainActor func testRowsSayTheirStepAndOpenOntoIt() {
        launch("light")
        let widget = row(Self.widget)
        XCTAssertTrue(widget.waitForExistence(timeout: 60), "no widget row:\n\(app.debugDescription)")
        sleep(2)
        // 7c: no subtasks, the Agent's latest report's step; the hub's summary after it
        XCTAssertTrue(widget.label.contains("第 3/5 步 · 在跑测试"), widget.label)
        XCTAssertFalse(widget.label.contains("swift test"), "the Agent's own words on the folded line: \(widget.label)")
        let tests = row(Self.tests)
        XCTAssertTrue(tests.label.contains("子任务 1/4"), tests.label)
        for sub in Self.subtasks {
            XCTAssertFalse(row(sub).exists, "\(sub) listed besides its parent's row")
        }
        let cache = row(Self.cache)
        XCTAssertTrue(cache.label.contains("第 1/3 步"), cache.label)
        // the entry's count stays every task's: the rows and the three folded subtasks still open (the done one is
        // Finished's)
        let shown = app.trayTasks.count + app.trayAgents.count
        let entry = app.buttons["action-bar.running"]
        XCTAssertTrue(entry.label.contains("\(shown + 3)"), "\(entry.label): not \(shown) rows and 3 folded")

        reveal(tests)
        tests.tap()
        let steps = app.buttons.matching(identifier: "action-tray.step")
        XCTAssertTrue(steps.firstMatch.waitForExistence(timeout: 5), "the subtasks row did not open:\n\(app.debugDescription)")
        XCTAssertEqual(steps.count, 4)
        XCTAssertTrue(steps.element(boundBy: 0).label.contains("请求重试和超时"), "the done one first: \(steps.element(boundBy: 0).label)")
        tests.tap()

        reveal(cache)
        cache.tap()
        let items = app.descendants(matching: .any).matching(identifier: "action-tray.plan-step")
        XCTAssertTrue(items.firstMatch.waitForExistence(timeout: 5), "the checklist row did not open:\n\(app.debugDescription)")
        XCTAssertEqual(items.count, 3)
        XCTAssertFalse(app.descendants(matching: .any)["action-tray.original"].exists, "its item in progress already says it")
        cache.tap()

        reveal(widget)
        widget.tap()
        let original = app.descendants(matching: .any)["action-tray.original"]
        XCTAssertTrue(original.waitForExistence(timeout: 5), "the widget row did not open onto its original")
        XCTAssertTrue(original.label.contains("swift test --filter WidgetLandscapeTests"), original.label)
        let open = app.buttons["action-tray.open-task"].firstMatch
        reveal(open)
        open.tap()
        XCTAssertTrue(app.otherElements["action-tray.running"].waitForNonExistence(timeout: 5), "the tray stayed for the task")
        XCTAssertTrue(app.buttons["关闭"].waitForExistence(timeout: 10), "Open Task did not open the task:\n\(app.debugDescription)")
    }

    // MARK: -

    @MainActor private func row(_ title: String) -> XCUIElement {
        app.trayTasks.matching(NSPredicate(format: "label CONTAINS %@", title)).firstMatch
    }

    @MainActor private func launch(_ look: String) {
        app?.terminate()
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // `-ui.scheme system`: the app follows the simulator's look and keeps its icon, so no icon notice comes over it.
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-app.tab", "assistant", "-showActionTray", "running",
                               "-ui.scheme", "system", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
    }

    /// Up the tray's list until the element is on screen (rows past the tray's cap scroll inside it).
    @MainActor private func reveal(_ element: XCUIElement) {
        let list = app.descendants(matching: .any)["action-tray.running"].firstMatch
        for _ in 0..<6 where !(element.exists && element.isHittable) && list.exists {
            let from = list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.8))
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -list.frame.height * 0.4)),
                       withVelocity: .slow, thenHoldForDuration: 0.3)
        }
    }

    @MainActor private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("running-\(name).png"))
        }
    }
}
