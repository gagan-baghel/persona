import Foundation
import MarkdownUI
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// Column bounds of a reply's table (`TablePlan`): a table that fits keeps each column between its narrowest piece and its
/// one-line width (the Grid shares the width between them, `ReplyBlockHeightTests`); one whose narrowest columns do not
/// fit scrolls, each column fixed at its one-line width, capped.
struct TablePlanTests {
    @Test func fitsAsIs() {
        let p = TablePlan.fit(natural: [20, 80, 100], minimum: [20, 30, 30], available: 300)
        #expect(p == TablePlan(minimum: [20, 30, 30], maximum: [20, 80, 100], scrolls: false))
    }

    /// 「# / 事项 / 裁定」 with a long 「裁定」: it fits, the long column narrowing as far as its words allow.
    @Test func longColumnWraps() {
        let p = TablePlan.fit(natural: [16, 120, 900], minimum: [16, 30, 30], available: 300)
        #expect(p == TablePlan(minimum: [16, 30, 30], maximum: [16, 120, 900], scrolls: false))
    }

    /// A column's narrowest is never more than its one-line width (a short header measured whole).
    @Test func minimumIsAtMostNatural() {
        let p = TablePlan.fit(natural: [16, 40], minimum: [20, 90], available: 300)
        #expect(p.minimum == [16, 40] && !p.scrolls)
    }

    /// Too many columns for the screen: it scrolls, each column fixed and capped so long text still wraps.
    @Test func scrollsWhenNothingFits() {
        let p = TablePlan.fit(natural: Array(repeating: 60, count: 6) + [500], minimum: Array(repeating: 50, count: 7), available: 300)
        #expect(p.scrolls && p.minimum == p.maximum && p.maximum.last == TablePlan.scrollCap && p.maximum.first == 60)
    }

    /// Where there is room, a column of figures keeps them on one line and a short line stays whole: the sentences
    /// (the first and last columns here) share what is left and wrap (#21184).
    @Test func figuresStayWholeWhereThereIsRoom() {
        let p = TablePlan.fit(natural: [170, 32, 105, 109], minimum: [50, 32, 50, 55], whole: [50, 32, 105, 75], available: 300)
        #expect(p == TablePlan(minimum: [50, 32, 105, 75], maximum: [170, 32, 105, 109], scrolls: false))
    }

    /// Without that room the figures wrap at their spaces before the table scrolls.
    @Test func figuresWrapBeforeTheTableScrolls() {
        let p = TablePlan.fit(natural: [170, 32, 105, 109], minimum: [50, 32, 50, 55], whole: [50, 32, 105, 75], available: 240)
        #expect(p == TablePlan(minimum: [50, 32, 50, 55], maximum: [170, 32, 105, 109], scrolls: false))
        #expect(TablePlan.fit(natural: [170, 32, 105, 109], minimum: [50, 32, 50, 55], whole: [50, 32, 105, 75], available: 180).scrolls)
    }

    /// What a line of figures is: digits with their signs and units, no words.
    @Test func linesOfFigures() {
        for line in ["6,120 / 14,800", "0.5–1.5", "18℃", "-3.2%", "$1,200", "12:30", "40% / 65%"] {
            #expect(MarkdownTableText.figures(line), "\(line)")
        }
        for line in ["约 0.8 小时", "A-1042", "about 4 h", "-", "第 3 部分"] {
            #expect(!MarkdownTableText.figures(line), "\(line)")
        }
    }

    /// A cell of figures or a short line is kept whole; a sentence only by its longest word.
    @Test func wholePiecesOfACell() {
        func measure(_ cell: String) -> MarkdownTableText.Measure {
            MarkdownTableText.measure("| t |\n| --- |\n| \(cell) |", fontSize: 15)
        }
        let figures = measure("6,120 / 14,800")
        #expect(figures.whole == figures.natural && figures.minimum[0] < figures.natural[0])
        let short = measure("约 0.8 小时")
        #expect(short.whole == short.natural)
        let sentence = measure("第 1 部分 C、第 3 部分 C，其余外包")
        #expect(sentence.whole[0] < sentence.natural[0] && sentence.whole[0] > sentence.minimum[0])
        #expect(sentence.whole[0] == MarkdownTableText.sentenceLine * 15, "a column of sentences keeps a few words' width")
        let broken = measure("约 0.5–1.5 小时<br>（后半部分较慢）")
        #expect(broken.whole[0] < broken.natural[0], "a line of words longer than a short line wraps")
        let narrow = measure("第 3 部")
        #expect(narrow.whole == narrow.natural, "never more than its widest cell")
    }

    /// Before the width is known the table fits: it is drawn as the Grid shares whatever width it is offered.
    @Test func fitsBeforeTheWidthIsKnown() {
        let p = TablePlan.fit(natural: Array(repeating: 60, count: 6) + [500], minimum: Array(repeating: 50, count: 7), available: nil)
        #expect(!p.scrolls && p.maximum.last == 500)
    }

    /// Four cells, three gaps and the Grid's two pads.
    @Test func chromeOfFourColumns() {
        #expect(TablePlan.chrome(columns: 4) == 4 * 2 * Theme.Space.s + 5 * Theme.Size.hairline)
    }

    /// MarkdownUI draws `<br>` in a cell as a line break: the cell is as wide as its widest line, and the break is no word.
    @Test func aBrokenCellIsAsWideAsItsWidestLine() {
        let broken = MarkdownTableText.measure("| t |\n| --- |\n| 约 0.5–1.5 小时<br>（后半部分较慢） |", fontSize: 15)
        let first = MarkdownTableText.measure("| t |\n| --- |\n| 约 0.5–1.5 小时 |", fontSize: 15)
        let second = MarkdownTableText.measure("| t |\n| --- |\n| （后半部分较慢） |", fontSize: 15)
        let whole = MarkdownTableText.measure("| t |\n| --- |\n| 约 0.5–1.5 小时（后半部分较慢） |", fontSize: 15)
        #expect(broken.natural[0] == max(first.natural[0], second.natural[0]))
        #expect(broken.natural[0] < whole.natural[0])
        #expect(MarkdownTableText.rows("| a<br/>b | c<BR> |")[0] == ["a\nb", "c\n"])
    }

    @Test func rowsOfMarkdown() {
        let rows = MarkdownTableText.rows("| # | 事项 | 裁定 |\n| --- | :-: | ---: |\n| 1 | **小组件** | 见 [文档](https://x) 和 `a\\|b` |")
        #expect(rows == [["#", "事项", "裁定"], ["1", "小组件", "见 文档 和 a|b"]])
    }

    /// Each column's alignment from the delimiter row, as GFM reads it (#3863): `--:` trailing, `:-:` centered, `:--`
    /// and `---` leading.
    @Test func alignmentsOfTheDelimiterRow() {
        #expect(MarkdownTableText.alignments("| # | 事项 | 金额 | 备注 |\n| --- | :-: | ---: | :-- |\n| 1 | 甲 | 12.50 | 乙 |")
            == [.leading, .center, .trailing, .leading])
        // Without the outer pipes, with longer runs and spaces.
        #expect(MarkdownTableText.alignments("a | b | c\n:----: |----:| ---\n1 | 2 | 3") == [.center, .trailing, .leading])
        // As MarkdownUI writes a table back out, which is what `FittedTable` measures.
        let rendered = MarkdownContent("| a | b | c | d |\n|:-|:-:|-:|-|\n| 1 | 2 | 3 | 4 |").renderMarkdown()
        #expect(MarkdownTableText.alignments(rendered) == [.leading, .center, .trailing, .leading])
        #expect(MarkdownTableText.measure(rendered, fontSize: 15).alignments == [.leading, .center, .trailing, .leading])
        // No delimiter row: none, and every cell is leading.
        #expect(MarkdownTableText.alignments("| a | b |\n| 1 | 2 |").isEmpty)
    }

    /// Digits are measured as the cells draw them, tabular, so a right-aligned column of numbers lines up and a number
    /// never wraps for a digit wider than measured: six 1s are as wide as six 8s.
    @Test func digitsAreMeasuredTabular() {
        let ones = MarkdownTableText.measure("| n |\n| --: |\n| 111111 |", fontSize: 15).natural
        let eights = MarkdownTableText.measure("| n |\n| --: |\n| 888888 |", fontSize: 15).natural
        #expect(ones == eights)
    }
}

struct MarkdownTableTests {
    static let mixed = """
    | 批次 | 范围 | 状态 | 去向 |
    | --- | --- | --- | --- |
    | 甲 **ReleaseWW** | 乙 **ReviewWW** | 丙 **PreviewWW** | 丁 **DeliveryWW** |
    """

    @Test(arguments: [CGFloat(15), CGFloat(26)])
    func strongWordsInCJKCellsCanMakeTheTableScroll(fontSize: CGFloat) {
        let table = Self.mixed
        let regular = MarkdownTableText.measure(table.replacingOccurrences(of: "**", with: ""), fontSize: fontSize)
        let strong = MarkdownTableText.measure(MarkdownContent(table).renderMarkdown(), fontSize: fontSize)
        let regularMinimum = regular.minimum.reduce(0, +)
        let strongMinimum = strong.minimum.reduce(0, +)
        func plan(_ measure: MarkdownTableText.Measure, available: CGFloat) -> TablePlan {
            TablePlan.fit(natural: measure.natural, minimum: measure.minimum, whole: measure.whole, available: available)
        }

        #expect(strongMinimum > regularMinimum)
        #expect(!plan(regular, available: regularMinimum).scrolls)
        #expect(plan(strong, available: regularMinimum).scrolls)
        #expect(plan(strong, available: strongMinimum.nextDown).scrolls)
        #expect(!plan(strong, available: strongMinimum).scrolls)
    }

    @Test func onlyTheStrongRunGetsTheStrongerWeight() {
        func measure(_ cell: String) -> MarkdownTableText.Measure {
            MarkdownTableText.measure("| t |\n| --- |\n| \(cell) |", fontSize: 26)
        }
        let regular = measure("WWW 稳定交付 ReleaseWW")
        let mixed = measure("__WWW__ 稳定交付 ReleaseWW")
        let strong = measure("**WWW 稳定交付 ReleaseWW**")

        #expect(mixed.natural[0] > regular.natural[0])
        #expect(mixed.natural[0] < strong.natural[0])
        #expect(mixed.minimum == regular.minimum)
    }

    @Test func aStrongRunAfterALineBreakKeepsItsWidth() {
        func measure(_ cell: String) -> MarkdownTableText.Measure {
            MarkdownTableText.measure("| t |\n| --- |\n| \(cell) |", fontSize: 26)
        }
        let lastLine = measure("交付 **ReleaseWW**")
        let broken = measure("状态<br>交付 **ReleaseWW**")
        #expect(broken.natural == lastLine.natural && broken.minimum == lastLine.minimum)
    }

    @MainActor
    @Test(arguments: [ColorScheme.light, .dark])
    func firstLayoutClipsTheTableBeforeItKnowsTheWidth(scheme: ColorScheme) throws {
        let previous = FittedTable.recentWidth
        defer { FittedTable.recentWidth = previous }
        FittedTable.recentWidth = 640
        let width = 220
        let view = Markdown(MarkdownContent(Self.mixed))
            .markdownTheme(.persona)
            .frame(width: CGFloat(width), alignment: .leading)
            .padding(.trailing, 48)
            .environment(\.colorScheme, scheme)
            .environment(\.dynamicTypeSize, .large)
        let renderer = ImageRenderer(content: view)
        renderer.scale = 2
        let image = try #require(renderer.cgImage)
        var pixels = [UInt8](repeating: 0, count: image.width * image.height * 4)
        let context = try #require(CGContext(
            data: &pixels, width: image.width, height: image.height, bitsPerComponent: 8,
            bytesPerRow: image.width * 4, space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ))
        context.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))

        let edge = width * 2
        var inside = 0
        var outside = 0
        for offset in stride(from: 3, to: pixels.count, by: 4) where pixels[offset] != 0 {
            if (offset / 4) % image.width < edge { inside += 1 } else { outside += 1 }
        }
        #expect(inside > 0)
        #expect(outside == 0, "the table drew \(outside) pixels past the offered width")

        func alpha(x: Int, row: Int) -> UInt8 { pixels[(row * image.width + x) * 4 + 3] }
        let edgeRow = try #require((0..<image.height).first { row in
            (0..<edge).contains { alpha(x: $0, row: row) != 0 }
        })
        #expect(alpha(x: 0, row: edgeRow) == 0)
        #expect(alpha(x: edge - 1, row: edgeRow) == 0)
    }
}
