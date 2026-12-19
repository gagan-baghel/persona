import Foundation
import XCTest
import PersonaTerminalVT

final class RecordedTerminalReplayTests: XCTestCase {
    func testThreeRecordedFramesRestoreTextWidthsAndCursor() throws {
        let root = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // PersonaTerminalVTTests
            .deletingLastPathComponent() // Tests
            .deletingLastPathComponent() // PersonaTerminalVT
            .deletingLastPathComponent() // Packages
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // repository root
        let data = try Data(contentsOf: root.appending(path: "spec/fixtures/terminal/recorded.json"))
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let fixture = try decoder.decode(Fixture.self, from: data)
        XCTAssertEqual(fixture.schemaVersion, 1)
        XCTAssertEqual(fixture.kind, "grid")

        let recording = try XCTUnwrap(fixture.cases.first)
        XCTAssertEqual(fixture.cases.count, 1)
        let frames = recording.input.frames
        let steps = recording.expected.steps
        XCTAssertEqual(frames.count, 3)
        XCTAssertEqual(steps.count, frames.count)
        let terminal = try TerminalVT(cols: recording.input.cols, rows: recording.input.rows, maxScrollback: 1000)
        var viewport: [Int: TerminalVTRow] = [:]
        for (index, pair) in zip(frames, steps).enumerated() {
            let (frame, expected) = pair
            if let reset = frame.reset {
                try terminal.resize(cols: reset.cols, rows: reset.rows)
                try terminal.reset()
            }
            try terminal.feed(frame.base64)
            let snapshot = try terminal.snapshot()
            if snapshot.dirtyKind == .full { viewport.removeAll() }
            for row in snapshot.dirtyRows { viewport[row.index] = row }

            let context = "recorded.json frame \(index + 1)"
            XCTAssertEqual(snapshot.cols, expected.cols, context)
            XCTAssertEqual(snapshot.rows, expected.rows, context)
            XCTAssertEqual(snapshot.cursor.col, expected.cursor.col, context)
            XCTAssertEqual(snapshot.cursor.row, expected.cursor.row, context)
            XCTAssertEqual(snapshot.cursor.visible, expected.cursor.visible, context)
            XCTAssertEqual(viewport.count, expected.rows, context)

            var wideCells: [[Int]] = []
            for rowIndex in 0..<expected.rows {
                let row = try XCTUnwrap(viewport[rowIndex], context)
                XCTAssertEqual(row.cells.count, expected.rowLengths[rowIndex], context)
                var text = ""
                for cell in row.cells {
                    if cell.width != 1 { wideCells.append([rowIndex, cell.col, cell.width]) }
                    if cell.width == 0 {
                        text.append("\u{FFF0}") // The shared fixture's wide continuation marker.
                    } else {
                        text.append(cell.grapheme.isEmpty ? " " : cell.grapheme)
                    }
                }
                XCTAssertEqual(Array(text.utf8), Array(expected.text[rowIndex].utf8), "\(context), row \(rowIndex)")
            }
            XCTAssertEqual(wideCells, expected.wideCells, context)
        }
    }
}

private struct Fixture: Decodable {
    let schemaVersion: Int
    let kind: String
    let cases: [Recording]

    struct Recording: Decodable {
        let input: Input
        let expected: Expected
    }

    struct Input: Decodable {
        let cols: Int
        let rows: Int
        let frames: [Frame]
    }

    struct Frame: Decodable {
        let base64: Data
        let reset: Size?
    }

    struct Size: Decodable {
        let cols: Int
        let rows: Int
    }

    struct Expected: Decodable {
        let steps: [Step]
    }

    struct Step: Decodable {
        let cols: Int
        let rows: Int
        let cursor: Cursor
        let rowLengths: [Int]
        let text: [String]
        let wideCells: [[Int]]
    }

    struct Cursor: Decodable {
        let col: Int
        let row: Int
        let visible: Bool
    }
}
