import XCTest

/// What the user is in the middle of survives the hub's live updates (2026-10-31, the user: the Agents ⋯ menu jumped
/// while choosing a machine, a screenshot being looked at in a chat's work closed itself). The mock hub pushes a busy
/// hub's updates on demand (GET /mock/churn: sessions with new lines and a moving order, the machine list, a new step
/// in each open conversation); the app counts view bodies and main-thread time per push (`-perfCounts YES`).
/// One manager keeps the MacBook on the default assistant's Agents list (#13574, #22027).
///   PORT=18797 MOCK_AGENTS=1 MOCK_CHURN=1 MOCK_MANAGERS=1 python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_CHURN_HUB=http://127.0.0.1:18797 xcodebuild test … -only-testing:PersonaUITests/LiveUpdateTests
final class LiveUpdateTests: XCTestCase {
    private var hub = ""
    private var app: XCUIApplication!
    private static let widget = "macbook/a1f3c2d4-0000-4000-8000-000000000001"
    private static let rounds = 12

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let h = ProcessInfo.processInfo.environment["PERSONA_CHURN_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_AGENTS=1 MOCK_CHURN=1 MOCK_MANAGERS=1 (PERSONA_CHURN_HUB)")
        }
        hub = h
        _ = mock("reset")
    }

    override func tearDown() {
        if let app, (testRun?.totalFailureCount ?? 0) > 0 {
            let a = XCTAttachment(screenshot: app.screenshot())
            a.name = "failure"
            a.lifetime = .keepAlways
            add(a)
        }
        super.tearDown()
    }

    /// `chat`: opened as the chat left open last time. A cold start restores it only when the tab saved with it is
    /// Agents (`app.tab`), so that is given too: otherwise the tab the last run ended on (another test's) decided it.
    /// `tab`: the tab opened at launch (the Sidebar layout's start is the conversation, `assistant`).
    private func launch(chat: String = "", tab: String = "dev", _ extra: [String] = []) {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "chats", "-dev.openChat", chat, "-tab", tab, "-openAgentsFresh", "YES", "-openChatsFresh", "YES", "-perfCounts", "YES"]
            + extra
        app.launchPinned()
    }

    @discardableResult
    private func mock(_ what: String) -> [String: Any] {
        let done = expectation(description: what)
        var out: [String: Any] = [:]
        URLSession.shared.dataTask(with: URL(string: hub + "/mock/" + what)!) { data, _, _ in
            out = (data.flatMap { try? JSONSerialization.jsonObject(with: $0) } as? [String: Any]) ?? [:]
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 10)
        return out
    }

    /// Pushes `rounds` rounds of updates, 400 ms apart, and waits for the last. `steps`: new steps per round in each
    /// open conversation.
    /// `real`: also what else a real hub's pushes change (an agent finishing and starting again, rows growing and shrinking).
    private func churn(steps: Int = 1, final: Bool = false, waiting: Bool = false, real: Bool = false) {
        mock("churn?n=\(Self.rounds)&ms=400&steps=\(steps)&final=\(final ? 1 : 0)&inbox=1&waiting=\(waiting ? 1 : 0)&real=\(real ? 1 : 0)")
        let deadline = Date.now.addingTimeInterval(30)
        while (mock("churned")["rounds"] as? Int ?? 0) < Self.rounds + (final ? 1 : 0), Date.now < deadline { usleep(300_000) }
        sleep(1) // the last round applied
    }

    private struct Counts {
        var bodies: [String: Int]
        var events: Int
        var passes: Int
        var ms: Double
        var max: Double
    }

    private func counts() -> Counts {
        let probe = app.staticTexts["perf.counts"]
        XCTAssertTrue(probe.waitForExistence(timeout: 5), "perf.counts (launched with -perfCounts YES)")
        let d = (try? JSONSerialization.jsonObject(with: Data(probe.label.utf8))) as? [String: Any] ?? [:]
        return Counts(bodies: d["bodies"] as? [String: Int] ?? [:], events: d["events"] as? Int ?? 0,
                      passes: d["passes"] as? Int ?? 0, ms: d["ms"] as? Double ?? 0, max: d["max"] as? Double ?? 0)
    }

    /// Bodies and main-thread time the churn cost, per round of pushes; attached to the test and printed.
    private func report(_ name: String, from a: Counts, to b: Counts) {
        let n = Double(Self.rounds)
        var lines = [String(format: "%@: per round (%d pushes in %d main-thread passes overall) %.1f ms on the main thread, slowest pass %.1f ms",
                            name, b.events - a.events, b.passes - a.passes, (b.ms - a.ms) / n, b.max)]
        for (k, v) in b.bodies.sorted(by: { $0.key < $1.key }) where v - (a.bodies[k] ?? 0) > 0 {
            lines.append(String(format: "  %@ %.1f", k, Double(v - (a.bodies[k] ?? 0)) / n))
        }
        let text = lines.joined(separator: "\n")
        print("PERF " + text.replacingOccurrences(of: "\n", with: "\nPERF "))
        let att = XCTAttachment(string: text)
        att.name = "perf " + name
        att.lifetime = .keepAlways
        add(att)
    }

    // The ⋯ menu over the Agents list stays open where it was while updates come in: it was rebuilt on every push
    // (the machine list, the sections it folds) and jumped, or scrolled itself, under the finger choosing a machine.
    @MainActor func testListMenuHoldsStillThroughUpdates() {
        launch()
        // Both retained pages carry the switch: use the one that can be tapped.
        XCTAssertTrue(app.buttons["shell-agents"].firstMatch.waitForExistence(timeout: 15), "the list's options")
        let shells = app.buttons.matching(identifier: "shell-agents").allElementsBoundByIndex
        let menuButton = shells.first(where: { $0.isHittable }) ?? app.buttons["shell-agents"].firstMatch
        sleep(2)
        menuButton.tap()
        // The first item is visible before the machine choices enter the accessibility tree (#22027).
        XCTAssertTrue(app.buttons[Self.menuItems[0]].waitForExistence(timeout: 5), "the menu opened")
        let machines = app.buttons["全部机器"]
        let last = app.buttons["训练机"]
        scrollMenu(toShow: machines, and: last)
        let lastY = last.frame.minY
        let machinesY = machines.frame.minY
        let before = counts()
        churn(waiting: true)
        // Where the menu is, before the counts: reading the probe while the menu is open moves the menu itself.
        let open = last.exists
        let (lastAfter, machinesAfter) = (last.frame.minY, machines.frame.minY)
        let after = counts()
        report("Agents list, ⋯ menu open", from: before, to: after)
        XCTAssertTrue(open, "the menu is still open")
        XCTAssertEqual(lastAfter, lastY, accuracy: 1, "the menu did not scroll or jump")
        XCTAssertEqual(machinesAfter, machinesY, accuracy: 1, "the menu did not scroll or jump")
        XCTAssertLessThanOrEqual((after.bodies["ListMenu.content"] ?? 0) - (before.bodies["ListMenu.content"] ?? 0), 1,
                                 "the open menu's content is not rebuilt for each push")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.95)).tap() // close it
    }

    // The same menu at the end of the Sidebar layout's Agents heading (#10738): there it is in the sidebar's list, whose
    // view graph updates with every push (states, times, the waiting count). SwiftUI handed the menu's items to UIKit
    // again on those updates (`updateVisibleMenuWithBlock:`), and UIKit replaced the open menu and scrolled it back to
    // its top: scrolled down to the machines, it jumped. The iPad's and the open Duo's column, or the phone's drawer.
    @MainActor func testSidebarAgentsMenuHoldsStillThroughUpdates() {
        launch(tab: "assistant", ["-app.navigation", "sidebar", "-sidebar.fold.places", "YES", "-sidebar.fold.chats", "YES"])
        let menuButton = app.descendants(matching: .any)["sidebar-agents-menu"].firstMatch
        let face = app.descendants(matching: .any)["assistant-sidebar-button"].firstMatch
        let shown = NSPredicate { _, _ in (menuButton.exists && menuButton.isHittable) || face.exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: shown, object: NSNull())], timeout: 25), .completed,
                       "no sidebar and no face:\n\(app.debugDescription)")
        if !(menuButton.exists && menuButton.isHittable) {
            face.tap() // a phone's drawer
            XCTAssertTrue(menuButton.waitForExistence(timeout: 10), "the drawer did not open:\n\(app.debugDescription)")
        }
        sleep(2)
        menuButton.tap()
        let machines = app.buttons["全部机器"]
        // Its first item: a short screen (the Duo on its side) leaves the rows below the fold out of the tree.
        let opened = app.buttons[Self.menuItems[0]].waitForExistence(timeout: 5)
        keep("menu-opened")
        XCTAssertTrue(opened, "the menu opened:\n\(app.debugDescription)")
        let last = app.buttons["训练机"]
        scrollMenu(toShow: machines, and: last)
        let lastY = last.frame.minY
        let machinesY = machines.frame.minY
        keep("menu-scrolled")
        let before = counts()
        churn(waiting: true, real: true)
        // Where the menu is, before the counts: reading the probe while the menu is open moves the menu itself. A menu
        // put back to its top may no longer list the machines at all (a phone's).
        let (lastShown, machinesShown) = (last.exists, machines.exists)
        let lastAfter = lastShown ? last.frame.minY : .infinity
        let machinesAfter = machinesShown ? machines.frame.minY : .infinity
        let onScreen = lastShown && last.isHittable && machines.isHittable
        keep("menu-after-updates")
        let after = counts()
        report("Sidebar Agents heading, ⋯ menu open", from: before, to: after)
        XCTAssertTrue(app.buttons[Self.menuItems[0]].exists || lastShown, "the menu is still open")
        XCTAssertTrue(lastShown && machinesShown, "the menu still lists the machines it was scrolled to")
        XCTAssertTrue(onScreen, "the machines it was scrolled to are still on screen")
        XCTAssertEqual(lastAfter, lastY, accuracy: 1, "the menu did not scroll or jump")
        XCTAssertEqual(machinesAfter, machinesY, accuracy: 1, "the menu did not scroll or jump")
        XCTAssertLessThanOrEqual((after.bodies["ListMenu.content"] ?? 0) - (before.bodies["ListMenu.content"] ?? 0), 1,
                                 "the open menu's content is not rebuilt for each push")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.95)).tap() // close it
    }

    /// A screenshot kept with the test's results, for the PR's before and after. PERSONA_SHOTS=<dir> also writes it there
    /// (PERSONA_SHOTS_DEVICE names the device, PERSONA_SHOTS_APPEARANCE the look; PERSONA_SHOTS_EXTERNAL=1 asks a watcher
    /// for a `simctl` screenshot instead, which the iPhone Duo needs, as SidebarHeadingGapsUITests does).
    @MainActor private func keep(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let device = env["PERSONA_SHOTS_DEVICE"] ?? (UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "iphone")
        let file = "agents-menu-\(device)-\(env["PERSONA_SHOTS_APPEARANCE"] ?? "light")-\(name).png"
        let folder = URL(fileURLWithPath: dir)
        guard env["PERSONA_SHOTS_EXTERNAL"] != nil else {
            try? XCUIScreen.main.screenshot().pngRepresentation.write(to: folder.appendingPathComponent(file))
            return
        }
        try? file.write(to: folder.appendingPathComponent("want"), atomically: true, encoding: .utf8)
        let target = folder.appendingPathComponent(file)
        let deadline = Date.now.addingTimeInterval(15)
        while Date.now < deadline, !FileManager.default.fileExists(atPath: target.path) { Thread.sleep(forTimeInterval: 0.2) }
    }

    /// The menu's items above the machines, in the app's test language: what a drag may start and end on.
    private static let menuItems = ["按仓库", "按项目", "按待办", "按状态", "按机器", "按 App", "最近使用", "按常驻", "优先级",
                                    "最近更新", "头像", "紧凑两行", "卡片", "细列表", "全部折叠", "全部展开"]

    /// Scrolls an open long menu until `target` is on screen. A swipe on the menu's own list where it can be found: a
    /// held drag that starts on an item is the menu's slide to choose on a phone, and letting go chose the item under
    /// the finger. Otherwise a drag inside its visible rows (the native menu exposes its offscreen rows too, an empty
    /// row frame takes no drag, and a drag that starts outside the menu closes it).
    @MainActor private func scrollMenu(to target: XCUIElement) {
        let list = app.collectionViews.containing(.button, identifier: Self.menuItems[0]).firstMatch
        for _ in 0..<3 where !target.isHittable && list.exists && list.isHittable {
            list.swipeUp(velocity: .slow)
            usleep(800_000)
        }
        for _ in 0..<4 where !target.isHittable {
            let rows = Self.menuItems.map { app.buttons[$0].firstMatch }.filter { $0.exists && $0.isHittable }
            guard let top = rows.min(by: { $0.frame.minY < $1.frame.minY }),
                  let bottom = rows.max(by: { $0.frame.maxY < $1.frame.maxY }) else { break }
            let origin = app.windows.firstMatch.coordinate(withNormalizedOffset: .zero)
            let start = origin.withOffset(CGVector(dx: bottom.frame.midX, dy: bottom.frame.midY))
            let end = origin.withOffset(CGVector(dx: bottom.frame.midX, dy: top.frame.midY))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: 600, thenHoldForDuration: 0)
            usleep(500_000)
        }
        XCTAssertTrue(target.isHittable, "\(target.label) must really be on screen:\n\(app.debugDescription)")
    }

    @MainActor private func scrollMenu(toShow first: XCUIElement, and last: XCUIElement) {
        scrollMenu(to: last)
        sleep(1)
        // The churn fixture's machines near the end give the short drag two visible menu rows to land on.
        let machineRows = app.buttons.matching(NSPredicate(format: "label IN %@", ["构建机", "测试机", "Mac mini", "Mac mini 2"]))
        for _ in 0..<4 {
            let firstVisible = first.isHittable
            if firstVisible && last.isHittable { break }
            let frames = machineRows.allElementsBoundByIndex.filter(\.isHittable).map(\.frame)
                .filter { !$0.isEmpty }.sorted { $0.midY < $1.midY }
            guard frames.count >= 2 else { break }
            let middle = frames.count / 2
            let upper = frames[middle - 1], lower = frames[middle]
            let (from, to) = firstVisible ? (lower, upper) : (upper, lower)
            let origin = app.windows.firstMatch.coordinate(withNormalizedOffset: .zero)
            let start = origin.withOffset(CGVector(dx: from.midX, dy: from.midY))
            let end = origin.withOffset(CGVector(dx: to.midX, dy: to.midY))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .slow, thenHoldForDuration: 0)
            usleep(500_000)
        }
        XCTAssertTrue(first.isHittable && last.isHittable, "both machine choices must really be on screen:\n\(app.debugDescription)")
    }

    // A row's long-press menu stays open through updates of that very agent (it is working: a new line every push).
    @MainActor func testRowMenuHoldsStillThroughUpdates() {
        launch(["-dev.machineFilter", "macbook"])
        let row = app.buttons.matching(NSPredicate(format: "identifier == 'agents.row' AND label CONTAINS %@", "给天气 App 加主屏幕小组件")).firstMatch
        XCTAssertTrue(app.buttons["agents.filter.all"].waitForExistence(timeout: 15))
        sleep(2)
        // Below the cards that need you, out of sight and not built yet (#836).
        app.bringAboveTabBar(row)
        row.press(forDuration: 1.2)
        // "Rename…" By Project, "Rename Agent…" By Repository (the default list: its menu renames the worktree too).
        let rename = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '重命名'")).firstMatch
        XCTAssertTrue(rename.waitForExistence(timeout: 5), "the long-press menu opened")
        let y = rename.frame.minY
        let before = counts()
        churn()
        XCTAssertTrue(rename.exists, "the long-press menu is still open")
        XCTAssertEqual(rename.frame.minY, y, accuracy: 1, "the long-press menu did not move")
        let after = counts()
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        report("Agents list, long-press menu open", from: before, to: after)
        XCTAssertEqual(after.bodies["RowMenu.content"] ?? 0, before.bodies["RowMenu.content"] ?? 0,
                       "the open long-press menu's content was not rebuilt by the pushes")
    }

    // Scrolled into the middle of the list, what is on screen stays where it is while agents above it change order.
    @MainActor func testScrolledListHoldsStillThroughUpdates() {
        launch()
        XCTAssertTrue(app.buttons["agents.filter.all"].waitForExistence(timeout: 15))
        sleep(2)
        let list = app.collectionViews.firstMatch
        let rows = app.buttons.matching(identifier: "agents.row")
        let screen = app.frame
        let mid = screen.midY
        var row: XCUIElement?
        // The Needs You cards can fill the screen after the first swipe (#22027).
        for _ in 0..<6 {
            list.swipeUp(velocity: .slow)
            sleep(2)
            row = rows.allElementsBoundByIndex
                .filter { $0.isHittable && abs($0.frame.midY - mid) <= screen.height / 4 }
                .min { abs($0.frame.midY - mid) < abs($1.frame.midY - mid) }
            if row != nil { break }
        }
        guard let row else { return XCTFail("no row on screen") }
        // Found again by its title: the label also has its time (「3 分钟前」), which may turn over meanwhile.
        let parts = row.label.components(separatedBy: "、")
        let title = parts.count > 1 ? "、" + parts[1] + "、" : row.label
        let y = row.frame.minY
        let before = counts()
        churn()
        let same = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", title)).firstMatch
        XCTAssertTrue(same.exists, "the row is still there")
        print("TRUTH reader row moved \(String(format: "%.1f", abs(same.frame.minY - y))) pt through the pushes")
        XCTAssertEqual(same.frame.minY, y, accuracy: 2, "the row under the reader stayed put")
        report("Agents list, scrolled to the middle", from: before, to: counts())
    }

    // A screenshot in a working agent's steps, open full screen, stays open while the agent goes on (new steps every
    // push, a word between them) and finishes: it was presented by its row, which the list rebuilds as the turn goes.
    func testImageViewerStaysOpenThroughUpdates() {
        launch(chat: Self.widget)
        let head = app.buttons["work-head"].firstMatch
        XCTAssertTrue(head.waitForExistence(timeout: 15))
        if head.label == "展开过程" { head.tap() }
        // The screenshot is the result of a tool call: open that step.
        let step = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "截一张小组件的图")).firstMatch
        if UITestStyle.isBeautiful, !step.waitForExistence(timeout: 3) {
            // The BeautifulUI style folds calls into runs of chips: open them until the screenshot's shows.
            let runs = app.buttons.matching(identifier: "tool-run")
            for i in 0..<runs.count where !step.exists {
                runs.element(boundBy: i).tap()
                _ = step.waitForExistence(timeout: 2)
            }
        }
        XCTAssertTrue(step.waitForExistence(timeout: 5), "the screenshot's step")
        step.tap()
        let image = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "图片，点按查看大图")).firstMatch
        XCTAssertTrue(image.waitForExistence(timeout: 5), "the screenshot in the work")
        image.tap()
        let save = app.buttons["保存"]
        XCTAssertTrue(save.waitForExistence(timeout: 5), "the viewer opened")
        let before = counts()
        // Many steps a round (a busy turn moves the list far past the screenshot's row), then the turn ends: its
        // last reply comes and the work line is laid out again.
        churn(steps: 6, final: true)
        XCTAssertTrue(save.exists, "the viewer is still open")
        app.buttons["关闭"].tap()
        sleep(1)
        report("Chat, image viewer open", from: before, to: counts())
    }

    // The open work card of a working agent stays open while steps and words come in.
    func testOpenWorkStaysOpenThroughUpdates() {
        launch(chat: Self.widget)
        let head = app.buttons["work-head"].firstMatch
        XCTAssertTrue(head.waitForExistence(timeout: 15))
        if head.label == "展开过程" { head.tap() }
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label == %@", "收起过程")).firstMatch.waitForExistence(timeout: 5))
        let before = counts()
        churn()
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label == %@", "收起过程")).firstMatch.exists, "the work card is still open")
        report("Chat, work card open", from: before, to: counts())
    }

    // The composer's model menu of a working agent (its models under the thinking effort, ultracode and the permission
    // mode), scrolled up from the models toward the effort, stays where it was while the agent's pushes come in. The
    // composer runs again on each of them, and SwiftUI handed the open menu to UIKit again each time, which put it back
    // at its first item, next to the button: on the way up to the effort it jumped back to the bottom (#29052).
    @MainActor func testComposerModelMenuHoldsStillThroughUpdates() {
        launch(chat: Self.widget)
        let field = app.descendants(matching: .any)["shell-composer-field"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 15), "the composer:\n\(app.debugDescription)")
        sleep(2) // the launcher's model list is read once the chat shows (RunningModelLists)
        field.tap() // the model button is on the open composer's second row
        let modes = app.buttons["shell-composer-modes"]
        XCTAssertTrue(modes.waitForExistence(timeout: 10), "the composer's model button")
        keep("composer-button-closed")
        // Read before the menu opens: reading the probe while it is open moves the menu itself.
        let before = counts()
        modes.tap()
        let other = NSPredicate(format: "label BEGINSWITH %@", "其他模型") // i18n-ignore: the test runs in zh-Hans
        XCTAssertTrue(app.buttons.matching(other).firstMatch.waitForExistence(timeout: 5), "the model menu opened:\n\(app.debugDescription)")
        sleep(1)
        keep("composer-menu-opened")
        let list = app.collectionViews.containing(other).firstMatch
        XCTAssertTrue(list.exists, "the menu's list:\n\(app.debugDescription)")
        // The rows above the models, from the effort's levels down to the last models (i18n-ignore: zh-Hans).
        let rows = ["很高", "最高", "高", "中", "低", "自动", "qwen-4-coder", "deepseek-v4", "glm-5.3", "Haiku 5.5", "Sonnet 5.5"]
            .map { list.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", $0)).firstMatch }
        func shown() -> XCUIElement? {
            rows.first { $0.exists && $0.isHittable && !$0.frame.isEmpty && list.frame.contains(CGPoint(x: $0.frame.midX, y: $0.frame.midY)) }
        }
        let opened = shown().map { ($0.label, $0.frame.minY) }
        // Up toward the effort: a swipe on the menu's own list (a held drag that starts on an item picks it).
        list.swipeDown(velocity: .slow)
        sleep(1)
        guard let row = shown() else { return XCTFail("no row above the models on screen after scrolling up:\n\(app.debugDescription)") }
        let label = row.label, y = row.frame.minY
        if let opened, opened.0 == label {
            XCTAssertGreaterThan(abs(opened.1 - y), 20, "the menu scrolled (it must be taller than the screen for this test)")
        }
        keep("composer-menu-scrolled")
        churn(steps: 2)
        // Where the menu is, before anything else is read: a menu put back at its first item shows the models again.
        let same = list.buttons.matching(NSPredicate(format: "label == %@", label)).firstMatch
        let still = same.exists && same.isHittable
        let after = still ? same.frame.minY : .infinity
        keep("composer-menu-after-updates")
        print("TRUTH composer model menu: \(label) at \(y) before the pushes, \(still ? String(format: "%.1f", after) : "gone") after")
        XCTAssertTrue(list.exists, "the menu is still open")
        XCTAssertTrue(still, "「\(label)」, scrolled to, is still on screen:\n\(app.debugDescription)")
        XCTAssertEqual(after, y, accuracy: 1, "the menu did not scroll or jump back to its first item")
        // The pushes reached the composer meanwhile, so a menu that held still was not one left alone by a mock that
        // stopped pushing this conversation: the chat's footer, which holds the composer and hands it its environment,
        // ran on them (the composer itself need not: what reached the menu was that environment).
        let pushed = counts()
        let footerRuns = (pushed.bodies["ChatFooter.body"] ?? 0) - (before.bodies["ChatFooter.body"] ?? 0)
        print("TRUTH composer model menu: \(pushed.events - before.events) pushes, the chat's footer ran \(footerRuns) times")
        XCTAssertGreaterThanOrEqual(pushed.events - before.events, Self.rounds, "the app took the churn's pushes")
        XCTAssertGreaterThanOrEqual(footerRuns, Self.rounds, "the pushes reached the chat's footer around the composer")
        // Closed by a tap on the chat beside it (the menu is on the leading side), the keyboard and the open composer stay.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.88, dy: 0.45)).tap()
        XCTAssertTrue(list.waitForNonExistence(timeout: 5), "the menu closed")
        // The button the menu hangs from, drawn apart from the composer, is still there with its words.
        XCTAssertTrue(modes.waitForExistence(timeout: 5) && modes.isHittable, "the model button after the menu closed")
        XCTAssertFalse(modes.value.map { "\($0)" }?.isEmpty ?? true, "the model button says the model and effort")
        keep("composer-button")
    }

    // Typing into the search field: the text and the keyboard stay while the list behind it changes. The field
    // starts folded away; a pull shows it.
    @MainActor func testSearchKeepsWhatIsTypedThroughUpdates() {
        launch()
        let field = app.revealAgentsSearch()
        field.tap()
        field.typeText("platform")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        let before = counts()
        churn()
        XCTAssertEqual(field.value as? String, "platform", "what was typed is still there")
        XCTAssertTrue(app.keyboards.firstMatch.exists, "the keyboard is still up")
        report("Agents list, searching", from: before, to: counts())
    }

    // A row's long-press menu (#1244: the rows do not swipe) stays open while its agent keeps working: the menu is built again
    // only when what it offers changes (`AgentRowMenu`'s ==), not on every push. In the list itself: one machine's
    // agents (the widget's), so the row is near the top.
    @MainActor func testARowMenuStaysOpenThroughUpdates() {
        launch(["-dev.machineFilter", "macbook"])
        XCTAssertTrue(app.buttons["agents.filter.all"].waitForExistence(timeout: 15))
        sleep(2)
        menuStaysOpen()
    }

    // The same for a search result's long-press menu (a search result is a button, not a link).
    @MainActor func testASearchResultsMenuStaysOpenThroughUpdates() {
        launch()
        XCTAssertTrue(app.buttons["agents.filter.all"].waitForExistence(timeout: 15))
        sleep(2)
        let field = app.revealAgentsSearch()
        field.tap()
        field.typeText("天气")
        menuStaysOpen()
    }

    @MainActor private func menuStaysOpen() {
        // Its long-press menu (the row's ⋯ went, #2530).
        let row = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier IN {'agents.row', 'agents.compactRow'} AND label CONTAINS %@", "给天气 App 加主屏幕小组件")).firstMatch
        // The row starts below the cards that need you (#836), or under the tab bar on a smaller iPhone (#488).
        app.bringAboveTabBar(row)
        row.press(forDuration: 1.2)
        let close = app.buttons["关闭 Agent"]
        XCTAssertTrue(close.waitForExistence(timeout: 5), "the row's menu")
        churn()
        XCTAssertTrue(close.exists, "the menu is still open")
    }

    // The badge counts Agents that need you (#22027). A question for a working Agent adds one within 2 s, and its
    // answer takes it off again (docs/apple/ios-state.md「Step 3」).
    @MainActor func testTheAgentsBadgeIsTheHubs() throws {
        launch()
        let needsYou = try XCTUnwrap(mock("truth")["needs_you"] as? [String], "the hub's Agents that need you")
        let before = needsYou.count
        eventually("the badge shows the hub's Agents that need you", within: 5) { self.badgeDiffers(before) }
        mock("bump?what=ask")
        if let took = eventually("a question adds one", within: 2, { self.badgeDiffers(before + 1) }) {
            print(String(format: "TRUTH badge: a question counted %.2f s after the push", took))
        }
        mock("bump?what=resolve")
        if let took = eventually("its answer takes it off", within: 2, { self.badgeDiffers(before) }) {
            print(String(format: "TRUTH badge: an answer counted %.2f s after the push", took))
        }
    }

    // A card read off the terminal of the agent whose conversation is open is up within a second of the hub's push,
    // while the hub is busy; answered on the computer, it is gone within a second too (#751: cards are never held).
    @MainActor func testAScreenCardInTheOpenConversation() {
        launch(chat: Self.widget)
        XCTAssertTrue(app.buttons["work-head"].firstMatch.waitForExistence(timeout: 15))
        sleep(1)
        mock("churn?n=\(Self.rounds)&ms=400&steps=1&inbox=1") // a busy hub meanwhile
        let session = String(Self.widget.split(separator: "/")[1])
        for round in 1...3 {
            guard let question = mock("bump?what=screen&session=" + session)["question"] as? String else {
                return XCTFail("the mock made no card")
            }
            let card = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", question)).firstMatch
            if let took = eventually("round \(round): the card is up", within: 1, poll: 0.05, { card.exists ? [] : ["no 「\(question)」"] }) {
                print(String(format: "TRUTH card: up %.2f s after the push", took))
            }
            mock("bump?what=resolve")
            if let took = eventually("round \(round): the card is gone", within: 1, poll: 0.05, { card.exists ? ["「\(question)」 still there"] : [] }) {
                print(String(format: "TRUTH card: gone %.2f s after the answer on the computer", took))
            }
        }
    }

    /// The Agents badge's number: the shell's (「N 个需要你」, the whole label: a space's header ends the same way) or the Agents tab's value; 0 when there is none.
    private func agentsBadge() -> Int {
        let shell = app.descendants(matching: .any).matching(NSPredicate(format: "label MATCHES %@", "[0-9]+ 个需要你")).firstMatch
        let text = shell.exists ? shell.label : ""
        return Int(text.prefix(while: \.isNumber)) ?? 0
    }

    private func badgeDiffers(_ want: Int) -> [String] {
        let got = agentsBadge()
        return got == want ? [] : ["badge \(got), hub \(want)"]
    }

}
