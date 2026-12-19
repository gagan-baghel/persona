import XCTest

/// Runs against the loopback placement fixture, which records requests and captures the attached simulator.
@MainActor
final class SecondaryLayoutUITests: XCTestCase {
    private let layoutStart = ["-tab", "settings", "-openAppearance", "conversationLayout"]
    private let inboxRegion = "core/inbox.list-toolbar"
    private let history = "core/inbox.history"

    override func setUp() { continueAfterFailure = false }

    func testDeviceChoiceAdoptsConflictsAndRestores() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=unadopted")
        let app = launch(hub, arguments: layoutStart)
        let scope = app.windows.firstMatch.frame.width > 700 ? "ios:regular" : "ios:compact"
        openRegion("inbox", inboxRegion, app)
        let control = row(history, app)
        try ready(control, app)
        try choose("Move to More", control, app)
        try ready(control, app)
        let adopted = try await fixture(hub)
        let patch = try XCTUnwrap(patches(adopted).last)
        let operations = try XCTUnwrap(patch["operations"] as? [[String: Any]])
        XCTAssertEqual(operations.compactMap { $0["op"] as? String }, ["adopt_recommendation", "set_visibility"])
        XCTAssertEqual(operations.last?["target"] as? [String: String], ["region_id": inboxRegion, "scope": scope, "id": history])
        XCTAssertEqual(reads(adopted), 1)

        let conflict = try await fixture(hub, "mode=conflict")
        try choose("Hide", control, app)
        let status = element("interface-layout-status", app)
        let changed = NSPredicate(format: "exists == true AND label CONTAINS[c] %@", "layout changed")
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: changed, object: status)], timeout: 12), .completed)
        let afterConflict = try await fixture(hub)
        XCTAssertEqual(reads(afterConflict), try XCTUnwrap(reads(conflict)) + 1)
        XCTAssertEqual(patches(afterConflict).count, patches(conflict).count + 1)

        try await fixture(hub, "mode=offline")
        try choose("Hide", control, app)
        XCTAssertTrue(control.wait(for: \.isEnabled, toEqual: false, timeout: 10))
        XCTAssertTrue(status.label.contains("temporarily"), status.label)
        try await fixture(hub, "capture=inbox-layout-offline")

        try await fixture(hub, "mode=ready")
        tap(app.buttons["Try Again"].firstMatch, app)
        let restore = element("restore-layout-region", app)
        try ready(restore, app)
        tap(restore, app)
        XCTAssertTrue(restore.wait(for: \.isEnabled, toEqual: false, timeout: 10))
        let restored = try await fixture(hub)
        let clear = try XCTUnwrap(patches(restored).last?["operations"] as? [[String: Any]])
        XCTAssertEqual(clear.map { $0["op"] as? String }, ["clear_override"])
        XCTAssertEqual(clear.last?["target"] as? [String: String], ["region_id": inboxRegion, "scope": scope, "id": history])
    }

    func testAdvertisedOldRouteLeavesSecondaryEditorReadOnly() async throws {
        let hub = try endpoint("PLACEMENT_LEGACY_HUB")
        let app = launch(hub, arguments: layoutStart)
        openRegion("inbox", inboxRegion, app)
        let status = element("interface-layout-status", app)
        XCTAssertTrue(status.waitForExistence(timeout: 12), app.debugDescription)
        let legacy = NSPredicate(format: "label == %@", "Update your Persona server to edit this layout.")
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: legacy, object: status)], timeout: 10), .completed, status.label)
        XCTAssertFalse(row(history, app).isEnabled)
        try await fixture(hub, "capture=layout-legacy-readonly")
    }

    func testInboxHistoryMovesWhileInboxNavigationStaysAvailable() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=accepted")
        let app = launch(hub, arguments: ["-tab", "mail"])
        let scope = app.windows.firstMatch.frame.width > 700 ? "ios:regular" : "ios:compact"
        let more = element("inbox.more", app)
        XCTAssertTrue(more.waitForExistence(timeout: 15), app.debugDescription)
        try await fixture(hub, "place=\(scope),\(inboxRegion),\(history),more")
        tap(more, app)
        let entry = app.buttons["History"].firstMatch
        XCTAssertTrue(entry.waitForExistence(timeout: 10), app.debugDescription)
        entry.tap()
        let inbox = app.buttons["Inbox"].firstMatch
        XCTAssertTrue(inbox.waitForExistence(timeout: 12), app.debugDescription)
        try await fixture(hub, "capture=inbox-history-from-more")
        inbox.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 10))
        try await fixture(hub, "place=\(scope),\(inboxRegion),\(history),hidden")
        tap(more, app)
        XCTAssertFalse(entry.exists)
    }

    func testGroupedSettingsCaptures() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=accepted")
        let pages: [(String, [(String, String)])] = [
            ("inbox", [(inboxRegion, "core/inbox.filters"), ("core/inbox.detail-toolbar", "core/inbox.create-todo")]),
            ("tasks", [("core/tasks.board-toolbar", "core/tasks.board-find"), ("core/tasks.detail-toolbar", "core/tasks.quiet")]),
            ("agents", [("core/agents.directory-actions", "core/agents.directory-search"), ("core/agents.row-menu", "core/agents.row-seen"),
                        ("core/agents.worktree-actions", "core/agents.worktree-open"), ("core/agents.history-actions", "core/agents.history-restore")]),
            ("terminal", [("core/terminal.history-and-pane-actions", "core/terminal.new")]),
            ("files", [("core/files.browser-toolbar", "core/files.hidden-files"), ("core/files.workspace-tabs", "core/files.workspace-browser"),
                       ("core/files.preview-toolbar", "core/files.view-mode")]),
            ("webPreview", [("core/web-and-document-preview.toolbar", "core/web-and-document-preview.copy-link")]),
        ]
        let environment = ProcessInfo.processInfo.environment
        let languages = environment["PLACEMENT_LANGUAGES"]?.split(separator: ",").map(String.init) ?? ["en", "zh-Hans", "ja"]
        let captureLargestText = environment["PLACEMENT_CAPTURE_LARGEST_TEXT"] == "1"
        for language in languages {
            for appearance in ["light", "dark"] {
                let app = launch(hub, language: language, appearance: appearance,
                                 accessibilitySize: captureLargestText || language != "en", arguments: layoutStart)
                let name = "\(language.lowercased())-\(appearance)" + (captureLargestText ? "-ax5" : "")
                XCTAssertTrue(element("conversation-layout-header", app).waitForExistence(timeout: 12), app.debugDescription)
                try await fixture(hub, "capture=layout-index-\(name)")
                for (page, regions) in pages where language == "en" || page == "agents" || page == "files" {
                    tap(element("interface-layout-" + page, app), app)
                    try await fixture(hub, "capture=layout-page-\(page.lowercased())-\(name)")
                    for (region, firstItem) in regions {
                        tap(element("interface-layout-" + region, app), app)
                        try ready(row(firstItem, app), app)
                        let path = region.replacingOccurrences(of: "core/", with: "").replacingOccurrences(of: ".", with: "-")
                        try await fixture(hub, "capture=layout-\(path)-\(name)")
                        back(app)
                    }
                    back(app)
                }
                app.terminate()
            }
        }
    }

    func testTaskBoardCaptures() async throws {
        guard ProcessInfo.processInfo.environment["PLACEMENT_CAPTURE_TASK_BOARD"] == "1" else {
            throw XCTSkip("Requires the optional task workspace fixture.")
        }
        let hub = try endpoint()
        try await fixture(hub, "reset=accepted")
        let tasksLink = try XCTUnwrap(URL(string: "persona://open/todos"))
        for accessibilitySize in [false, true] {
            for appearance in ["light", "dark"] {
                let app = launch(hub, appearance: appearance, accessibilitySize: accessibilitySize, arguments: ["-tab", "assistant"])
                app.open(tasksLink)
                let open = XCUIApplication(bundleIdentifier: "com.apple.springboard").alerts.buttons
                    .matching(NSPredicate(format: "label IN %@", ["Open", "打开", "開く"])).firstMatch
                if open.waitForExistence(timeout: 2) { open.tap() }
                let board = app.buttons["Board"].firstMatch
                XCTAssertTrue(board.waitForExistence(timeout: 15), app.debugDescription)
                let sizeSuffix = accessibilitySize ? "-ax5" : ""
                try await fixture(hub, "capture=native-tasks-\(appearance)\(sizeSuffix)")
                tap(board, app)
                let actions = app.buttons["Task Actions"].firstMatch
                XCTAssertTrue(actions.waitForExistence(timeout: 15), app.debugDescription)
                try await fixture(hub, "capture=native-task-board-\(appearance)\(sizeSuffix)")
                let openTask = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Confirm the release date")).firstMatch
                tap(openTask, app)
                XCTAssertTrue(app.buttons["Task Actions"].firstMatch.waitForExistence(timeout: 12), app.debugDescription)
                XCTAssertTrue(app.staticTexts["Confirm the release date"].firstMatch.exists, app.debugDescription)
                try await fixture(hub, "capture=native-task-detail-\(appearance)\(sizeSuffix)")
                app.terminate()
            }
        }
    }

    func testArchivedAgentRestoreRespectsDeviceLayout() async throws {
        guard ProcessInfo.processInfo.environment["PLACEMENT_ARCHIVED_AGENTS"] == "1" else {
            throw XCTSkip("Requires an archived Agent in the loopback fixture.")
        }
        let hub = try endpoint()
        for accessibilitySize in [false, true] {
            for appearance in ["light", "dark"] {
                try await fixture(hub, "reset=accepted")
                let app = launch(hub, appearance: appearance, accessibilitySize: accessibilitySize,
                                 arguments: ["-tab", "dev", "-dev.openChat", "", "-openAgentsFresh", "YES",
                                             "-app.navigation", "separate", "-ui.style", "glass"])
                openArchivedAgents(app)
                let row = element("archived-agent", app)
                let restore = element("archivedAgents.restore", app)
                XCTAssertTrue(restore.waitForExistence(timeout: 12), app.debugDescription)
                let suffix = "\(appearance)" + (accessibilitySize ? "-ax5" : "")
                try await fixture(hub, "capture=native-archived-agents-\(suffix)")

                let scope = app.windows.firstMatch.frame.width > 700 ? "ios:regular" : "ios:compact"
                try await fixture(hub, "place=\(scope),core/agents.history-actions,core/agents.history-restore,hidden")
                XCTAssertTrue(restore.wait(for: \.exists, toEqual: false, timeout: 10), app.debugDescription)
                XCTAssertTrue(row.exists)
                app.terminate()
            }
        }
    }

    func testTenWarmSettingsVisits() async throws {
        let hub = try endpoint()
        let variant = try XCTUnwrap(ProcessInfo.processInfo.environment["PLACEMENT_BUILD"])
        let rounds = Int(ProcessInfo.processInfo.environment["PLACEMENT_ROUNDS"] ?? "3") ?? 3
        var maximum = 0
        for round in 1...rounds {
            try await fixture(hub, "reset=accepted")
            let app = launch(hub, arguments: ["-tab", "settings"])
            let appearance = element("settings-v2-category-appearance", app)
            if appearance.waitForExistence(timeout: 7) { appearance.tap() }
            else { app.settingsEntry("settings-appearance").tap() }
            let link = element("settings-conversation-layout", app)
            func visit() throws {
                tap(link, app)
                if variant == "head" {
                    openRegion("agents", "core/agents.row-menu", app)
                    try ready(row("core/agents.row-seen", app), app)
                    back(app)
                    back(app)
                } else {
                    tap(element("conversation-layout-header", app), app)
                    try ready(row("core/conversation.terminal", app), app)
                    back(app)
                }
                back(app)
                XCTAssertTrue(link.waitForExistence(timeout: 8), app.debugDescription)
            }
            try visit()
            try await Task.sleep(for: .seconds(2))
            try await fixture(hub, "sample=start")
            if round == 1 { try await fixture(hub, "leakcheck=\(variant)-start-\(round)") }
            for index in 1...10 {
                try visit()
                try await Task.sleep(for: .milliseconds(400))
                try await fixture(hub, "sample=\(index)")
            }
            try await Task.sleep(for: .seconds(2))
            let result = try await fixture(hub, "sample=end")
            if round == 1 { try await fixture(hub, "leakcheck=\(variant)-end-\(round)") }
            let samples = try XCTUnwrap(result["footprints"] as? [[String: Any]])
            XCTAssertEqual(Set(samples.compactMap { $0["pid"] as? Int }).count, 1)
            XCTAssertEqual(samples.count, 12)
            let sizes = samples.compactMap { $0["bytes"] as? Int }
            let start = try XCTUnwrap(sizes.first)
            let peak = sizes.map { abs($0 - start) }.max() ?? 0
            maximum = max(maximum, peak)
            let json = try JSONSerialization.data(withJSONObject: samples, options: [.sortedKeys])
            print("FOOTPRINT \(variant) \(round) \(String(decoding: json, as: UTF8.self))")
            print("P12 \(variant) round \(round) maximum absolute change \(peak) bytes")
            app.terminate()
        }
        XCTAssertLessThanOrEqual(maximum, 5_000_000)
    }

    private func launch(_ hub: String, language: String = "en", appearance: String = "light", accessibilitySize: Bool = false,
                        arguments: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        let encoded = hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? hub
        app.launchArguments = ["-pairURL", "persona://pair?url=\(encoded)&token=mock", "-lang", language,
                               "-AppleLanguages", "(\(language))", "-AppleLocale", "en_US", "-ui.scheme", appearance,
                               "-showSameIcon", "YES",
                               "-UIPreferredContentSizeCategoryName", accessibilitySize ? "UICTContentSizeCategoryAccessibilityXXXL" : "UICTContentSizeCategoryL"] + arguments
        app.launchPinned()
        for host in [XCUIApplication(bundleIdentifier: "com.apple.springboard"), app] {
            let accept = host.alerts.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许", "許可", "OK", "好"])).firstMatch
            if accept.exists { accept.tap() }
        }
        return app
    }

    private func openRegion(_ page: String, _ region: String, _ app: XCUIApplication) {
        tap(element("interface-layout-" + page, app), app)
        tap(element("interface-layout-" + region, app), app)
    }

    private func openArchivedAgents(_ app: XCUIApplication) {
        XCTAssertTrue(element("agents.filter.all", app).waitForExistence(timeout: 15), app.debugDescription)
        let menuIDs = ["sidebar-agents-menu", "agents-options", "shell-agents"]
        let menus = menuIDs.flatMap { app.buttons.matching(identifier: $0).allElementsBoundByIndex }
        let directoryMenu = app.buttons.matching(NSPredicate(format: "label CONTAINS %@ AND identifier != %@",
                                                             "Grouping:", "agents.grouping")).firstMatch
        tap(menus.first(where: \.isHittable) ?? directoryMenu, app)
        let archived = app.buttons["Archived Agents"].firstMatch
        if !archived.waitForExistence(timeout: 2) || !archived.isHittable {
            // At large text sizes the menu scrolls inside its popover. A swipe outside dismisses it.
            let group = app.buttons["By Project"].firstMatch
            XCTAssertTrue(group.waitForExistence(timeout: 4), app.debugDescription)
            let origin = app.coordinate(withNormalizedOffset: .zero)
            let row = group.frame
            let bottom = origin.withOffset(CGVector(dx: row.midX, dy: row.midY + 200))
            let top = origin.withOffset(CGVector(dx: row.midX, dy: row.midY - 40))
            for _ in 0..<4 where !archived.exists || !archived.isHittable {
                bottom.press(forDuration: 0.05, thenDragTo: top, withVelocity: .fast, thenHoldForDuration: 0.2)
            }
        }
        tap(archived, app)
    }

    private func ready(_ control: XCUIElement, _ app: XCUIApplication) throws {
        XCTAssertTrue(control.waitForExistence(timeout: 12), app.debugDescription)
        XCTAssertTrue(control.wait(for: \.isEnabled, toEqual: true, timeout: 10), app.debugDescription)
    }

    private func choose(_ title: String, _ control: XCUIElement, _ app: XCUIApplication) throws {
        tap(control, app)
        let option = app.buttons[title].firstMatch
        XCTAssertTrue(option.waitForExistence(timeout: 8), app.debugDescription)
        option.tap()
    }

    private func tap(_ element: XCUIElement, _ app: XCUIApplication) {
        XCTAssertTrue(element.waitForExistence(timeout: 12), element.debugDescription)
        for _ in 0..<6 where !element.isHittable {
            if app.collectionViews.firstMatch.exists { app.collectionViews.firstMatch.swipeUp() }
            else { app.swipeUp() }
        }
        XCTAssertTrue(element.isHittable, app.debugDescription)
        element.tap()
    }

    private func back(_ app: XCUIApplication) {
        let button = app.navigationBars.buttons["BackButton"].firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 8), app.debugDescription)
        button.tap()
    }

    private func element(_ id: String, _ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    private func row(_ id: String, _ app: XCUIApplication) -> XCUIElement { element("layout-placement-" + id, app) }

    private func endpoint(_ variable: String = "PLACEMENT_HUB") throws -> String {
        guard let url = ProcessInfo.processInfo.environment[variable] else { throw XCTSkip("Requires the loopback placement fixture.") }
        return url
    }

    @discardableResult private func fixture(_ hub: String, _ query: String = "") async throws -> [String: Any] {
        let url = try XCTUnwrap(URL(string: hub + "/mock/placements?" + query))
        let (data, response) = try await URLSession.shared.data(from: url)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    private func reads(_ state: [String: Any]) -> Int? { (state["reads"] as? [String: Int])?["public"] }
    private func patches(_ state: [String: Any]) -> [[String: Any]] { state["patches"] as? [[String: Any]] ?? [] }
}

extension SecondaryLayoutUITests {
    private var messageBlocks: String { "core/message.process-blocks" }
    private var replyBlock: String { "core/message.answer-body" }
    private var thinkingBlock: String { "core/message.thinking-block" }
    private var workBlock: String { "core/message.work-steps" }
    private var changesBlock: String { "core/message.turn-changes" }

    func testMessageBlocksFirstMoveConflictRestoreAndOffline() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=unadopted")
        let app = launch(hub, arguments: layoutStart)
        let scope = app.windows.firstMatch.frame.width > 700 ? "ios:regular" : "ios:compact"
        openMessageBlocks(app)
        let up = element("message-block-up-" + replyBlock, app)
        let down = element("message-block-down-" + replyBlock, app)
        let work = element("message-block-visibility-" + workBlock, app)
        let status = element("message-blocks-status", app)
        try ready(up, app)
        XCTAssertFalse(element("message-block-visibility-" + replyBlock, app).exists)
        XCTAssertTrue(app.staticTexts["Always Shown"].exists)
        tap(up, app)
        try ready(up, app)
        assertAbove(up, work)

        let adopted = try await fixture(hub)
        let operations = try XCTUnwrap(patches(adopted).last?["operations"] as? [[String: Any]])
        XCTAssertEqual(operations.compactMap { $0["op"] as? String }, ["adopt_recommendation", "move_before"])
        XCTAssertEqual(operations.last?["target"] as? [String: String], ["region_id": messageBlocks, "scope": scope, "id": replyBlock])
        XCTAssertEqual(operations.last?["before_id"] as? String, workBlock)

        let beforeConflict = try await fixture(hub, "mode=conflict")
        tap(up, app)
        let conflict = NSPredicate(format: "exists == true AND label CONTAINS[c] %@", "layout changed")
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: conflict, object: status)], timeout: 12), .completed)
        let afterConflict = try await fixture(hub)
        XCTAssertEqual(reads(afterConflict), try XCTUnwrap(reads(beforeConflict)) + 1)
        XCTAssertEqual(patches(afterConflict).count, patches(beforeConflict).count + 1)

        try await fixture(hub, "mode=offline")
        tap(down, app)
        XCTAssertTrue(up.wait(for: \.isEnabled, toEqual: false, timeout: 10))
        XCTAssertTrue(work.wait(for: \.isEnabled, toEqual: false, timeout: 10))
        XCTAssertTrue(status.label.contains("temporarily"), status.label)
        try await fixture(hub, "capture=message-blocks-unavailable")

        try await fixture(hub, "mode=ready")
        tap(app.buttons["Try Again"].firstMatch, app)
        try ready(work, app)
        try choose("Hide", work, app)
        let restore = element("restore-layout-region", app)
        try ready(restore, app)
        tap(restore, app)
        XCTAssertTrue(restore.wait(for: \.isEnabled, toEqual: false, timeout: 10))
        assertAbove(work, up)
        let restored = try await fixture(hub)
        let clear = try XCTUnwrap(patches(restored).last?["operations"] as? [[String: Any]])
        XCTAssertEqual(clear.filter { $0["leaf"] as? String == "order" }.count, 4)
        XCTAssertEqual(clear.filter { $0["leaf"] as? String == "visibility" }.count, 1)
        XCTAssertTrue(clear.allSatisfy { ($0["target"] as? [String: String])?["scope"] == scope })
    }

    func testMessageBlocksOnAdvertisedLegacyHubAreReadOnly() async throws {
        let hub = try endpoint("PLACEMENT_LEGACY_HUB")
        let app = launch(hub, arguments: layoutStart)
        openMessageBlocks(app)
        let status = element("message-blocks-status", app)
        XCTAssertTrue(status.waitForExistence(timeout: 12))
        let update = NSPredicate(format: "label CONTAINS[c] %@", "to edit this layout")
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: update, object: status)], timeout: 10), .completed)
        XCTAssertFalse(element("message-block-up-" + replyBlock, app).isEnabled)
        XCTAssertFalse(element("message-block-visibility-" + workBlock, app).isEnabled)
        XCTAssertFalse(element("restore-layout-region", app).isEnabled)
        try await fixture(hub, "capture=message-blocks-legacy")
    }

    func testMessageBlocksChangeNativeTranscriptOrderAndVisibility() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=unadopted")
        let app = launch(hub, arguments: ["-openSession", "macbook/a1f3c2d4-0000-4000-8000-0000004b3001",
                                         "-openAllWork", "YES"])
        let scope = app.windows.firstMatch.frame.width > 700 ? "ios:regular" : "ios:compact"
        let answer = element("chat.answer.process-answer", app)
        let work = app.buttons["work-head"].firstMatch
        let thought = app.staticTexts["Review the sample."].firstMatch
        let changes = element("turn-changes.card", app)
        XCTAssertTrue(answer.waitForExistence(timeout: 18), app.debugDescription)
        XCTAssertTrue(work.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(thought.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(changes.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertLessThan(thought.frame.midY, answer.frame.midY)
        XCTAssertLessThan(work.frame.midY, answer.frame.midY)
        XCTAssertLessThan(answer.frame.midY, changes.frame.midY)
        try await fixture(hub, "capture=chat-native-order")

        try await fixture(hub, "order=global,\(replyBlock),\(thinkingBlock),\(workBlock),\(changesBlock)")
        assertAbove(answer, thought)
        assertAbove(thought, work)
        try await fixture(hub, "capture=chat-answer-first")

        try await fixture(hub, "order=\(scope),\(thinkingBlock),\(workBlock),\(replyBlock),\(changesBlock)")
        assertAbove(thought, answer)
        assertAbove(work, answer)
        try await fixture(hub, "place=\(scope),\(messageBlocks),\(thinkingBlock),hidden")
        XCTAssertTrue(thought.wait(for: \.exists, toEqual: false, timeout: 10))
        XCTAssertTrue(work.exists)
        try await fixture(hub, "place=\(scope),\(messageBlocks),\(workBlock),hidden")
        XCTAssertTrue(work.wait(for: \.exists, toEqual: false, timeout: 10))
        try await fixture(hub, "place=\(scope),\(messageBlocks),\(changesBlock),hidden"
                          + "&place=\(scope),\(messageBlocks),\(replyBlock),hidden")
        XCTAssertTrue(changes.wait(for: \.exists, toEqual: false, timeout: 10))
        XCTAssertTrue(answer.exists)
        try await fixture(hub, "capture=chat-protected-reply")
    }

    func testMessageBlockSettingsCaptures() async throws {
        let hub = try endpoint()
        let largest = ProcessInfo.processInfo.environment["PLACEMENT_CAPTURE_LARGEST_TEXT"] == "1"
        for language in ["en", "zh-Hans", "ja"] {
            for appearance in ["light", "dark"] {
                try await fixture(hub, "reset=accepted")
                let app = launch(hub, language: language, appearance: appearance, accessibilitySize: largest, arguments: layoutStart)
                let name = "\(language.lowercased())-\(appearance)" + (largest ? "-ax5" : "")
                XCTAssertTrue(element("conversation-layout-message-blocks", app).waitForExistence(timeout: 12), app.debugDescription)
                try await fixture(hub, "capture=interface-layout-\(name)")
                openMessageBlocks(app)
                try ready(element("message-block-up-" + replyBlock, app), app)
                try await fixture(hub, "capture=message-blocks-\(name)")
                if largest {
                    if app.collectionViews.firstMatch.exists { app.collectionViews.firstMatch.swipeUp() }
                    else { app.swipeUp() }
                    try await fixture(hub, "capture=message-blocks-\(name)-bottom")
                }
                app.terminate()

                try await fixture(hub, "order=global,\(replyBlock),\(thinkingBlock),\(workBlock),\(changesBlock)")
                let chat = launch(hub, language: language, appearance: appearance, accessibilitySize: largest, arguments: [
                    "-openSession", "macbook/a1f3c2d4-0000-4000-8000-0000004b3001",
                ])
                let answer = element("chat.answer.process-answer", chat)
                XCTAssertTrue(answer.waitForExistence(timeout: 18), chat.debugDescription)
                let work = chat.buttons["work-head"].firstMatch
                assertAbove(answer, work)
                try await fixture(hub, "capture=chat-answer-first-\(name)")
                chat.terminate()
            }
        }
    }

    func testLocalizedQuickCommandsInTerminalMore() async throws {
        let hub = try endpoint()
        try await fixture(hub, "reset=accepted")
        try await fixture(hub, "terminalShortcuts=more")
        let labels = [("en", "Quick Commands"), ("zh-Hans", "快捷命令"), ("ja", "クイックコマンド")]
        let largest = ProcessInfo.processInfo.environment["PLACEMENT_CAPTURE_LARGEST_TEXT"] == "1"
        for (language, label) in labels {
            for appearance in ["light", "dark"] {
                let app = launch(hub, language: language, appearance: appearance, accessibilitySize: largest, arguments: [
                    "-tab", "dev", "-openSession", "macbook/a1f3c2d4-0000-4000-8000-000000000001", "-openPane", "terminal",
                ])
                tap(element("terminal-more", app), app)
                XCTAssertTrue(app.buttons[label].firstMatch.waitForExistence(timeout: 8), app.debugDescription)
                let name = "terminal-more-\(language.lowercased())-\(appearance)" + (largest ? "-ax5" : "")
                try await fixture(hub, "capture=\(name)")
                app.terminate()
            }
        }
    }

    func testTenWarmMessageLayoutVisits() async throws {
        let hub = try endpoint()
        let variant = try XCTUnwrap(ProcessInfo.processInfo.environment["PLACEMENT_BUILD"])
        try await fixture(hub, "reset=accepted")
        let app = launch(hub, arguments: layoutStart)
        func visit() throws {
            if variant == "head" {
                openMessageBlocks(app)
                try ready(element("message-block-up-" + replyBlock, app), app)
            } else {
                tap(element("conversation-layout-header", app), app)
                try ready(row("core/conversation.terminal", app), app)
            }
            back(app)
        }
        try visit()
        try await fixture(hub, "leakcheck=\(variant)-start-1")
        try await fixture(hub, "sample=start")
        for index in 1...10 {
            try visit()
            try await fixture(hub, "sample=\(index)")
        }
        let result = try await fixture(hub, "sample=end")
        try await fixture(hub, "leakcheck=\(variant)-end-1")
        let samples = try XCTUnwrap(result["footprints"] as? [[String: Int]])
        XCTAssertEqual(Set(samples.compactMap { $0["pid"] }).count, 1)
        XCTAssertEqual(samples.count, 12)
        let sizes = samples.compactMap { $0["bytes"] }
        let start = try XCTUnwrap(sizes.first)
        let peak = sizes.map { abs($0 - start) }.max() ?? 0
        print("P12 \(variant), bytes \(sizes), maximum absolute change \(peak)")
        XCTAssertLessThanOrEqual(peak, 5_000_000)
    }

    private func openMessageBlocks(_ app: XCUIApplication) {
        tap(element("conversation-layout-message-blocks", app), app)
    }

    private func assertAbove(_ upper: XCUIElement, _ lower: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        let ordered = NSPredicate { _, _ in upper.exists && lower.exists && upper.frame.midY < lower.frame.midY }
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: ordered, object: nil)], timeout: 12),
                       .completed, "Expected \(upper.identifier) above \(lower.identifier)", file: file, line: line)
    }
}
