import Foundation
import XCTest
import PersonaTerminalVT

final class TerminalVTTests: XCTestCase {
    func testLifecycleAndSnapshotOwnership() throws {
        var terminal: TerminalVT? = try TerminalVT(cols: 20, rows: 10)
        weak var released: TerminalVT?
        released = terminal
        let initial = try XCTUnwrap(terminal).snapshot()
        XCTAssertEqual(initial.dirtyKind, .full)
        XCTAssertEqual(initial.cols, 20)
        XCTAssertEqual(initial.rows, 10)
        XCTAssertEqual(initial.dirtyRows.map(\.index), Array(0..<10))
        XCTAssertTrue(initial.dirtyRows.allSatisfy { $0.cells.count == 20 })

        try XCTUnwrap(terminal).feed(Data())
        XCTAssertEqual(try XCTUnwrap(terminal).snapshot().dirtyKind, .none)
        try XCTUnwrap(terminal).feed(Data("first".utf8))
        let retained = try XCTUnwrap(terminal).snapshot()
        terminal = nil
        XCTAssertNil(released)

        let next = try TerminalVT(cols: 20, rows: 10, maxScrollback: nil)
        XCTAssertEqual(try next.snapshot().dirtyRows[0].cells[0].grapheme, "")
        XCTAssertEqual(retained.dirtyRows[0].cells.prefix(5).map(\.grapheme).joined(), "first")
    }

    func testInvalidDimensionsAndScrollback() throws {
        let invalidDimensions = [(0, 20), (20, 0), (-1, 20), (20, -1), (65_536, 20), (20, 65_536)]
        let terminal = try TerminalVT(cols: 20, rows: 10)
        for (cols, rows) in invalidDimensions {
            XCTAssertThrowsError(try TerminalVT(cols: cols, rows: rows)) { error in
                XCTAssertEqual(error as? TerminalVTError, .invalidDimensions)
            }
            XCTAssertThrowsError(try terminal.resize(cols: cols, rows: rows)) { error in
                XCTAssertEqual(error as? TerminalVTError, .invalidDimensions)
            }
        }
        XCTAssertThrowsError(try TerminalVT(cols: 20, rows: 10, maxScrollback: -1)) { error in
            XCTAssertEqual(error as? TerminalVTError, .invalidScrollback)
        }
        let snapshot = try terminal.snapshot()
        XCTAssertEqual(snapshot.cols, 20)
        XCTAssertEqual(snapshot.rows, 10)
    }

    func testSplitUTF8WideCellsAndCombiningMarks() throws {
        let terminal = try TerminalVT(cols: 20, rows: 4)
        try terminal.feed(Data([0xE4]))
        XCTAssertEqual(try terminal.snapshot().dirtyRows[0].cells[0].grapheme, "")

        try terminal.feed(Data([0xB8, 0xAD, 0x65, 0xCC]))
        try terminal.feed(Data([0x81]))
        let snapshot = try terminal.snapshot()
        let cells = try XCTUnwrap(snapshot.dirtyRows.first).cells
        XCTAssertEqual(cells.prefix(3).map(\.col), [0, 1, 2])
        XCTAssertEqual(cells.prefix(3).map(\.width), [2, 0, 1])
        XCTAssertEqual(cells[0].grapheme, "中")
        XCTAssertEqual(cells[1].grapheme, "")
        XCTAssertEqual(Array(cells[2].grapheme.utf8), [0x65, 0xCC, 0x81])
        XCTAssertEqual(snapshot.cursor.col, 3)
    }

    func testStylesAndOSC8HyperlinksUseOneEntryPerURI() throws {
        let terminal = try TerminalVT(cols: 20, rows: 4)
        let first = "https://example.com/vt"
        let second = "https://example.com/help"
        try terminal.feed(Data((
            "\u{1B}[1;3;4;38;5;208;48;2;32;64;96m"
                + "\u{1B}]8;id=one;\(first)\u{1B}\\AB\u{1B}]8;;\u{1B}\\-"
                + "\u{1B}]8;id=two;\(first)\u{1B}\\C\u{1B}]8;;\u{1B}\\"
                + "\u{1B}]8;;\(second)\u{1B}\\D\u{1B}]8;;\u{1B}\\"
                + "\u{1B}[0mE"
        ).utf8))
        let snapshot = try terminal.snapshot()
        let cells = try XCTUnwrap(snapshot.dirtyRows.first).cells
        XCTAssertEqual(cells.prefix(6).map(\.grapheme).joined(), "AB-CDE")
        XCTAssertEqual(snapshot.hyperlinks, [first, second])
        XCTAssertEqual(cells.prefix(6).map(\.hyperlinkID), [1, 1, 0, 1, 2, 0])
        XCTAssertEqual(cells.prefix(6).map { snapshot.hyperlink(for: $0) }, [first, first, nil, first, second, nil])
        for cell in cells.prefix(5) {
            XCTAssertEqual(cell.flags, [.bold, .italic])
            XCTAssertEqual(cell.underline, .single)
            XCTAssertEqual(cell.foreground, .palette(208))
            XCTAssertEqual(cell.background, .rgb(red: 32, green: 64, blue: 96))
        }
        XCTAssertEqual(cells[5].flags, [])
        XCTAssertEqual(cells[5].underline, .none)
        XCTAssertEqual(cells[5].foreground, .default)
        XCTAssertEqual(cells[5].background, .default)
    }

    func testAlternateScreenRestoresPrimaryScreenAndCursor() throws {
        let terminal = try TerminalVT(cols: 20, rows: 4)
        try terminal.feed(Data("\u{1B}[2;3Hprimary".utf8))
        let primary = try terminal.snapshot()
        XCTAssertFalse(primary.isAltScreen)

        try terminal.feed(Data("\u{1B}[?1049h\u{1B}[Halt\u{1B}[5 q\u{1B}[?25l".utf8))
        let alternate = try terminal.snapshot()
        XCTAssertEqual(alternate.dirtyKind, .full)
        XCTAssertTrue(alternate.isAltScreen)
        XCTAssertFalse(alternate.cursor.visible)
        XCTAssertEqual(alternate.cursor.style, .bar)
        XCTAssertEqual(alternate.dirtyRows[0].cells.prefix(3).map(\.grapheme).joined(), "alt")

        try terminal.feed(Data("\u{1B}[?1049l\u{1B}[?25h".utf8))
        let restored = try terminal.snapshot()
        XCTAssertEqual(restored.dirtyKind, .full)
        XCTAssertFalse(restored.isAltScreen)
        XCTAssertEqual(restored.cursor.col, primary.cursor.col)
        XCTAssertEqual(restored.cursor.row, primary.cursor.row)
        XCTAssertEqual(restored.cursor.visible, primary.cursor.visible)
        XCTAssertEqual(restored.dirtyRows, primary.dirtyRows)
    }

    func testTallTerminalDirtyRowsAndAcknowledgement() throws {
        let terminal = try TerminalVT(cols: 120, rows: 80)
        XCTAssertEqual(try terminal.snapshot().dirtyRows.map(\.index), Array(0..<80))

        try terminal.feed(Data("A\u{1B}[66;1HB\u{1B}[80;1HC".utf8))
        let pending = try terminal.snapshot(ackClean: false)
        XCTAssertEqual(pending.dirtyKind, .partial)
        XCTAssertEqual(pending.dirtyRows.map(\.index), [0, 65, 79])
        XCTAssertEqual(pending.dirtyRows.map { $0.cells.count }, [120, 120, 120])
        XCTAssertEqual(pending.dirtyRows.map { $0.cells[0].grapheme }, ["A", "B", "C"])
        XCTAssertEqual(try terminal.snapshot(ackClean: false), pending)
        XCTAssertEqual(try terminal.snapshot(ackClean: true), pending)

        let clean = try terminal.snapshot()
        XCTAssertEqual(clean.dirtyKind, .none)
        XCTAssertTrue(clean.dirtyRows.isEmpty)
        XCTAssertEqual(clean.cursor, pending.cursor)

        try terminal.feed(Data("\u{1B}[2;1HD".utf8))
        let first = try terminal.snapshot(ackClean: false)
        XCTAssertTrue(first.dirtyRows.map(\.index).contains(1))
        try terminal.feed(Data("\u{1B}[3;1HE".utf8))
        let accumulated = try terminal.snapshot()
        XCTAssertEqual(accumulated.dirtyRows.map(\.index), [1, 2, 79])
    }

    func testResizePreservesContentAndResetClearsPendingUTF8() throws {
        let terminal = try TerminalVT(cols: 20, rows: 10)
        try terminal.feed(Data("old".utf8))
        try terminal.resize(cols: 25, rows: 12)
        let resized = try terminal.snapshot()
        XCTAssertEqual(resized.dirtyKind, .full)
        XCTAssertEqual(resized.cols, 25)
        XCTAssertEqual(resized.rows, 12)
        XCTAssertEqual(resized.dirtyRows[0].cells.prefix(3).map(\.grapheme).joined(), "old")

        try terminal.feed(Data([0xE4]))
        try terminal.reset()
        try terminal.feed(Data("N".utf8))
        let reset = try terminal.snapshot()
        XCTAssertEqual(reset.dirtyKind, .full)
        XCTAssertEqual(reset.rows, 12)
        XCTAssertEqual(reset.cols, 25)
        XCTAssertEqual(reset.cursor.col, 1)
        XCTAssertEqual(reset.cursor.row, 0)
        XCTAssertEqual(reset.dirtyRows[0].cells.prefix(3).map(\.grapheme), ["N", "", ""])
    }
}
