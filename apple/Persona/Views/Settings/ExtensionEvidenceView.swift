import PersonaWire
import SwiftUI

/// Evidence has no controller, link destination, inherited HTML bridge, or writable model.
struct ExtensionEvidenceView: View {
    var view: ExtensionView

    var body: some View {
        let display = Self.displayView(view)
        if display.sections.isEmpty {
            if let fallback = display.fallback {
                Text(verbatim: fallback)
            }
        } else {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if let title = display.title, !title.isEmpty {
                    Text(title).font(Theme.Font.heading).accessibilityAddTraits(.isHeader)
                }
                ExtensionViewStack(view: display, cards: false, titles: true, link: .constant(nil))
            }
            .environment(\.assistantHTMLRendering, nil)
            .environment(\.extensionV14Runtime, nil)
            .environment(\.extensionDisplaysEvidence, true)
            .environment(\.pluginUICompact, true)
            .buttonStyle(.borderless)
        }
    }

    /// Match the display subset of the question contract, stripping every action from reused renderers.
    nonisolated static func displayView(_ view: ExtensionView) -> ExtensionView {
        let sections = view.sections.compactMap { section -> ExtensionSection? in
            guard ExtensionVisibility.shows(section.visible, model: [:]) else { return nil }
            let items = section.items.compactMap { item in
                ExtensionVisibility.shows(item.visibility, model: [:]) && !ExtensionViewStack.leftOut(item, html: false)
                    ? displayItem(item) : nil
            }
            guard !items.isEmpty else { return nil }
            return ExtensionSection(key: section.key, title: section.title, footer: section.footer, items: items,
                                    icon: section.icon, iconColor: section.iconColor, columns: section.columns)
        }
        return ExtensionView(title: view.title, sections: sections, fallback: view.fallback)
    }

    private nonisolated static func displayItem(_ item: ExtensionComponent) -> ExtensionComponent? {
        switch item {
        case .text(let text):
            return text.text.isEmpty ? nil : item
        case .markdown(let markdown):
            return markdown.text.isEmpty ? nil : item
        case .table(let table):
            return table.columns.isEmpty ? nil : item
        case .chart(let chart):
            return chart.series.isEmpty ? nil : item
        case .statGrid(let grid):
            return grid.stats.isEmpty ? nil : item
        case .cellStrip(let strip):
            return strip.cells.isEmpty ? nil : item
        case .matrixGrid(let matrix):
            return matrix.cells.isEmpty ? nil : item
        case .diagram(let diagram):
            return diagram.nodes.isEmpty ? nil : item
        case .formula(let formula):
            return formula.terms.isEmpty ? nil : item
        case .metric, .progress, .loading, .header:
            return item
        case .row(var row):
            row.action = nil
            row.actions = nil
            row.control = nil
            return .row(row)
        case .empty(var empty):
            empty.button = nil
            return .empty(empty)
        case .code(var code):
            code.load = nil
            code.navigate = nil
            code.lineUrl = nil
            return .code(code)
        case .breadcrumb(var breadcrumb):
            for index in breadcrumb.crumbs.indices { breadcrumb.crumbs[index].action = nil }
            return .breadcrumb(breadcrumb)
        case .image(var image):
            image.noZoom = true
            return .image(image)
        case .grid(var grid):
            guard !grid.tiles.isEmpty else { return nil }
            grid.tiles = grid.tiles.map(displayTile)
            return .grid(grid)
        case .carousel(var carousel):
            guard !carousel.tiles.isEmpty else { return nil }
            carousel.tiles = carousel.tiles.map(displayTile)
            return .carousel(carousel)
        case .graph(var graph):
            guard graph.nodes.contains(where: { !$0.id.isEmpty }) else { return nil }
            for index in graph.nodes.indices {
                graph.nodes[index].action = nil
                graph.nodes[index].links = nil
            }
            return .graph(graph)
        case .button, .link, .field, .divider, .segmented, .html, .fileTree, .diff, .commentThread,
             .composer, .scene, .map, .controlBar, .unknown:
            return nil
        }
    }

    private nonisolated static func displayTile(_ tile: ExtensionTile) -> ExtensionTile {
        var display = tile
        display.action = nil
        display.actions = nil
        display.control = nil
        return display
    }
}

extension EnvironmentValues {
    @Entry var extensionDisplaysEvidence = false
}
