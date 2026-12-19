import MarkdownUI
import Observation
import PersonaKit
import SwiftUI
import Testing
@testable import Persona

/// A reply's table and code blocks are as tall as their rows and lines (#10012): a table was cut under a row, the
/// paragraph after it drawn whole right under the cut. Offered less height than they need, they keep it all, as the
/// theme's paragraphs keep their lines; their columns fitted again after they were first drawn (the width they get
/// changes, a streamed reply's table grows), they grow and shrink with them. Each is compared with the same reply drawn
/// once, as it ends up, from the start. The views are hosted in a window, as `AnswerPartsLookTests` does: the table
/// fits its columns after a first layout, and MarkdownUI spaces its blocks after one.
@MainActor
@Suite(.serialized)
struct ReplyBlockHeightTests {
    /// Three columns, empty cells, a first column that fits on one line where there is room and wraps where there is
    /// not, and a paragraph after the table: the shape of the table the bug was reported on, in made-up words.
    static let table = """
    先看总时长，按几种做法分开算：

    | 做法 | 拿到第一版 | 全部完成 |
    | --- | --- | --- |
    | 自己做，熟手 | 约 20 天 | |
    | 自己做，一般 | 约 26 天 | 约 35 天 |
    | 自己做，新手 | 约 33 天 | |
    | 请人帮忙，约 $22 | | 约 23 天 |
    | 全部外包，约 $88 | 约 6 天 | 约 15 天 |
    | 混合做，核心部分自己做 | 约 12 天 | |

    表格后的这一段从最后一行下面开始。
    """

    static let code = """
    改完重启一次：

    ```yaml
    service:
      name: example-builder
      env:
        EXAMPLE_TOKEN_FILE: /etc/example/token
      restart: on-failure
    ```

    代码块后的这一段从最后一行下面开始。
    """

    /// The shape of the table #21184 was reported on, in made-up words: four columns, the first the longest, a cell of the
    /// last broken by `<br>`, ten rows; on a phone its long columns share the width and wrap.
    static let fourColumns = """
    | 批次 | 并发 | 已生成 | 生成还要 |
    | --- | --- | --- | --- |
    | 第 3 部分 A-1042 | 128 | 6,120 / 14,800 | 约 0.8 小时 |
    | 第 1 部分 A-1047 | 128 | 3,410 / 14,800 | 约 1.2 小时 |
    | 第 2 部分 A-1049 | 128 | 3,388 / 14,800 | 约 1.1 小时 |
    | 第 1 部分 B-1051 | 256 | 452 / 9,100 | 约 1.3 小时 |
    | 第 2 部分 D-1053 | 256 | 641 / 4,400 | 约 0.5–1.5 小时<br>（后半部分较慢） |
    | 第 1 部分 D-1044 | 128 | 1,230 / 4,400 | 约 2 小时 |
    | 第 2 部分 B-1038 | 64 | 3,470 / 9,100 | 约 1.8 小时 |
    | 第 1 部分 C、第 3 部分 C | 64 | 2,050 / 6,200 | 约 1.6 小时 |
    | 第 2 部分 C-1036 | 64 | 1,980 / 6,200 | 约 1.7 小时 |
    | 第 3 部分 B-1055 | 32 | 210 / 9,100 | 约 4 小时 |
    """

    /// Too many columns for a phone even at their narrowest: it scrolls sideways.
    static let wideTable = """
    | 城市 | 温度 | 湿度 | 风速 | 降雨 | 空气质量 | 数据来源 | 更新时间 | 备注 |
    | --- | --- | --- | --- | --- | --- | --- | --- | --- |
    | 北京 | 18℃ | 40% | 3 级 | 10% | 良 | 示例气象开放平台 | 每小时整点 | 夜间降到每三小时 |
    | 上海 | 21℃ | 65% | 2 级 | 30% | 优 | 示例气象开放平台 | 每小时整点 | 夜间降到每三小时 |
    """

    /// The phone's width for a reply, and one with room for every column on one line.
    static let narrow: CGFloat = 330
    static let wide: CGFloat = 640

    @Observable final class Shown {
        var width: CGFloat
        var text: String
        var typeSize: DynamicTypeSize
        /// The height offered to the reply; nil: what it needs.
        var offer: CGFloat?

        init(width: CGFloat, text: String, offer: CGFloat? = nil, typeSize: DynamicTypeSize = .large) {
            self.width = width
            self.text = text
            self.offer = offer
            self.typeSize = typeSize
        }
    }

    /// Offers the reply `height` (nil: the height it is offered) and is as tall as the reply then is, more included.
    private struct Offered: Layout {
        var height: CGFloat?

        func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
            subviews.first?.sizeThatFits(ProposedViewSize(width: proposal.width, height: height ?? proposal.height)) ?? .zero
        }

        func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
            subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: height ?? bounds.height))
        }
    }

    private struct Host: View {
        let shown: Shown
        let box: ReplyHeightBox

        var body: some View {
            Offered(height: shown.offer) {
                Markdown(MarkdownMemo.content(shown.text))
                    .markdownTheme(.persona)
                    .markdownSoftBreakMode(.lineBreak)
                    .environment(\.dynamicTypeSize, shown.typeSize)
            }
            .frame(width: shown.width, alignment: .topLeading)
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { box.height = $0 }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    /// The reply's height in a window once it has settled; `change` runs once it has, and it settles again.
    private func height(_ shown: Shown, change: (() -> Void)? = nil) async throws -> CGFloat {
        let box = ReplyHeightBox()
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(x: 0, y: 0, width: Self.wide + 60, height: 3000)
        window.windowLevel = .alert + 1
        window.rootViewController = UIHostingController(rootView: Host(shown: shown, box: box))
        window.makeKeyAndVisible()
        defer { window.isHidden = true }
        try await settle(window, box)
        if let change {
            change()
            try await settle(window, box)
        }
        return box.height
    }

    /// The sideways scroll views in the reply once it has settled: what each shows and what it holds. The reply starts
    /// with a line of words: a scroll view at the window's top edge runs on under its safe area, taller than drawn.
    private func scrollViews(_ shown: Shown) async throws -> [(bounds: CGSize, content: CGSize)] {
        let box = ReplyHeightBox()
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(x: 0, y: 0, width: Self.wide + 60, height: 3000)
        window.windowLevel = .alert + 1
        shown.text = "表格前的一段。\n\n" + shown.text
        window.rootViewController = UIHostingController(rootView: Host(shown: shown, box: box))
        window.makeKeyAndVisible()
        defer { window.isHidden = true }
        try await settle(window, box)
        var found: [(bounds: CGSize, content: CGSize)] = []
        func visit(_ view: UIView) {
            if let s = view as? UIScrollView { found.append((s.bounds.size, s.contentSize)) }
            view.subviews.forEach(visit)
        }
        visit(window)
        return found
    }

    /// The reply's height from one layout, before anything it learns from that layout is applied.
    private func firstLayoutHeight(_ text: String, width: CGFloat) -> CGFloat {
        let host = UIHostingController(rootView: Markdown(MarkdownMemo.content(text)).markdownTheme(.persona).markdownSoftBreakMode(.lineBreak))
        return host.sizeThatFits(in: CGSize(width: width, height: .greatestFiniteMagnitude)).height
    }

    /// Until the height has held for a quarter of a second (the table fits its columns a layout after the first).
    private func settle(_ window: UIWindow, _ box: ReplyHeightBox) async throws {
        var last: CGFloat = -1, steady = 0
        for _ in 0..<60 where steady < 5 {
            try await Task.sleep(for: .milliseconds(50))
            window.layoutIfNeeded()
            steady = box.height == last && box.height > 0 ? steady + 1 : 0
            last = box.height
        }
    }

    /// One layout gets a table right (#21184): its columns share the width it is offered in that same layout, so a table
    /// made anew where the last one was drawn (as MarkdownUI makes a streamed table every few characters) is as tall then
    /// as once it has settled. The columns used to wait for the width to come back from a first layout, the table drawn
    /// meanwhile at its one-line widths in a sideways scroll view that kept the size it measured then: on a phone it ran
    /// off the right edge and was cut under a row, the heading after it drawn on its lower edge. A table alone, so
    /// MarkdownUI's spacing between blocks (learned after a first layout too) is not in it.
    @Test func tableIsRightInItsFirstLayout() async throws {
        let rows = Self.table.components(separatedBy: "\n").filter { $0.hasPrefix("|") }.joined(separator: "\n")
        for text in [Self.fourColumns, rows] {
            let settled = try await height(Shown(width: Self.narrow, text: text))
            FittedTable.recentWidth = Self.narrow // the last table drawn, whatever other tests drew meanwhile
            let first = firstLayoutHeight(text, width: Self.narrow)
            #expect(abs(first - settled) <= 1, "first layout \(first) pt, settled \(settled) pt")
        }
    }

    /// A table that fits sits in no sideways scroll view, which would keep the size it first measured; one that cannot
    /// fit scrolls to its last column and is as tall as its rows (#21184). The wide table is drawn first where it fits, so
    /// on the phone's width it starts as one that fits (a new table starts from the last one's width) and has to find out
    /// it does not: drawn so, it once widened the whole reply around it and then fitted that, never scrolling.
    @Test func onlyATableThatCannotFitScrolls() async throws {
        let fits = try await scrollViews(Shown(width: Self.narrow, text: Self.fourColumns))
        #expect(fits.isEmpty, "a table that fits in a scroll view: \(fits)")
        let roomy = try await scrollViews(Shown(width: Self.wide, text: Self.wideTable))
        #expect(roomy.isEmpty, "a table that fits at \(Self.wide) pt in a scroll view: \(roomy)")
        let wide = try await scrollViews(Shown(width: Self.narrow, text: Self.wideTable))
        #expect(wide.count == 1, "\(wide)")
        if let s = wide.first {
            #expect(s.bounds.width <= Self.narrow, "wider than the reply: \(s)")
            #expect(s.content.width > s.bounds.width + 1, "nothing to scroll to: \(s)")
            #expect(abs(s.content.height - s.bounds.height) <= 1, "cut: shows \(s.bounds.height) pt of \(s.content.height) pt")
        }
    }

    @Test(arguments: [DynamicTypeSize.large, .accessibility5])
    func mixedStrongTableKeepsItsScrollingViewportInsideTheReply(typeSize: DynamicTypeSize) async throws {
        let width: CGFloat = 280
        let views = try await scrollViews(Shown(width: width, text: MarkdownTableTests.mixed, typeSize: typeSize))
        let viewport = try #require(views.first)
        #expect(views.count == 1)
        #expect(viewport.bounds.width <= width)
        #expect(viewport.content.width > viewport.bounds.width)
        #expect(abs(viewport.content.height - viewport.bounds.height) <= 1)
    }

    @Test func scrollingCellsKeepTheirWrappedLinesAtLargestTextSize() async throws {
        let short = """
        | 批次 | 范围 | 状态 | 去向 |
        | --- | --- | --- | --- |
        | 甲 **A** | 乙 **B** | 丙 **C** | 丁 **D** |
        """
        let width: CGFloat = 280
        let shortViews = try await scrollViews(Shown(width: width, text: short, typeSize: .accessibility5))
        let wrappedViews = try await scrollViews(Shown(width: width, text: MarkdownTableTests.mixed, typeSize: .accessibility5))
        let oneLine = try #require(shortViews.first)
        let wrapped = try #require(wrappedViews.first)
        #expect(wrapped.bounds.height > oneLine.bounds.height)
        #expect(abs(wrapped.content.height - wrapped.bounds.height) <= 1)
    }

    /// The four-column table after a paragraph, then a phone's width, as the reply settles: as tall as when drawn there
    /// from the start (the shape #21184 was reported on).
    @Test func fourColumnsNarrowedGrowWithTheirRows() async throws {
        let text = "按现在的速度，剩下几批大约要再跑 13–15 小时：\n\n" + Self.fourColumns + "\n\n### 校对决定完工时间\n\n表格后的这一段从最后一行下面开始。"
        let fresh = try await height(Shown(width: Self.narrow, text: text))
        let shown = Shown(width: Self.wide, text: text)
        let moved = try await height(shown) { shown.width = Self.narrow }
        #expect(abs(moved - fresh) <= 1, "wide, then narrow: \(moved) pt, drawn narrow from the start \(fresh) pt")
    }

    /// Offered 60 pt less than it needs, a table keeps all its rows (it gave the shortfall up and was cut).
    @Test func tableOfferedLessKeepsItsRows() async throws {
        let free = try await height(Shown(width: Self.narrow, text: Self.table))
        let offered = try await height(Shown(width: Self.narrow, text: Self.table, offer: free - 60))
        #expect(abs(offered - free) <= 1, "offered \(free - 60) pt: \(offered) pt, as tall as it needs \(free) pt")
    }

    /// The same for a code block's lines.
    @Test func codeBlockOfferedLessKeepsItsLines() async throws {
        let free = try await height(Shown(width: Self.narrow, text: Self.code))
        let offered = try await height(Shown(width: Self.narrow, text: Self.code, offer: free - 60))
        #expect(abs(offered - free) <= 1, "offered \(free - 60) pt: \(offered) pt, as tall as it needs \(free) pt")
    }

    /// Room for every column on one line, then a phone's width: the first column wraps and the table grows.
    @Test func narrowedTableGrowsWithItsRows() async throws {
        let fresh = try await height(Shown(width: Self.narrow, text: Self.table))
        let wide = try await height(Shown(width: Self.wide, text: Self.table))
        #expect(fresh > wide, "the narrow table has no wrapped rows: \(fresh) pt, wide \(wide) pt")
        let shown = Shown(width: Self.wide, text: Self.table)
        let moved = try await height(shown) { shown.width = Self.narrow }
        #expect(abs(moved - fresh) <= 1, "wide, then narrow: \(moved) pt, drawn narrow from the start \(fresh) pt")
    }

    /// A phone's width, then room for every column: the wrapped cells unwrap and the table is no taller than its rows.
    @Test func widenedTableShrinksToItsRows() async throws {
        let fresh = try await height(Shown(width: Self.wide, text: Self.table))
        let shown = Shown(width: Self.narrow, text: Self.table)
        let moved = try await height(shown) { shown.width = Self.wide }
        #expect(abs(moved - fresh) <= 1, "narrow, then wide: \(moved) pt, drawn wide from the start \(fresh) pt")
    }

    /// A streamed reply: the table with its short rows first, then the rows whose first cells wrap.
    @Test func grownTableGrowsWithItsRows() async throws {
        let lines = Self.table.components(separatedBy: "\n")
        let partial = (lines.prefix(7) + ["", lines.last ?? ""]).joined(separator: "\n")
        let fresh = try await height(Shown(width: Self.narrow, text: Self.table))
        let shown = Shown(width: Self.narrow, text: partial)
        let moved = try await height(shown) { shown.text = Self.table }
        #expect(abs(moved - fresh) <= 1, "rows added: \(moved) pt, drawn whole from the start \(fresh) pt")
    }
}

/// The drawn height, written by the view's geometry callback without redrawing anything.
private final class ReplyHeightBox {
    var height: CGFloat = 0
}
