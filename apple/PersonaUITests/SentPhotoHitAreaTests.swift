import XCTest

/// A photo you sent takes taps only on its own box in the chat (#18234). Its thumbnail is drawn filling the box
/// (`ChatThumbnail`, `scaledToFill`) and cut to it; a very tall or very wide picture's thumbnail is laid out far past the
/// box, and a clip limits only what is drawn: the tall photo's button took taps over the messages and the photo below
/// it, and the wide one's reached the screen's left edge (as the + panel's grid did, #3702). VoiceOver's frame for the
/// button was the picture's whole size too.
/// A photo alone in its message keeps its shape in a 240 pt box, between 1:2 and 2:1 (`MessagePictureLayout`, #23286),
/// so the three are not on the screen at once: each is found by its box and brought on screen in turn.
/// MOCK_SENT_SHAPES=1: the blog conversation ends with three photos sent one after another, each a message of its own: a
/// tall (1000 × 4800), a wide (4800 × 1000) and a square (1932 × 1932) made-up picture, each with a color of its own at its
/// middle (`SENT_SHAPE_COLORS` in the mock), which is what the viewer shows at the middle of the screen.
///   PORT=18831 MOCK_SENT_SHAPES=1 python3 scripts/mock/mock_hub.py &
///   TEST_RUNNER_PERSONA_MOCK_HUB=http://127.0.0.1:18831 xcodebuild test … -only-testing:PersonaUITests/SentPhotoHitAreaTests
/// `TEST_RUNNER_PERSONA_SHOTS=<dir>` also writes the screenshots there; for dark ones, `xcrun simctl ui <udid> appearance
/// dark` and `TEST_RUNNER_PERSONA_LOOK=dark`.
final class SentPhotoHitAreaTests: XCTestCase {
    private var hub = ""
    /// The simulator's look (`TEST_RUNNER_PERSONA_LOOK`, set with `simctl ui <udid> appearance` before the run): the app
    /// follows it (`-ui.scheme system`), so it keeps its icon and the system's "You have changed the icon" alert never
    /// comes up over the chat (a `-ui.scheme light|dark` launch switches the icon).
    private let look = ProcessInfo.processInfo.environment["PERSONA_LOOK"] ?? "light"
    private let blog = "studio/a1f3c2d4-0000-4000-8000-000000000003"
    /// The photos in the order they were sent, with the color at each picture's middle and the box it is drawn in: its
    /// shape held at 1:2, at 2:1, and the square, in 240 pt.
    private static let photos: [(name: String, rgb: [Int], box: CGSize)] = [
        ("tall", [13, 148, 136], CGSize(width: 120, height: 240)),
        ("wide", [37, 99, 235], CGSize(width: 240, height: 120)),
        ("square", [234, 88, 12], CGSize(width: 240, height: 240)),
    ]
    /// Where on a box the map taps, as fractions of its sides: the middle and near each corner.
    private static let spots: [CGVector] = [
        CGVector(dx: 0.5, dy: 0.5), CGVector(dx: 0.12, dy: 0.12), CGVector(dx: 0.88, dy: 0.12),
        CGVector(dx: 0.12, dy: 0.88), CGVector(dx: 0.88, dy: 0.88),
    ]

    override func setUpWithError() throws {
        guard let h = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_SENT_SHAPES=1 (PERSONA_MOCK_HUB)")
        }
        hub = h
        // Every tap is checked and listed: one that goes elsewhere doesn't hide what the rest of the map finds.
        continueAfterFailure = true
    }

    /// Each photo's button is as large as its box; a tap anywhere on a box opens that photo and no other; a tap beside a
    /// box, where a tall or wide picture's thumbnail used to reach, opens none.
    @MainActor func testATapOpensThePhotoUnderTheFinger() throws {
        let app = open()
        var wrong: [String] = []
        for (i, photo) in Self.photos.enumerated() {
            let tile = try photoTile(app, i)
            for spot in Self.spots {
                let opened = tapAndSee(app, CGPoint(x: tile.minX + tile.width * spot.dx, y: tile.minY + tile.height * spot.dy))
                if opened != photo.name {
                    wrong.append("a tap on the \(photo.name) photo at (\(spot.dx), \(spot.dy)) opened \(opened ?? "nothing")")
                }
            }
            // Beside the box, inside what the picture's thumbnail used to cover: the message under the tall photo, the
            // row's empty side left of the wide one, and the message right above the square one.
            let (what, point): (String, CGPoint) = switch i {
            case 0: ("on the message under the tall photo", CGPoint(x: tile.midX, y: tile.maxY + 24))
            case 1: ("left of the wide photo", CGPoint(x: tile.minX - 60, y: tile.midY))
            default: ("on the message above the square photo", CGPoint(x: tile.midX, y: tile.minY - 24))
            }
            if let opened = tapAndSee(app, point, wait: 3) { wrong.append("a tap \(what) opened the \(opened) photo") }
        }
        XCTAssertTrue(wrong.isEmpty, "taps that went elsewhere:\n" + wrong.joined(separator: "\n"))
    }

    /// The chat with the tall photo, then what a tap on the message under it and one on the middle of the wide photo bring
    /// up (nothing; the wide photo), in the simulator's look (run it light and dark).
    @MainActor func testShots() throws {
        let app = open()
        let tall = try photoTile(app, 0)
        shot(app, "sent-photos-\(look)")
        let under = tapAndSee(app, CGPoint(x: tall.midX, y: tall.maxY + 24), wait: 3, shot: "tap-message-under-tall-photo-\(look)")
        XCTAssertNil(under, "a tap on the message under the tall photo (\(look))")
        let wide = try photoTile(app, 1)
        let opened = tapAndSee(app, CGPoint(x: wide.midX, y: wide.midY), shot: "tap-wide-photo-\(look)")
        XCTAssertEqual(opened, "wide", "a tap on the middle of the wide photo (\(look))")
        app.terminate()
    }

    // MARK: Helpers

    @MainActor private func open() -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // No chat or picture kept from an earlier run: a mock with other pictures in this conversation (another
        // test's, a screenshot run's) left tiles where the map taps beside the photos.
        app.launchArguments = ["-pairURL", pair, "-tab", "dev", "-openSession", blog, "-ui.scheme", "system",
                               "-openChatsFresh", "YES", "-openImagesFresh", "YES"]
        app.launchPinned()
        return app
    }

    /// Photo `i`'s box as the element tree has it, on screen clear of the top bar and the composer: the sent photos'
    /// button whose frame is that photo's box (one larger than its box, as a thumbnail laid out past it made it, is no
    /// match). Drags the chat down while it is not laid out yet (the tall one, the oldest, is above where the chat opens;
    /// the others are below it) or is under the top bar, up while it is under the composer.
    @MainActor private func photoTile(_ app: XCUIApplication, _ i: Int) throws -> CGRect {
        let box = Self.photos[i].box
        let buttons = app.buttons.matching(identifier: "sent-photo-0")
        XCTAssertTrue(waitUntil(30) { buttons.count >= 1 }, "no sent photo in the chat:\n\(app.debugDescription)")
        let window = app.windows.firstMatch.frame
        let top = window.minY + 140, bottom = window.maxY - 160 // clear of the top bar and the composer
        let find = { buttons.allElementsBoundByIndex.map(\.frame).first { abs($0.width - box.width) <= 1 && abs($0.height - box.height) <= 1 } }
        var frame: CGRect?
        for _ in 0..<8 {
            frame = find()
            let by: CGFloat
            if let f = frame {
                if f.minY >= top, f.maxY <= bottom { break }
                by = f.minY < top ? top - f.minY + 20 : bottom - f.maxY - 20
            } else {
                by = i == 0 ? 200 : -200
            }
            let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.5))
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: by)), withVelocity: .slow, thenHoldForDuration: 0.5)
            _ = waitUntil(3) { find() != nil }
        }
        guard var f = frame else {
            throw Missing(photo: Self.photos[i].name, frames: buttons.allElementsBoundByIndex.map(\.frame), tree: app.debugDescription)
        }
        // A tap while the list still glides lands somewhere else: wait until the photo stops moving.
        _ = waitUntil(5) {
            guard let now = find() else { return false }
            defer { f = now }
            return now == f
        }
        XCTAssertTrue(f.minY >= top && f.maxY <= bottom && f.minX >= 0 && f.maxX <= window.maxX,
                      "the \(Self.photos[i].name) photo's box is not on screen: \(f)")
        return f
    }

    /// Taps `point` (in the window) and returns the photo the viewer opened on, if one opened, and closes it. `shot`:
    /// the screen as the tap left it (the viewer, or the chat when none opened).
    @MainActor private func tapAndSee(_ app: XCUIApplication, _ point: CGPoint, wait: TimeInterval = 8, shot name: String? = nil) -> String? {
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: point.x, dy: point.y)).tap()
        let close = app.buttons["viewer-close"]
        guard close.waitForExistence(timeout: wait) else {
            if let name { shot(app, name) }
            return nil
        }
        var seen: String?
        var middle: [Int] = []
        // The zoom transition first, then the picture decoded: its middle at the middle of the screen.
        _ = waitUntil(15) {
            (seen, middle) = self.pictureAtMiddle(app)
            return seen != nil
        }
        if let name { shot(app, name) }
        if seen == nil { shot(app, "viewer-unrecognized-\(Int(point.x))-\(Int(point.y))") }
        close.tap()
        _ = close.waitForNonExistence(timeout: 8)
        return seen ?? "a viewer with none of the three pictures (\(middle) at its middle)"
    }

    /// Which of the photos the middle of the screen shows: the one whose color is close to the pixels there, if any, and
    /// the color there.
    @MainActor private func pictureAtMiddle(_ app: XCUIApplication) -> (String?, [Int]) {
        let image = app.screenshot().image
        guard let cg = image.cgImage else { return (nil, []) }
        let window = app.windows.firstMatch.frame
        let scale = CGFloat(cg.width) / window.width
        let n = 8 // a small square of pixels, averaged
        var px = [UInt8](repeating: 0, count: n * n * 4)
        guard let ctx = CGContext(data: &px, width: n, height: n, bitsPerComponent: 8, bytesPerRow: n * 4,
                                  space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
        else { return (nil, []) }
        let x = window.midX * scale - CGFloat(n) / 2, y = window.midY * scale - CGFloat(n) / 2
        ctx.draw(cg, in: CGRect(x: -x, y: -(CGFloat(cg.height) - y - CGFloat(n)), width: CGFloat(cg.width), height: CGFloat(cg.height)))
        var mean = [0, 0, 0]
        for i in stride(from: 0, to: px.count, by: 4) { for c in 0..<3 { mean[c] += Int(px[i + c]) } }
        mean = mean.map { $0 / (n * n) }
        let nearest = Self.photos.min { distance($0.rgb, mean) < distance($1.rgb, mean) }
        guard let nearest, distance(nearest.rgb, mean) < 90 else { return (nil, mean) }
        return (nearest.name, mean)
    }

    private struct Missing: Error {
        var photo: String
        var frames: [CGRect]
        var tree: String
    }

    private func distance(_ a: [Int], _ b: [Int]) -> Int { zip(a, b).map { abs($0 - $1) }.reduce(0, +) }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
        }
    }

    private func waitUntil(_ timeout: TimeInterval, _ ok: @escaping () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if ok() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.3))
        }
        return false
    }
}
