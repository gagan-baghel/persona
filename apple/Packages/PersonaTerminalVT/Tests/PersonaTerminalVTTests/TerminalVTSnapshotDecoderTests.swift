import Foundation
import XCTest
import PersonaTerminalVT

final class TerminalVTSnapshotDecoderTests: XCTestCase {
    func testDecodesLittleEndianMetadataWithoutDirtyRows() throws {
        let bytes: [UInt8] = [
            0x50, 0x54, 0x56, 0x54, 1, 0, 1, 1, // PTVT v1, partial, alternate screen
            2, 1, 80, 0, 1, 1, 79, 0, // 258 columns, cursor at (257, 79)
            1, 3, 0, 0, // Visible hollow block
        ] + Array(repeating: 0, count: 20)
        let snapshot = try TerminalVTSnapshot.decode(Data(bytes))
        XCTAssertEqual(snapshot.dirtyKind, .partial)
        XCTAssertEqual(snapshot.cols, 258)
        XCTAssertEqual(snapshot.rows, 80)
        XCTAssertTrue(snapshot.isAltScreen)
        XCTAssertEqual(snapshot.cursor.col, 257)
        XCTAssertEqual(snapshot.cursor.row, 79)
        XCTAssertTrue(snapshot.cursor.visible)
        XCTAssertEqual(snapshot.cursor.style, .hollowBlock)
        XCTAssertTrue(snapshot.dirtyRows.isEmpty)
        XCTAssertTrue(snapshot.hyperlinks.isEmpty)
    }

    func testDecoderRejectsTruncationWrongMagicAndUnknownVersion() throws {
        let valid = oneCellSnapshot
        XCTAssertEqual(try TerminalVTSnapshot.decode(Data(valid)).dirtyRows[0].cells[0].grapheme, "A")
        for length in 0..<valid.count {
            XCTAssertThrowsError(try TerminalVTSnapshot.decode(Data(valid.prefix(length))), "length \(length)")
        }
        XCTAssertThrowsError(try TerminalVTSnapshot.decode(Data(valid + [0])))
        XCTAssertThrowsError(try TerminalVTSnapshot.decode(Data([0x40] + valid.dropFirst())))
        var unknown = valid
        unknown[4] = 2
        XCTAssertThrowsError(try TerminalVTSnapshot.decode(Data(unknown))) { error in
            XCTAssertEqual(error as? TerminalVTSnapshotError, .unsupportedVersion)
        }
    }

    func testDecoderRejectsInvalidFieldsAndPoolReferences() {
        let edits: [(description: String, offset: Int, bytes: [UInt8])] = [
            ("damage enum", 6, [3]),
            ("boolean", 7, [2]),
            ("zero geometry", 8, [0]),
            ("cursor outside viewport", 12, [1]),
            ("cursor style", 17, [4]),
            ("oversized row table", 20, [0xFF, 0xFF, 0xFF, 0xFF]),
            ("oversized byte pool", 32, [0xFF, 0xFF, 0xFF, 0xFF]),
            ("row outside viewport", 40, [1]),
            ("row points beyond cell array", 44, [1]),
            ("row has fewer than viewport columns", 48, [0]),
            ("nonsequential cell column", 52, [1]),
            ("width enum", 54, [3]),
            ("continuation carrying a grapheme", 54, [0]),
            ("color tag", 55, [3]),
            ("unknown style bits", 59, [0x80]),
            ("default color with a nonzero value", 60, [1]),
            ("hyperlink outside table", 68, [2]),
            ("grapheme begins beyond the pool", 72, [0xFF]),
            ("grapheme ends beyond the pool", 76, [3]),
            ("hyperlink begins beyond the pool", 80, [0xFF]),
            ("hyperlink ends beyond the pool", 84, [3]),
            ("empty hyperlink", 84, [0]),
            ("invalid grapheme UTF-8", 88, [0xFF]),
            ("invalid hyperlink UTF-8", 89, [0xFF]),
        ]
        for edit in edits {
            var bytes = oneCellSnapshot
            bytes.replaceSubrange(edit.offset..<(edit.offset + edit.bytes.count), with: edit.bytes)
            XCTAssertThrowsError(try TerminalVTSnapshot.decode(Data(bytes)), edit.description)
        }
    }

    private let oneCellSnapshot: [UInt8] = [
        0x50, 0x54, 0x56, 0x54, 1, 0, 2, 0, // PTVT v1, full, primary screen
        1, 0, 1, 0, 0, 0, 0, 0, // Geometry and cursor position
        1, 1, 0, 0, // Visible block and reserved bytes
        1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, // Section sizes
        0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, // Row record
        0, 0, 1, 0, 0, 0, 0, 0, // Narrow default-style cell at column zero
        0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, // Default colors and hyperlink ID 1
        0, 0, 0, 0, 1, 0, 0, 0, // Grapheme pool offset and length
        1, 0, 0, 0, 1, 0, 0, 0, // Hyperlink pool offset and length
        0x41, 0x2F, // Grapheme and relative URI
    ]
}
