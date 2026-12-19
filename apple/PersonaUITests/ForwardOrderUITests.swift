import XCTest

/// Forward To lists the Agents in the Agents list's order (#28723). Against scripts/mock/mock_hub.py (PERSONA_MOCK_URL),
/// the Agents page read from the top down and Forward To's Agents read the same way name the same Agents in the same
/// order, By Repository (the default) and By Machine; Forward To also lists, in their place, the ones the page folds away.
///   TEST_RUNNER_PERSONA_MOCK_URL=http://127.0.0.1:18760 xcodebuild test … -only-testing:PersonaUITests/ForwardOrderUITests
/// TEST_RUNNER_PERSONA_SHOTS=<dir> saves the screens read.
final class ForwardOrderUITests: XCTestCase {
    private let review = "macbook/a1f3c2d4-0000-4000-8000-000000000006"
    private let answer = "PR #42 看完了"
    private var hub = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let mock = ProcessInfo.processInfo.environment["PERSONA_MOCK_URL"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_URL)")
        }
        hub = mock
    }

    /// The hub's Agents (not Persona's chats): session id → title.
    private func agents() throws -> [String: String] {
        struct List: Decodable { struct Row: Decodable { var session_id: String; var title: String?; var assistant: Bool? }; var sessions: [Row] }
        let data = try Data(contentsOf: try XCTUnwrap(URL(string: hub + "/api/v1/sessions")))
        let rows = try JSONDecoder().decode(List.self, from: data).sessions
        return Dictionary(rows.filter { $0.assistant != true && !($0.title ?? "").isEmpty }.map { ($0.session_id, $0.title ?? "") },
                          uniquingKeysWith: { a, _ in a })
    }

    @MainActor private func launch(_ extra: [String], tab: String = "dev", scheme: String = "light") -> XCUIApplication {
        let url = hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? hub
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", "persona://pair?url=\(url)&token=mock", "-tab", tab, "-ui.scheme", scheme,
                               "-openChatsFresh", "YES", "-openDraftsFresh", "YES"] + extra
            // the list, not the chat a run before left open
            + (extra.contains("-openSession") ? [] : ["-dev.openChat", ""])
        app.launchPinned()
        return app
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let png = app.screenshot().pngRepresentation
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
        }
        let a = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    /// Reads `ids` (each screen's, top down) while scrolling `list` up, a screen at a time, until nothing new shows.
    @MainActor private func readDown(_ list: XCUIElement, _ ids: () -> [String]) -> [String] {
        var seen: [String] = []
        for _ in 0..<12 {
            let before = seen.count
            for id in ids() where !seen.contains(id) { seen.append(id) }
            if seen.count == before && before > 0 { break }
            list.swipeUp(velocity: .slow)
            sleep(1)
        }
        return seen
    }

    /// The Agents page's agents from the top down: each row by the agent whose title its label holds (the longest one).
    @MainActor private func page(_ app: XCUIApplication, titles: [String: String], name: String) -> [String] {
        let all = app.buttons["agents.filter.all"]
        XCTAssertTrue(all.waitForExistence(timeout: 30), "no Agents list:\n\(app.debugDescription)")
        sleep(2)
        shot(app, name)
        let rows = app.descendants(matching: .any).matching(NSPredicate(format: "identifier IN %@", ["agents.row", "agents.compactRow"]))
        let byLength = titles.sorted { $0.value.count > $1.value.count }
        return readDown(app.collectionViews.firstMatch) {
            rows.allElementsBoundByIndex.compactMap { row in byLength.first { row.label.contains($0.value) }?.key }
        }
    }

    /// Forward To's agents from the top down, for the chat's reply.
    @MainActor private func forward(_ app: XCUIApplication, titles: [String: String], name: String) -> [String] {
        let text = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", answer)).firstMatch
        XCTAssertTrue(text.waitForExistence(timeout: 30), "「\(answer)」 is not on screen:\n\(app.debugDescription)")
        sleep(2)
        text.press(forDuration: 0.6)
        let button = app.buttons["转发"]
        XCTAssertTrue(button.waitForExistence(timeout: 5), "no Forward in the bar")
        button.tap()
        XCTAssertTrue(app.navigationBars["转发到"].waitForExistence(timeout: 5), "Forward To did not open")
        sleep(1)
        let sheet = app.collectionViews.matching(identifier: "forward.sheet").firstMatch.exists
            ? app.collectionViews.matching(identifier: "forward.sheet").firstMatch : app.collectionViews.firstMatch
        sheet.swipeUp(velocity: .slow) // the sheet to its full height
        sleep(1)
        shot(app, name)
        let rows = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "forward.session."))
        return readDown(sheet) {
            rows.allElementsBoundByIndex.map { String($0.identifier.dropFirst("forward.session.".count)) }
        }.filter { titles[$0] != nil }
    }

    @MainActor func testForwardListsTheAgentsInTheAgentsListsOrder() throws {
        let titles = try agents()
        XCTAssertGreaterThan(titles.count, 3, "the mock lists too few Agents to compare")
        for grouping in ["repo", "machine"] {
            let shown = page(launch(["-dev.grouping", grouping]), titles: titles, name: "agents-\(grouping)")
            let listed = forward(launch(["-dev.grouping", grouping, "-openSession", review]), titles: titles, name: "forward-\(grouping)")
            XCTAssertGreaterThan(shown.count, 1, "\(grouping): the page showed no Agents to compare")
            // every Agent the page shows is in Forward To, in the page's order; Forward To may add the folded ones
            let review = String(self.review.split(separator: "/").last ?? "")
            XCTAssertEqual(listed.filter { shown.contains($0) }, shown.filter { $0 != review }, "\(grouping): page \(shown), Forward To \(listed)")
        }
    }

    /// Persona's chats: the sidebar's rows from the top down (Directions under their names, then Recent) and Forward To's
    /// Persona rows, read in launches of their own (so Forward To reads what the sidebar reads by itself), in the same
    /// order; Forward To goes on past Recent with the rest.
    @MainActor func testForwardListsPersonasChatsInTheSidebarsOrder() throws {
        let sidebar = launch(["-app.tab", "assistant"], tab: "assistant")
        let menu = sidebar.buttons["assistant-sidebar-button"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 30), "no sidebar button")
        sleep(2)
        menu.tapCenter()
        let rows = sidebar.buttons.matching(identifier: "sidebar-conversation")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10), "the sidebar did not open")
        sleep(2)
        shot(sidebar, "sidebar-persona")
        let labels = rows.allElementsBoundByIndex.map(\.label)

        let app = launch(["-openSession", review])
        let text = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", answer)).firstMatch
        XCTAssertTrue(text.waitForExistence(timeout: 30), "「\(answer)」 is not on screen")
        sleep(2)
        text.press(forDuration: 0.6)
        XCTAssertTrue(app.buttons["转发"].waitForExistence(timeout: 5), "no Forward in the bar")
        app.buttons["转发"].tap()
        XCTAssertTrue(app.navigationBars["转发到"].waitForExistence(timeout: 5), "Forward To did not open")
        sleep(3) // the scheduled tasks' chats read, the lists made again once
        let sheet = app.collectionViews.firstMatch
        sheet.swipeUp(velocity: .slow)
        sleep(1)
        shot(app, "forward-persona")
        let agents = try agents()
        // Forward To's Persona rows: each by its title (its first line), top down
        let forwardRows = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "forward.session."))
        let titles = readDown(sheet) {
            forwardRows.allElementsBoundByIndex
                .filter { agents[String($0.identifier.dropFirst("forward.session.".count))] == nil }
                .map { $0.staticTexts.firstMatch.label }
        }
        // the sidebar's rows by the Forward To title each holds (the longest)
        let byLength = titles.sorted { $0.count > $1.count }
        let shown = labels.compactMap { label in byLength.first { !$0.isEmpty && label.contains($0) } }
        XCTAssertGreaterThan(shown.count, 3, "too few of the sidebar's chats found in Forward To: sidebar \(labels), Forward To \(titles)")
        XCTAssertEqual(titles.filter { shown.contains($0) }, shown, "sidebar \(labels), Forward To \(titles)")
        XCTAssertEqual(shown.count, labels.count, "a chat the sidebar lists is not in Forward To: sidebar \(labels), Forward To \(titles)")
    }

    /// The screens for review (PERSONA_SHOTS): the Persona drawer, the Agents page and Forward To, each read from the top
    /// down a screen at a time, in each of PERSONA_SCHEMES ("light dark") and PERSONA_SIZES ("default xxxl"), grouped by
    /// PERSONA_GROUPING (machine).
    @MainActor func testShots() throws {
        let env = ProcessInfo.processInfo.environment
        guard env["PERSONA_SHOTS"] != nil else { throw XCTSkip("PERSONA_SHOTS names no folder") }
        let grouping = env["PERSONA_GROUPING"] ?? "machine"
        for scheme in (env["PERSONA_SCHEMES"] ?? "light dark").split(separator: " ").map(String.init) {
            for size in (env["PERSONA_SIZES"] ?? "default xxxl").split(separator: " ").map(String.init) {
                // the targets an earlier version listed first (Recent, gone since #28723): read only by a build before it
                let recents = #"("session:studio/a1f3c2d4-0000-4000-8000-000000000003", "persona", "session:macbook/a1f3c2d4-0000-4000-8000-000000000002")"#
                let look = ["-dev.grouping", grouping, "-forward.recentTargets", recents]
                    + (size == "xxxl" ? ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] : [])
                let tag = "\(scheme)-\(size)"
                // the sidebar as AssistantArchiveTests opens it, in the layout the runs pin (`launchPinned`)
                let drawer = launch(look + ["-app.tab", "assistant"], tab: "assistant", scheme: scheme)
                let menu = drawer.buttons["assistant-sidebar-button"].firstMatch
                XCTAssertTrue(menu.waitForExistence(timeout: 30), "no sidebar button")
                sleep(2)
                menu.tapCenter()
                XCTAssertTrue(drawer.buttons.matching(identifier: "sidebar-conversation").firstMatch.waitForExistence(timeout: 10),
                              "the sidebar did not open:\n\(drawer.debugDescription)")
                sleep(2)
                screens(drawer, at: 0.4, "1-side-\(tag)")
                let agents = launch(look, scheme: scheme)
                XCTAssertTrue(agents.buttons["agents.filter.all"].waitForExistence(timeout: 30), "no Agents list")
                sleep(2)
                screens(agents, at: 0.5, "2-agents-\(tag)")
                let chat = launch(look + ["-openSession", review], scheme: scheme)
                open(chat)
                screens(chat, at: 0.5, "3-forward-\(tag)", parts: 5)
            }
        }
    }

    /// Forward To for the chat's reply, at its full height.
    @MainActor private func open(_ app: XCUIApplication) {
        let text = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", answer)).firstMatch
        XCTAssertTrue(text.waitForExistence(timeout: 30), "「\(answer)」 is not on screen")
        sleep(2)
        text.press(forDuration: 0.6)
        XCTAssertTrue(app.buttons["转发"].waitForExistence(timeout: 5), "no Forward in the bar")
        app.buttons["转发"].tap()
        XCTAssertTrue(app.navigationBars["转发到"].waitForExistence(timeout: 5), "Forward To did not open")
        sleep(1)
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85))
        from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.2)), withVelocity: .slow,
                   thenHoldForDuration: 0.3)
        sleep(1)
        // the drag that raised the sheet may have scrolled it too: back to the top
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3)).press(forDuration: 0.05,
            thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.95)), withVelocity: .slow, thenHoldForDuration: 0.3)
        sleep(1)
    }

    /// Screen after screen (`parts` at most), each a drag up of half the screen at `x` (a fraction of the width), until the
    /// list stops moving.
    @MainActor private func screens(_ app: XCUIApplication, at x: CGFloat, _ name: String, parts: Int = 3) {
        var last = Data()
        for i in 0..<parts {
            let png = app.screenshot().pngRepresentation
            if png == last { break }
            last = png
            shot(app, "\(name)-\(i)")
            let from = app.coordinate(withNormalizedOffset: CGVector(dx: x, dy: 0.8))
            from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: x, dy: 0.35)), withVelocity: .slow,
                       thenHoldForDuration: 0.4)
            sleep(1)
        }
    }
}
