#if os(iOS)
import SwiftUI
import PersonaWire

/// Draws only the native controls named by the workspace contract.
struct WorkspaceRendererView: View {
    let view: WorkspaceBlockView
    let interactions: WorkspaceInteractions

    var body: some View {
        ForEach(view.sections) { section in
            Section {
                if section.id == view.sections.first?.id, let subtitle = view.subtitle {
                    Text(subtitle).font(Theme.Font.secondary).foregroundStyle(.secondary)
                }
                WorkspaceItems(items: section.items, interactions: interactions)
            } header: {
                Text(section.title ?? view.title)
            }
        }
    }
}

struct WorkspaceInteractions {
    var invoke: (WorkspaceAction, String?, [String: JSONValue]) -> Void
    var filter: (String) -> Void
    var isWriting: Bool

    func run(_ action: WorkspaceAction, label: String? = nil, values: [String: JSONValue] = [:]) {
        invoke(action, label, values)
    }
}

private struct WorkspaceItems: View {
    let items: [WorkspaceItem]
    let interactions: WorkspaceInteractions

    private struct ItemRow: Identifiable {
        let id: String
        let item: WorkspaceItem
    }

    private var rows: [ItemRow] {
        var counts: [String: Int] = [:]
        return items.map { item in
            let key = item.identity
            let count = counts[key, default: 0]
            counts[key] = count + 1
            return ItemRow(id: key + "/" + String(count), item: item)
        }
    }

    var body: some View {
        ForEach(rows) { row in
            WorkspaceItemView(item: row.item, interactions: interactions)
        }
    }
}

private struct WorkspaceItemView: View {
    let item: WorkspaceItem
    let interactions: WorkspaceInteractions

    private var fields: WorkspaceItem.Fields { item.fields }
    private var title: String { fields.title ?? fields.label ?? "" }

    var body: some View {
        switch fields.kind {
        case .statGrid:
            FlowLayoutRow(spacing: Theme.Space.l) {
                ForEach(fields.stats ?? [], id: \.label) { stat in
                    WorkspaceMetric(label: stat.label, value: stat.value.string ?? "", delta: nil, tone: stat.tone)
                }
            }
        case .progress:
            if let value = fields.value?.double, value.isFinite {
                let max = fields.max ?? 100
                if max.isFinite, max > 0 {
                    ProgressView(value: min(max, Swift.max(0, value)), total: max) {
                        Text(title).font(Theme.Font.secondary)
                    }
                    .tint(fields.tone.map { WorkspaceMetric.color($0) } ?? Theme.accent)
                }
            }
        case .row:
            WorkspaceActionRow(title: title, subtitle: fields.subtitle, badge: fields.badge, tone: fields.tone,
                               primary: fields.action, trailing: fields.trailingActions ?? [],
                               swipe: fields.swipeActions ?? [], interactions: interactions)
        case .metric:
            WorkspaceMetric(label: title, value: fields.value?.string ?? "", delta: fields.delta, tone: fields.tone)
        case .markdown:
            if let text = fields.text { WorkspaceMarkdown(text: text) }
        case .breadcrumb:
            if let crumbs = item.crumbs, !crumbs.isEmpty { breadcrumb(crumbs) }
        case .fileTree:
            files
        case .diff:
            if let diff = fields.diff { WorkspaceDiffCounts(diff: diff) }
            if let text = fields.text { WorkspaceDiffText(text: text) }
        case .button:
            if let action = fields.action, !title.isEmpty { actionButton(title, action: action) }
        case .empty:
            WorkspaceItemTitle(title: title, subtitle: fields.subtitle)
        case .disclosureList:
            if let nodes = item.disclosure, !nodes.isEmpty {
                WorkspaceDisclosureView(nodes: nodes, interactions: interactions)
            }
        case .list:
            if let nodes = item.disclosure, !nodes.isEmpty {
                if !title.isEmpty { Text(title).font(Theme.Font.heading).accessibilityAddTraits(.isHeader) }
                ForEach(nodes) { node in
                    WorkspaceNodeRow(node: node, interactions: interactions)
                }
            }
        case .sheet:
            if !title.isEmpty { Text(title).font(Theme.Font.heading).accessibilityAddTraits(.isHeader) }
            ForEach(fields.sections ?? []) { section in
                if let title = section.title { Text(title).font(Theme.Font.heading).accessibilityAddTraits(.isHeader) }
                WorkspaceItems(items: section.items, interactions: interactions)
            }
        case .picker, .toggle, .filterChips:
            WorkspaceControl(fields: fields, title: title, interactions: interactions)
        case .card:
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                WorkspaceItemTitle(title: title, subtitle: fields.description ?? fields.subtitle)
                if let status = fields.statusLabel { Chip(text: status) }
                WorkspaceItems(items: fields.primitives ?? [], interactions: interactions)
            }
            .padding(.vertical, Theme.Space.s)
        case .actions, .swipeActions:
            ForEach(item.actions ?? [], id: \.self) { action in
                if let label = action.label { actionButton(label, action: action) }
            }
        case .options, nil:
            EmptyView()
        }
    }

    private func actionButton(_ title: String, action: WorkspaceAction) -> some View {
        Button(role: action.destructive == true ? .destructive : nil) {
            interactions.run(action, label: title)
        } label: {
            Text(title).lineLimit(1)
        }
        .themedButton()
        .disabled(interactions.isWriting)
    }

    private func breadcrumb(_ crumbs: [WorkspaceCrumb]) -> some View {
        FlowLayoutRow(spacing: Theme.Space.s) {
            ForEach(crumbs, id: \.self) { crumb in
                let label = crumb.label ?? crumb.title ?? ""
                if let action = crumb.action {
                    Button { interactions.run(action, label: label) } label: {
                        Text(label).lineLimit(1)
                            .scaledFrame(minHeight: Theme.Size.tapTarget)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.borderless)
                    ThemedIcon(Theme.Icon.disclosure)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                } else {
                    Text(label).font(Theme.Font.bodyStrong)
                }
            }
        }
    }

    @ViewBuilder private var files: some View {
        if !title.isEmpty { Text(title).font(Theme.Font.heading).accessibilityAddTraits(.isHeader) }
        if let diff = fields.diff { WorkspaceDiffCounts(diff: diff) }
        ForEach(item.files ?? []) { file in
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.file).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(file.path).font(Theme.Font.code).textSelection(.enabled)
                    if !file.displayStatus.isEmpty {
                        Text(file.displayStatus).font(Theme.Font.caption).foregroundStyle(.secondary)
                    }
                    if file.added != nil || file.deleted != nil {
                        WorkspaceChangeCounts(added: file.added ?? 0, deleted: file.deleted ?? 0)
                    }
                }
            }
        }
    }
}

private struct WorkspaceControl: View {
    let fields: WorkspaceItem.Fields
    let title: String
    let interactions: WorkspaceInteractions

    @State private var localValue: JSONValue?

    private var value: JSONValue? { localValue ?? fields.value }
    private var options: [WorkspaceOption] { fields.options ?? [] }

    var body: some View {
        switch fields.kind {
        case .picker:
            Picker(selection: Binding(get: { value?.string ?? "" }, set: { change(.string($0)) })) {
                ForEach(options) { Text($0.label).tag($0.value) }
            } label: {
                Text(title)
            }
            .pickerStyle(.menu)
            .disabled(fields.disabled == true || interactions.isWriting || options.isEmpty)
        case .toggle:
            Toggle(isOn: Binding(get: { value?.bool ?? false }, set: { change(.bool($0)) })) {
                Text(title)
            }
            .disabled(fields.disabled == true || interactions.isWriting)
        case .filterChips:
            FlowLayoutRow(spacing: Theme.Space.s) {
                ForEach(options) { option in
                    let selected = (value?.string ?? options.first?.value) == option.value
                    Button {
                        if let source = option.source { interactions.filter(source) }
                        else { change(.string(option.value)) }
                    } label: {
                        Text(option.label).lineLimit(1)
                            .padding(.horizontal, Theme.Space.s)
                            .scaledFrame(minHeight: Theme.Size.tapTarget)
                            .contentShape(.rect)
                    }
                    .themedButton(prominent: selected)
                    .accessibilityAddTraits(selected ? .isSelected : [])
                }
            }
        default:
            EmptyView()
        }
    }

    private func change(_ value: JSONValue) {
        if let action = fields.action, let key = fields.valueKey ?? fields.key {
            interactions.run(action, label: action.label ?? title, values: [key: value])
        } else {
            localValue = value
        }
    }
}

private struct WorkspaceItemTitle: View {
    let title: String
    let subtitle: String?

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(title).font(Theme.Font.bodyStrong)
            if let subtitle, !subtitle.isEmpty {
                Text(subtitle).font(Theme.Font.secondary).foregroundStyle(.secondary)
            }
        }
    }
}

private struct WorkspaceMetric: View {
    let label: String
    let value: String
    let delta: String?
    let tone: String?

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(label).font(Theme.Font.secondary).foregroundStyle(.secondary)
            Text(value).font(Theme.Font.heading).monospacedDigit()
            if let delta { Text(delta).font(Theme.Font.secondary).foregroundStyle(Self.color(tone)) }
        }
        .accessibilityElement(children: .combine)
    }

    static func color(_ tone: String?) -> Color {
        switch tone {
        case "good": Theme.positive
        case "warn": Theme.cautionText
        case "bad": Theme.danger
        case "info": Theme.accent
        default: .primary
        }
    }
}

private struct WorkspaceActionRow: View {
    let title: String
    let subtitle: String?
    let badge: String?
    var tone: String? = nil
    let primary: WorkspaceAction?
    let trailing: [WorkspaceTrailingAction]
    let swipe: [WorkspaceTrailingAction]
    var showDisclosure = false
    var expanded = false
    var depth = 0
    var expand: (() -> Void)? = nil
    let interactions: WorkspaceInteractions

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            if showDisclosure {
                if let expand {
                    Button(action: expand) {
                        ThemedIcon(expanded ? Theme.Icon.expand : Theme.Icon.disclosure)
                            .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel(expanded ? Text("Collapse") : Text("Expand"))
                }
            }
            if let primary {
                Button {
                    interactions.run(primary, label: title)
                } label: {
                    label
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .scaledFrame(minHeight: Theme.Size.tapTarget)
                        .contentShape(.rect)
                }
                .buttonStyle(.borderless)
            } else {
                label
                Spacer(minLength: .zero)
            }
            if !trailing.isEmpty || !swipe.isEmpty {
                // The same actions are reachable without making a swipe gesture.
                Menu {
                    buttons(trailing + swipe)
                } label: {
                    ThemedIcon(Theme.Icon.more)
                        .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                        .contentShape(.rect)
                }
                .accessibilityLabel(Text("Actions"))
                .disabled(interactions.isWriting)
            }
        }
        .padding(.leading, Theme.Space.s * CGFloat(min(depth, 6)))
        .swipeActions(allowsFullSwipe: false) { buttons(swipe) }
    }

    private var label: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            WorkspaceItemTitle(title: title, subtitle: subtitle)
            if let badge, !badge.isEmpty {
                Chip(text: badge, look: tone.map { .tint(WorkspaceMetric.color($0)) } ?? .neutral)
            }
        }
        .foregroundStyle(Color.primary)
    }

    private func buttons(_ actions: [WorkspaceTrailingAction]) -> some View {
        ForEach(actions, id: \.self) { trailing in
            // A destructive SwiftUI swipe removes its row immediately. The confirmation owns the destructive role.
            Button {
                interactions.run(trailing.action, label: trailing.label)
            } label: {
                Text(trailing.label).lineLimit(1)
            }
            .disabled(interactions.isWriting)
        }
    }
}

private struct WorkspaceNodeRow: View {
    let node: DisclosureNode
    var row: WorkspaceTreeBuilder.Row? = nil
    var expand: (() -> Void)? = nil
    let interactions: WorkspaceInteractions

    private var trailing: [WorkspaceTrailingAction] {
        (node.trailingActions ?? []) + (node.actions ?? []).dropFirst(node.action == nil ? 1 : 0).compactMap { action in
            action.label.map { WorkspaceTrailingAction(label: $0, action: action) }
        }
    }

    var body: some View {
        WorkspaceActionRow(title: node.title, subtitle: node.subtitle ?? node.statusLabel, badge: node.badge,
                           primary: node.action ?? node.actions?.first, trailing: trailing,
                           swipe: node.swipeActions ?? [], showDisclosure: row?.hasChildren == true,
                           expanded: row?.expanded == true, depth: row?.depth ?? 0, expand: expand,
                           interactions: interactions)
        if let diff = node.diff { WorkspaceDiffCounts(diff: diff) }
    }
}

private struct WorkspaceDisclosureView: View {
    let nodes: [DisclosureNode]
    let interactions: WorkspaceInteractions

    @State private var tree: WorkspaceTreeBuilder.Tree?
    @State private var rows: [WorkspaceTreeBuilder.Row] = []
    @State private var expansion: [String: Bool] = [:]

    var body: some View {
        ForEach(rows) { row in
            WorkspaceNodeRow(node: row.node, row: row, expand: { toggle(row) }, interactions: interactions)
        }
        .task(id: nodes) {
            let tree = await Task.detached { [nodes] in WorkspaceTreeBuilder.Tree(nodes) }.value
            guard !Task.isCancelled else { return }
            self.tree = tree
            rows = tree.rows(expansion: expansion)
        }
    }

    private func toggle(_ row: WorkspaceTreeBuilder.Row) {
        expansion[row.id] = !row.expanded
        rows = tree?.rows(expansion: expansion) ?? []
    }
}

private struct WorkspaceMarkdown: View {
    let text: String
    @State private var formatted: AttributedString?

    var body: some View {
        Group {
            if let formatted { Text(formatted) } else { Text(text) }
        }
        .font(Theme.Font.body)
        .textSelection(.enabled)
        .task(id: text) {
            let parsed = await Task.detached { [text] in
                try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
            }.value
            if !Task.isCancelled { formatted = parsed }
        }
    }
}

private struct WorkspaceChangeCounts: View {
    let added: Int
    let deleted: Int

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            Text("+\(added)").foregroundStyle(Theme.Diff.add)
            Text(verbatim: "−\(deleted)").foregroundStyle(Theme.Diff.del)
        }
        .font(Theme.Font.code)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("\(added) additions, \(deleted) deletions"))
    }
}

private struct WorkspaceDiffCounts: View {
    let diff: WorkspaceDiffSummary

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if let summary = diff.summary, !summary.isEmpty {
                Text(summary).font(Theme.Font.secondary)
            }
            WorkspaceChangeCounts(added: diff.added, deleted: diff.deleted)
        }
    }
}

private struct WorkspaceDiffText: View {
    let text: String

    var body: some View {
        ScrollView(.horizontal) {
            Text(text).font(Theme.Font.code).textSelection(.enabled)
        }
    }
}
#endif
