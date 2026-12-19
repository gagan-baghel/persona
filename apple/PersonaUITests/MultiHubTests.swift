import Synchronization
import XCTest

/// Several groups of hubs on one phone (docs/protocol/multi-hub.md), against three scripts/mock/mock_hub.py: A alone (Home),
/// B and C one group (Work and Work 2, each lists the other in its hello's mesh). Both groups reuse machine and session ids.
/// Start them as docs/operations/testing.md「Multiple hubs」 says and pass TEST_RUNNER_PERSONA_HUB_A / _B / _C.
final class MultiHubTests: XCTestCase {
    private struct Hubs { var a: String; var b: String; var c: String }

    private func hubs() throws -> Hubs {
        let env = ProcessInfo.processInfo.environment
        guard let a = env["PERSONA_HUB_A"], let b = env["PERSONA_HUB_B"], let c = env["PERSONA_HUB_C"] else {
            throw XCTSkip("needs three scripts/mock_hub.py (PERSONA_HUB_A, PERSONA_HUB_B, PERSONA_HUB_C)")
        }
        return Hubs(a: a, b: b, c: c)
    }

    private func pair(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    /// The current hub is kept across launches (`hub.group`), so a case that made another group current (`-openHub 2`)
    /// would hand it to the next case. Each launch makes the first group current unless the case picks one itself:
    /// every case starts as on a fresh install, whatever ran before it.
    private func launch(_ h: Hubs, _ args: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        let hub = args.contains("-openHub") ? [] : ["-openHub", "1"]
        app.launchArguments = ["--", "-pairURL", pair(h.a), "-pairURL2", pair(h.b), "-pairURL3", pair(h.c),
                               "-openAgentsFresh", "YES", "-openChatsFresh", "YES", "-dev.openChat", ""] + hub + args
        app.launchPinned()
        dismissNotificationPrompt()
        return app
    }

    /// A launch without -pairURL before this one (the unit tests' host app) asked for notifications: the system's
    /// alert can still be up, over the app (and the app inactive under it).
    private func dismissNotificationPrompt() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["不允许", "Don’t Allow", "Don't Allow"] where springboard.alerts.buttons[label].waitForExistence(timeout: 1) {
            springboard.alerts.buttons[label].tap()
            return
        }
    }

    private func mock(_ hub: String, _ path: String) -> [String: Any] {
        guard let data = try? Data(contentsOf: URL(string: hub + path)!),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return [:] }
        return obj
    }

    private static func fixtureRequest(_ hub: String, _ path: String, body: [String: Any]?) throws -> URLRequest {
        let url = try XCTUnwrap(URL(string: hub + path))
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 5)
        if let body {
            request.httpMethod = "POST"
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        return request
    }

    private static func fixtureResponse(_ data: Data, _ response: URLResponse, endpoint: String) throws -> [String: Any] {
        _ = try XCTUnwrap((response as? HTTPURLResponse).flatMap { $0.statusCode == 200 ? $0 : nil },
                          "\(endpoint): \(String(decoding: data, as: UTF8.self))")
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any], "no JSON from \(endpoint)")
    }

    private static func fixture(_ hub: String, _ path: String, body: [String: Any]? = nil) async throws -> [String: Any] {
        let request = try fixtureRequest(hub, path, body: body)
        let (data, response) = try await URLSession.shared.data(for: request)
        return try fixtureResponse(data, response, endpoint: hub + path)
    }

    /// XCTest runs synchronous teardown on the main thread. URLSession completes on its own queue.
    private static func teardownFixture(_ hub: String, _ path: String, body: [String: Any]? = nil) throws -> [String: Any] {
        let request = try fixtureRequest(hub, path, body: body)
        let completed = DispatchSemaphore(value: 0)
        let result = Mutex<(Data?, URLResponse?, Error?)>((nil, nil, nil))
        let task = URLSession.shared.dataTask(with: request) { data, response, error in
            result.withLock { $0 = (data, response, error) }
            completed.signal()
        }
        task.resume()
        guard completed.wait(timeout: .now() + request.timeoutInterval) == .success else {
            task.cancel()
            throw URLError(.timedOut)
        }
        let (data, response, error) = result.withLock { $0 }
        if let error { throw error }
        guard let data, let response else { throw URLError(.badServerResponse) }
        return try fixtureResponse(data, response, endpoint: hub + path)
    }

    private struct MockAnswer: Equatable {
        let id: String
        let allow: Bool?
    }

    private func shot(_ name: String) {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["好", "OK"] where springboard.alerts.buttons[label].waitForExistence(timeout: 1) {
            springboard.alerts.buttons[label].tap()
            _ = springboard.alerts.firstMatch.waitForNonExistence(timeout: 2)
            break
        }
        let s = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        s.name = name
        s.lifetime = .keepAlways
        add(s)
    }

    private func text(_ app: XCUIApplication, containing s: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch
    }

    @MainActor private func waitForHittable(_ element: XCUIElement, timeout: TimeInterval) -> Bool {
        let deadline = Date.now + timeout
        while !(element.exists && element.isHittable) {
            let now = Date.now
            guard now < deadline else { return false }
            RunLoop.current.run(until: min(now + 0.2, deadline))
        }
        return true
    }

    private func port(_ hub: String) -> String { URL(string: hub)?.port.map(String.init) ?? hub }

    /// Settings › Hub Connection, by the page's identifier: its title was renamed and is translated (#22907).
    @MainActor private func hubsPage(_ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)["hubs.page"].firstMatch
    }

    /// Settings › Hub Connection's row for the paired hub at this address.
    @MainActor private func hubRow(_ app: XCUIApplication, _ hub: String) -> XCUIElement {
        app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier BEGINSWITH 'hubs.hub.' AND label CONTAINS %@", ":" + port(hub))).firstMatch
    }

    /// Settings › Hub Connection's Disconnect This Group buttons, one per group, in the page's order. The list makes a row
    /// only near the screen and the second group's button is below it, so this scrolls to the end collecting them, then
    /// back up until `top` can be tapped.
    @MainActor private func groupDisconnects(_ app: XCUIApplication, top: XCUIElement) -> [String] {
        let page = hubsPage(app)
        let removes = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'hubs.remove.'"))
        var ids: [String] = []
        for _ in 0..<10 {
            for id in removes.allElementsBoundByIndex.map { $0.identifier } where !ids.contains(id) { ids.append(id) }
            let add = app.buttons["hubs.add"]
            if add.exists && add.isHittable { break }
            page.swipeUp()
        }
        for _ in 0..<10 where !(top.exists && top.isHittable) { page.swipeDown() }
        return ids
    }

    /// Waits until the groups listed are `count` (B and C merge once their hellos are in).
    @MainActor private func waitForGroups(_ app: XCUIApplication, _ count: Int, top: XCUIElement) -> [String] {
        var groups = groupDisconnects(app, top: top)
        let deadline = Date.now.addingTimeInterval(20)
        while groups.count != count, Date.now < deadline {
            usleep(500_000)
            groups = groupDisconnects(app, top: top)
        }
        return groups
    }

    /// The selected Agents side of the shell switch opens the list's options on iPhone.
    @MainActor private func pickHubFilter(_ app: XCUIApplication, _ group: String) {
        let menu = app.buttons["shell-agents"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 5), "no Agents menu:\n\(app.debugDescription)")
        menu.tapCenter()
        let item = app.buttons[group].firstMatch
        let picker = app.collectionViews.firstMatch
        for _ in 0..<6 where !(item.exists && item.isHittable) {
            if picker.exists { picker.swipeUp(velocity: .slow) } else { app.swipeUp(velocity: .slow) }
        }
        XCTAssertTrue(item.exists && item.isHittable, "no \(group) in the Agents menu:\n\(app.debugDescription)")
        item.tap()
    }

    /// A chat's pictures come from its own group's hub while another group is the current one (#1555: they were asked
    /// of the current group's hub, which did not have them, and stayed on Retry). Home (A) runs with
    /// `MOCK_TURN_IMAGES=many` (the blog chat on its studio machine, whose last turn looked at five pictures; Work keeps
    /// no studio), said with TEST_RUNNER_PERSONA_HUB_A_TURN_IMAGES=1.
    @MainActor func testAChatsPicturesComeFromItsOwnHub() throws {
        let h = try hubs()
        guard ProcessInfo.processInfo.environment["PERSONA_HUB_A_TURN_IMAGES"] == "1" else {
            throw XCTSkip("hub A with MOCK_TURN_IMAGES=many (PERSONA_HUB_A_TURN_IMAGES=1)")
        }
        let app = launch(h, ["-tab", "dev", "-openHub", "2", "-openSession", "studio/a1f3c2d4-0000-4000-8000-000000000003",
                             "-openImagesFresh", "YES"])
        let tile = app.buttons["viewed-image-0"]
        XCTAssertTrue(tile.waitForExistence(timeout: 30), "no viewed images in Home's blog chat:\n\(app.debugDescription)")
        let notLoaded = "图片没载入，点按重试"
        let tiles = (0..<5).map { app.buttons["viewed-image-\($0)"] }
        // Loaded: every tile there has its picture's caption, none says it did not load.
        let deadline = Date.now.addingTimeInterval(20)
        while Date.now < deadline, tiles.contains(where: { $0.exists && $0.label == notLoaded }) || tile.label.isEmpty {
            usleep(500_000)
        }
        shot("pictures from their own hub")
        XCTAssertFalse(tiles.contains { $0.exists && $0.label == notLoaded }, "a picture did not load: \(tiles.map(\.label))")
        tile.tap()
        XCTAssertTrue(app.descendants(matching: .any)["viewer-page-0"].waitForExistence(timeout: 10), "the viewer has no picture")
        // And none was asked of Work's hubs, which do not have them.
        for (name, hub) in [("B", h.b), ("C", h.c)] {
            XCTAssertEqual(mock(hub, "/mock/images?asked=1")["asked"] as? Int, 0, "a picture was asked of hub \(name)")
        }
    }

    /// The Agents list shows both groups' requests, each saying its group, and can show one group only; Allow on each
    /// goes to that group's hub only (both groups have the same interaction id on the same machine and session ids).
    @MainActor func testMergedListAndAnswersGoToTheirOwnHub() async throws {
        continueAfterFailure = false
        let h = try hubs()
        let endpoints = [h.a, h.b, h.c]
        // Seed the same permission on the default assistant's Orders session on each mock. The built-in MacBook's
        // requests belong to another assistant, and Work can read and answer through either of its hubs.
        let session = "a1f3c2d4-0000-4000-8000-000000000004"
        var ids: [String] = []
        for hub in endpoints {
            let seeded = try await Self.fixture(hub, "/mock/sync/card", body: ["session": session])
            let id = try XCTUnwrap(seeded["id"] as? String, "could not seed approval on \(hub)")
            ids.append(id)
            addTeardownBlock {
                do {
                    let state = try Self.teardownFixture(hub, "/api/v1/interactions")
                    let pending = try XCTUnwrap(state["interactions"] as? [[String: Any]])
                    if pending.contains(where: { $0["id"] as? String == id }) {
                        _ = try Self.teardownFixture(hub, "/api/v1/interactions/\(id)/resolve", body: ["allow": false])
                    }
                } catch {
                    XCTFail("Could not clean up interaction \(id) on \(hub): \(error)")
                }
            }
        }
        XCTAssertEqual(Set(ids).count, 1, "start all three mocks fresh to give their approvals the same id: \(ids)")
        let approval = MockAnswer(id: ids[0], allow: true)

        func answers() async throws -> [[MockAnswer]] {
            var logs: [[MockAnswer]] = []
            for hub in endpoints {
                let result = try await Self.fixture(hub, "/mock/resolved")
                let rows = try XCTUnwrap(result["resolved"] as? [[String: Any]], "no resolution log from \(hub)")
                try logs.append(rows.map { row in
                    let id = try XCTUnwrap(row["id"] as? String)
                    let resolution = try XCTUnwrap(row["resolution"] as? [String: Any])
                    return MockAnswer(id: id, allow: resolution["allow"] as? Bool)
                })
            }
            return logs
        }

        func answers(after baseline: [[MockAnswer]]) async throws -> [[MockAnswer]] {
            let deadline = ContinuousClock.now + .seconds(10)
            var result = try await answers()
            while result == baseline, ContinuousClock.now < deadline {
                try await Task.sleep(for: .milliseconds(200))
                result = try await answers()
            }
            return result
        }

        let app = launch(h, ["-tab", "dev", "-openHub", "1"])
        let needs = app.buttons["agents.filter.needsYou"].firstMatch
        XCTAssertTrue(needs.waitForExistence(timeout: 20), "no Needs You filter:\n\(app.debugDescription)")
        needs.tap()

        func approvalCell(_ machine: String) -> XCUIElement {
            app.cells.containing(NSPredicate(format: "label ENDSWITH %@", " · \(machine)"))
                .containing(NSPredicate(format: "label == %@", "允许")).firstMatch
        }

        func revealApproval(_ button: XCUIElement, on machine: String) {
            var hittable = button.exists && button.isHittable
            for _ in 0..<6 where !hittable {
                app.swipeUp(velocity: .slow)
                hittable = waitForHittable(button, timeout: 1.5)
            }
            for _ in 0..<6 where !hittable {
                app.swipeDown(velocity: .slow)
                hittable = waitForHittable(button, timeout: 1.5)
            }
            XCTAssertTrue(waitForHittable(button, timeout: 3) && button.isEnabled,
                          "no reachable Allow on \(machine)'s approval card:\n\(app.debugDescription)")
        }

        let home = approvalCell("服务器 · Home")
        let work = approvalCell("Work server · Work")
        let allowHome = home.buttons["允许"].firstMatch
        let allowWork = work.buttons["允许"].firstMatch
        revealApproval(allowHome, on: "服务器 · Home")
        revealApproval(allowWork, on: "Work server · Work")
        shot("merged")

        pickHubFilter(app, "Work")
        let homeRow = app.staticTexts.matching(NSPredicate(format: "label ENDSWITH %@", " · Home")).firstMatch
        XCTAssertTrue(homeRow.waitForNonExistence(timeout: 5), "the Work filter left Home's rows on the list")
        // A row just off screen may not be realized by the list. Check around Work's approval as well.
        for _ in 0..<3 {
            app.swipeDown(velocity: .slow)
            XCTAssertFalse(homeRow.exists, "the Work filter left Home's rows above the visible rows")
        }
        for _ in 0..<3 {
            app.swipeUp(velocity: .slow)
            XCTAssertFalse(homeRow.exists, "the Work filter left Home's rows below the visible rows")
        }
        revealApproval(allowWork, on: "Work server · Work")
        shot("second group only")

        let before = try await answers()
        allowWork.tap()
        let afterWork = try await answers(after: before)
        XCTAssertEqual(afterWork[0], before[0], "Home got Work's answer")
        let workAnswers = (1...2).flatMap { afterWork[$0].dropFirst(before[$0].count) }
        XCTAssertEqual(workAnswers, [approval], "Work must get exactly one Allow for \(approval.id) across B and C")
        XCTAssertTrue(work.waitForNonExistence(timeout: 10), "Work's answered approval is still on the list")

        // All Hubs keeps Work current. Home's answer must still take Home's route.
        pickHubFilter(app, "全部 Persona 服务器")
        revealApproval(allowHome, on: "服务器 · Home")
        allowHome.tap()
        let afterHome = try await answers(after: afterWork)
        XCTAssertEqual(afterHome[1...2], afterWork[1...2], "Work got Home's answer")
        XCTAssertEqual(afterHome[0], before[0] + [approval], "Home must get exactly one Allow for \(approval.id)")
        XCTAssertTrue(home.waitForNonExistence(timeout: 10), "Home's answered approval is still on the list")
        shot("answered")
    }

    /// Settings › Hub Connection lists the two groups (B and C one group); disconnecting Work leaves Home and its agents as they were.
    @MainActor func testDisconnectingOneGroupLeavesTheOther() throws {
        let h = try hubs()
        let app = launch(h, ["-tab", "settings", "-openHubs", "YES"])
        XCTAssertTrue(hubsPage(app).waitForExistence(timeout: 20), "no Hub Connection page:\n\(app.debugDescription)")
        // Two groups: the second one has both its hubs.
        let home = hubRow(app, h.a)
        XCTAssertTrue(home.waitForExistence(timeout: 10) && hubRow(app, h.b).waitForExistence(timeout: 10) && hubRow(app, h.c).exists,
                      "not every hub is listed:\n\(app.debugDescription)")
        let groups = waitForGroups(app, 2, top: home)
        XCTAssertEqual(groups.count, 2, "B and C did not become one group: \(groups)\n\(app.debugDescription)")
        shot("hubs")
        // The second group's Disconnect This Group (the default group is first), and the dialog's, which says the same.
        let second = app.buttons[groups[groups.count - 1]]
        for _ in 0..<10 where !(second.exists && second.isHittable) { hubsPage(app).swipeUp() }
        second.tap()
        let confirm = app.buttons.matching(NSPredicate(format: "label == '断开这一组' AND NOT (identifier BEGINSWITH 'hubs.remove.')")).firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "no confirmation:\n\(app.debugDescription)")
        confirm.tap()
        XCTAssertTrue(second.waitForNonExistence(timeout: 10), "the disconnected group is still listed")
        XCTAssertEqual(groupDisconnects(app, top: home), Array(groups.prefix(1)), "not only the first group is left")
        shot("one group left")

        // Back to one group: a cold launch with what this device kept (no -pairURL, which would pair the first hub afresh)
        // shows Agents as with one hub (no group names), the first hub's agents all there.
        app.terminate()
        let relaunch = XCUIApplication()
        relaunch.launchArguments = ["--", "-openAgentsFresh", "YES", "-dev.openChat", "", "-tab", "dev"]
        relaunch.launchPinned()
        // The current assistant's agents: the mock's MacBook, and its 「补齐网络层的单元测试」, belong to another assistant.
        XCTAssertTrue(relaunch.buttons["agents.filter.all"].waitForExistence(timeout: 20), "no Agents list:\n\(relaunch.debugDescription)")
        // An idle agent someone has seen folds into a quiet repository (the blog chat after
        // testAChatsPicturesComeFromItsOwnHub, which marks it seen on the hub). Folded rows are opened on the way, so the
        // agents are counted whether or not an earlier case read them.
        let folded = relaunch.buttons["agents.quietSpace"].firstMatch
        for title in ["排查 /orders 接口变慢", "博客迁移到 Astro"] {
            let row = text(relaunch, containing: title)
            for _ in 0..<6 where !row.waitForExistence(timeout: 3) {
                if folded.exists && folded.isHittable { folded.tap() } else { relaunch.swipeUp(velocity: .slow) }
            }
            XCTAssertTrue(row.exists, "no \(title): the first hub's agents are not all there:\n\(relaunch.debugDescription)")
        }
        XCTAssertFalse(text(relaunch, containing: "· Home").exists, "one group but rows still name it")
        for work in ["· Work", "Work MacBook", "Work server"] {
            XCTAssertFalse(text(relaunch, containing: work).exists, "the disconnected group's rows are still there (\(work))")
        }
    }

    /// Switching from Home's server to Work's server clears Home's directories before Work answers. If neither of
    /// Work's hubs answers, the form and the directory browser explain why, and the browser offers Retry.
    @MainActor func testNewChatOnTheOtherGroupsMachine() async throws {
        continueAfterFailure = false
        let h = try hubs()
        // No -newChat.machine: a launch argument outranks what the sheet saves, so the picked card would never change.
        let app = launch(h, ["-tab", "dev", "-openHub", "1"])
        let workHubs = [h.b, h.c]
        for hub in workHubs {
            addTeardownBlock {
                do {
                    _ = try Self.teardownFixture(hub, "/mock/delay?s=0")
                } catch {
                    XCTFail("Could not reset the mock delay on \(hub): \(error)")
                }
                do {
                    _ = try Self.teardownFixture(hub, "/mock/down?s=0")
                } catch {
                    XCTFail("Could not bring the mock back up on \(hub): \(error)")
                }
            }
        }
        let newChat = app.buttons["agents-new"].firstMatch
        XCTAssertTrue(newChat.waitForExistence(timeout: 20), "no New Session button:\n\(app.debugDescription)")
        newChat.tap()

        let machineCardPredicate = NSPredicate(format: "identifier BEGINSWITH %@", "newChat.machine.")
        let machineCards = app.buttons.matching(machineCardPredicate)
        func machine(_ name: String, group: String) -> XCUIElement {
            machineCards.matching(NSPredicate(format: "label BEGINSWITH %@ AND label ENDSWITH %@", name, group)).firstMatch
        }
        func revealMachine(_ target: XCUIElement, toRight: Bool) throws {
            var hittable = target.isHittable
            for _ in 0..<5 where !hittable {
                let windowMaxX = app.windows.firstMatch.frame.maxX
                // A clipped or disabled card can still report that it is hittable.
                let visible = machineCards.allElementsBoundByIndex.first { card in
                    guard card.isEnabled else { return false }
                    let frame = card.frame
                    return frame.minX >= 0 && frame.maxX <= windowMaxX && card.isHittable
                }
                let swipeOrigin = try visible ?? XCTUnwrap(
                    app.scrollViews.containing(machineCardPredicate).allElementsBoundByIndex.first,
                    "no scroll view containing machine cards"
                )
                if toRight { swipeOrigin.swipeLeft() } else { swipeOrigin.swipeRight() }
                hittable = waitForHittable(target, timeout: 1.5)
            }
            XCTAssertTrue(waitForHittable(target, timeout: 3) && target.isEnabled,
                          "machine card cannot be picked:\n\(app.debugDescription)")
        }

        func recent(_ name: String) -> XCUIElement {
            app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@ AND identifier != %@ AND NOT (identifier BEGINSWITH %@)",
                                             name, "newChat.directory", "newChat.recent.")).firstMatch
        }
        let home = machine("服务器", group: "Home")
        let work = machine("Work server", group: "Work")
        let weather = recent("weather"), blog = recent("blog")
        let directory = app.buttons["newChat.directory"].firstMatch
        let chooseDirectory = app.buttons.matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@",
                                                               "newChat.directory", "选择目录")).firstMatch
        let start = app.buttons["开始对话"].firstMatch
        let loadingMessage = NSPredicate(format: "identifier == %@ AND label CONTAINS %@",
                                         "newChat.notReady", "正在载入这台电脑的目录和启动器")
        let loading = app.descendants(matching: .any).matching(loadingMessage).firstMatch

        func folderReads(_ hub: String) async throws -> Int {
            let response = try await Self.fixture(hub, "/mock/hits")
            let hits = try XCTUnwrap(response["hits"] as? [String: Int], "no request log from \(hub)")
            return hits["GET /api/v1/machines/server/dirs", default: 0]
        }

        XCTAssertTrue(home.waitForExistence(timeout: 15), "no 服务器 card for Home:\n\(app.debugDescription)")
        try revealMachine(home, toRight: false)
        home.tap()
        XCTAssertTrue(weather.waitForExistence(timeout: 15) && blog.waitForExistence(timeout: 5),
                      "Home's server did not list weather and blog:\n\(app.debugDescription)")
        XCTAssertTrue(start.wait(for: \.isEnabled, toEqual: true, timeout: 5),
                      "Home's server never became ready to start a chat:\n\(app.debugDescription)")
        shot("first group")

        try revealMachine(work, toRight: true)
        let homeBefore = try await folderReads(h.a)
        XCTAssertGreaterThan(homeBefore, 0, "Home was never asked for its server's folders")
        let workBefore = try await folderReads(h.b) + folderReads(h.c)
        // Keep both Work routes waiting long enough to check the form before either can return folders.
        for hub in workHubs { _ = try await Self.fixture(hub, "/mock/delay?s=12") }
        work.tap()
        XCTAssertTrue(loading.waitForExistence(timeout: 5), "no folder loading message after switching to Work:\n\(app.debugDescription)")
        XCTAssertFalse(weather.exists || blog.exists, "Home's recent folders are still shown while Work loads")
        XCTAssertTrue(chooseDirectory.exists, "Home's selected folder is still set while Work loads")
        XCTAssertTrue(start.exists && !start.isEnabled, "Start Chat must be disabled while Work loads")
        shot("second group loading")
        XCTAssertTrue(weather.waitForExistence(timeout: 30) && blog.waitForExistence(timeout: 5),
                      "Work's server did not list weather and blog:\n\(app.debugDescription)")
        for hub in workHubs { _ = try await Self.fixture(hub, "/mock/delay?s=0") }
        // Both servers return the same paths. The request logs tell which group actually supplied them.
        let homeAfter = try await folderReads(h.a)
        let workAfter = try await folderReads(h.b) + folderReads(h.c)
        XCTAssertEqual(homeAfter, homeBefore, "Work's server asked Home for folders")
        XCTAssertGreaterThan(workAfter, workBefore, "neither Work hub was asked for the server's folders")

        try revealMachine(home, toRight: false)
        home.tap()
        XCTAssertTrue(weather.waitForExistence(timeout: 15) && blog.waitForExistence(timeout: 5), "Home's folders did not return")
        try revealMachine(work, toRight: true)
        for hub in workHubs { _ = try await Self.fixture(hub, "/mock/down?s=120") }
        work.tap()
        let unreachable = "连不上这台电脑所在的 Persona 服务器"
        let error = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@",
                                                                        "newChat.error", unreachable)).firstMatch
        XCTAssertTrue(error.waitForExistence(timeout: 45), "New Chat did not say Work's hub was unreachable:\n\(app.debugDescription)")
        XCTAssertFalse(weather.exists || blog.exists, "Home's recent folders are still shown after Work fails to load")
        XCTAssertTrue(chooseDirectory.exists, "Home's selected folder is still set after Work fails to load")
        XCTAssertTrue(start.exists && !start.isEnabled, "Start Chat must be disabled when Work is unreachable")
        shot("second group out of reach")

        directory.tap()
        XCTAssertTrue(app.navigationBars["目录"].waitForExistence(timeout: 10), "the directory browser did not open")
        let retry = app.buttons["dirBrowser.retry"].firstMatch
        XCTAssertTrue(retry.waitForExistence(timeout: 45), "the directory browser did not offer Retry:\n\(app.debugDescription)")
        XCTAssertTrue(retry.isHittable && retry.isEnabled, "Retry is unavailable in the directory browser")
        XCTAssertTrue(text(app, containing: unreachable).isHittable, "the directory browser does not say the hub is unreachable")
        shot("directory browser out of reach")
    }

    /// The hub the second group is on goes away: the group goes on through its other hub.
    @MainActor func testGroupMovesToItsOtherHub() throws {
        let h = try hubs()
        let app = launch(h, ["-tab", "settings", "-openHubs", "YES"])
        XCTAssertTrue(hubsPage(app).waitForExistence(timeout: 20), "no Hub Connection page:\n\(app.debugDescription)")
        let b = hubRow(app, h.b), c = hubRow(app, h.c)
        XCTAssertTrue(b.waitForExistence(timeout: 10) && c.exists)
        let deadline = Date.now.addingTimeInterval(15)
        while Date.now < deadline, !b.label.contains("在用"), !c.label.contains("在用") { usleep(300_000) }
        let onB = b.label.contains("在用")
        XCTAssertTrue(onB || c.label.contains("在用"), "neither of the second group's hubs is in use: \(b.label) / \(c.label)")
        let (down, other) = onB ? (h.b, c) : (h.c, b)
        _ = mock(down, "/mock/down?s=40")
        let moved = NSPredicate(format: "label CONTAINS '在用'")
        expectation(for: moved, evaluatedWith: other)
        waitForExpectations(timeout: 30)
        shot("moved")
        _ = mock(down, "/mock/down?s=0")
    }

    /// A rejected credential belongs to one group, not to the merged title while another group remains online (#1872).
    /// Both hubs of the work group refuse the device so its route cannot recover through the other member.
    @MainActor func testRevokedGroupSaysPairingExpiredAndOffersPairAgain() throws {
        let h = try hubs()
        let scheme = ProcessInfo.processInfo.environment["PERSONA_SCHEME"] ?? "light"
        let app = launch(h, ["-tab", "settings", "-openHubs", "YES", "-ui.scheme", scheme])
        defer { for hub in [h.b, h.c] { _ = mock(hub, "/mock/reject?s=0") } }
        XCTAssertTrue(hubsPage(app).waitForExistence(timeout: 20), "no Hub Connection page:\n\(app.debugDescription)")
        let home = hubRow(app, h.a), work = [hubRow(app, h.b), hubRow(app, h.c)]
        XCTAssertTrue(home.waitForExistence(timeout: 15) && work[0].waitForExistence(timeout: 15) && work[1].exists,
                      "not every hub is listed:\n\(app.debugDescription)")
        let groups = waitForGroups(app, 2, top: home)
        XCTAssertEqual(groups.count, 2, "B and C did not become one group: \(groups)\n\(app.debugDescription)")
        // Both groups in use before: what follows checks that only one of them stops.
        func inUse(_ row: XCUIElement) -> Bool { row.label.contains("在用") }
        let ready = Date.now.addingTimeInterval(15)
        while Date.now < ready, !(inUse(home) && work.contains(where: inUse)) { usleep(300_000) }
        XCTAssertTrue(inUse(home) && work.contains(where: inUse), "not both groups in use: \(home.label) / \(work.map { $0.label })")

        for hub in [h.b, h.c] { _ = mock(hub, "/mock/reject?s=30") }
        let stopped = Date.now.addingTimeInterval(10)
        while Date.now < stopped, work.contains(where: inUse) { usleep(300_000) }
        XCTAssertFalse(work.contains(where: inUse), "the rejected group stayed in use: \(work.map { $0.label })")
        XCTAssertTrue(inUse(home), "the other group was rejected too: \(home.label)")
        shot("revoked group header \(scheme)")
        let expired = text(app, containing: "配对已失效")
        let deadline = Date.now.addingTimeInterval(15)
        while Date.now < deadline, !expired.exists {
            app.swipeUp()
            _ = expired.waitForExistence(timeout: 1)
        }
        XCTAssertTrue(expired.exists, "the revoked group looks merely offline:\n\(app.debugDescription)")
        let repair = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'hubs.repair.'")).firstMatch
        XCTAssertTrue(repair.waitForExistence(timeout: 5), "no Pair Again for the revoked group:\n\(app.debugDescription)")
        shot("revoked group \(scheme)")
        repair.tap()
        XCTAssertTrue(app.navigationBars["连接 Persona 服务器"].waitForExistence(timeout: 5), "Pair Again did not open the pairing sheet")
    }

    /// A new device whose network can only reach a member hub pairs through `via`, reads center data, survives a cold
    /// relaunch through the saved member candidate, and moves to the center once the center is back and answers faster
    /// than the member (#19592, #25245).
    /// Start two fresh `scripts/mock/mock_hub.py` instances for every run, as docs/operations/testing.md says (center
    /// with `MOCK_HUB_ID=hub-center MOCK_PAIR_TOKEN=jp_mockpair MOCK_MESH_CENTER=hub-center` and `MOCK_MACHINE_NAMES`
    /// naming its `server` machine 「中心服务器」, the name this test looks for, and member with
    /// `MOCK_HUB_ID=hub-member MOCK_MESH_CENTER=hub-center MOCK_MESH_FORWARD=<center>`) and pass
    /// TEST_RUNNER_PERSONA_PAIR_CENTER / TEST_RUNNER_PERSONA_PAIR_MEMBER.
    @MainActor func testPairThroughMemberOnlyRoute() throws {
        let env = ProcessInfo.processInfo.environment
        guard let center = env["PERSONA_PAIR_CENTER"], let member = env["PERSONA_PAIR_MEMBER"] else {
            throw XCTSkip("needs center + forwarding member mock_hub.py (PERSONA_PAIR_CENTER, PERSONA_PAIR_MEMBER)")
        }
        let centerPort = try XCTUnwrap(URL(string: center)?.port).description
        let memberPort = try XCTUnwrap(URL(string: member)?.port).description
        let token = env["PERSONA_PAIR_TOKEN"] ?? "jp_mockpair"
        func encode(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! }
        let pairLink = "persona://pair?url=\(encode(center))&token=\(encode(token))&hub=hub-center&via=\(encode(member))"

        _ = mock(center, "/mock/down?s=180")
        defer { _ = mock(center, "/mock/down?s=0") }

        let app = XCUIApplication()
        app.launchArguments = ["--", "-openWelcome", "YES", "-openPairLink", pairLink,
                               "-openAgentsFresh", "YES", "-openChatsFresh", "YES", "-dev.openChat", "", "-tab", "dev"]
        app.launchPinned()
        dismissNotificationPrompt()

        // Pairing succeeded through the member and loaded the center's machines even while direct center access is down:
        // a scanned link ends on the engine step for the hub machine, under the name only the center gives it.
        let save = app.buttons["engine.save"]
        XCTAssertTrue(save.waitForExistence(timeout: 30),
                      "member-only pairing did not reach the engine step:\n\(app.debugDescription)")
        XCTAssertTrue(text(app, containing: "中心服务器").waitForExistence(timeout: 5),
                      "the engine step does not show the center's machine:\n\(app.debugDescription)")
        // It has no skip (EngineChoiceTests): confirm the preselected engine. It saves with PUT, so a write to the center
        // goes through the member as well.
        for _ in 0..<4 where !save.isHittable { app.collectionViews.firstMatch.swipeUp(velocity: .slow) }
        save.tap()
        XCTAssertTrue(save.waitForNonExistence(timeout: 15), "the engine step did not finish:\n\(app.debugDescription)")
        XCTAssertTrue(text(app, containing: "中心服务器").waitForExistence(timeout: 30),
                      "center data did not load after member-only pairing:\n\(app.debugDescription)")
        let hits = mock(member, "/mock/hits")["hits"] as? [String: Int] ?? [:]
        XCTAssertGreaterThanOrEqual(hits["POST /api/v1/auth/tokens"] ?? 0, 1,
                                    "pairing token exchange did not go through member hub: \(hits)")
        XCTAssertGreaterThanOrEqual(hits["GET /api/v1/ws"] ?? 0, 1, "the live connection did not go through member hub: \(hits)")
        XCTAssertTrue(hits.keys.contains { $0.hasPrefix("PUT /api/v1/machines/") && $0.hasSuffix("/engine") },
                      "the engine step's save did not go through member hub: \(hits)")
        shot("paired via member")

        // Cold relaunch without -openPairLink while center is still down: the saved mesh route reconnects via member.
        app.terminate()
        let relaunch = XCUIApplication()
        relaunch.launchArguments = ["--", "-tab", "settings", "-openHubs", "YES"]
        relaunch.launchPinned()
        dismissNotificationPrompt()
        XCTAssertTrue(hubsPage(relaunch).waitForExistence(timeout: 20),
                      "no Hub Connection page on cold relaunch:\n\(relaunch.debugDescription)")
        let centerRow = relaunch.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier BEGINSWITH 'hubs.hub.' AND label CONTAINS %@", centerPort)).firstMatch
        let memberRow = relaunch.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'hubs.mesh.hub-member' AND label CONTAINS %@", memberPort)).firstMatch
        XCTAssertTrue(centerRow.waitForExistence(timeout: 15), "paired center row missing:\n\(relaunch.debugDescription)")
        XCTAssertTrue(memberRow.waitForExistence(timeout: 15), "linked member row missing:\n\(relaunch.debugDescription)")
        let inUse = NSPredicate(format: "label CONTAINS '在用'")
        expectation(for: inUse, evaluatedWith: memberRow)
        waitForExpectations(timeout: 20)
        shot("cold start via member")

        // Center recovers and answers faster than member: the next connection takes center. Routing is RTT-first
        // (#25245, docs/protocol/multi-hub.md「Connections and routing」): coming back to the front, the app races the
        // member it last used against center and the faster verified one wins. On loopback both answer alike and the
        // app rightly stays on member, so member's own health answer is made two seconds late for this step.
        _ = mock(center, "/mock/down?s=0")
        _ = mock(member, "/mock/delay?s=2")
        defer { _ = mock(member, "/mock/delay?s=0") }
        XCUIDevice.shared.press(.home)
        sleep(2)
        relaunch.activate()
        expectation(for: inUse, evaluatedWith: centerRow)
        waitForExpectations(timeout: 30)
        // Only one route is in use: the member's row is gone (the mock center does not list its member) or not in use.
        XCTAssertFalse(memberRow.exists && memberRow.label.contains("在用"),
                       "member still in use next to center:\n\(relaunch.debugDescription)")
        shot("recovered to center")
    }
}
