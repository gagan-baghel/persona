import Foundation
import XCTest
import PersonaTerminalVT

final class TerminalVTFixtureParityTests: XCTestCase {
    private let fixtures = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appending(path: "spec/fixtures/terminal")

    func testNativeGridParity() throws {
        let files = ["grid": 22, "recorded": 1, "scroll_detection": 14, "styles": 4]
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        var caseDeltas: [String: [Int: [String]]] = [:]
        var exactCases = 0
        var displayExactCases = 0
        var exactFrames = 0
        var displayExactFrames = 0
        var frames = 0
        for (file, count) in files.sorted(by: { $0.key < $1.key }) {
            let data = try Data(contentsOf: fixtures.appending(path: "\(file).json"))
            let suite = try decoder.decode(GridFixtures.self, from: data)
            XCTAssertEqual(suite.schemaVersion, 1)
            XCTAssertEqual(suite.kind, "grid")
            XCTAssertEqual(suite.cases.count, count)
            var fileExact = 0
            for fixture in suite.cases {
                let input = fixture.input
                let terminal = try TerminalVT(cols: max(input.cols, 1), rows: max(input.rows, 1))
                var viewport = NativeViewport()
                var differences: [Int: [String]] = [:]
                var displayExact = true
                XCTAssertEqual(input.frames.count, fixture.expected.steps.count)
                for (index, pair) in zip(input.frames, fixture.expected.steps).enumerated() {
                    let (frame, expected) = pair
                    if let reset = frame.reset {
                        try terminal.resize(cols: max(reset.cols, 1), rows: max(reset.rows, 1))
                        try terminal.reset()
                    }
                    try terminal.feed(frame.bytes)
                    let snapshot = try terminal.snapshot()
                    viewport.apply(snapshot)
                    let fields = try viewport.differences(from: expected, snapshot: snapshot)
                    if fields.isEmpty {
                        exactFrames += 1
                    } else {
                        differences[index + 1] = fields
                        print("Native terminal fixture \(file)/\(fixture.name) frame \(index + 1): \(fields.joined(separator: ", "))")
                    }
                    if fields.allSatisfy({ $0 == "row_lengths" }) { displayExactFrames += 1 }
                    else { displayExact = false }
                    frames += 1
                }
                if differences.isEmpty { fileExact += 1 }
                else { caseDeltas[fixture.name] = differences }
                if displayExact { displayExactCases += 1 }
            }
            exactCases += fileExact
            print("Native terminal fixtures \(file).json: \(fileExact) exact, \(count - fileExact) delta")
        }
        XCTAssertEqual(exactCases + caseDeltas.count, 41)
        print("Native terminal fixtures: \(exactCases) exact, \(caseDeltas.count) delta; \(exactFrames)/\(frames) exact frames")
        print("Native terminal display parity: \(displayExactCases)/41 exact cases and \(displayExactFrames)/\(frames) exact frames")
        XCTAssertEqual(caseDeltas, Self.expectedDeltas)
    }

    func testNativeSemanticsForKnownLegacyQuirks() throws {
        let edge = try TerminalVT(cols: 4, rows: 2)
        try edge.feed(Data("abcd中X".utf8)) // i18n-ignore
        var screen = NativeViewport()
        let wrapped = try edge.snapshot()
        screen.apply(wrapped)
        XCTAssertEqual(screen.rows.map(\.text), ["abcd", "中\u{FFF0}X "]) // i18n-ignore
        XCTAssertEqual(wrapped.cursor.row, 1)

        let alternate = try TerminalVT(cols: 8, rows: 2)
        try alternate.feed(Data("ab".utf8))
        screen.apply(try alternate.snapshot())
        try alternate.feed(Data("\u{1B}[?1049h\u{1B}[HX".utf8))
        let entered = try alternate.snapshot()
        screen.apply(entered)
        XCTAssertTrue(entered.isAltScreen)
        XCTAssertEqual(screen.rows.first?.text, "X       ")
        try alternate.feed(Data("\u{1B}[?1049lY".utf8))
        let restored = try alternate.snapshot()
        screen.apply(restored)
        XCTAssertFalse(restored.isAltScreen)
        XCTAssertEqual(screen.rows.first?.text, "abY     ")

        let erase = try TerminalVT(cols: 6, rows: 1)
        try erase.feed(Data("中文\u{1B}[1;2H\u{1B}[X".utf8)) // i18n-ignore
        screen.apply(try erase.snapshot())
        XCTAssertEqual(screen.rows.first?.widths, [[0, 2, 2], [0, 3, 0]])
        XCTAssertEqual(screen.rows.first?.text, "  文\u{FFF0}  ") // i18n-ignore

        let utf8 = try TerminalVT(cols: 8, rows: 1)
        try utf8.feed(Data([0xE4]))
        screen.apply(try utf8.snapshot())
        XCTAssertEqual(screen.rows.first?.text, "        ")
        try utf8.feed(Data([0xB8, 0xAD]))
        screen.apply(try utf8.snapshot())
        XCTAssertEqual(screen.rows.first?.text, "中\u{FFF0}      ") // i18n-ignore
    }

    func testIsolatedHerdrCaptureWhenProvided() throws {
        guard let path = ProcessInfo.processInfo.environment["PERSONA_TERMINAL_VT_HERDR_CAPTURE"] else {
            throw XCTSkip("Set PERSONA_TERMINAL_VT_HERDR_CAPTURE to the isolated sample replay")
        }
        let recording = try String(contentsOfFile: path, encoding: .utf8)
        let decoder = JSONDecoder()
        let frames = try recording.split(separator: "\n").map { try decoder.decode(CapturedFrame.self, from: Data($0.utf8)) }
        XCTAssertEqual(frames.count, 3)
        XCTAssertEqual(frames.map(\.full), [true, false, false])
        let first = try XCTUnwrap(frames.first)
        let terminal = try TerminalVT(cols: first.width, rows: first.height)
        var screen = NativeViewport()
        let expectedRows = [
            ["PHASE3B-RED", "wide: 中─", "", "", "", ""], // i18n-ignore
            ["PHASE3B-RED", "wide: 中─", "link", "", "", ""], // i18n-ignore
            ["PHASE3B-RED", "wide: 新─", "link", "final", "", ""], // i18n-ignore
        ]
        for (index, frame) in frames.enumerated() {
            XCTAssertEqual(frame.width, 24)
            XCTAssertEqual(frame.height, 6)
            if frame.full {
                try terminal.resize(cols: frame.width, rows: frame.height)
                try terminal.reset()
            }
            try terminal.feed(frame.bytes)
            let snapshot = try terminal.snapshot()
            screen.apply(snapshot)
            XCTAssertFalse(snapshot.isAltScreen)
            XCTAssertEqual(screen.rows.map(\.plainText), expectedRows[index])
            XCTAssertEqual(screen.rows[0].cells.first?.style["fg"] as? [String: Int], ["indexed": 1])
            XCTAssertEqual(screen.rows[1].cells[6].width, 2)
            if index > 0 {
                XCTAssertEqual(screen.rows[2].cells.prefix(4).compactMap { $0.style["link"] as? String },
                               Array(repeating: "https://example.com/docs", count: 4))
            }
        }
        print("Isolated herdr sample: 3 exact rendered frames (1 initial, 2 redraws)")
    }

    // The fixtures describe the Legacy implementation. Pin the observed native differences separately.
    private static let wrapDelta = ["cursor_position", "text", "row_lengths", "wide_cells"]
    private static let cursorTextLength = ["cursor_position", "text", "row_lengths"]
    private static let expectedDeltas = [
        "alternate_screen_is_ignored": [2: cursorTextLength],
        "combining_across_frames": [2: ["text"], 3: ["text"], 4: ["text"]],
        "control_characters": [5: ["cursor_position", "text"]],
        "erase_and_overwrite": [3: wrapDelta, 4: wrapDelta, 5: ["text", "row_lengths", "wide_cells", "style_runs"]],
        "erase_wide_half_is_literal": [2: ["text", "wide_cells"]],
        "grapheme_widths_in_grid": [1: wrapDelta],
        "insert_delete_characters": [3: ["row_lengths"], 4: ["row_lengths"]],
        "minimum_grid_size": [1: cursorTextLength],
        "osc_bel_and_escape_termination": [1: cursorTextLength],
        "right_edge_does_not_wrap": [1: wrapDelta, 2: wrapDelta],
        "sgr_colon_and_clamp": [1: ["style_runs"]],
        "sgr_flags_and_resets": [3: ["style_runs"]],
        "utf8_replacement_per_frame": [1: cursorTextLength, 2: wrapDelta],
        "wide_redraw_in_place": [2: ["row_lengths"]],
    ]
}

private struct NativeViewport {
    struct Row {
        let index: Int
        let cells: [Cell]

        var text: String { cells.map { $0.width == 0 ? "\u{FFF0}" : $0.grapheme.isEmpty ? " " : $0.grapheme }.joined() }
        var plainText: String {
            cells.filter { $0.width > 0 }.map { $0.grapheme.isEmpty ? " " : $0.grapheme }.joined()
                .replacingOccurrences(of: " +$", with: "", options: .regularExpression)
        }
        var widths: [[Int]] { cells.compactMap { $0.width == 1 ? nil : [index, $0.col, $0.width] } }
        // Unwritten native cells have no grapheme. Their physical allocation is the whole viewport.
        var occupiedLength: Int {
            (cells.lastIndex { !$0.grapheme.isEmpty || $0.width != 1 || !$0.style.isEmpty } ?? -1) + 1
        }

        func styleRuns() throws -> [JSONObject] {
            var result: [JSONObject] = []
            var start = 0
            while start < cells.count {
                let style = cells[start].style
                let encoded = try encode(style)
                var end = start + 1
                while end < cells.count, try encode(cells[end].style) == encoded { end += 1 }
                if !style.isEmpty { result.append(["row": index, "from": start, "to": end, "style": style]) }
                start = end
            }
            return result
        }
    }

    struct Cell {
        let col: Int
        let width: Int
        let grapheme: String
        let style: JSONObject

        init(_ cell: TerminalVTCell, in snapshot: TerminalVTSnapshot) {
            col = cell.col
            width = cell.width
            grapheme = cell.grapheme
            func color(_ color: TerminalVTColor) -> JSONObject? {
                switch color {
                case .default: nil
                case .palette(let index): ["indexed": Int(index)]
                case .rgb(let red, let green, let blue): ["rgb": [Int(red), Int(green), Int(blue)]]
                }
            }
            var style: JSONObject = [:]
            style["fg"] = color(cell.foreground)
            style["bg"] = color(cell.background)
            style["link"] = snapshot.hyperlink(for: cell)
            let flags: [(String, TerminalVTStyleFlags)] = [
                ("bold", .bold), ("dim", .faint), ("italic", .italic), ("inverse", .inverse), ("hidden", .invisible),
                ("strike", .strikethrough), ("blink", .blink), ("overline", .overline),
            ]
            for (name, flag) in flags where cell.flags.contains(flag) { style[name] = true }
            if cell.underline != .none { style["underline"] = true }
            if cell.underline != .none && cell.underline != .single { style["underline_variant"] = cell.underline.rawValue }
            self.style = style
        }
    }

    private(set) var rows: [Row] = []

    mutating func apply(_ snapshot: TerminalVTSnapshot) {
        if snapshot.dirtyKind == .full {
            XCTAssertEqual(snapshot.dirtyRows.map(\.index), Array(0..<snapshot.rows))
            rows = Array(repeating: Row(index: 0, cells: []), count: snapshot.rows)
        }
        XCTAssertEqual(rows.count, snapshot.rows)
        for row in snapshot.dirtyRows {
            XCTAssertEqual(row.cells.count, snapshot.cols)
            rows[row.index] = Row(index: row.index, cells: row.cells.map { Cell($0, in: snapshot) })
        }
    }

    func differences(from expected: GridFixtures.Step, snapshot: TerminalVTSnapshot) throws -> [String] {
        var fields: [String] = []
        if snapshot.cols != expected.cols || snapshot.rows != expected.rows { fields.append("geometry") }
        if snapshot.cursor.col != expected.cursor.col || snapshot.cursor.row != expected.cursor.row { fields.append("cursor_position") }
        if snapshot.cursor.visible != expected.cursor.visible { fields.append("cursor_visibility") }
        if rows.map({ Array($0.text.utf8) }) != expected.text.map({ Array($0.utf8) }) { fields.append("text") }
        if rows.map(\.occupiedLength) != expected.rowLengths { fields.append("row_lengths") }
        if rows.flatMap(\.widths) != expected.wideCells { fields.append("wide_cells") }
        if try encode(rows.flatMap { try $0.styleRuns() }) != encode(expected.styleRuns.map(\.value)) { fields.append("style_runs") }
        return fields
    }
}

private struct CapturedFrame: Decodable {
    let full: Bool
    let width: Int
    let height: Int
    let bytes: Data
}

private struct GridFixtures: Decodable {
    let schemaVersion: Int
    let kind: String
    let cases: [Fixture]

    struct Fixture: Decodable {
        let name: String
        let input: Input
        let expected: Expected
    }

    struct Input: Decodable {
        let cols: Int
        let rows: Int
        let frames: [Frame]
    }

    struct Frame: Decodable {
        let vt: String?
        let base64: Data?
        let reset: Size?

        var bytes: Data {
            get throws {
                XCTAssertNotEqual(vt == nil, base64 == nil)
                return try XCTUnwrap(base64 ?? vt.map { Data($0.utf8) })
            }
        }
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
        let styleRuns: [StyleRun]
    }

    struct Cursor: Decodable {
        let col: Int
        let row: Int
        let visible: Bool
    }

    struct StyleRun: Decodable {
        let row: Int
        let from: Int
        let to: Int
        let style: Style

        var value: JSONObject { ["row": row, "from": from, "to": to, "style": style.value] }
    }

    // Decode every style field without conflating numbers, flags, and URLs.
    struct Style: Decodable {
        let value: JSONObject

        private struct Key: CodingKey {
            let stringValue: String
            let intValue: Int? = nil
            init(stringValue: String) { self.stringValue = stringValue }
            init?(intValue: Int) { return nil }
        }

        private struct Color: Decodable {
            let indexed: Int?
            let rgb: [Int]?

            var value: JSONObject {
                if let indexed { return ["indexed": indexed] }
                if let rgb { return ["rgb": rgb] }
                return [:]
            }
        }

        init(from decoder: any Decoder) throws {
            let container = try decoder.container(keyedBy: Key.self)
            var fields: JSONObject = [:]
            for key in container.allKeys {
                switch key.stringValue {
                case "fg", "bg": fields[key.stringValue] = try container.decode(Color.self, forKey: key).value
                case "link": fields[key.stringValue] = try container.decode(String.self, forKey: key)
                default: fields[key.stringValue] = try container.decode(Bool.self, forKey: key)
                }
            }
            value = fields
        }
    }
}

private typealias JSONObject = [String: Any]

private func encode(_ value: Any) throws -> Data {
    try JSONSerialization.data(withJSONObject: value, options: [.sortedKeys, .fragmentsAllowed])
}
