import SwiftUI
import PersonaWire

/// An extension's View drawn with the app's design system (docs/extensions/extensions.md「Declarative UI」「UI version 3」): each section a
/// section of the form (a divider starts another one), each component a row: text, Markdown, a number with what it is,
/// a bar, a list row (with an icon, an avatar or a thumbnail), a table, a button, a link opened in the app, a field to
/// fill in, an empty state, a spinner. Tones are the app's role colors. Controls that ask first ask; the ones that
/// submit take the page's fields along; a section's `more` loads the next part when it is scrolled to. The page's
/// search field is the hosting page's (`ExtensionPageView`), its filter is drawn here.
///
/// Without a model (the assistant's cards, docs/extensions/extensions.md「Assistant cards: `persona-view` and `persona-card`」) nothing can be used: rows and buttons do
/// nothing, fields, search, filter and more are not drawn; links open as usual.
struct ExtensionViewRenderer: View {
    @State private var localFolds = ExtensionSectionFolds()
    private var folds: ExtensionSectionFolds { (model as? ExtensionViewModel)?.sectionFolds ?? localFolds }
    @Environment(\.assistantHTMLRendering) private var htmlContext
    @Environment(\.extensionV14Runtime) private var v14Runtime
    /// UI version 8: the page's width, where its page measured it (rows side by side need it), and the text size.
    @Environment(\.extensionPageWidth) private var pageWidth
    @Environment(\.dynamicTypeSize) private var typeSize
    var view: ExtensionView
    var model: (any ExtensionViewControlling)?
    /// The first section's title when it has none of its own (a launcher's section: what the extension calls it).
    var heading: String? = nil
    /// Where links and `open_url` open: the page's link card.
    @Binding var link: LinkTarget?

    var body: some View {
        if let search = view.search, let model, model.managesConfirmation {
            Section { ExtensionSearchRow(search: search, model: model, link: $link) }
                .listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
        }
        if let f = view.filter, let model {
            Section { ExtensionFilterChips(filter: f, model: model, link: $link) }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
        }
        let runtime = v14Runtime ?? (model as? ExtensionViewModel)?.v14Runtime
        ForEach(ExtensionParts.of(view, heading: heading, includeHTML: htmlContext != nil, liveModel: runtime?.model, folds: folds)) { g in
            Section {
                if sideBySide(g) {
                    // UI version 8: a run of rows side by side is one list row (no hairlines between them, as on the
                    // web); each row's button is its own (borderless), and a swipe would move them all.
                    ForEach(ExtensionPartsBlock.of(g.items, columns: g.columns)) { block in
                        switch block.content {
                        case .one(let item):
                            ExtensionItemRow(item: item.component, model: model, link: $link)
                                .environment(\.extensionItemLocation, ExtensionV14ItemLocation(page: "", sectionIndex: item.sectionIndex, itemIndex: item.itemIndex))
                        case .rows(let items):
                            ExtensionColumnsLayout(most: g.columns, minimum: ExtensionColumns.minimum(typeSize)) {
                                ForEach(items) { item in
                                    ExtensionItemRow(item: item.component, model: model, link: $link)
                                        .environment(\.extensionItemLocation, ExtensionV14ItemLocation(page: "", sectionIndex: item.sectionIndex, itemIndex: item.itemIndex))
                                        .fixedSize(horizontal: false, vertical: true)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                            }
                            .buttonStyle(.borderless)
                            .environment(\.extensionRowSwipes, false)
                        }
                    }
                } else {
                    ForEach(g.items) { item in
                        ExtensionItemRow(item: item.component, model: model, link: $link)
                            .environment(\.extensionItemLocation, ExtensionV14ItemLocation(page: "", sectionIndex: item.sectionIndex, itemIndex: item.itemIndex))
                    }
                }
                if let more = g.more, let model { ExtensionMoreRow(more: more, model: model, link: $link) }
            } header: {
                // UI version 8: a section's icon and link beside its title; one without them keeps its plain title.
                if let s = g.head {
                    ExtensionSectionHead(section: s, title: g.title, index: g.sectionIndex, folds: folds, place: .list, model: model, link: $link)
                } else if let t = g.title, !t.isEmpty { SettingsHeading(t) }
            } footer: {
                if let f = g.footer, !f.isEmpty { Text(f) }
            }
            .environment(\.extensionV14Runtime, runtime)
            .environment(\.extensionVisibilityModel, runtime?.model ?? view.model?.additionalProperties ?? [:])
        }
    }

    /// The part's rows go side by side: its section asks for it (`columns`) and its page is wide enough for two.
    private func sideBySide(_ g: ExtensionParts) -> Bool {
        guard g.columns > 1, let pageWidth else { return false }
        return ExtensionColumns.count(width: ExtensionColumns.listRowWidth(pageWidth), minimum: ExtensionColumns.minimum(typeSize),
                                      gap: Theme.Space.m, most: g.columns) > 1
    }
}

/// A View's sections split at their dividers: the title goes with the first part, the footer and `more` with the last.
/// Components are kept apart by their `key` when they have one (a page drawn again keeps its place), else by where
/// they are.
struct ExtensionParts: Identifiable {
    struct Item: Identifiable {
        var id: String
        var component: ExtensionComponent
        var sectionIndex: Int = 0
        var itemIndex: Int = 0

        /// A component's identity in its View: its key, else its place (`index` in section `section`).
        nonisolated static func id(_ c: ExtensionComponent, section: Int, index: Int) -> String {
            c.key.map { "k:" + $0 } ?? "\(section).\(index)"
        }
    }

    var id: String
    var title: String?
    var footer: String?
    var more: ExtensionMore?
    var items: [Item]
    /// UI version 8: the section, on its first part, when its title has an icon or a link beside it.
    var head: ExtensionSection? = nil
    var sectionIndex = 0
    /// UI version 8: how many of its rows sit side by side where there is room (its section's `columns`).
    var columns = 1

    static func of(_ view: ExtensionView, heading: String? = nil, includeHTML: Bool = false,
                   liveModel: [String: JSONValue]? = nil, folds: ExtensionSectionFolds? = nil) -> [ExtensionParts] {
        let model = liveModel ?? view.model?.additionalProperties ?? [:]
        var out: [ExtensionParts] = []
        for entry in ExtensionViewStack.sections(in: view, model: model) {
            let i = entry.index
            let s = entry.section
            if folds?.collapsed(s, at: i) == true {
                out.append(ExtensionParts(id: entry.id, title: s.title ?? (i == 0 ? heading : nil),
                                          items: [], head: s, sectionIndex: i))
                continue
            }
            var parts: [(index: Int, items: [Item])] = [(0, [])]
            var leftOut = false
            for (j, c) in s.items.enumerated() {
                guard ExtensionVisibility.shows(c.visibility, model: model) else { leftOut = true; continue }
                if case .divider = c { parts.append((j + 1, [])); continue }
                // Left out: a component this app doesn't know, and the assistant's HTML outside its chat (extensions never
                // receive the assistant sandbox context).
                if case .unknown = c { leftOut = true; continue }
                #if !os(iOS)
                // Only iPhone and iPad draw UI version 11's 3D scene (#12544), UI version 12's interactive map,
                // and UI version 14's reactive visualization primitives.
                if case .scene = c { leftOut = true; continue }
                if case .map = c { leftOut = true; continue }
                if case .cellStrip = c { leftOut = true; continue }
                if case .matrixGrid = c { leftOut = true; continue }
                if case .diagram = c { leftOut = true; continue }
                if case .formula = c { leftOut = true; continue }
                if case .controlBar = c { leftOut = true; continue }
                #endif
                if case .html = c, !includeHTML { leftOut = true; continue }
                parts[parts.count - 1].items.append(Item(id: Item.id(c, section: i, index: j), component: c, sectionIndex: i, itemIndex: j))
            }
            parts = parts.filter { !$0.items.isEmpty }
            if parts.isEmpty {
                // Every component left out: the title would stand alone over nothing (#827), unless the footer or `more`
                // has something to say. A section sent with no components at all keeps its title.
                if leftOut, s.footer?.isEmpty != false, s.more == nil { continue }
                parts = [(0, [])]
            }
            for (j, part) in parts.enumerated() {
                let title = j == 0 ? (s.title?.isEmpty == false ? s.title : (out.isEmpty ? heading : nil)) : nil
                let last = j == parts.count - 1
                let id = j == 0 ? entry.id : entry.id + ".part:\(part.index)"
                out.append(ExtensionParts(id: id, title: title, footer: last ? s.footer : nil, more: last ? s.more : nil,
                                          items: part.items, head: j == 0 && ExtensionSectionHead.wanted(s) ? s : nil,
                                          sectionIndex: i, columns: ExtensionColumns.rowColumns(s)))
            }
        }
        return out
    }
}

/// How an extension's words map onto the app's look.
enum ExtensionUIStyle {
    /// neutral | positive | caution | danger → the role colors; anything else reads as neutral.
    static func tone(_ t: String?) -> Color {
        switch t {
        case "positive": Theme.positive
        case "caution": Theme.caution
        case "danger": Theme.danger
        default: .secondary
        }
    }

    /// A metric's number: its tone, or the text's own color when neutral.
    static func ink(_ t: String?) -> Color {
        t == nil || t == "neutral" ? .primary : tone(t)
    }

    /// A chart series' color: a role color when the extension names a tone, nil (the next data hue) when it does not.
    static func series(_ t: String?) -> Color? {
        switch t {
        case "positive": Theme.positive
        case "caution": Theme.caution
        case "danger": Theme.danger
        case nil: nil
        // neutral, and a tone this app does not know.
        default: Theme.Hue.gray
        }
    }

    /// A bar's fill: neutral takes the accent.
    static func bar(_ t: String?) -> Color {
        t == nil || t == "neutral" ? Theme.accent : tone(t)
    }

    static func font(_ style: String?) -> Font {
        switch style {
        case "secondary": Theme.Font.secondary
        case "caption": Theme.Font.caption
        case "code": Theme.Font.code
        // UI version 6: a section's big title and a small heading.
        case "title": Theme.Font.title
        case "headline": Theme.Font.heading
        default: Theme.Font.body
        }
    }

    /// A named color (UI version 6, schema `Color`) as the app's own hue, right in light and dark; nil for a name this
    /// app does not know (the quiet ink then). Marks only: icons, badges' tints, tiles, chart series, never text.
    static func color(_ name: String?) -> Color? {
        switch name {
        case "red": Theme.Hue.red
        case "orange": Theme.Hue.orange
        case "amber": Theme.Hue.amber
        case "yellow": Theme.Hue.yellow
        case "green": Theme.Hue.green
        case "teal": Theme.Hue.teal
        case "blue": Theme.Hue.blue
        case "indigo": Theme.Hue.indigo
        case "purple": Theme.Hue.purple
        case "pink": Theme.Hue.pink
        case "gray": Theme.Hue.gray
        default: nil
        }
    }

    /// A badge's look: its tone (words and fill in the role color); else its named color as a soft tint behind words
    /// in the text's own color (UI version 6: a color is never on text); else neutral.
    static func badge(_ b: ExtensionBadge) -> Chip.Look {
        if let t = b.tone, t != "neutral" { return .tint(tone(t)) }
        if let c = color(b.color) { return .tint(c.opacity(0.14), text: .primary) }
        return .neutral
    }

    /// The icon set's names (docs/extensions/extensions.md「New components」: a row's `icon`, an empty state's, a nav_page's) as the app's
    /// symbols: one meaning each; anything else (and `extension`, `plugin`) is the extensions' own.
    static func icon(_ name: String?) -> String {
        switch name {
        case "chart": Theme.Icon.pluginChart
        case "gauge": Theme.Icon.pluginGauge
        case "list": Theme.Icon.pluginList
        case "bell": Theme.Icon.pluginBell
        case "doc": Theme.Icon.pluginDoc
        case "calendar": Theme.Icon.pluginCalendar
        case "money": Theme.Icon.pluginMoney
        case "person": Theme.Icon.person
        case "chat": Theme.Icon.message
        case "mail": Theme.Icon.mail
        case "link": Theme.Icon.link
        case "folder": Theme.Icon.folder
        case "star": Theme.Icon.pluginStar
        case "check": Theme.Icon.success
        case "warning": Theme.Icon.error
        case "clock": Theme.Icon.time
        case "tag": Theme.Icon.label
        case "search": Theme.Icon.search
        case "settings": Theme.Icon.settings
        // UI version 4's code hosting.
        case "branch": Theme.Icon.gitBranch
        case "commit": Theme.Icon.pluginCommit
        case "code": Theme.Icon.code
        case "pull_request": Theme.Icon.pullRequest
        case "merge": Theme.Icon.merged
        case "file": Theme.Icon.file
        // UI version 6: homes and markets; meanings the app has draw its own.
        case "home": Theme.Icon.home
        case "sofa": Theme.Icon.pluginSofa
        case "light": Theme.Icon.pluginLight
        case "power": Theme.Icon.pluginPower
        case "fan": Theme.Icon.pluginFan
        case "thermometer": Theme.Icon.pluginThermometer
        case "droplet": Theme.Icon.pluginDroplet
        case "lock": Theme.Icon.locked
        case "unlock": Theme.Icon.pluginUnlock
        case "door": Theme.Icon.pluginDoor
        case "window": Theme.Icon.pluginWindow
        case "camera": Theme.Icon.camera
        case "video": Theme.Icon.video
        case "play": Theme.Icon.run
        case "pause": Theme.Icon.pause
        case "stop": Theme.Icon.interrupt
        case "speaker": Theme.Icon.voiceSpeaking
        case "music": Theme.Icon.music
        case "tv": Theme.Icon.pluginTV
        case "plug": Theme.Icon.pluginPlug
        case "battery": Theme.Icon.pluginBattery
        case "bolt": Theme.Icon.pluginBolt
        case "sun": Theme.Icon.lightMode
        case "moon": Theme.Icon.darkMode
        case "cloud": Theme.Icon.pluginCloud
        case "rain": Theme.Icon.pluginRain
        case "snow": Theme.Icon.pluginSnow
        case "wind": Theme.Icon.pluginWind
        case "leaf": Theme.Icon.pluginLeaf
        case "car": Theme.Icon.pluginCar
        case "map": Theme.Icon.map
        case "location": Theme.Icon.currentLocation
        case "robot": Theme.Icon.pluginRobot
        case "wifi": Theme.Icon.pluginWifi
        case "shield": Theme.Icon.protection
        case "trend_up": Theme.Icon.pluginTrendUp
        case "trend_down": Theme.Icon.pluginTrendDown
        case "wallet": Theme.Icon.pluginWallet
        case "bank": Theme.Icon.pluginBank
        case "heart": Theme.Icon.health
        case "plus": Theme.Icon.add
        case "minus": Theme.Icon.pluginMinus
        case "trash": Theme.Icon.delete
        case "edit": Theme.Icon.edit
        case "refresh": Theme.Icon.retry
        case "share": Theme.Icon.share
        case "info": Theme.Icon.info
        default: Theme.Icon.plugins
        }
    }
}

/// One component of an extension's View.
struct ExtensionItemRow: View {
    var item: ExtensionComponent
    @Environment(\.assistantHTMLRendering) private var htmlContext
    @Environment(\.extensionPicture) private var picture
    @Environment(\.extensionV14Runtime) private var v14Runtime
    @Environment(\.extensionItemLocation) private var itemLocation
    @Environment(\.assistantCardPinned) private var pinned
    @Environment(\.extensionVisibilityModel) private var visibilityModel
    var model: (any ExtensionViewControlling)?
    @Binding var link: LinkTarget?

    var body: some View {
        if ExtensionVisibility.shows(item.visibility, model: v14Runtime?.model ?? visibilityModel) {
            renderedItem
        }
    }

    @ViewBuilder private var renderedItem: some View {
        switch item {
        case .text(let t):
            let resolvedText = v14Runtime?.boundString(literal: t.text, componentKey: t.key, location: itemLocation, field: "text") ?? t.text
            Text(resolvedText)
                .font(ExtensionUIStyle.font(t.style))
                .foregroundStyle(t.style == "secondary" || t.style == "caption" ? Color.secondary : Color.primary)
                .textSelection(.enabled)
                .accessibilityAddTraits(t.style == "title" || t.style == "headline" ? .isHeader : [])
        case .markdown(let m): ExtensionMarkdown(text: m.text, link: $link)
        case .metric(let m): metric(m)
        case .progress(let p): progress(p)
        case .row(let r):
            let resolvedRow = resolveRow(r)
            Group {
                if let control = resolvedRow.control, control.drawable, picture {
                    // In a picture its control as it looks (`ExtensionPictureControl`).
                    ExtensionComponentRowLabel(row: resolvedRow, model: model, chevron: false) { ExtensionPictureControl(control: control) }
                } else if let control = resolvedRow.control, control.drawable {
                    // UI version 6: a switch, a slider or a stepper in the row (`ExtensionControlRow`).
                    ExtensionControlRow(row: resolvedRow, control: control, model: model, link: $link)
                } else if let action = resolvedRow.action, let model {
                    ExtensionActionButton(action: action, title: resolvedRow.title, model: model, link: $link) { ExtensionComponentRowLabel(row: resolvedRow, model: model, chevron: true) }
                        .foregroundStyle(Color.primary)
                } else {
                    // In a picture a row the chat lets you tap keeps its chevron.
                    ExtensionComponentRowLabel(row: resolvedRow, model: model, chevron: picture && resolvedRow.action != nil)
                }
            }
            // UI version 6: its extra actions (`ExtensionRowActions.swift`).
            .extensionRowActions(resolvedRow.actions, model: model, link: $link)
        case .button(let b):
            if let model {
                // In an open pinned card a button keeps the pinned card's own tinted look (#23000).
                if v14Runtime != nil && !pinned {
                    ExtensionActionButton(action: b.action, title: b.title, destructive: b.role == "destructive", model: model, link: $link) {
                        HStack(spacing: Theme.Space.s) {
                            if model.selected(b.action.id) {
                                ThemedIcon(Theme.Icon.success).foregroundStyle(EditorialV35.botanicalSage).accessibilityLabel("Selected [Extension Components 7ecf1c]")
                            }
                            Text(b.title)
                                .font(Theme.Font.captionStrong)
                                .foregroundStyle(b.role == "destructive" ? EditorialV35.terracotta : EditorialV35.inkInverse)
                                .lineLimit(1)
                                .minimumScaleFactor(0.8)
                            if model.running == b.action.id { ProgressView().controlSize(.small) }
                        }
                        .padding(.horizontal, EditorialV35.ctaPadH)
                        .padding(.vertical, EditorialV35.ctaPadV)
                        .background(
                            b.role == "destructive" ? EditorialV35.terracotta.opacity(0.12) : EditorialV35.ink,
                            in: .capsule
                        )
                    }
                    .buttonStyle(.plain)
                } else {
                    ExtensionActionButton(action: b.action, title: b.title, destructive: b.role == "destructive", model: model, link: $link) {
                        HStack(spacing: Theme.Space.s) {
                            if model.selected(b.action.id) {
                                ThemedIcon(Theme.Icon.success).foregroundStyle(Theme.positive).accessibilityLabel("Selected [Extension Components 7ecf1c]")
                            }
                            Text(b.title).lineLimit(1).minimumScaleFactor(0.8)
                            if model.running == b.action.id { ProgressView().controlSize(.small) }
                        }
                        // In an open pinned card, the whole width (#23000).
                        .frame(maxWidth: pinned ? .infinity : nil)
                    }
                    .pinnedCardButton()
                }
            } else if picture {
                if v14Runtime != nil {
                    Text(b.title)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(b.role == "destructive" ? EditorialV35.terracotta : EditorialV35.inkInverse)
                        .lineLimit(1)
                        .padding(.horizontal, EditorialV35.ctaPadH)
                        .padding(.vertical, EditorialV35.ctaPadV)
                        .background(
                            b.role == "destructive" ? EditorialV35.terracotta.opacity(0.12) : EditorialV35.ink,
                            in: .capsule
                        )
                } else {
                    ExtensionPictureButton(title: b.title, destructive: b.role == "destructive")
                }
            }
        case .link(let l):
            if let url = URL(string: l.url), url.scheme == "https" {
                Button { link = LinkTarget(url: url) } label: {
                    Label { Text(l.title.isEmpty ? (url.host() ?? "") : l.title).lineLimit(1) } icon: { ThemedIcon(Theme.Icon.link) }
                }
                .accessibilityIdentifier("plugin-ui-link")
            }
        case .field(let f):
            if let model { ExtensionFieldItem(field: f, model: model) } else if picture { ExtensionPictureField(field: f) }
        case .chart(let c): ExtensionChartItem(item: c)
        case .statGrid(let g): ExtensionStatGrid(stats: g.stats, componentKey: g.key)
        case .segmented(let s):
            if let model { ExtensionSegmented(item: s, model: model, link: $link) } else if picture { ExtensionPictureSegmented(item: s) }
        case .table(let t): ExtensionTable(table: t)
        case .empty(let e): ExtensionEmpty(empty: e, model: model, link: $link)
        case .loading(let l):
            HStack(spacing: Theme.Space.s) {
                if !picture { ProgressView().controlSize(.small) } // a spinner does not draw into a picture
                Text(l.title?.isEmpty == false ? l.title! : String(localized: "Loading… [Personal Agent Session View 4927a5]")).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
            }
            .accessibilityIdentifier("plugin-ui-loading")
        // A divider splits sections before this; a component this app does not know (a newer extension's) is left out.
        case .html(let html):
            if let context = htmlContext {
                AssistantHTMLCard(title: html.title, html: html.html, height: html.height, fallback: context.fallback,
                    answered: context.answered, enabled: context.enabled, onReply: { _ in false }, onOpen: { _ in },
                    version: context.version, bridgeEnabled: context.bridgeAvailable && html.key?.isEmpty == false,
                    seamless: context.intelligentUIV1, density: context.density,
                    displayMode: AssistantCardDisplayMode.parse(context.displayMode), isStreaming: context.isStreaming,
                    onConfirmedRequest: { request, version in
                        guard let key = html.key else { return false }
                        return await context.onRequest(request, key, version)
                    })
            }
        // UI version 6's tiles (`ExtensionTiles.swift`): on the page's background, as wide as the sections.
        case .grid(let g):
            ExtensionGridItem(grid: g, model: model, link: $link)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: Theme.Space.flush, bottom: Theme.Space.s, trailing: Theme.Space.flush))
        case .carousel(let c):
            ExtensionCarouselItem(carousel: c, model: model, link: $link)
                .listRowBackground(Color.clear)
                // Its own page margin lines its first tile up with the rows' words; it scrolls to the section's edges.
                .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: Theme.Space.flush, bottom: Theme.Space.s, trailing: Theme.Space.flush))
        case .graph(let graph):
            #if os(iOS)
            ExtensionGraph(graph: graph, controller: model, link: $link)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: Theme.Space.flush,
                                          bottom: Theme.Space.s, trailing: Theme.Space.flush))
            #else
            // The frozen Mac app and other older surfaces report an older UI version, so the hub sends rows.
            EmptyView()
            #endif
        // UI version 6's picture (`ExtensionMedia.swift`).
        case .image(let i): ExtensionImageItem(item: i, model: model)
        case .scene(let scene):
            #if os(iOS)
            ExtensionScene(scene: scene, controller: model, link: $link)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: Theme.Space.flush,
                                          bottom: Theme.Space.s, trailing: Theme.Space.flush))
            #else
            EmptyView()
            #endif
        case .map(let map):
            #if os(iOS)
            ExtensionMap(map: map, controller: model, link: $link)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: Theme.Space.flush,
                                          bottom: Theme.Space.s, trailing: Theme.Space.flush))
            #else
            EmptyView()
            #endif
        // UI version 14 native reactive primitives (`ExtensionV14Components.swift`).
        case .cellStrip(let strip):
            #if os(iOS)
            ExtensionCellStripView(component: strip)
            #else
            EmptyView()
            #endif
        case .matrixGrid(let matrix):
            #if os(iOS)
            ExtensionMatrixGridView(component: matrix)
            #else
            EmptyView()
            #endif
        case .diagram(let diagram):
            #if os(iOS)
            ExtensionDiagramView(component: diagram)
            #else
            EmptyView()
            #endif
        case .formula(let formula):
            #if os(iOS)
            ExtensionFormulaView(component: formula)
            #else
            EmptyView()
            #endif
        case .controlBar(let controlBar):
            #if os(iOS)
            ExtensionControlBarView(component: controlBar)
            #else
            EmptyView()
            #endif
        case .divider, .unknown: EmptyView()
        // UI version 4–5's code-hosting components: a whole page with them is drawn by the code page (`ExtensionCodePage`,
        // #2961); a card or a section says what they say (`ExtensionCodeSummary`).
        case .header, .breadcrumb, .fileTree, .code, .diff, .commentThread, .composer:
            ExtensionCodeSummary(item: item, model: model, link: $link)
        }
    }

    private func resolveRow(_ r: ExtensionRowComponent) -> ExtensionRowComponent {
        guard let v14Runtime, !v14Runtime.bindings.isEmpty else { return r }
        var out = r
        out.title = v14Runtime.boundString(literal: r.title, componentKey: r.key, location: itemLocation, field: "title")
        out.subtitle = v14Runtime.boundOptionalString(literal: r.subtitle, componentKey: r.key, location: itemLocation, field: "subtitle")
        out.value = v14Runtime.boundOptionalString(literal: r.value, componentKey: r.key, location: itemLocation, field: "value")
        if var b = r.badge {
            b.text = v14Runtime.boundString(literal: b.text, componentKey: r.key, location: itemLocation, field: "badge.text")
            b.tone = v14Runtime.boundTone(literal: b.tone, componentKey: r.key, location: itemLocation, field: "badge.tone")
            b.color = v14Runtime.boundColor(literal: b.color, componentKey: r.key, location: itemLocation, field: "badge.color")
            out.badge = b
        }
        return out
    }

    private func metric(_ m: ExtensionMetricComponent) -> some View {
        let label = v14Runtime?.boundString(literal: m.label, componentKey: m.key, location: itemLocation, field: "label") ?? m.label
        let value = v14Runtime?.boundString(literal: m.value, componentKey: m.key, location: itemLocation, field: "value") ?? m.value
        let detail = v14Runtime?.boundOptionalString(literal: m.detail, componentKey: m.key, location: itemLocation, field: "detail") ?? m.detail
        let tone = v14Runtime?.boundTone(literal: m.tone, componentKey: m.key, location: itemLocation, field: "tone") ?? m.tone
        let iconColor = v14Runtime?.boundColor(literal: m.iconColor, componentKey: m.key, location: itemLocation, field: "icon_color") ?? m.iconColor
        return VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(spacing: Theme.Space.xs) {
                // UI version 6: an icon before the label, in its named color (else the quiet ink).
                if let i = m.icon, !i.isEmpty {
                    ThemedIcon(ExtensionUIStyle.icon(i)).foregroundStyle(ExtensionUIStyle.color(iconColor) ?? Color.secondary)
                        .accessibilityHidden(true)
                }
                Text(label).lineLimit(1)
            }
            .font(Theme.Font.label).foregroundStyle(.secondary)
            ExtensionChangingText(value).font(Theme.Font.title.monospacedDigit()).foregroundStyle(ExtensionUIStyle.ink(tone)).lineLimit(1)
                .minimumScaleFactor(0.6)
            // UI version 6: its trend under the number, as wide as the metric.
            if let spark = m.spark { ExtensionSparkLine(spark: spark, width: nil).frame(maxWidth: .infinity) }
            if let d = detail, !d.isEmpty { Text(d).font(Theme.Font.label).foregroundStyle(.secondary) }
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityElement(children: .combine)
    }

    private func progress(_ p: ExtensionProgressComponent) -> some View {
        let label = v14Runtime?.boundString(literal: p.label, componentKey: p.key, location: itemLocation, field: "label") ?? p.label
        let rawRatio = v14Runtime?.boundNumber(literal: p.ratio, componentKey: p.key, location: itemLocation, field: "ratio") ?? p.ratio
        let detail = v14Runtime?.boundOptionalString(literal: p.detail, componentKey: p.key, location: itemLocation, field: "detail") ?? p.detail
        let tone = v14Runtime?.boundTone(literal: p.tone, componentKey: p.key, location: itemLocation, field: "tone") ?? p.tone
        let ratio = min(max(rawRatio, 0), 1)
        return VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.sm) {
                Text(label).font(Theme.Font.caption).lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                Text("\(Int((ratio * 100).rounded()))%").font(Theme.Font.caption.monospacedDigit())
                    .foregroundStyle(tone == nil || tone == "neutral" ? Color.secondary : ExtensionUIStyle.tone(tone)).lineLimit(1)
            }
            if picture {
                ExtensionPictureBar(ratio: ratio, tint: ExtensionUIStyle.bar(tone))
            } else {
                ProgressView(value: ratio).tint(ExtensionUIStyle.bar(tone))
            }
            if let d = detail, !d.isEmpty { Text(d).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(2) }
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityElement(children: .combine)
    }
}

extension EnvironmentValues {
    /// An extension's View drawn as a card (`size: compact`): charts without axis text, the rest as usual.
    @Entry var pluginUICompact = false
    /// Drawn into a picture (Share as Image of a reply with a card, #7261, `ShareCardViewCard`): without a model, buttons,
    /// fields, segmented choices and row controls are drawn as they look instead of left out, progress bars as shapes,
    /// tables and Markdown wrap (`ImageRenderer` draws no scroll views and no UIKit controls).
    @Entry var extensionPicture = false
    /// Drawn inside a card (a section of `ExtensionViewStack`, a code page, a columns view), its padding: a carousel
    /// then scrolls to the card's edges and is cut there (#10233); nil on the page's list, where it scrolls to the
    /// section's edges.
    @Entry var extensionCardInset: CGFloat? = nil
}

/// An extension's View on a page that is not a list (a machine's page, a card, the assistant's reply): each section a
/// heading and a card of its components, a divider a line between them. The same components as
/// `ExtensionViewRenderer`, drawn by `ExtensionItemRow`.
struct ExtensionViewStack: View {
    @State private var localFolds = ExtensionSectionFolds()
    private var folds: ExtensionSectionFolds { (model as? ExtensionViewModel)?.sectionFolds ?? v14Runtime?.sectionFolds ?? localFolds }
    struct SectionEntry: Identifiable {
        var index: Int
        var section: ExtensionSection
        var id: String { Self.id(section, index: index) }

        /// A section's identity in its View: its key, else its place.
        nonisolated static func id(_ s: ExtensionSection, index: Int) -> String { s.key.map { "k:" + $0 } ?? "\(index)" }
    }

    @Environment(\.assistantHTMLRendering) private var htmlContext
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.extensionV14Runtime) private var v14Runtime
    @Environment(\.assistantCardPinned) private var pinned
    var view: ExtensionView
    var model: (any ExtensionViewControlling)?
    /// The first section's heading when it has none of its own.
    var heading: String? = nil
    /// Draw the sections' cards (a page); false: the caller's card holds them (an overview card).
    var cards = true
    /// Draw the sections' titles; nil: when it draws their cards (an overview card has its own title).
    var titles: Bool? = nil
    @Binding var link: LinkTarget?

    var body: some View {
        let runtime = v14Runtime ?? (model as? ExtensionViewModel)?.v14Runtime
        let visibleModel = runtime?.model ?? view.model?.additionalProperties ?? [:]
        VStack(alignment: .leading, spacing: v14Runtime != nil && !pinned ? EditorialV35.sectionGap : (cards ? Theme.Space.l : Theme.Space.m)) {
            if let search = view.search, let model, model.managesConfirmation {
                ExtensionSearchRow(search: search, model: model, link: $link)
            }
            if let f = view.filter, let model { ExtensionFilterChips(filter: f, model: model, link: $link) }
            ForEach(Self.sections(in: view, model: visibleModel)) { entry in
                let i = entry.index
                let s = entry.section
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    let title = titles ?? cards ? (s.title?.isEmpty == false ? s.title : (i == 0 ? heading : nil)) : nil
                    if ExtensionSectionHead.wanted(s) {
                        // UI version 8: its icon and link beside the title; with them, a card that draws no section
                        // titles (an overview card) shows the section's own, so the link says where it goes.
                        ExtensionSectionHead(section: s, title: title ?? s.title, index: i, folds: folds, place: .stack, model: model, link: $link)
                            .padding(.horizontal, Theme.Space.xs)
                    } else if let t = title, !t.isEmpty {
                        Text(t).font(Theme.Font.sectionHeader).foregroundStyle(.secondary).lineLimit(1)
                            .padding(.horizontal, Theme.Space.xs)
                    }
                    if !folds.collapsed(s, at: i), s.items.contains(where: {
                        !Self.leftOut($0, html: htmlContext != nil) && ExtensionVisibility.shows($0.visibility, model: visibleModel)
                    }) || (s.more != nil && model != nil) {
                        let body = ExtensionSectionItems(section: s, index: i, model: model, link: $link)
                        if cards { body.environment(\.extensionCardInset, CardStyle.padding).card() } else { body }
                    }
                    if !folds.collapsed(s, at: i), let f = s.footer, !f.isEmpty {
                        Text(f).font(Theme.Font.label).foregroundStyle(.secondary).padding(.horizontal, Theme.Space.xs)
                    }
                }
                .transition(.opacity)
            }
        }
        .environment(\.extensionVisibilityModel, visibleModel)
        .environment(\.extensionItemPage, (model as? AssistantViewModel)?.page ?? "")
        .environment(\.extensionV14Runtime, runtime)
        // Drawn again with blocks that came or went, they fade in and out and the rest moves (#37); a model's redraw
        // comes animated already (`ExtensionMotion.redraw`), this covers a View changed by its caller (a card).
        .animation(reduceMotion ? nil : Theme.Motion.layout, value: ExtensionMotion.blocks(view))
    }

    static func sections(in view: ExtensionView, model: [String: JSONValue]) -> [SectionEntry] {
        view.sections.enumerated().compactMap { index, section in
            guard ExtensionVisibility.shows(section.visible, model: model) else { return nil }
            return SectionEntry(index: index, section: section)
        }
    }

    /// A component left out of a section (`ExtensionSectionItems` draws the rest): one this app does not know, and the
    /// assistant's HTML outside its chat.
    nonisolated static func leftOut(_ c: ExtensionComponent, html: Bool) -> Bool {
        if case .unknown = c { return true }
        #if !os(iOS)
        if case .scene = c { return true }
        if case .map = c { return true }
        if case .cellStrip = c { return true }
        if case .matrixGrid = c { return true }
        if case .diagram = c { return true }
        if case .formula = c { return true }
        if case .controlBar = c { return true }
        #endif
        if case .html = c, !html { return true }
        return false
    }
}

extension View {
    /// Where an extension's links open: the link card.
    @ViewBuilder func pluginLinks(_ link: Binding<LinkTarget?>) -> some View {
        modifier(ExtensionLinkSheet(link: link))
    }

    /// The pages `models` ask to push (docs/extensions/extensions.md「Page navigation」), on the navigation stack this page is on; the one
    /// that asked draws again when its page closes. Put on the page itself, not a row: a list's rows cannot push.
    func extensionPushes(_ models: [ExtensionViewModel]) -> some View { modifier(ExtensionPushes(models: models)) }
}

private struct ExtensionLinkSheet: ViewModifier {
    @Environment(AppModel.self) private var model
    @Binding var link: LinkTarget?

    func body(content: Content) -> some View {
        content.sheet(item: $link) { t in LinkSheet(target: t, key: model.assistantMain ?? model.assistantCurrent) }
    }
}

/// A page an extension pushes: its extension, which of its interfaces (its `ui`), the state it starts with.
nonisolated struct ExtensionPushTarget: Hashable, Identifiable, Sendable {
    var id: Self { self }
    var plugin: String
    var ui: String
    var state: String?
    var title: String
    var depth: Int
    var group: String
    var manager: String?
    var context: ExtensionUIContext

    @MainActor init(model: ExtensionViewModel, push: ExtensionPush) {
        plugin = model.plugin
        ui = push.ui?.isEmpty == false ? push.ui! : model.ui
        state = push.state
        title = push.title ?? ""
        depth = model.depth + 1
        group = model.group
        manager = model.selectedManager
        context = model.context
        context.size = nil
    }
}

private struct ExtensionPushes: ViewModifier {
    var models: [ExtensionViewModel]
    /// The stack's own way to push by value (settings, the inbox): the page goes where the list's pages go.
    @Environment(\.splitPush) private var splitPush

    func body(content: Content) -> some View {
        // Read here, so that a model asking to push draws this again.
        let asking = models.first { $0.pushed != nil }
        let target = asking.flatMap { m in
            m.pushed.map { ExtensionPushTarget(model: m, push: $0) }
        }
        let isSheet = asking?.pushed?.presentation == .sheet
        page(content, asking: asking, target: isSheet ? nil : target)
            .sheet(item: Binding(get: { isSheet ? target : nil }, set: { new in
                if new == nil { close(asking) }
            })) { t in
                NavigationStack {
                    ExtensionPageView(plugin: t.plugin, ui: t.ui, title: t.title, state: t.state, depth: t.depth,
                                      group: t.group, context: t.context, manager: t.manager)
                        .toolbar {
                            SheetClose(id: "plugin-ui-sheet-close") { close(asking) }
                        }
                }
                .environment(\.splitPush, nil)
            }
    }

    private func close(_ model: ExtensionViewModel?) {
        guard let model, model.pushed != nil else { return }
        model.pushed = nil
        Task { await model.refresh() }
    }

    @ViewBuilder private func page(_ content: Content, asking: ExtensionViewModel?, target: ExtensionPushTarget?) -> some View {
        if let splitPush {
            content
                .onChange(of: target) { _, t in
                    guard let t, let asking else { return }
                    asking.pushed = nil
                    asking.returning = true
                    splitPush.push(t)
                }
                // Back from the page it pushed (closed, or `pop`): the page below is drawn again.
                .onAppear {
                    for m in models where m.returning {
                        m.returning = false
                        Task { await m.refresh() }
                    }
                }
        } else {
            content.navigationDestination(item: Binding(get: { target }, set: { new in
                guard new == nil, let asking else { return }
                asking.pushed = nil
                Task { await asking.refresh() }
            })) { t in
                ExtensionPageView(plugin: t.plugin, ui: t.ui, title: t.title, state: t.state, depth: t.depth,
                                  group: t.group, context: t.context, manager: t.manager)
            }
        }
    }
}

extension View {
    /// Where the pages extensions push open, registered with a stack's other destinations (`splitPush` pushes them).
    func extensionPushDestination() -> some View {
        navigationDestination(for: ExtensionPushTarget.self) { t in
            ExtensionPageView(plugin: t.plugin, ui: t.ui, title: t.title, state: t.state, depth: t.depth,
                                  group: t.group, context: t.context, manager: t.manager).splitDetailPage()
        }
    }
}

private struct ExtensionPageSource: Hashable {
    let group: String
    let manager: String?
    let plugin: String
    var ui: String
    let context: ExtensionUIContext
    let state: String?
    let depth: Int
    let opening: UUID?
}

/// Settings › Extensions › an extension › one of its pages (placement extension_page / plugin_page), and the pages it pushes: its
/// View as a page of its own, with its search field when it has one.
struct ExtensionPageView: View {
    @Environment(AppModel.self) private var app
    private let source: ExtensionPageSource
    private let title: String
    private let initial: ExtensionSystemOpen?

    init(plugin: String, ui: String, title: String, state: String? = nil, depth: Int = 1,
         group: String? = nil, context: ExtensionUIContext = .here(), initial: ExtensionSystemOpen? = nil,
         manager: String? = nil) {
        source = ExtensionPageSource(group: group ?? AppModel.shared.hub?.group ?? "", manager: manager,
                                     plugin: plugin, ui: ui, context: context, state: state, depth: depth, opening: initial?.id)
        self.title = title
        self.initial = initial
    }

    var body: some View {
        ExtensionConversationHostContainer(defaultTitle: title) {
            destination
                .id(source)
                .id(app.link(source.group).map(ObjectIdentifier.init))
        }
    }

    @ViewBuilder private var destination: some View {
        #if os(iOS)
        if let route = ExtensionSlots.shared.webPage(owner: source.plugin, ui: source.ui, group: source.group,
                                                      manager: source.manager), let api = app.api(source.group) {
            WebBundlePage(client: .init(api: api.manager(source.manager), route: route),
                          socket: app.socket(source.group), title: title) { fallback in
                declarative(fallback)
            }
            .id(route)
        } else {
            declarative(source.ui)
        }
        #else
        declarative(source.ui)
        #endif
    }

    private func declarative(_ ui: String) -> some View {
        var target = source
        target.ui = ui
        return MountedExtensionPage(source: target, title: title, initial: initial).id(target)
    }

    static func headerTitle(plugin: String, ui: String, view: String?, opened: String) -> String {
        DashboardsUI.owns(plugin) ? DashboardsUI.title(view: view, place: opened, ui: ui) : view ?? opened
    }
}

/// An incoming route change replaces the entire page, including its stream and
/// drafts. A redraw of that route keeps the existing model.
private struct MountedExtensionPage: View {
    @State private var page: ExtensionViewModel
    @State private var link: LinkTarget?
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var phase
    @Environment(\.tabIsActive) private var tabActive
    @State private var pageVisible = false
    @FocusState private var focusedField: String?
    var title: String
    var initial: ExtensionSystemOpen?

    @Environment(\.extensionConversationHost) private var conversationHost

    init(source: ExtensionPageSource, title: String, initial: ExtensionSystemOpen?) {
        _page = State(initialValue: ExtensionViewModel(plugin: source.plugin, ui: source.ui,
            context: source.context.forPage(), state: source.state, depth: source.depth,
            deps: .live(group: source.group), manager: source.manager))
        self.title = title
        self.initial = initial
    }

    var body: some View {
        // Keep one page host while a committed snapshot changes the native renderer.
        ZStack {
            if page.view?.wantsCodePage == true {
                // UI version 4's code-hosting parts (#2961): tabs, a split, a tree, diffs, code, comments.
                ExtensionCodePage(model: page, link: $link)
                    // One container, so that the page's own identifier (extension-ui-ready) stays on it and does not
                    // replace its first control's (it took the back row's and the code's).
                    .accessibilityElement(children: .contain)
            } else if let v = page.view, v.wantsPageWidth {
                // UI version 8 (#9158): a columns view is a grid of cards once the page is wide enough, its list
                // otherwise; a section's rows go side by side by the same width.
                ExtensionWidthPage(view: v, model: page, link: $link) { form }
            } else {
                form
            }
        }
        .accessibilityIdentifier(page.view == nil ? "extension-ui-waiting" : "extension-ui-ready")
        .modifier(ExtensionStreamProbe(stream: page.stream,
            lifecycle: "mounted=\(pageVisible):tab=\(tabActive):phase=\(String(describing: phase))"))
        .overlay { if page.view == nil && page.error == nil && !page.unsupported { ProgressView() } }
        .detailTitle(headerTitle)
        .navigationBarTitleDisplayMode(.inline)
        .dashboardsOwnership(DashboardsUI.showsOwnership(page.plugin, ui: page.ui), title: headerTitle)
        .extensionSearch(page)
        .pluginLinks($link)
        .environment(\.extensionFieldFocus, $focusedField)
        .environment(\.extensionDisplayedRevision, page.stream?.displayedRevision)
        .extensionPushes([page])
        // Alert dismissal writes its binding before running the selected action. Consent/cancellation
        // is owned by the explicit buttons (and page lifecycle), never by that presentation write.
        .alert(page.confirmation?.action.confirm ?? "", isPresented: Binding(
            get: { page.confirmation != nil }, set: { _ in })) {
            Button { page.approveConfirmation() } label: { Text("Confirm").lineLimit(1) }
                .accessibilityIdentifier("plugin-ui-confirm")
            Button(role: .cancel) { page.cancelConfirmation() } label: { Text("Cancel").lineLimit(1) }
        }
        .onTabVisibility(appear: { pageVisible = true; updateVisibility() },
                         disappear: { pageVisible = false; updateVisibility() })
        .onChange(of: phase) { _, _ in updateVisibility() }
        .onChange(of: resolvedConversationAccess) { _, _ in
            page.mountConversationHost(conversationHost)
        }
        .onChange(of: page.popped) { _, popped in
            guard popped else { return }
            if page.depth > 1 { dismiss() }
            else if let initial, app.extensionOpen?.id == initial.id { app.extensionOpen = nil }
        }
        .task {
            if let initial {
                let outcome = await initial.start(page)
                ExtensionOutcome.show(outcome, app: app, link: $link)
            } else { await page.load() }
        }
        .pluginRefresh(page)
        .refreshable { await page.load() }
    }

    private var resolvedConversationAccess: ExtensionViewModel.ConversationAccess? {
        guard page.isExtensionPage, page.hasValidConversationOriginIDs else { return nil }
        return page.access(for: conversationHost)
    }

    private func updateVisibility() {
        let foreground = phase == .active
        if pageVisible && tabActive && foreground {
            page.mountConversationHost(conversationHost)
            page.setVisible(true)
        } else {
            page.setVisible(false)
        }
    }

    /// The bar's title: the View's, else the one the page was opened with; a Dashboards page never shows its raw id
    /// (`DashboardsUI.title`).
    private var headerTitle: String { ExtensionPageView.headerTitle(plugin: page.plugin, ui: page.ui, view: page.view?.title, opened: title) }

    private var form: some View {
        SettingsForm {
            if let v = page.view {
                ExtensionViewRenderer(view: v, model: page, link: $link)
            } else if let e = page.error {
                Section {
                    EmptyStateView(symbol: Theme.Icon.error, title: String(localized: "Couldn't Load This Page"), message: e,
                                   action: (String(localized: "Retry [Components b8784c]"), { Task { await page.load() } }))
                }
                .listRowBackground(Color.clear)
            } else if page.unsupported {
                Section {
                    EmptyStateView(symbol: Theme.Icon.plugins, title: String(localized: "Nothing Here"), message: String(localized: "The extension isn't showing anything here right now."))
                }
                .listRowBackground(Color.clear)
            }
        }
        .themedPage()
    }
}

extension View {
    /// The page's `search` field, while its View has one.
    func extensionSearch(_ page: ExtensionViewModel) -> some View { modifier(ExtensionSearchField(page: page)) }
}

/// A page's `search`: the search field in the navigation bar while the View has one; what is typed goes to the
/// extension once the typing pauses for 0.3 s.
private struct ExtensionSearchField: ViewModifier {
    @Environment(\.extensionDisplayedRevision) private var displayed
    @Bindable var page: ExtensionViewModel
    @Environment(AppModel.self) private var app

    func body(content: Content) -> some View {
        if let s = page.view?.search {
            content
                .pageSearchable(text: $page.query, placement: .navigationBarDrawer(displayMode: .always),
                            prompt: s.placeholder?.isEmpty == false ? s.placeholder! : String(localized: "Search"))
                .task(id: page.query) {
                    // Only what was typed since the last search: coming back to the page asks nothing again.
                    guard s.action.copy == nil, page.query != page.searchedQuery else { return }
                    let query = page.query
                    var chosen = ["q": query]
                    if let filter = page.view?.filter { chosen[filter.name] = page.values[filter.name] ?? filter.value }
                    let execute = displayed.map { page.prepared(s.action, with: chosen, displayed: $0) }
                    try? await Task.sleep(for: .milliseconds(300))
                    guard !Task.isCancelled else { return }
                    let o: ExtensionViewModel.Outcome
                    if let execute { o = await execute(); page.searched(query, outcome: o) }
                    else { o = await page.search() }
                    if let e = o.error { app.toast = Toast(e, style: .error) }
                    else { _ = ExtensionOutcome.openHandoff(o, app: app) }
                }
        } else {
            content
        }
    }
}

/// A launcher's page › what extensions draw for it (placement launcher_section): a section each, after its quota. An
/// extension that says the launcher's gateway is not its own (404 unsupported) draws nothing, and that is not an error.
/// The page owns the model and loads it (`ExtensionLauncherModel.load`, with a hub that has extensions).
struct ExtensionLauncherSections: View {
    var page: ExtensionLauncherModel
    @Binding var link: LinkTarget?

    var body: some View {
        ForEach(page.shown) { entry in
            if let v = entry.model.view {
                ExtensionViewRenderer(view: v, model: entry.model, heading: entry.place.title, link: $link)
                    .environment(\.pluginUICompact, true)
                    .pluginRefresh(entry.model)
            } else {
                Section {
                    if let e = entry.model.error {
                        Label(e, systemImage: Theme.Icon.error).font(Theme.Font.label).foregroundStyle(Theme.danger)
                        Button { Task { await entry.model.load() } } label: { Text("Retry [Components b8784c]").lineLimit(1) }
                            .accessibilityIdentifier("plugin-ui-retry")
                    } else {
                        HStack(spacing: Theme.Space.s) {
                            ProgressView()
                            Text("Loading… [File Viewer 86b6d0]").font(Theme.Font.label).foregroundStyle(.secondary)
                        }
                    }
                } header: {
                    SettingsHeading(entry.place.title)
                }
            }
        }
    }
}
