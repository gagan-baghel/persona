import Testing
import UIKit
@testable import Persona

@MainActor struct TerminalDamageTests {
    @Test func mapsLiveRowsAfterHistoryAndIgnoresTrimmedBlankRows() {
        let before = TerminalContent(rows: Array(repeating: [TermCell.blank], count: 4), cols: 10, screenStart: 2,
                                     olderRows: 1, liveDamage: .init(generation: 10, rows: .full))
        var after = before
        after.liveDamage = .init(generation: 11, rows: .partial([0, 1, 2]))
        #expect(after.dirtyRows(after: before) == Set([2, 3]))
        after.liveDamage = .init(generation: 11, rows: .none)
        #expect(after.dirtyRows(after: before)?.isEmpty == true)
    }

    @Test func requestsFullRefreshWhenDeltaCannotDescribeThePreviousScreen() {
        let before = TerminalContent(rows: Array(repeating: [TermCell.blank], count: 4), cols: 10, screenStart: 2,
                                     olderRows: 1, liveDamage: .init(generation: 10, rows: .full))
        var after = before
        after.liveDamage = .init(generation: 12, rows: .partial([0]))
        #expect(after.dirtyRows(after: before) == nil)
        after.liveDamage = .init(generation: 11, rows: .full)
        #expect(after.dirtyRows(after: before) == nil)
        after.liveDamage = nil
        #expect(after.dirtyRows(after: before) == nil)
        after.liveDamage = .init(generation: 11, rows: .partial([0]))
        after.screenStart = 3
        #expect(after.dirtyRows(after: before) == nil)
        after.screenStart = before.screenStart
        after.rows.append([.blank])
        #expect(after.dirtyRows(after: before) == nil)
    }

    @Test func unionsWrappedRowsAndOverlaysInCanvasCoordinates() {
        let lines = [
            DisplayLine(row: 0, from: 0, to: 10), DisplayLine(row: 1, from: 0, to: 10),
            DisplayLine(row: 2, from: 0, to: 10), DisplayLine(row: 2, from: 10, to: 20, indent: 1),
            DisplayLine(row: 3, from: 0, to: 10), DisplayLine(row: 4, from: 0, to: 10),
            DisplayLine(row: 5, from: 0, to: 10), DisplayLine(row: 6, from: 0, to: 10),
        ]
        let frame = CGRect(x: 40, y: 25, width: 160, height: 70)
        let wrapped = TerminalCanvasDamage.rect(rows: [2], lines: lines, frame: frame, top: 5, lineHeight: 10, overlays: [])
        #expect(wrapped == CGRect(x: 0, y: 0, width: 160, height: 20))
        #expect(TerminalCanvasDamage.lineIndices(in: CGRect(x: 40, y: 25, width: 160, height: 20),
                                                top: 5, lineHeight: 10, count: lines.count) == 2..<4)

        let oldCursor = CGRect(x: 72, y: 46, width: 6, height: 8)
        let newCursor = CGRect(x: 112, y: 53, width: 6, height: 8)
        let selection = CGRect(x: 140, y: 64, width: 60, height: 9)
        let marked = CGRect(x: 58, y: 70, width: 30, height: 10)
        let offscreen = CGRect(x: 72, y: 105, width: 6, height: 8)
        let combined = TerminalCanvasDamage.rect(rows: [2], lines: lines, frame: frame, top: 5, lineHeight: 10,
                                                 overlays: [oldCursor, newCursor, selection, marked, offscreen])
        #expect(combined == CGRect(x: 0, y: 0, width: 160, height: 55))
        #expect(TerminalCanvasDamage.rect(rows: [0], lines: lines, frame: frame, top: 5,
                                         lineHeight: 10, overlays: [offscreen]) == nil)
    }

    @Test func partialDrawKeepsTheFullDrawsCoordinatesAtANonzeroScrollOffset() throws {
        let view = TerminalScrollView(frame: CGRect(x: 0, y: 0, width: 150, height: 110))
        var style = TermStyle.plain
        style.bg = .indexed(4)
        let row = Array(repeating: TermCell(text: "A", width: 1, style: style), count: 42)
        show(TerminalContent(rows: Array(repeating: row, count: 20), cols: 42, cursor: (2, 5)), in: view)
        view.contentOffset = CGPoint(x: 15, y: 12)
        layout(view)
        #expect(view.canvas.frame.origin == CGPoint(x: 15, y: 12))

        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let renderer = UIGraphicsImageRenderer(size: view.canvas.bounds.size, format: format)
        let cursor = view.cursorRect()
        let dirty = CGRect(x: 0, y: cursor.minY - view.canvas.frame.minY, width: view.canvas.bounds.width, height: cursor.height)
        let partial = renderer.image { _ in view.canvas.draw(dirty) }
        let full = renderer.image { _ in view.canvas.draw(view.canvas.bounds) }
        let clear = renderer.image { _ in }

        #expect(try pixels(partial, in: dirty) == pixels(full, in: dirty))
        #expect(try pixels(partial, in: dirty) != pixels(clear, in: dirty))
        let untouched = CGRect(x: 0, y: 0, width: 20, height: 8)
        #expect(try pixels(partial, in: untouched) == pixels(clear, in: untouched))
        #expect(try pixels(full, in: untouched) != pixels(clear, in: untouched))
    }

    @Test func keepsTheVisibleRowWhenAnOlderPageWithTheSameFirstRowIsPrepended() {
        let view = TerminalScrollView(frame: CGRect(x: 0, y: 0, width: 180, height: 140))
        let recent = Array(repeating: [TermCell.blank], count: 20)
        show(TerminalContent(rows: recent, cols: 12), in: view)
        view.contentOffset.y = 70
        let before = view.contentOffset.y, oldHeight = view.contentSize.height
        let older = Array(repeating: [TermCell.blank], count: 6)
        show(TerminalContent(rows: older + recent, cols: 12, screenStart: older.count, olderRows: older.count), in: view)
        #expect(view.contentOffset.y == before + view.contentSize.height - oldHeight)
    }

    @Test func keepsTheSameOffsetWhenScrollbackGrowsBelowTheViewport() {
        let view = TerminalScrollView(frame: CGRect(x: 0, y: 0, width: 180, height: 140))
        let rows = (0..<30).map { [TermCell(text: String($0), width: 1, style: .plain)] }
        show(TerminalContent(rows: Array(rows.prefix(25)), cols: 12, screenStart: 10), in: view)
        view.contentOffset.y = 70
        let before = view.contentOffset.y
        show(TerminalContent(rows: rows, cols: 12, screenStart: 15), in: view)
        #expect(view.contentOffset.y == before)
    }

    @Test func keyboardResizeKeepsLiveBottomOrTheCurrentHistoryPosition() {
        let view = TerminalScrollView(frame: CGRect(x: 0, y: 0, width: 180, height: 200))
        let rows = Array(repeating: [TermCell(text: "A", width: 1, style: .plain)], count: 30)
        show(TerminalContent(rows: rows, cols: 12, screenStart: 10), in: view)
        #expect(view.contentOffset.y == view.contentSize.height - view.bounds.height)
        view.frame.size.height = 120
        layout(view)
        #expect(view.contentOffset.y == view.contentSize.height - view.bounds.height)
        view.contentOffset.y = 70
        view.frame.size.height = 200
        layout(view)
        #expect(view.contentOffset.y == 70)
    }

    private func show(_ content: TerminalContent, in view: TerminalScrollView) {
        view.update(content: content, wrap: false, fontSize: 13, font: .system, theme: .ink, dark: true)
        layout(view)
    }

    private func layout(_ view: TerminalScrollView) {
        view.setNeedsLayout()
        view.layoutIfNeeded()
    }

    // Blank images can use grayscale, so identical pixels can have different PNG bytes.
    private func pixels(_ image: UIImage, in rect: CGRect) throws -> [UInt8] {
        let source = try #require(image.cgImage)
        let crop = try #require(source.cropping(to: rect))
        let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
        let bytesPerRow = crop.width * 4
        let bitmapInfo = CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.premultipliedLast.rawValue
        var bytes = [UInt8](repeating: 0, count: bytesPerRow * crop.height)
        try bytes.withUnsafeMutableBytes { buffer in
            let context = try #require(CGContext(data: buffer.baseAddress, width: crop.width, height: crop.height,
                                                 bitsPerComponent: 8, bytesPerRow: bytesPerRow, space: colorSpace,
                                                 bitmapInfo: bitmapInfo))
            context.draw(crop, in: CGRect(x: 0, y: 0, width: crop.width, height: crop.height))
        }
        return bytes
    }
}
