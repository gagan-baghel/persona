import Foundation

public enum TerminalVTDirtyKind: UInt8, Equatable, Sendable {
    case none = 0
    case partial = 1
    case full = 2
}

public enum TerminalVTCursorStyle: UInt8, Equatable, Sendable {
    case bar = 0
    case block = 1
    case underline = 2
    case hollowBlock = 3
}

public struct TerminalVTCursor: Equatable, Sendable {
    public let col: Int
    public let row: Int
    public let visible: Bool
    public let style: TerminalVTCursorStyle
}

public enum TerminalVTColor: Equatable, Sendable {
    case `default`
    case palette(UInt8)
    case rgb(red: UInt8, green: UInt8, blue: UInt8)
}

public struct TerminalVTStyleFlags: OptionSet, Sendable {
    public let rawValue: UInt8

    public init(rawValue: UInt8) {
        self.rawValue = rawValue
    }

    public static let bold = Self(rawValue: 1 << 0)
    public static let italic = Self(rawValue: 1 << 1)
    public static let faint = Self(rawValue: 1 << 2)
    public static let blink = Self(rawValue: 1 << 3)
    public static let inverse = Self(rawValue: 1 << 4)
    public static let invisible = Self(rawValue: 1 << 5)
    public static let strikethrough = Self(rawValue: 1 << 6)
    public static let overline = Self(rawValue: 1 << 7)
}

public enum TerminalVTUnderline: UInt8, Equatable, Sendable {
    case none = 0
    case single = 1
    case double = 2
    case curly = 3
    case dotted = 4
    case dashed = 5
}

public struct TerminalVTCell: Equatable, Sendable {
    public let col: Int
    public let width: Int
    public let grapheme: String
    public let flags: TerminalVTStyleFlags
    public let underline: TerminalVTUnderline
    public let foreground: TerminalVTColor
    public let background: TerminalVTColor

    /// Zero means no link. Other IDs are one-based and local to this snapshot.
    public let hyperlinkID: Int
}

public struct TerminalVTRow: Equatable, Sendable {
    public let index: Int
    public let cells: [TerminalVTCell]
}

public struct TerminalVTSnapshot: Equatable, Sendable {
    public let dirtyKind: TerminalVTDirtyKind
    public let cols: Int
    public let rows: Int
    public let isAltScreen: Bool
    public let cursor: TerminalVTCursor
    public let dirtyRows: [TerminalVTRow]
    public let hyperlinks: [String]

    /// Resolve a cell's link against the table from the snapshot that produced it.
    public func hyperlink(for cell: TerminalVTCell) -> String? {
        guard cell.hyperlinkID > 0, cell.hyperlinkID <= hyperlinks.count else { return nil }
        return hyperlinks[cell.hyperlinkID - 1]
    }

    public static func decode(_ data: Data) throws -> Self {
        try data.withUnsafeBytes { try decode($0) }
    }

    static func decode(_ bytes: UnsafeRawBufferPointer) throws -> Self {
        let layout = try PTVTLayout(bytes)
        return Self(
            dirtyKind: layout.dirtyKind,
            cols: layout.cols,
            rows: layout.rows,
            isAltScreen: layout.isAltScreen,
            cursor: layout.cursor,
            dirtyRows: try layout.decodeRows(),
            hyperlinks: try layout.decodeHyperlinks()
        )
    }
}

public enum TerminalVTSnapshotError: Error, Equatable {
    case malformed
    case unsupportedVersion
}

private struct PTVTLayout {
    private static let headerSize = 40
    private static let rowSize = 12
    private static let cellSize = 28
    private static let linkSize = 8

    private let bytes: UnsafeRawBufferPointer
    let dirtyKind: TerminalVTDirtyKind
    let cols: Int
    let rows: Int
    let isAltScreen: Bool
    let cursor: TerminalVTCursor

    private let rowCount: Int
    private let linkCount: Int
    private let cellStart: Int
    private let linkStart: Int
    private let poolStart: Int

    init(_ bytes: UnsafeRawBufferPointer) throws {
        guard bytes.count >= Self.headerSize, bytes[0..<4].elementsEqual([0x50, 0x54, 0x56, 0x54]) else {
            throw TerminalVTSnapshotError.malformed
        }
        guard bytes.littleEndianUInt16(at: 4) == 1 else { throw TerminalVTSnapshotError.unsupportedVersion }

        let cols = Int(bytes.littleEndianUInt16(at: 8))
        let rows = Int(bytes.littleEndianUInt16(at: 10))
        let cursorCol = Int(bytes.littleEndianUInt16(at: 12))
        let cursorRow = Int(bytes.littleEndianUInt16(at: 14))
        guard let dirtyKind = TerminalVTDirtyKind(rawValue: bytes[6]),
              bytes[7] <= 1,
              cols > 0, rows > 0, cursorCol < cols, cursorRow < rows,
              bytes[16] <= 1,
              let cursorStyle = TerminalVTCursorStyle(rawValue: bytes[17]),
              bytes.littleEndianUInt16(at: 18) == 0, bytes.littleEndianUInt32(at: 36) == 0
        else {
            throw TerminalVTSnapshotError.malformed
        }

        let rowCount = Int(bytes.littleEndianUInt32(at: 20))
        let cellCount = Int(bytes.littleEndianUInt32(at: 24))
        let linkCount = Int(bytes.littleEndianUInt32(at: 28))
        let poolLength = Int(bytes.littleEndianUInt32(at: 32))
        guard rowCount <= rows,
              dirtyKind != .none || rowCount == 0,
              dirtyKind != .full || rowCount == rows,
              cellCount == rowCount * cols,
              linkCount <= cellCount
        else {
            throw TerminalVTSnapshotError.malformed
        }

        // Bound each section using the remaining byte count before multiplying.
        let cellStart = try Self.end(of: rowCount, stride: Self.rowSize, from: Self.headerSize, limit: bytes.count)
        let linkStart = try Self.end(of: cellCount, stride: Self.cellSize, from: cellStart, limit: bytes.count)
        let poolStart = try Self.end(of: linkCount, stride: Self.linkSize, from: linkStart, limit: bytes.count)
        guard bytes.count - poolStart == poolLength else { throw TerminalVTSnapshotError.malformed }

        self.bytes = bytes
        self.dirtyKind = dirtyKind
        self.cols = cols
        self.rows = rows
        self.isAltScreen = bytes[7] == 1
        self.cursor = TerminalVTCursor(col: cursorCol, row: cursorRow, visible: bytes[16] == 1, style: cursorStyle)
        self.rowCount = rowCount
        self.linkCount = linkCount
        self.cellStart = cellStart
        self.linkStart = linkStart
        self.poolStart = poolStart
    }

    private static func end(of count: Int, stride: Int, from start: Int, limit: Int) throws -> Int {
        guard count <= (limit - start) / stride else { throw TerminalVTSnapshotError.malformed }
        return start + count * stride
    }

    func decodeRows() throws -> [TerminalVTRow] {
        var previousIndex = -1
        return try (0..<rowCount).map { row in
            let offset = Self.headerSize + row * Self.rowSize
            let index = Int(bytes.littleEndianUInt32(at: offset))
            let firstCell = row * cols
            guard index > previousIndex, index < rows,
                  bytes.littleEndianUInt32(at: offset + 4) == UInt32(firstCell),
                  bytes.littleEndianUInt32(at: offset + 8) == UInt32(cols)
            else {
                throw TerminalVTSnapshotError.malformed
            }
            previousIndex = index
            let cells = try (0..<cols).map { col in
                try decodeCell(at: cellStart + (firstCell + col) * Self.cellSize, col: col)
            }
            return TerminalVTRow(index: index, cells: cells)
        }
    }

    func decodeHyperlinks() throws -> [String] {
        try (0..<linkCount).map { index in
            let offset = linkStart + index * Self.linkSize
            let length = Int(bytes.littleEndianUInt32(at: offset + 4))
            guard length > 0 else { throw TerminalVTSnapshotError.malformed }
            return try poolString(offset: Int(bytes.littleEndianUInt32(at: offset)), length: length)
        }
    }

    private func decodeCell(at offset: Int, col: Int) throws -> TerminalVTCell {
        let width = Int(bytes[offset + 2])
        let style = bytes.littleEndianUInt16(at: offset + 6)
        let hyperlinkID = Int(bytes.littleEndianUInt32(at: offset + 16))
        let textLength = Int(bytes.littleEndianUInt32(at: offset + 24))
        guard bytes.littleEndianUInt16(at: offset) == UInt16(col),
              width <= 2, width != 0 || textLength == 0, bytes[offset + 5] == 0,
              style & 0xf800 == 0,
              let underline = TerminalVTUnderline(rawValue: UInt8(style >> 8)),
              hyperlinkID <= linkCount
        else {
            throw TerminalVTSnapshotError.malformed
        }
        return TerminalVTCell(
            col: col,
            width: width,
            grapheme: try poolString(offset: Int(bytes.littleEndianUInt32(at: offset + 20)), length: textLength),
            flags: TerminalVTStyleFlags(rawValue: UInt8(truncatingIfNeeded: style)),
            underline: underline,
            foreground: try color(tag: bytes[offset + 3], value: bytes.littleEndianUInt32(at: offset + 8)),
            background: try color(tag: bytes[offset + 4], value: bytes.littleEndianUInt32(at: offset + 12)),
            hyperlinkID: hyperlinkID
        )
    }

    private func color(tag: UInt8, value: UInt32) throws -> TerminalVTColor {
        switch tag {
        case 0 where value == 0:
            return .default
        case 1 where value <= 0xff:
            return .palette(UInt8(value))
        case 2 where value <= 0xff_ffff:
            return .rgb(
                red: UInt8(truncatingIfNeeded: value >> 16),
                green: UInt8(truncatingIfNeeded: value >> 8),
                blue: UInt8(truncatingIfNeeded: value)
            )
        default:
            throw TerminalVTSnapshotError.malformed
        }
    }

    private func poolString(offset start: Int, length count: Int) throws -> String {
        let poolLength = bytes.count - poolStart
        guard start <= poolLength, count <= poolLength - start else { throw TerminalVTSnapshotError.malformed }
        if count == 0 { return "" }
        let range = (poolStart + start)..<(poolStart + start + count)
        guard let result = String(bytes: bytes[range], encoding: .utf8) else { throw TerminalVTSnapshotError.malformed }
        return result
    }
}

private extension UnsafeRawBufferPointer {
    func littleEndianUInt16(at offset: Int) -> UInt16 {
        UInt16(littleEndian: loadUnaligned(fromByteOffset: offset, as: UInt16.self))
    }

    func littleEndianUInt32(at offset: Int) -> UInt32 {
        UInt32(littleEndian: loadUnaligned(fromByteOffset: offset, as: UInt32.self))
    }
}
