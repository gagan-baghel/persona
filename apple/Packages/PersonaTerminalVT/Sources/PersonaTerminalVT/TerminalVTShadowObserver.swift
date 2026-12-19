/// Compares a legacy viewport with successive VT snapshots. Its output contains counts only.
public final class TerminalVTShadowObserver {
    public struct Position: Equatable, Sendable {
        public let row: Int
        public let col: Int

        public init(row: Int, col: Int) {
            self.row = row
            self.col = col
        }
    }

    public struct Cell: Sendable {
        public let grapheme: String
        public let width: Int
        public let appearance: Appearance

        public init(grapheme: String, width: Int, appearance: Appearance = Appearance()) {
            self.grapheme = grapheme
            self.width = width
            self.appearance = appearance
        }

        fileprivate static let blank = Cell(grapheme: " ", width: 1)

        // A legacy blank is a space. An unoccupied native cell has an empty grapheme.
        fileprivate var displayText: String { grapheme.isEmpty && width == 1 ? " " : grapheme }
    }

    /// The styling shared by both grids. Hyperlinks compare by presence only.
    public struct Appearance: Equatable, Sendable {
        public let foreground: TerminalVTColor
        public let background: TerminalVTColor
        public let flags: TerminalVTStyleFlags
        public let underlined: Bool
        public let linked: Bool

        public init(
            foreground: TerminalVTColor = .default, background: TerminalVTColor = .default,
            flags: TerminalVTStyleFlags = [], underlined: Bool = false, linked: Bool = false
        ) {
            self.foreground = foreground
            self.background = background
            self.flags = flags.intersection([.bold, .italic, .faint, .inverse, .invisible, .strikethrough])
            self.underlined = underlined
            self.linked = linked
        }
    }

    public struct Metrics: Equatable, Sendable {
        public fileprivate(set) var comparedFrames = 0
        public fileprivate(set) var comparedRows = 0
        public fileprivate(set) var geometryMismatches = 0
        public fileprivate(set) var textMismatchedRows = 0
        public fileprivate(set) var widthMismatchedRows = 0
        public fileprivate(set) var appearanceMismatchedRows = 0
        public fileprivate(set) var cursorVisibilityMismatches = 0
        public fileprivate(set) var cursorPositionMismatches = 0
        public fileprivate(set) var engineFailures = 0
    }

    private let enabled: Bool
    private let emit: (Metrics) -> Void
    private var metrics = Metrics()
    private var viewport: [[Cell]] = []

    public init(enabled: Bool = false, emit: @escaping (Metrics) -> Void) {
        self.enabled = enabled
        self.emit = emit
    }

    /// Discards projected rows at stream boundaries while keeping the aggregate counters.
    public func reset() { viewport = [] }

    public func engineFailed() {
        guard enabled else { return }
        reset()
        metrics.engineFailures += 1
        emit(metrics)
    }

    /// Begin with a full snapshot, then pass every snapshot in stream order. Legacy rows may omit trailing blanks.
    public func observe(
        _ snapshot: TerminalVTSnapshot, legacyRows: [[Cell]], legacyCursor: Position?, legacyCols: Int? = nil
    ) {
        guard enabled else { return }
        if snapshot.dirtyKind == .full { viewport = Array(repeating: [], count: snapshot.rows) }
        guard viewport.count == snapshot.rows else { return }
        for row in snapshot.dirtyRows {
            viewport[row.index] = row.cells.map { cell in
                let appearance = Appearance(
                    foreground: cell.foreground, background: cell.background, flags: cell.flags,
                    underlined: cell.underline != .none, linked: cell.hyperlinkID != 0
                )
                return Cell(grapheme: cell.grapheme, width: cell.width, appearance: appearance)
            }
        }

        metrics.comparedFrames += 1
        if legacyRows.count != snapshot.rows || (legacyCols ?? snapshot.cols) != snapshot.cols ||
            legacyRows.contains(where: { $0.count > snapshot.cols }) {
            metrics.geometryMismatches += 1
        }
        for (native, legacy) in zip(viewport, legacyRows) {
            compareRow(native, legacy)
        }
        let nativeCursor = snapshot.cursor.visible ? Position(row: snapshot.cursor.row, col: snapshot.cursor.col) : nil
        if (nativeCursor == nil) != (legacyCursor == nil) {
            metrics.cursorVisibilityMismatches += 1
        } else if nativeCursor != legacyCursor {
            metrics.cursorPositionMismatches += 1
        }
        emit(metrics)
    }

    private func compareRow(_ native: [Cell], _ legacy: [Cell]) {
        metrics.comparedRows += 1
        var textMismatch = false
        var widthMismatch = false
        var appearanceMismatch = false
        for col in 0..<max(native.count, legacy.count) {
            let a = col < native.count ? native[col] : .blank
            let b = col < legacy.count ? legacy[col] : .blank
            textMismatch = textMismatch || a.displayText != b.displayText
            widthMismatch = widthMismatch || a.width != b.width
            if a.width > 0, b.width > 0 { appearanceMismatch = appearanceMismatch || a.appearance != b.appearance }
        }
        if textMismatch { metrics.textMismatchedRows += 1 }
        if widthMismatch { metrics.widthMismatchedRows += 1 }
        if appearanceMismatch { metrics.appearanceMismatchedRows += 1 }
    }
}
