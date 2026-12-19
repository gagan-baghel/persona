import Foundation
import XCTest
import PersonaTerminalVT

final class TerminalVTShadowObserverTests: XCTestCase {
    func testDisabledByDefaultEmitsNothing() throws {
        let terminal = try TerminalVT(cols: 20, rows: 2)
        let observer = TerminalVTShadowObserver { _ in XCTFail("disabled observer emitted metrics") }
        observer.observe(try terminal.snapshot(), legacyRows: [], legacyCursor: nil)
        observer.engineFailed()
        observer.reset()
    }

    func testAggregateCountsAcrossFullPartialAndCleanSnapshots() throws {
        typealias Shadow = TerminalVTShadowObserver
        var metrics: [Shadow.Metrics] = []
        let observer = Shadow(enabled: true) { metrics.append($0) }
        let terminal = try TerminalVT(cols: 6, rows: 2)
        let firstCursor = Shadow.Position(row: 0, col: 1)
        let a = Shadow.Cell(grapheme: "A", width: 1)
        let b = Shadow.Cell(grapheme: "B", width: 1)

        try terminal.feed(Data("A".utf8))
        observer.observe(try terminal.snapshot(), legacyRows: [[a], []], legacyCursor: firstCursor, legacyCols: 6)
        let first = try XCTUnwrap(metrics.last)
        XCTAssertEqual(first.comparedFrames, 1)
        XCTAssertEqual(first.comparedRows, 2)
        XCTAssertEqual(first.textMismatchedRows, 0)
        XCTAssertEqual(first.widthMismatchedRows, 0)
        XCTAssertEqual(first.cursorVisibilityMismatches, 0)
        XCTAssertEqual(first.cursorPositionMismatches, 0)

        try terminal.feed(Data("\u{1B}[2;1HB".utf8))
        let partial = try terminal.snapshot()
        XCTAssertEqual(partial.dirtyKind, .partial)
        observer.observe(
            partial,
            legacyRows: [[Shadow.Cell(grapheme: "Z", width: 1)], [Shadow.Cell(grapheme: "B", width: 2)]],
            legacyCursor: firstCursor,
            legacyCols: 6
        )
        let second = try XCTUnwrap(metrics.last)
        XCTAssertEqual(second.comparedFrames, 2)
        XCTAssertEqual(second.comparedRows, 4)
        XCTAssertEqual(second.textMismatchedRows, 1)
        XCTAssertEqual(second.widthMismatchedRows, 1)
        XCTAssertEqual(second.cursorVisibilityMismatches, 0)
        XCTAssertEqual(second.cursorPositionMismatches, 1)

        let clean = try terminal.snapshot()
        XCTAssertEqual(clean.dirtyKind, .none)
        observer.observe(clean, legacyRows: [[a], [b]], legacyCursor: nil, legacyCols: 6)
        let third = try XCTUnwrap(metrics.last)
        XCTAssertEqual(third.comparedFrames, 3)
        XCTAssertEqual(third.comparedRows, 6)
        XCTAssertEqual(third.textMismatchedRows, 1)
        XCTAssertEqual(third.widthMismatchedRows, 1)
        XCTAssertEqual(third.cursorVisibilityMismatches, 1)
        XCTAssertEqual(third.cursorPositionMismatches, 1)
        XCTAssertEqual(third.geometryMismatches, 0)

        observer.engineFailed()
        let failure = try XCTUnwrap(metrics.last)
        XCTAssertEqual(failure.comparedFrames, third.comparedFrames)
        XCTAssertEqual(failure.comparedRows, third.comparedRows)
        XCTAssertEqual(failure.engineFailures, 1)
        observer.observe(clean, legacyRows: [[a], [b]], legacyCursor: nil, legacyCols: 6)
        XCTAssertEqual(metrics.count, 4, "a clean snapshot cannot restore a discarded viewport")

        try terminal.reset()
        observer.observe(try terminal.snapshot(), legacyRows: [[], []], legacyCursor: .init(row: 0, col: 0), legacyCols: 5)
        let resized = try XCTUnwrap(metrics.last)
        XCTAssertEqual(resized.geometryMismatches, 1)
        XCTAssertEqual(resized.engineFailures, 1)
    }

    func testMetricsContainOnlyCountsAndIgnoreDifferentTerminalTextAndURLs() throws {
        typealias Shadow = TerminalVTShadowObserver
        var results: [[String: Int]] = []
        for (text, path) in [("sample-one", "link-one"), ("different-sample", "another-link")] {
            let terminal = try TerminalVT(cols: 20, rows: 2)
            let url = "https://example.com/\(path)"
            try terminal.feed(Data("\u{1B}]8;;\(url)\u{1B}\\\(text)\u{1B}]8;;\u{1B}\\".utf8))
            let snapshot = try terminal.snapshot()
            XCTAssertEqual(snapshot.hyperlinks, [url])
            XCTAssertEqual(snapshot.dirtyRows[0].cells.prefix(text.count).map(\.grapheme).joined(), text)

            let observer = Shadow(enabled: true) { metrics in
                var counts: [String: Int] = [:]
                for field in Mirror(reflecting: metrics).children {
                    guard let label = field.label, let count = field.value as? Int else {
                        return XCTFail("observer emitted a non-count field")
                    }
                    counts[label] = count
                }
                results.append(counts)
            }
            observer.observe(snapshot, legacyRows: [[], []], legacyCursor: .init(row: 0, col: text.count), legacyCols: 20)
        }
        XCTAssertEqual(results.count, 2)
        let counts = try XCTUnwrap(results.first)
        XCTAssertEqual(counts, results.last)
        XCTAssertEqual(counts["comparedFrames"], 1)
        XCTAssertEqual(counts["textMismatchedRows"], 1)
        XCTAssertEqual(counts["appearanceMismatchedRows"], 1)
    }
}
