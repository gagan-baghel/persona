import XCTest

/// The app captures every display frame of the handoff. XCTest reads the accumulated measurements after the reply,
/// work line, action bar and usage have settled, so a flash between accessibility snapshots still fails the test.
@MainActor
final class StreamingScrollTests: XCTestCase {
    private let tolerance = 2.0

    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    func testFollowingWhileAReplyStreams() throws {
        try run("assistant")
    }

    func testFollowingAnAgentAtWork() throws {
        try run("agent", split: true)
    }

    func testFollowingWhenTheClearComesFirst() throws {
        try run("clearFirst", late: true)
    }

    func testFollowingWhenTheAgentClearComesFirst() throws {
        try run("agentClearFirst", split: true, late: true)
    }

    func testFollowingARunningTurn() throws {
        try run("work", work: true)
    }

    func testReadingWhileAReplyStreams() throws {
        try run("assistant", reading: .history)
    }

    func testReadingHistoryWhenWorkFinishes() throws {
        try run("work", reading: .history, work: true)
    }

    func testReadingWhileAnAgentWorks() throws {
        try run("work", reading: .reply, work: true)
    }

    func testDragAwayWhileAReplyStreams() throws {
        try run("assistant", reading: .reply)
    }

    func testArrowWhileAReplyStreams() throws {
        let app = launch("assistant")
        try readOlder(app, depth: .history)
        try start(app)
        let arrow = app.buttons["Jump to Latest"].firstMatch
        XCTAssertTrue(arrow.waitForExistence(timeout: 5))
        arrow.tap()
        _ = try waitForState(app, "returned to the live reply") {
            $0["follows"] == "1" && $0["bottom"] == "1"
        }
        try finish(app, caseName: "arrow")
    }

    private enum Reading { case history, reply }

    private func run(_ scenario: String, reading: Reading? = nil, split: Bool = false,
                     late: Bool = false, work: Bool = false) throws {
        let app = launch(scenario)
        if reading == .history { try readOlder(app, depth: .history) }
        try start(app)
        if reading == .reply { try readOlder(app, depth: .reply) }
        let expectedMode = reading == nil ? "1" : "0"
        _ = try waitForState(app, "reached the requested scroll mode") {
            $0["follows"] == expectedMode && (reading != nil ? $0["mode"] == "reading" : $0["bottom"] == "1")
        }
        try finish(app, caseName: scenario + (reading.map { "-\($0)" } ?? ""),
                   reading: reading, split: split, late: late, work: work)
    }

    private func launch(_ scenario: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-streamScrollFixture", scenario, "-showScrollState", "YES", "-scrollTrace", "YES",
                               "-assistant.minimalReplies", "NO", "-AppleLanguages", "(en)"]
        app.launchPinned()
        return app
    }

    private func start(_ app: XCUIApplication) throws {
        let advance = app.buttons["stream-scroll.advance"]
        XCTAssertTrue(advance.waitForExistence(timeout: 15))
        _ = try waitUntil("fixture history is ready") { advance.isEnabled }
        advance.tap()
        _ = try waitUntil("live reply is ready") { advance.value as? String == "streaming" && advance.isEnabled }
    }

    private func readOlder(_ app: XCUIApplication, depth: Reading) throws {
        _ = try waitForState(app, "initial list has landed") { $0["bottom"] == "1" && $0["follows"] == "1" }
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.35, dy: 0.33))
        let to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.35, dy: 0.69))
        for _ in 0..<(depth == .history ? 2 : 1) {
            from.press(forDuration: 0.05, thenDragTo: to, withVelocity: .slow, thenHoldForDuration: 0.3)
        }
        _ = try waitForState(app, "released the list into reading mode") { $0["mode"] == "reading" && $0["bottom"] == "0" }
    }

    private func finish(_ app: XCUIApplication, caseName: String, reading: Reading? = nil, split: Bool = false,
                        late: Bool = false, work: Bool = false) throws {
        mark(caseName, "start")
        app.buttons["stream-scroll.advance"].tap()
        let result = try waitForState(app, "collected the final frame measurements", timeout: 15) { $0["settled"] == "1" }
        mark(caseName, "end")

        let values = result.sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value)" }.joined(separator: " ")
        print("STREAM-FRAMES \(caseName) \(values)")
        let attachment = XCTAttachment(string: values)
        attachment.name = "Stream handoff frame measurements"
        attachment.lifetime = .keepAlways
        add(attachment)

        func number(_ key: String) throws -> Double {
            let raw = try XCTUnwrap(result[key], "Missing \(key) in \(values)")
            let number = try XCTUnwrap(Double(raw), "Invalid \(key) in \(values)")
            XCTAssertTrue(number.isFinite, values)
            return number
        }

        let frames = try number("handoffFrames")
        XCTAssertGreaterThan(frames, 8, values)
        XCTAssertEqual(try number("missingListFrames"), 0, values)
        XCTAssertEqual(try number("startMends"), 0, values)
        XCTAssertEqual(try number("modeChanges"), 0, values)
        if late { XCTAssertGreaterThan(try number("lateFrames"), 0, values) }
        if work { XCTAssertEqual(try number("workCollapsed"), 1, values) }
        if let reading {
            XCTAssertEqual(result["mode"], "reading", values)
            XCTAssertEqual(try number("readingFrames"), frames, values)
            XCTAssertEqual(try number("anchorMissingFrames"), 0, values)
            XCTAssertLessThanOrEqual(try number("maxAnchorDrift"), tolerance, values)
            if reading == .reply {
                XCTAssertEqual(try number("readingLiveFrames"), frames, values)
            } else {
                XCTAssertEqual(try number("readingLiveFrames"), 0, values)
            }
        } else {
            XCTAssertEqual(result["follows"], "1", values)
            XCTAssertEqual(try number("replyBlankFrames"), 0, values)
            XCTAssertGreaterThan(try number("finalReplyFrames"), 0, values)
            XCTAssertEqual(try number("upwardReversals"), 0, values)
            XCTAssertLessThanOrEqual(try number("maxGapAfterStream"), tolerance, values)
            if split { XCTAssertGreaterThan(try number("splitParts"), 1, values) }
        }
    }

    private func mark(_ name: String, _ phase: String) {
        print(String(format: "STREAM %@ %@ %.3f", name, phase, Date.now.timeIntervalSince1970))
    }

    private func waitForState(_ app: XCUIApplication, _ description: String, timeout: TimeInterval = 10,
                              matching predicate: ([String: String]) -> Bool) throws -> [String: String] {
        let probe = app.staticTexts["chat.scrollState"].firstMatch
        var label = ""
        var fields: [String: String] = [:]
        let deadline = Date.now.addingTimeInterval(timeout)
        repeat {
            if probe.exists {
                label = probe.label
                fields = Dictionary(label.split(separator: " ").compactMap { field in
                    let pair = field.split(separator: "=", maxSplits: 1)
                    return pair.count == 2 ? (String(pair[0]), String(pair[1])) : nil
                }, uniquingKeysWith: { _, newer in newer })
                if predicate(fields) { return fields }
            }
            Thread.sleep(forTimeInterval: 0.15)
        } while Date.now < deadline
        return try XCTUnwrap(nil as [String: String]?, "Timed out waiting for \(description). Probe: \(label)")
    }

    private func waitUntil(_ description: String, _ condition: () -> Bool) throws -> Bool {
        let deadline = Date.now.addingTimeInterval(10)
        repeat {
            if condition() { return true }
            Thread.sleep(forTimeInterval: 0.15)
        } while Date.now < deadline
        return try XCTUnwrap(nil as Bool?, "Timed out waiting for \(description)")
    }
}
