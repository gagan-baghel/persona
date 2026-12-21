import MarkdownUI
import PersonaKit
import SwiftUI
import PersonaWire

// The components of an extension's View (docs/extensions/extensions.md「Declarative UI」「UI version 3」), drawn by `ExtensionItemRow`.

/// A row's look: what leads it (an icon, an avatar or a thumbnail), its title and subtitle, its value and badge, and a
/// chevron when it can be used (a spinner while it runs); `trailing` at its very end (a control, UI version 6).
/// At the accessibility text sizes the title wraps and the value and badge go under it, so neither is cut to a word
/// beside the other (#5634); the default sizes keep them on one line. In the hub's open pinned card (#23000,
/// `assistantCardPinned`) a row is a size smaller and its badge leads its second line, in the badge's color before a
/// " · ", or, without one, its title, as a tag.
struct ExtensionComponentRowLabel<Trailing: View>: View {
    var row: ExtensionRowComponent
    var model: (any ExtensionViewControlling)?
    var chevron: Bool
    @ViewBuilder var trailing: Trailing
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.assistantCardPinned) private var pinned

    var body: some View {
        HStack(spacing: Theme.Space.m) {
            leading
            if pinned {
                // First in line for the row's width, before the spacer.
                pinnedLines.layoutPriority(1)
            } else {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(row.title).font(Theme.Font.body).lineLimit(1).minimumScaleFactor(0.8)
                    if let s = row.subtitle, !s.isEmpty { Text(s).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(2) }
                }
                // A row with an action is a button's label, and a button centers the lines of its text: a subtitle on
                // two lines stays leading like every other row (#23000).
                .multilineTextAlignment(.leading)
            }
            Spacer(minLength: Theme.Space.s)
            details(lines: 1)
            if let action = row.action, model?.selected(action.id) == true {
                ThemedIcon(Theme.Icon.success).font(Theme.Font.labelStrong).foregroundStyle(Theme.positive)
                    .accessibilityLabel("Selected [Extension Components 7ecf1c]")
            } else if chevron {
                if let a = row.action, model?.running == a.id {
                    ProgressView().controlSize(.small)
                } else {
                    ThemedIcon(Theme.Icon.disclosure).font(Theme.Font.labelStrong).foregroundStyle(.tertiary)
                }
            }
            trailing
        }
        .contentShape(.rect)
    }

    /// A row's lines in an open pinned card: its title, and its subtitle in two lines at most; the badge before the
    /// subtitle in its own color, or as a tag before the title when there is no subtitle.
    private var pinnedLines: some View {
        let subtitle = row.subtitle ?? ""
        let badge = row.badge.flatMap { $0.text.isEmpty ? nil : $0 }
        return VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(spacing: Theme.Space.sm) {
                if let badge, subtitle.isEmpty {
                    Text(badge.text)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(Self.ink(badge))
                        .padding(.horizontal, Theme.Space.sm)
                        .padding(.vertical, Theme.Space.xxs)
                        .background(Self.ink(badge).opacity(0.14), in: .rect(cornerRadius: Theme.Radius.badge))
                }
                // Every row's title the same size: a minimum scale shrank some short titles to 0.8 in this nested
                // layout, row by row; one too long for the line ends in "…" instead.
                Text(row.title).font(Theme.Font.secondary).lineLimit(1)
            }
            if !subtitle.isEmpty {
                Group {
                    if let badge {
                        Text(badge.text).foregroundStyle(Self.ink(badge)).fontWeight(.semibold) + Text(verbatim: " · ") + Text(subtitle)
                    } else {
                        Text(subtitle)
                    }
                }
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .lineLimit(2)
            }
        }
        .multilineTextAlignment(.leading)
    }

    /// A badge's words in the pinned card: its tone's text color, else its named color's (`pinnedInk`).
    private static func ink(_ b: ExtensionBadge) -> Color {
        if let t = b.tone, t != "neutral" { return t == "caution" ? Theme.cautionText : ExtensionUIStyle.tone(t) }
        return pinnedInk(b.color)
    }

    /// The trend (UI version 6), the value and the badge: after the title's column (in the pinned card the badge is in
    /// the lines, `pinnedLines`).
    @ViewBuilder private func details(lines: Int) -> some View {
        // UI version 6: its trend before its value.
        if let spark = row.spark { ExtensionSparkLine(spark: spark) }
        if let v = row.value, !v.isEmpty { ExtensionChangingText(v).font(Theme.Font.body.monospacedDigit()).foregroundStyle(.secondary).lineLimit(lines) }
        if let b = row.badge, !pinned {
            // Drawn again with another tone, its colors change; with other words, they fade in (#37).
            Chip(text: b.text, look: ExtensionUIStyle.badge(b))
                .contentTransition(.opacity)
                .animation(reduceMotion ? nil : Theme.Motion.state, value: b)
        }
    }

    @ViewBuilder private var leading: some View {
        if let t = row.thumbnail, let url = Self.image(t.url ?? "") {
            let wide = t.aspect == ExtensionThumbnailAspect.wide
            ExtensionRemoteImage(url: url)
                .scaledFrame(width: wide ? Theme.Size.box80 : Theme.Size.box50, height: Theme.Size.box50)
                .clipShape(.rect(cornerRadius: Theme.Radius.badge))
                .accessibilityHidden(true)
        } else if let t = row.thumbnail, let path = t.path {
            // UI version 6: the extension's own picture, served by the hub for this page.
            let wide = t.aspect == ExtensionThumbnailAspect.wide
            ExtensionPicture(src: ExtensionImageSource(path: path), model: model, points: wide ? Theme.Size.box80 : Theme.Size.box50)
                .scaledFrame(width: wide ? Theme.Size.box80 : Theme.Size.box50, height: Theme.Size.box50)
                .clipShape(.rect(cornerRadius: Theme.Radius.badge))
                .accessibilityHidden(true)
        } else if let a = row.avatar, let path = a.path, a.url == nil {
            ExtensionPicture(src: ExtensionImageSource(path: path), model: model, points: Theme.Size.wellL)
                .scaledFrame(width: Theme.Size.wellL, height: Theme.Size.wellL)
                .clipShape(.circle)
                .accessibilityHidden(true)
        } else if let a = row.avatar, a.url != nil || a.text?.isEmpty == false {
            Group {
                if let url = a.url.flatMap(Self.image) {
                    ExtensionRemoteImage(url: url, fallback: a.text)
                } else {
                    Monogram(name: a.text ?? "", size: Theme.Size.wellL, fill: Theme.Fill.chip, font: Theme.Font.labelStrong, letters: 2)
                }
            }
            .scaledFrame(width: Theme.Size.wellL, height: Theme.Size.wellL)
            .clipShape(.circle)
            .accessibilityHidden(true)
        } else if let i = row.icon, !i.isEmpty, let hue = ExtensionUIStyle.color(row.iconColor) {
            // UI version 6: its named color on the app's tile.
            IconTile(ExtensionUIStyle.icon(i), tint: hue).accessibilityHidden(true)
        } else if let i = row.icon, !i.isEmpty {
            // The icon and its column stop growing at the largest standard size, where the glyph still fits: past it the
            // glyph followed the text to 3 × while the column stopped at `sizeScale`'s 1.6 ×, and spilled into the
            // title and past the inset (#4841). The title keeps growing; the default sizes are unchanged.
            ThemedIcon(ExtensionUIStyle.icon(i))
                .font(Theme.Font.heading)
                .foregroundStyle(Theme.accent)
                .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .accessibilityHidden(true)
        }
    }

    /// An image the extension points at: https only, loaded without any of the app's credentials.
    static func image(_ s: String) -> URL? {
        ExtensionImageCache.url(s)
    }
}

extension ExtensionComponentRowLabel where Trailing == EmptyView {
    init(row: ExtensionRowComponent, model: (any ExtensionViewControlling)?, chevron: Bool) {
        self.init(row: row, model: model, chevron: chevron) { EmptyView() }
    }
}

/// A picture an extension points at (a row's avatar or thumbnail): loaded with a session that sends no cookies or
/// credentials, a placeholder while it loads and when it cannot be loaded.
struct ExtensionRemoteImage: View {
    var url: URL
    /// An avatar's letters when the picture fails.
    var fallback: String?
    /// Catalog logos use the existing extension mark while loading or unavailable.
    var fallbackSymbol: String? = nil
    var points: CGFloat = Theme.Size.box80
    var contentMode: ContentMode = .fill
    @Environment(\.displayScale) private var displayScale
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var image: Image?
    @State private var failed = false

    private struct Request: Hashable { var url: URL; var pixels: Int }

    var body: some View {
        ZStack {
            if let image {
                image.resizable().aspectRatio(contentMode: contentMode)
            } else if let fallbackSymbol {
                ThemedIcon(fallbackSymbol).font(Theme.Font.heading).foregroundStyle(Theme.accent)
            } else if failed, let f = fallback, !f.isEmpty {
                Monogram(name: f, size: Theme.Size.wellL, fill: Theme.Fill.chip, font: Theme.Font.labelStrong, letters: 2)
            } else {
                Rectangle().fill(Theme.Fill.chip)
            }
        }
        .task(id: Request(url: url, pixels: Int(ceil(points * displayScale * Theme.sizeScale(typeSize))))) {
            image = nil
            failed = false
            let pixels = Int(ceil(points * displayScale * Theme.sizeScale(typeSize)))
            guard let cg = await ExtensionImageCache.shared.image(url, maxPixel: pixels) else {
                if !Task.isCancelled { failed = true }
                return
            }
            guard !Task.isCancelled else { return }
            image = Image(decorative: cg, scale: displayScale)
        }
    }
}

/// Catalog artwork uses the same safe image component as extension rows, with a fitted logo and generic fallback.
struct ExtensionLogo: View {
    var url: String?
    var side: CGFloat = Theme.Size.wellM

    var body: some View {
        Group {
            if let url = ExtensionImageCache.url(url) {
                ExtensionRemoteImage(url: url, fallbackSymbol: Theme.Icon.plugins, points: side, contentMode: .fit)
            } else {
                ThemedIcon(Theme.Icon.plugins).font(Theme.Font.heading).foregroundStyle(Theme.accent)
            }
        }
        .scaledFrame(width: side, height: side)
        .clipShape(.rect(cornerRadius: Theme.Radius.badge))
        .accessibilityHidden(true)
    }
}

/// An extension's `markdown`: the safe subset (headings, paragraphs, lists, emphasis, code, quotes, links) in the chat's
/// theme. Pictures are never loaded; links open in the app, https only.
struct ExtensionMarkdown: View {
    var text: String
    @Binding var link: LinkTarget?
    @Environment(\.extensionPicture) private var picture
    @Environment(\.extensionDisplaysEvidence) private var displaysEvidence

    var body: some View {
        Markdown(SingleTildeEscape.apply(text))
            // In a picture the share card's theme: its code blocks wrap (`ImageRenderer` draws no scroll views).
            .markdownTheme(picture ? .card : .persona)
            .markdownImageProvider(NoImages())
            .markdownInlineImageProvider(NoImages())
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
            .environment(\.openURL, OpenURLAction { url in
                if !displaysEvidence, url.scheme?.lowercased() == "https" { link = LinkTarget(url: url) }
                return .handled
            })
            .accessibilityIdentifier("plugin-ui-markdown")
            // An extension card's words look up on a tap (#10977); never in a picture of it.
            .textLookupSurface(picture || displaysEvidence ? "" : "card")
    }

    /// The subset has no pictures: whatever an image points at is not loaded.
    private struct NoImages: ImageProvider, InlineImageProvider {
        func makeImage(url: URL?) -> some View { EmptyView() }
        func image(with url: URL, label: String) async throws -> Image { throw URLError(.unsupportedURL) }
    }
}

/// An extension's `table`: its columns' titles, its rows, a cell on one line each; wider than the screen it scrolls
/// sideways. Its caption under it. In a picture (`extensionPicture`) it fits the width and its cells wrap: a picture
/// cannot scroll, and `ImageRenderer` draws no scroll views at all.
struct ExtensionTable: View {
    var table: ExtensionTableComponent
    @Environment(\.extensionPicture) private var picture
    @State private var presentation = ExtensionTablePresentation()

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if picture {
                grid(ExtensionTablePresentation(table: table))
            } else {
                ScrollView(.horizontal) {
                    grid(presentation)
                }
                .textSelection(.enabled)
                .onChange(of: table, initial: true) { _, table in presentation.update(table) }
            }
            if let c = table.caption, !c.isEmpty { Text(c).font(Theme.Font.label).foregroundStyle(.secondary) }
        }
        .accessibilityIdentifier("plugin-ui-table")
    }

    private func grid(_ display: ExtensionTablePresentation) -> some View {
        let columns = table.columns.prefix(ExtensionTablePresentation.columnLimit)
        let sourceRows = table.rows.prefix(ExtensionTablePresentation.rowLimit)
        return Grid(alignment: .leading, horizontalSpacing: Theme.Space.l, verticalSpacing: Theme.Space.s) {
            GridRow {
                ForEach(columns.indices, id: \.self) { index in
                    header(columns[index].title, column: index)
                        .gridColumnAlignment(columns[index].align == ExtensionTableAlign.end ? .trailing : .leading)
                }
            }
            Divider().gridCellUnsizedAxes(.horizontal)
            ForEach(display.sortedRows ?? Array(sourceRows.indices), id: \.self) { row in
                if sourceRows.indices.contains(row) {
                    GridRow {
                        ForEach(columns.indices, id: \.self) { column in
                            cell(ExtensionTablePresentation.value(in: sourceRows[row], at: column),
                                 alignsToEnd: columns[column].align == ExtensionTableAlign.end,
                                 style: display.style(row: row, column: column))
                        }
                    }
                }
            }
        }
        .padding(.vertical, Theme.Space.xs)
    }

    @ViewBuilder
    private func header(_ title: String, column: Int) -> some View {
        if table.sortable == true, !picture {
            let direction = presentation.direction(in: column)
            Button {
                presentation.cycleSort(column: column, in: table)
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    Text(title).lineLimit(1)
                    ThemedIcon(sortIcon(direction)).accessibilityHidden(true)
                }
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .tapTargetHeight()
                .frame(minWidth: Theme.Size.tapTarget)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(.isHeader)
            .accessibilityValue(sortDescription(direction))
            .accessibilityIdentifier("plugin-ui-table-sort-\(column)")
        } else {
            Text(title).font(Theme.Font.labelStrong).foregroundStyle(.secondary).lineLimit(picture ? nil : 1)
                .accessibilityAddTraits(.isHeader)
        }
    }

    private func sortIcon(_ direction: ExtensionTablePresentation.Direction?) -> String {
        switch direction {
        case .ascending: Theme.Icon.collapse
        case .descending: Theme.Icon.expand
        case nil: Theme.Icon.upDown
        }
    }

    private func sortDescription(_ direction: ExtensionTablePresentation.Direction?) -> Text {
        switch direction {
        case .ascending: Text("Ascending [Visual Answer Table]")
        case .descending: Text("Descending [Visual Answer Table]")
        case nil: Text("Original order [Visual Answer Table]")
        }
    }

    @ViewBuilder
    private func cell(_ value: String, alignsToEnd: Bool, style: ExtensionTableCellStyle?) -> some View {
        let text = Text(value)
            .font(alignsToEnd ? Theme.Font.secondary.monospacedDigit() : Theme.Font.secondary)
            .lineLimit(picture ? nil : 1)
            .fixedSize(horizontal: !picture, vertical: true)
        if let style {
            HStack(spacing: Theme.Space.xs) {
                toneMark(style.tone)
                text
                if let badge = style.badge {
                    Chip(text: badge.text, look: ExtensionUIStyle.badge(badge), compact: true)
                }
            }
            .padding(.horizontal, Theme.Space.xs)
            .background(style.tone.map(toneFill) ?? .clear, in: .rect(cornerRadius: Theme.Radius.badge))
        } else {
            text
        }
    }

    @ViewBuilder
    private func toneMark(_ tone: String?) -> some View {
        switch tone {
        case ExtensionTone.positive:
            ThemedIcon(Theme.Icon.success).accessibilityLabel(Text("Positive [Visual Answer Table]"))
        case ExtensionTone.caution:
            ThemedIcon(Theme.Icon.error).accessibilityLabel(Text("Caution [Visual Answer Table]"))
        case ExtensionTone.danger:
            ThemedIcon(Theme.Icon.critical).accessibilityLabel(Text("Danger [Visual Answer Table]"))
        default:
            EmptyView()
        }
    }

    private func toneFill(_ tone: String) -> Color {
        switch tone {
        case ExtensionTone.positive, ExtensionTone.caution, ExtensionTone.danger:
            Theme.softTint(ExtensionUIStyle.tone(tone))
        default:
            Theme.Fill.well
        }
    }
}

/// Local order projects source indexes without changing the payload. Cell styles always use source coordinates.
nonisolated struct ExtensionTablePresentation {
    static let rowLimit = 100
    static let columnLimit = 8
    private static let styleLimit = 200

    enum Direction: Equatable {
        case ascending, descending
    }

    private struct Sort {
        let column: Int
        let direction: Direction
    }

    private struct Cell: Hashable {
        let row: Int
        let column: Int
    }

    private struct SortValue {
        let row: Int
        let text: String
        let number: Double?

        init(row: Int, text: String) {
            self.row = row
            self.text = text
            let parsed = Double(text.trimmingCharacters(in: .whitespacesAndNewlines))
            self.number = parsed?.isFinite == true ? parsed : nil
        }

        func compare(to other: Self) -> ComparisonResult {
            // Keep numbers together so a column mixing numbers and words still has a consistent order.
            switch (number, other.number) {
            case let (number?, otherNumber?):
                if number == otherNumber { return .orderedSame }
                return number < otherNumber ? .orderedAscending : .orderedDescending
            case (_?, nil): return .orderedAscending
            case (nil, _?): return .orderedDescending
            case (nil, nil): return text.localizedStandardCompare(other.text)
            }
        }
    }

    private var sort: Sort?
    private var styles: [Cell: ExtensionTableCellStyle] = [:]
    private(set) var sortedRows: [Int]?

    init() {}

    init(table: ExtensionTableComponent) {
        update(table)
    }

    static func value(in row: [String], at column: Int) -> String {
        row.indices.contains(column) ? row[column] : ""
    }

    mutating func update(_ table: ExtensionTableComponent) {
        let rows = table.rows.prefix(Self.rowLimit).indices
        let columns = table.columns.prefix(Self.columnLimit).indices
        styles.removeAll(keepingCapacity: true)
        for style in (table.cellStyles ?? []).prefix(Self.styleLimit) {
            guard rows.contains(style.row), columns.contains(style.col) else { continue }
            styles[Cell(row: style.row, column: style.col)] = style
        }
        if let sort, table.sortable != true || !columns.contains(sort.column) { self.sort = nil }
        updateOrder(table)
    }

    func direction(in column: Int) -> Direction? {
        sort?.column == column ? sort?.direction : nil
    }

    func style(row: Int, column: Int) -> ExtensionTableCellStyle? {
        styles[Cell(row: row, column: column)]
    }

    mutating func cycleSort(column: Int, in table: ExtensionTableComponent) {
        guard table.sortable == true, table.columns.prefix(Self.columnLimit).indices.contains(column) else { return }
        switch direction(in: column) {
        case nil: sort = Sort(column: column, direction: .ascending)
        case .ascending: sort = Sort(column: column, direction: .descending)
        case .descending: sort = nil
        }
        updateOrder(table)
    }

    private mutating func updateOrder(_ table: ExtensionTableComponent) {
        guard let sort else {
            sortedRows = nil
            return
        }
        let rows = table.rows.prefix(Self.rowLimit).indices
        let values = rows.map { SortValue(row: $0, text: Self.value(in: table.rows[$0], at: sort.column)) }
        let desired: ComparisonResult = sort.direction == .ascending ? .orderedAscending : .orderedDescending
        sortedRows = values.sorted { lhs, rhs in
            let order = lhs.compare(to: rhs)
            return order == .orderedSame ? lhs.row < rhs.row : order == desired
        }.map(\.row)
    }
}

/// An extension's `empty`: the app's empty state with its icon, words and at most one button.
struct ExtensionEmpty: View {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(AppModel.self) private var app
    var empty: ExtensionEmptyComponent
    var model: (any ExtensionViewControlling)?
    @Binding var link: LinkTarget?

    @State private var asking = false

    var body: some View {
        EmptyStateView(symbol: ExtensionUIStyle.icon(empty.icon), title: empty.title, message: empty.detail ?? "",
                       action: button, tint: ExtensionUIStyle.color(empty.iconColor))
            .frame(maxWidth: .infinity)
            .listRowBackground(Color.clear)
            .accessibilityIdentifier("plugin-ui-empty")
            .disabled(model?.managesConfirmation == true && empty.button.map { model?.isEnabled($0.action) != true } == true)
            .accessibleConfirmationDialog(empty.button?.action.confirm ?? "", isPresented: $asking, titleVisibility: .visible, hasCancel: true) {
                Button { run() } label: { Text(empty.button?.title ?? String(localized: "OK [Interactive Assistant View Card fac2a6]")).lineLimit(1) }
                    .accessibilityIdentifier("plugin-ui-confirm")
                Button("Cancel", role: .cancel) {}
            }
    }

    private var button: (title: String, run: () -> Void)? {
        guard let b = empty.button, let model else { return nil }
        return (b.title, {
            if b.action.confirm?.isEmpty == false, !model.managesConfirmation { asking = true } else { run() }
        })
    }

    private func run() {
        guard let b = empty.button, let model, model.isEnabled(b.action) else { return }
        let execute = model.prepared(b.action, with: [:], displayed: displayed)
        Task { ExtensionOutcome.show(await execute(), app: app, link: $link) }
    }
}

/// A section's `more`: a row at its end that loads the next part when it scrolls into view (once, until the extension
/// answers) or is tapped.
struct ExtensionMoreRow: View {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(AppModel.self) private var app
    var more: ExtensionMore
    var model: any ExtensionViewControlling
    @Binding var link: LinkTarget?

    var body: some View {
        Button { load() } label: {
            HStack(spacing: Theme.Space.s) {
                Text(more.title?.isEmpty == false ? more.title! : String(localized: "Load More")).lineLimit(1)
                if model.loadingMore == more.action.id { ProgressView().controlSize(.small) }
            }
            .frame(maxWidth: .infinity)
        }
        .disabled(model.loadingMore != nil || (model.managesConfirmation && !model.isEnabled(more.action)))
        .onAppear { if !model.managesConfirmation && more.action.copy == nil { load() } }
        .accessibilityIdentifier("plugin-ui-more")
    }

    private func load() {
        guard model.loadingMore == nil else { return }
        if let page = model as? ExtensionViewModel, let displayed {
            let execute = page.preparedMore(more, displayed: displayed)
            Task { ExtensionOutcome.show(await execute(), app: app, link: $link) }
        } else { Task { ExtensionOutcome.show(await model.more(more), app: app, link: $link) } }
    }
}

/// The page's `filter`: its choices as chips under the search field, the picked one on; picking another asks the
/// extension for the view at once.
struct ExtensionFilterChips: View {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(AppModel.self) private var app
    var filter: ExtensionFilter
    var model: any ExtensionViewControlling
    @Binding var link: LinkTarget?

    var body: some View {
        let picked = model.values[filter.name] ?? filter.value
        ScrollView(.horizontal) {
            HStack(spacing: Theme.Space.s) {
                ForEach(filter.choices.prefix(20)) { c in
                    FilterChip(title: c.label, on: c.value == picked) {
                        if let displayed {
                            let before = model.values[filter.name]
                            model.values[filter.name] = c.value
                            let execute = model.prepared(filter.action, with: [filter.name: c.value, "q": model.query], displayed: displayed)
                            Task {
                                let outcome = await execute()
                                if outcome.error != nil || outcome.cancelled { model.values[filter.name] = before }
                                ExtensionOutcome.show(outcome, app: app, link: $link)
                            }
                        } else { Task { ExtensionOutcome.show(await model.filter(c.value), app: app, link: $link) } }
                    }
                    .accessibilityIdentifier("plugin-ui-filter-\(c.value)")
                }
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.vertical, Theme.Space.xs)
        }
        .disabled(model.running != nil || (model.managesConfirmation && !model.isEnabled(filter.action)))
        .accessibilityLabel(filter.title ?? String(localized: "Filter"))
    }
}

/// A card's explicit search control. Unlike extension-page debounce, typing cannot send an assistant reply.
struct ExtensionSearchRow: View {
    var search: ExtensionSearch
    var model: any ExtensionViewControlling
    @Binding var link: LinkTarget?
    @Environment(AppModel.self) private var app

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            TextField(search.placeholder ?? String(localized: "Search"), text: Binding(get: { model.query }, set: { model.query = $0 }))
                .font(Theme.Font.body).textInputAutocapitalization(.never).autocorrectionDisabled()
                .onSubmit { run() }
            Button { run() } label: { ThemedIcon(Theme.Icon.search) }
                .themedButton().accessibilityLabel("Search")
        }
        .padding(Theme.Space.s)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control))
        .disabled(!model.isEnabled(search.action))
        .accessibilityIdentifier("assistant-view-search")
    }
    private func run() { Task { ExtensionOutcome.show(await model.search(), app: app, link: $link) } }
}

/// What using a control came to, on screen: an error or the extension's word as a toast, its link in the app.
enum ExtensionOutcome {
    @MainActor static func show(_ o: ExtensionViewModel.Outcome, app: AppModel, link: Binding<LinkTarget?>) {
        if let e = o.error {
            Haptics.error()
            app.toast = Toast(e, style: .error)
        } else if let t = o.toast {
            app.toast = Toast(t, style: .success)
        }
        if let target = o.openTarget {
            link.wrappedValue = nil
            app.openExtensionTarget(target, group: o.openGroup)
            return
        }
        if openHandoff(o, app: app) {
            link.wrappedValue = nil
            return
        }
        if let url = o.url, !app.openIfExtensionSettings(url, from: o.settingsOwner), !app.openIfAsk(url), !app.openIfSourcesGraph(url) {
            if let key = ExtensionConversationLink.session(url) {
                app.extensionOpen = nil
                link.wrappedValue = nil
                app.openAssistantConversation(key)
            } else {
                link.wrappedValue = LinkTarget(url: url)
            }
        }
    }

    @MainActor static func openHandoff(_ outcome: ExtensionViewModel.Outcome, app: AppModel) -> Bool {
        guard let url = outcome.url, case .page(let manager) = outcome.settingsOwner else { return false }
        if PhoneConnectorSettingsLink.matches(url.absoluteString) {
            app.openPhoneConnectorSettings()
            return true
        }
        return app.openIfCompose(url, manager: manager, group: outcome.openGroup)
    }
}

/// An extension's `chart`: its title, the chart (bars or lines, stacked when it says so; a donut or pie a `RingChart` of
/// the first series), what it says under it. A
/// series' tone is a role color, without one it takes the next data hue; values the extension did not write are compact
/// numbers with its unit. Compact (a card) when the environment says so.
struct ExtensionChartItem: View {
    let item: ExtensionChartComponent
    private let geometry: ExtensionChartGeometry?

    init(item: ExtensionChartComponent) {
        self.item = item
        geometry = ExtensionChartGeometry(item)
    }
    @Environment(\.pluginUICompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var series: [ExtensionChartSeries] { Array(item.series.prefix(4)) }
    /// The x axis: the first series' labels (the others line up with them).
    private var labels: [String] { series.first?.points.map(\.label) ?? [] }

    private var mapped: [DataChart.Series] {
        series.enumerated().map { i, s in
            DataChart.Series(name: s.name?.isEmpty == false ? s.name! : String(localized: "Series \(i + 1)"),
                             color: ExtensionUIStyle.series(s.tone) ?? ExtensionUIStyle.color(s.color), values: s.points.map(\.value),
                             displays: s.points.map(\.display))
        }
    }

    /// UI version 6 adds `area`; every other kind but `line` is drawn as bars.
    private var chartKind: DataChart.Kind {
        item.kind == "line" ? .line : item.kind == ExtensionChartKind.area ? .area : .bar
    }

    /// A stacked bar of one category (a single day's parts): it is a horizontal segmented bar, not a lone column.
    private var singleShare: [SegmentedShareBar.Share]? {
        let mapped = mapped
        guard let ratios = DataChart.singleCategoryShares(kind: chartKind, stacked: item.stacked == true, series: mapped) else { return nil }
        return mapped.enumerated().map { i, s in
            SegmentedShareBar.Share(id: i, color: s.color ?? DataChart.hues[i % DataChart.hues.count], ratio: ratios[i])
        }
    }

    var body: some View {
        if item.series.first?.points.isEmpty == false {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if let t = item.title, !t.isEmpty {
                    Text(t).font(compact ? Theme.Font.labelStrong : Theme.Font.secondaryStrong).foregroundStyle(compact ? .secondary : .primary).lineLimit(geometry == nil ? 1 : nil)
                }
                if item.kind == ExtensionChartKind.donut || item.kind == ExtensionChartKind.pie, let s = series.first {
                    RingChart(parts: s.points.map { RingChart.Part(label: $0.label, value: $0.value, display: $0.display ?? format($0.value)) },
                              center: item.center, pie: item.kind == ExtensionChartKind.pie)
                } else if item.kind == ExtensionChartKind.candlestick, let s = series.first {
                    // UI version 6: one series of open / high / low / close (value is the close), rising green unless
                    // the extension says red (as its market writes it).
                    let up = item.rising == "red" ? Theme.Diff.del : Theme.Diff.add
                    let down = item.rising == "red" ? Theme.Diff.add : Theme.Diff.del
                    CandleChart(candles: s.points.map { p in
                                    CandleChart.Candle(label: p.label, open: p.open ?? p.value, high: p.high ?? p.value, low: p.low ?? p.value,
                                                       close: p.close ?? p.value, volume: p.volume)
                                },
                                rising: up, falling: down, format: format, compact: compact)
                        .animation(reduceMotion ? nil : Theme.Motion.layout, value: item.series)
                } else if let geometry {
                    ExtensionChartV17(item: item, geometry: geometry, compact: compact)
                } else if let shares = singleShare {
                    if series.count > 1 { shareLegend }
                    SegmentedShareBar(shares: shares)
                } else {
                DataChart(kind: chartKind, labels: labels,
                          series: mapped,
                          stacked: item.stacked == true, format: format, compact: compact)
                // Drawn again with other values, the bars and lines move to them (#37).
                .animation(reduceMotion ? nil : Theme.Motion.layout, value: item.series)
                }
                if let d = item.detail, !d.isEmpty, !compact {
                    Text(d).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(3)
                }
            }
            .padding(.vertical, Theme.Space.xs)
        }
    }

    /// The color and name of each share, one line that wraps on a narrow card (the rows below carry the values).
    private var shareLegend: some View {
        let shares = singleShare ?? []
        return HStack(spacing: Theme.Space.m) {
            ForEach(Array(series.enumerated()), id: \.offset) { i, s in
                HStack(spacing: Theme.Space.xs) {
                    Circle().fill(shares.first { $0.id == i }?.color ?? DataChart.hues[i % DataChart.hues.count])
                        .scaledFrame(width: Theme.Size.dot, height: Theme.Size.dot)
                    Text(s.name?.isEmpty == false ? s.name! : String(localized: "Series \(i + 1)")).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                }
            }
        }
    }

    private func format(_ v: Double) -> String {
        let n = DataChart.compact(v)
        guard let u = item.unit, !u.isEmpty else { return n }
        return n + " " + u
    }
}

/// An extension's `spark` (UI version 6): a small trend line, in its named color, else its tone's, else the quiet ink.
struct ExtensionSparkLine: View {
    var spark: ExtensionSpark
    var width: CGFloat? = Theme.Size.box56

    var body: some View {
        if spark.values.filter(\.isFinite).count >= 2 {
            TrendLine(values: spark.values, color: Self.color(spark), fill: spark.fill == true, width: width)
        }
    }

    static func color(_ s: ExtensionSpark) -> Color {
        ExtensionUIStyle.color(s.color) ?? (s.tone == nil || s.tone == "neutral" ? Color.secondary : ExtensionUIStyle.tone(s.tone))
    }
}

/// An extension's `stat_grid`: a few numbers side by side (two or three a row on an iPhone, all of them in a row when
/// there is room), each with what it is and a line under it in its tone.
/// Inside a UI v14 reactive card, renders in the v3.5 Editorial Borderless Flat style with separated tabular digits +
/// muted units, quiet semantic status dots, and generous column breathing room so iPhone portrait never truncates.
struct ExtensionStatGrid: View {
    var stats: [ExtensionStat]
    var componentKey: String? = nil
    @Environment(\.extensionV14Runtime) private var v14Runtime
    @Environment(\.extensionItemLocation) private var itemLocation
    @Environment(\.assistantCardPinned) private var pinned

    /// The hub's open pinned card keeps its own look (#23000).
    private var isEditorialV14: Bool { v14Runtime != nil && !pinned }

    var body: some View {
        let shown = Array(stats.prefix(6))
        if isEditorialV14 {
            ViewThatFits(in: .horizontal) {
                editorialRow(shown)
                editorialGrid(shown, columns: 2)
                editorialStack(shown)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        } else {
            ViewThatFits(in: .horizontal) {
                row(shown, columns: shown.count)
                grid(shown, columns: shown.count == 4 ? 2 : 3)
                grid(shown, columns: 2)
            }
            .padding(.vertical, Theme.Space.xs)
        }
    }

    private func editorialRow(_ items: [ExtensionStat]) -> some View {
        HStack(alignment: .top, spacing: Theme.Space.flush) {
            ForEach(Array(items.enumerated()), id: \.offset) { idx, s in
                editorialCell(s, index: idx)
                    .fixedSize(horizontal: true, vertical: false)
                if idx < items.count - 1 {
                    Spacer(minLength: Theme.Space.s)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func editorialGrid(_ items: [ExtensionStat], columns: Int) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: EditorialV35.statColumnGap, verticalSpacing: EditorialV35.statRowGap) {
            ForEach(Array(stride(from: 0, to: items.count, by: columns)), id: \.self) { start in
                GridRow {
                    ForEach(start..<min(start + columns, items.count), id: \.self) { i in
                        editorialCell(items[i], index: i)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func editorialStack(_ items: [ExtensionStat]) -> some View {
        VStack(alignment: .leading, spacing: EditorialV35.statRowGap) {
            ForEach(Array(items.enumerated()), id: \.offset) { idx, s in
                editorialCell(s, index: idx)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func editorialCell(_ s: ExtensionStat, index: Int) -> some View {
        let label = v14Runtime?.boundSubString(literal: s.label, componentKey: componentKey, location: itemLocation, subIndex: index, field: "label") ?? s.label
        let value = v14Runtime?.boundSubString(literal: s.value, componentKey: componentKey, location: itemLocation, subIndex: index, field: "value") ?? s.value
        let detail = v14Runtime?.boundSubOptionalString(literal: s.detail, componentKey: componentKey, location: itemLocation, subIndex: index, field: "detail") ?? s.detail
        let tone = v14Runtime?.boundSubTone(literal: s.tone, componentKey: componentKey, location: itemLocation, subIndex: index, field: "tone") ?? s.tone
        let parts = EditorialMetricParts.split(value)

        return VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(label)
                .font(EditorialV35.metricLabelFont)
                .foregroundStyle(EditorialV35.ink3)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
            HStack(alignment: .firstTextBaseline, spacing: parts.tight ? Theme.Space.xxs : Theme.Space.xs) {
                ExtensionChangingText(parts.primary)
                    .font(EditorialV35.metricNumberFont)
                    .foregroundStyle(EditorialV35.ink)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                if let unit = parts.unit, !unit.isEmpty {
                    Text(unit)
                        .font(parts.tight ? EditorialV35.metricUnitTightFont : EditorialV35.metricUnitFont)
                        .foregroundStyle(EditorialV35.ink3)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }
            }
            if let spark = s.spark { ExtensionSparkLine(spark: spark) }
            if let d = detail, !d.isEmpty {
                HStack(spacing: Theme.Space.sm) {
                    if let dotColor = Self.editorialDotColor(for: tone) {
                        Circle()
                            .fill(dotColor)
                            .frame(width: EditorialV35.statusDot, height: EditorialV35.statusDot)
                    }
                    Text(d)
                        .font(Theme.Font.label.monospacedDigit())
                        .foregroundStyle(EditorialV35.ink2)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }

    private static func editorialDotColor(for tone: String?) -> Color? {
        switch tone {
        case "positive": EditorialV35.botanicalSage
        case "caution": EditorialV35.ochreSand
        case "danger": EditorialV35.terracotta
        default: nil
        }
    }

    private func row(_ items: [ExtensionStat], columns: Int) -> some View {
        HStack(alignment: .top, spacing: Theme.Space.l) {
            ForEach(Array(items.enumerated()), id: \.offset) { idx, s in cell(s, index: idx).fixedSize() }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func grid(_ items: [ExtensionStat], columns: Int) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: Theme.Space.l, verticalSpacing: Theme.Space.m) {
            ForEach(Array(stride(from: 0, to: items.count, by: columns)), id: \.self) { start in
                GridRow {
                    ForEach(start..<min(start + columns, items.count), id: \.self) { i in
                        cell(items[i], index: i).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
    }

    private func cell(_ s: ExtensionStat, index: Int) -> some View {
        let label = v14Runtime?.boundSubString(literal: s.label, componentKey: componentKey, location: itemLocation, subIndex: index, field: "label") ?? s.label
        let value = v14Runtime?.boundSubString(literal: s.value, componentKey: componentKey, location: itemLocation, subIndex: index, field: "value") ?? s.value
        let detail = v14Runtime?.boundSubOptionalString(literal: s.detail, componentKey: componentKey, location: itemLocation, subIndex: index, field: "detail") ?? s.detail
        let tone = v14Runtime?.boundSubTone(literal: s.tone, componentKey: componentKey, location: itemLocation, subIndex: index, field: "tone") ?? s.tone
        return VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            Text(label).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
            ExtensionChangingText(value).font(Theme.Font.heading.monospacedDigit()).lineLimit(1).minimumScaleFactor(0.6)
            if let spark = s.spark { ExtensionSparkLine(spark: spark) }
            if let d = detail, !d.isEmpty {
                Text(d).font(Theme.Font.label).foregroundStyle(ExtensionUIStyle.tone(tone)).lineLimit(1).minimumScaleFactor(0.8)
            }
        }
        .accessibilityElement(children: .combine)
    }
}

/// An extension's `segmented`: a few choices, one picked; picking another sends it to the extension at once (its
/// action, with `{name: value}`), whose answer is the view for it.
struct ExtensionSegmented: View {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(AppModel.self) private var app
    var item: ExtensionSegmentedComponent
    var model: any ExtensionViewControlling
    @Binding var link: LinkTarget?

    var body: some View {
        let choices = Array(item.choices.prefix(5))
        if choices.count >= 2 {
            SegmentedChoice(item.name, choices.map { ($0.value, $0.label) }, selection: Binding(
                get: { model.values[item.name] ?? (item.value.isEmpty ? choices[0].value : item.value) },
                set: { v in
                    if let displayed {
                        let before = model.values[item.name]
                        model.values[item.name] = v
                        let execute = model.prepared(item.action, with: [item.name: v], displayed: displayed)
                        Task {
                            let outcome = await execute()
                            if outcome.error != nil || outcome.cancelled { model.values[item.name] = before }
                            ExtensionOutcome.show(outcome, app: app, link: $link)
                        }
                    } else { Task { ExtensionOutcome.show(await model.choose(item.name, v, action: item.action), app: app, link: $link) } }
                }))
            // It has no label of its own (the name is the extension's key): a Mac picker would write the key beside it.
            .labelsHidden()
            .disabled(!model.isEnabled(item.action))
            .accessibilityIdentifier("plugin-ui-segmented-\(item.name)")
            .padding(.vertical, Theme.Space.xxs)
        }
    }
}

/// A button or row that sends its action back to the extension, asking first when it says so (a `push` opens its page
/// without asking the extension); the answer's word is a toast, its link opens in the app.
struct ExtensionActionButton<Content: View>: View {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(AppModel.self) private var app
    var action: ExtensionAction
    var title: String
    var destructive = false
    var model: any ExtensionViewControlling
    var values: [String: String] = [:]
    @Binding var link: LinkTarget?
    /// Its accessibility identifier; nil: `plugin-ui-action-<action id>`.
    var identifier: String? = nil
    /// A canvas or other transient container that a push closes after confirmation, before the page navigates.
    var onPush: (() -> Void)? = nil
    @ViewBuilder var label: Content
    @State private var asking = false

    var body: some View {
        Button(role: destructive ? .destructive : nil) {
            if action.confirm?.isEmpty == false, !model.managesConfirmation { asking = true } else { run() }
        } label: {
            label
        }
        // A Mac form draws a button in the accent whatever its role: red as on the phone (#1512).
        .tint(destructive ? Theme.danger : nil)
        .disabled(!model.isEnabled(action))
        .accessibilityIdentifier(identifier ?? "plugin-ui-action-\(action.id)")
        .accessibleConfirmationDialog(action.confirm ?? "", isPresented: $asking, titleVisibility: .visible, hasCancel: true) {
            Button(role: destructive ? .destructive : nil) { run() } label: { Text(title.isEmpty ? String(localized: "OK [Interactive Assistant View Card fac2a6]") : title).lineLimit(1) }
                .accessibilityIdentifier("plugin-ui-confirm")
            Button("Cancel", role: .cancel) {}
        }
    }

    private func run() {
        if action.push != nil || action.open?.isEmpty == false { onPush?() }
        let execute = model.prepared(action, with: values, displayed: displayed)
        if model.managesConfirmation && displayed == nil { Keyboard.dismiss() }
        Task {
            // Let the conversation's simultaneous focus-dismiss gesture settle before presenting a native alert.
            if model.managesConfirmation && displayed == nil { await Task.yield() }
            ExtensionOutcome.show(await execute(), app: app, link: $link)
        }
    }
}

/// A field of an extension's View: text, a secret (typed in hidden, never filled in for you), a number, a switch, a
/// choice; UI version 6's date, time and date-and-time (the system's pickers), several choices, and text of several
/// lines; with its `detail` (UI version 6) as a line of help under it.
struct ExtensionFieldItem: View {
    @Environment(\.extensionFieldFocus) private var focus
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Environment(\.scenePhase) private var phase
    @State private var secretDraft = ""
    var field: ExtensionFieldComponent
    var model: any ExtensionViewControlling

    private var name: String { field.name }
    private var label: String { field.label.isEmpty ? name : field.label }
    private var privateInput: Bool {
        guard let page = model as? ExtensionViewModel else { return false }
        return page.stream?.tree != nil
    }
    private var text: Binding<String> {
        if field.kind == "secret", privateInput {
            return Binding(get: { secretDraft }, set: { secretDraft = $0 })
        }
        return Binding(get: { model.fieldValue(field) }, set: { model.edit(field, to: $0) })
    }

    var body: some View {
        Group {
            // Fields without a detail are laid out as they always were.
            if let d = field.detail, !d.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    input
                    Text(d).font(Theme.Font.label).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            } else {
                input
            }
        }
        .disabled(!model.fieldsEnabled)
        .accessibilityIdentifier("plugin-ui-field-\(name)")
        .onDisappear { secretDraft = "" }
        .onChange(of: displayed) { _, _ in secretDraft = "" }
        .onChange(of: field.kind) { _, _ in secretDraft = "" }
        .onChange(of: phase) { _, phase in if phase != .active { secretDraft = "" } }
        .onTabVisibility(appear: {}, disappear: { secretDraft = "" })
    }

    @ViewBuilder private var input: some View {
            switch field.kind {
            case "date", "time", "datetime":
                ExtensionDateField(field: field, label: label, value: text)
            case "multichoice":
                ExtensionMultiChoiceField(field: field, label: label, value: text)
            case "multiline":
                labeled {
                    TextField(field.placeholder ?? "", text: text, axis: .vertical)
                        .lineLimit(3...8)
                        .modifier(ExtensionFieldFocus(binding: focus, key: field.key ?? name))
                }
            case "toggle":
                Toggle(isOn: Binding(get: { model.fieldValue(field) == "true" }, set: { model.edit(field, to: $0 ? "true" : "false") })) {
                    Text(label).lineLimit(2)
                }
            case "choice":
                Picker(selection: text) {
                    if !(field.choices ?? []).contains(where: { $0.value == model.fieldValue(field) }) {
                        Text(field.placeholder ?? String(localized: "None [Extension Components 3005ea]")).tag(model.fieldValue(field))
                    }
                    ForEach(field.choices ?? []) { c in Text(c.label).tag(c.value) }
                } label: {
                    Text(label).lineLimit(2)
                }
            case "secret":
                labeled {
                    SecretField(field.placeholder ?? "", filled: privateInput ? String(localized: "Hidden") : String(localized: "Filled in; sent when you submit"), text: text)
                        .modifier(ExtensionFieldFocus(binding: focus, key: field.key ?? name))
                }
            case "number":
                labeled {
                    TextField(field.placeholder ?? "", text: text).keyboardType(.decimalPad)
                        .modifier(ExtensionFieldFocus(binding: focus, key: field.key ?? name))
                }
            default:
                labeled {
                    TextField(field.placeholder ?? "", text: text)
                        .modifier(ExtensionFieldFocus(binding: focus, key: field.key ?? name))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
            }
    }

    /// The label above the field.
    private func labeled(@ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(label).font(Theme.Font.labelStrong).foregroundStyle(.secondary).lineLimit(2)
            content()
        }
        .padding(.vertical, Theme.Space.xxs)
    }
}
