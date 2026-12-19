import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// A published page's data (#26631, docs/server/web-publishing.md "Owner API"): what the page keeps for its owner
/// ("My Data"), what anyone with its link can read ("Public Data") and, while the page takes or holds them, what its
/// visitors added ("Visitors", #28536), with usage, a key-prefix search, each key's value, who last changed it,
/// deleting, clearing, export and the read-only lock. Opens for online, expired and offline pages.
struct ArtifactStateSheet: View {
    @Environment(AppModel.self) private var appModel
    @Environment(\.dismiss) private var dismiss
    @State private var model: ArtifactStateModel
    @State private var confirmClear = false
    @State private var exportFile: WebPublishingExportFile?

    init(artifact: WebPublishing.Artifact, deps: ArtifactStateModel.Deps) {
        _model = State(initialValue: ArtifactStateModel(artifact: artifact, deps: deps))
    }

    var body: some View {
        NavigationStack {
            content
                .themedGroupedPage()
                .navigationTitle(String(localized: "Page Data [Web Publishing]"))
                .navigationBarTitleDisplayMode(.inline)
                // The shared page search (`TabActivity.swift`), as every page's: on the Mac only the page in front puts
                // its field in the window's toolbar (#26814).
                .pageSearchable(text: $model.prefix, placement: .navigationBarDrawer(displayMode: .always),
                                prompt: String(localized: "Names starting with… [Web Publishing]"))
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .toolbar {
                    SheetClose(id: "page-data.close") { dismiss() }
                    ToolbarItem(placement: .topBarTrailing) { actionsMenu }
                }
                .task(id: QueryKey(scope: model.scope, prefix: model.prefix)) { [prefix = model.prefix] in
                    if !prefix.isEmpty {
                        // Typing: wait for a pause before asking.
                        try? await Task.sleep(for: .milliseconds(250))
                        if Task.isCancelled { return }
                    }
                    await model.load()
                }
                .refreshable { await model.load() }
                .navigationDestination(for: WebPublishing.StateItem.self) { item in
                    ArtifactStateValueView(model: model, item: item)
                }
        }
        .accessibleConfirmationDialog(
            Text(clearTitle),
            isPresented: $confirmClear,
            titleVisibility: .visible,
            hasCancel: true
        ) {
            Button(String(localized: "Clear [Web Publishing]"), role: .destructive) {
                Task {
                    if let deleted = await model.clear() {
                        Haptics.success()
                        appModel.toast = Toast(WebPublishingText.stateClearedToast(deleted), style: .success)
                    } else {
                        Haptics.error()
                    }
                }
            }
            .accessibilityIdentifier("page-data.clear.confirm")
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(clearMessage)
        }
        .sheet(item: $exportFile) { file in
            WebPublishingShareSheet(items: [file.url]) { exportFile = nil }
        }
        .accessibilityIdentifier("page-data-sheet")
    }

    private struct QueryKey: Hashable {
        let scope: WebPublishing.StateScope
        let prefix: String
    }

    @ViewBuilder private var content: some View {
        switch model.loadState {
        case .idle, .loading:
            ProgressView()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Theme.pageBackground)
        case .failed(let message):
            EmptyStateView(
                symbol: Theme.Icon.error,
                title: String(localized: "Couldn't Load Page Data [Web Publishing]"),
                message: message,
                action: (String(localized: "Try Again [Web Publishing]"), { Task { await model.load() } })
            )
            .padding(Theme.Space.l)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Theme.pageBackground)
        case .ready:
            list
        }
    }

    private var list: some View {
        List {
            if let message = model.errorMessage {
                Section {
                    HStack(alignment: .top, spacing: Theme.Space.s) {
                        ThemedIcon(Theme.Icon.errorFilled)
                            .foregroundStyle(Theme.danger)
                        Text(message)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(Theme.primaryText)
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: Theme.Space.xs)
                        Button {
                            model.dismissError()
                        } label: {
                            ThemedIcon(Theme.Icon.close)
                                .font(Theme.Font.captionStrong)
                                .foregroundStyle(.secondary)
                                .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                                .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(String(localized: "Dismiss"))
                    }
                    .listRowBackground(Theme.softTint(Theme.danger))
                    .accessibilityIdentifier("page-data.error")
                }
            }

            usageSection

            Section {
                Picker(String(localized: "Data [Web Publishing]"), selection: $model.scope) {
                    ForEach(model.scopes) { scope in
                        Text(WebPublishingText.stateScopeLabel(scope)).tag(scope)
                    }
                }
                .pickerStyle(.segmented)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: Theme.Space.xs, leading: Theme.Space.flush, bottom: Theme.Space.xs, trailing: Theme.Space.flush))
                .accessibilityIdentifier("page-data.scope")
            } footer: {
                Text(WebPublishingText.stateScopeHint(model.scope, takesGuestEntries: model.takesGuestEntries))
            }

            itemsSection

            Section {
                Toggle(isOn: Binding(get: { model.locked }, set: { on in Task { await model.setLocked(on) } })) {
                    Label {
                        Text("Read-Only [Web Publishing]")
                    } icon: {
                        ThemedIcon(Theme.Icon.locked)
                    }
                }
                .disabled(model.isUpdatingLock)
                .accessibilityIdentifier("page-data.lock")
            } footer: {
                Text("While it's on, the page, its visitors and the assistant can't change this page's data. You can still delete it here. [Web Publishing]")
            }
        }
    }

    private var usageSection: some View {
        Section {
            if let usage = model.usage, let limits = model.limits {
                usageRow(
                    title: String(localized: "This Page [Web Publishing]"),
                    detail: String(localized: "\(WebPublishingText.formattedQuotaBytes(usage.bytes)) of \(WebPublishingText.formattedQuotaBytes(limits.maxPageBytes)) · \(usage.keys) of \(limits.maxPageKeys) items [Web Publishing]"),
                    fraction: max(model.pageFraction, limits.maxPageKeys > 0 ? Double(usage.keys) / Double(limits.maxPageKeys) : 0),
                    breakdown: model.showsGuestEntries ? WebPublishingText.stateUsageBreakdown(usage) : nil,
                    id: "page-data.usage.page"
                )
                usageRow(
                    title: String(localized: "All Your Pages [Web Publishing]"),
                    detail: String(localized: "\(WebPublishingText.formattedQuotaBytes(model.ownerBytes)) of \(WebPublishingText.formattedQuotaBytes(limits.maxOwnerBytes)) [Web Publishing]"),
                    fraction: model.ownerFraction,
                    id: "page-data.usage.total"
                )
            }
        } header: {
            Text("Storage [Web Publishing]")
        }
    }

    private func usageRow(title: String, detail: String, fraction: Double, breakdown: String? = nil, id: String) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                Text(title)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(Theme.primaryText)
                Spacer(minLength: Theme.Space.xs)
                Text(detail)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.trailing)
            }
            MeterBar(fraction: max(fraction, 0), color: fraction >= 0.8 ? Theme.caution : Theme.accent)
            if let breakdown {
                Text(breakdown)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier(id)
    }

    @ViewBuilder private var itemsSection: some View {
        Section {
            if model.items.isEmpty {
                EmptyStateView(
                    symbol: model.prefix.isEmpty ? Theme.Icon.pageData : Theme.Icon.search,
                    title: model.prefix.isEmpty
                        ? emptyTitle
                        : String(localized: "No Matching Items [Web Publishing]"),
                    message: model.prefix.isEmpty
                        ? emptyMessage
                        : (model.prefixIsValid
                            ? String(localized: "No item name starts with this. Try a shorter start. [Web Publishing]")
                            : String(localized: "Item names use only letters, digits and . _ : / - [Web Publishing]"))
                )
                .padding(.vertical, Theme.Space.l)
                .listRowBackground(Color.clear)
                .accessibilityIdentifier("page-data.empty")
            } else {
                ForEach(model.items) { item in
                    NavigationLink(value: item) {
                        ArtifactStateRow(item: item, deleting: model.deletingKeys.contains(item.key))
                    }
                    .swipeActions(edge: .trailing) {
                        Button(role: .destructive) {
                            Task {
                                if await model.delete(item) { Haptics.success() } else { Haptics.error() }
                            }
                        } label: {
                            Label(String(localized: "Delete [Web Publishing]"), systemImage: Theme.Icon.delete)
                        }
                    }
                    .accessibilityIdentifier("page-data.row.\(item.key)")
                }
                if model.nextCursor != nil {
                    HStack {
                        Spacer()
                        ProgressView()
                        Spacer()
                    }
                    .listRowBackground(Color.clear)
                    .task(id: model.nextCursor) { await model.loadMore() }
                    .accessibilityIdentifier("page-data.more")
                }
            }
        }
    }

    private var actionsMenu: some View {
        Menu {
            Button {
                Task {
                    if let url = await model.export() {
                        exportFile = WebPublishingExportFile(url: url)
                    } else {
                        Haptics.error()
                    }
                }
            } label: {
                Label(String(localized: "Export Data [Web Publishing]"), systemImage: Theme.Icon.share)
            }
            .disabled(model.isExporting)
            .accessibilityIdentifier("page-data.export")

            Divider()
            Button(role: .destructive) {
                confirmClear = true
            } label: {
                Label(clearTitle, systemImage: Theme.Icon.delete)
            }
            .disabled(model.scopeKeyCount == 0 || model.isClearing)
            .accessibilityIdentifier("page-data.clear")
        } label: {
            if model.isExporting || model.isClearing {
                ProgressView()
            } else {
                ThemedIcon(Theme.Icon.moreMenu)
            }
        }
        .accessibilityLabel(String(localized: "More Actions [Web Publishing]"))
        .accessibilityIdentifier("page-data.menu")
    }

    private var clearTitle: String {
        WebPublishingText.stateClearTitle(model.scope)
    }

    private var emptyTitle: String {
        model.scope == .guestAppend
            ? String(localized: "No Entries Yet [Web Publishing]")
            : String(localized: "Nothing Saved Yet [Web Publishing]")
    }

    private var emptyMessage: String {
        model.scope == .guestAppend
            ? String(localized: "Comments, sign-ups and votes that visitors add on the page show up here. [Web Publishing]")
            : String(localized: "What the page saves in this place shows up here. [Web Publishing]")
    }

    private var clearMessage: String {
        WebPublishingText.stateClearMessage(scope: model.scope, keys: model.scopeKeyCount)
    }
}

/// One key: its name, size, who last changed it and when; a visitors' entry also shows its value as plain text and
/// who added it.
private struct ArtifactStateRow: View {
    let item: WebPublishing.StateItem
    let deleting: Bool

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(item.key)
                    .font(Theme.Font.code)
                    .foregroundStyle(Theme.primaryText)
                    .lineLimit(2)
                    .truncationMode(.middle)
                if let text = item.entryText {
                    // Verbatim: what a visitor typed is never read as Markdown, a link or anything but text.
                    Text(verbatim: text)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(Theme.primaryText)
                        .lineLimit(3)
                }
                Text(detail)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            Spacer(minLength: Theme.Space.xs)
            if deleting { ProgressView().controlSize(.small) }
        }
        .padding(.vertical, Theme.Space.xxs)
    }

    private var detail: String {
        var parts = [WebPublishingText.formattedBytes(item.bytes)]
        if let writer = WebPublishingText.stateItemAuthorLabel(item) { parts.append(writer) }
        parts.append(item.updatedAt.formatted(.relative(presentation: .named)))
        return parts.joined(separator: " · ")
    }
}

/// One key's value as the page stored it, its details, and Delete.
private struct ArtifactStateValueView: View {
    @Environment(\.dismiss) private var dismiss
    let model: ArtifactStateModel
    let item: WebPublishing.StateItem
    @State private var value: Result<WebPublishing.StateValue, ArtifactStateModel.LoadFailure>?
    @State private var confirmDelete = false

    /// Longer values are cut for reading here; export has them whole.
    private static let shownCharacters = 100_000

    var body: some View {
        List {
            Section {
                Text(item.key)
                    .font(Theme.Font.code)
                    .foregroundStyle(Theme.primaryText)
                    .textSelection(.enabled)
                LabeledContent(String(localized: "Size [Web Publishing]"), value: WebPublishingText.formattedBytes(shown.bytes))
                LabeledContent(isGuestEntry ? String(localized: "Added [Web Publishing]") : String(localized: "Updated [Web Publishing]"),
                               value: shown.updatedAt.formatted(date: .abbreviated, time: .shortened))
                if let writer = WebPublishingText.stateItemAuthorLabel(shown) {
                    Text(writer)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            }

            Section {
                switch value {
                case nil:
                    ProgressView().frame(maxWidth: .infinity, alignment: .center)
                case .failure(let failure):
                    Text(failure.message)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(Theme.danger)
                case .success(let loaded):
                    let cut = loaded.json.count > Self.shownCharacters
                    Text(cut ? String(loaded.json.prefix(Self.shownCharacters)) + "…" : loaded.json)
                        .font(Theme.Font.code)
                        .foregroundStyle(Theme.primaryText)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityIdentifier("page-data.value")
                    if cut {
                        Text("Only the start is shown here. Export the data to see all of it. [Web Publishing]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            } header: {
                Text("Value (JSON) [Web Publishing]")
            }

            Section {
                Button(role: .destructive) {
                    confirmDelete = true
                } label: {
                    Label(String(localized: "Delete This Item [Web Publishing]"), systemImage: Theme.Icon.delete)
                        .foregroundStyle(Theme.danger)
                }
                .disabled(model.deletingKeys.contains(item.key))
                .accessibilityIdentifier("page-data.value.delete")
            }
        }
        .themedGroupedPage()
        .navigationTitle(item.key)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: item.key) { value = await model.value(of: item) }
        .accessibleConfirmationDialog(
            Text("Delete This Item? [Web Publishing]"),
            isPresented: $confirmDelete,
            titleVisibility: .visible,
            hasCancel: true
        ) {
            Button(String(localized: "Delete [Web Publishing]"), role: .destructive) {
                Task {
                    if await model.delete(currentItem) {
                        Haptics.success()
                        dismiss()
                    } else {
                        Haptics.error()
                    }
                }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("The page loses this value. This can't be undone. [Web Publishing]")
        }
    }

    /// The key as last read: the list's row, or the value read here (it may be newer).
    private var currentItem: WebPublishing.StateItem {
        if case .success(let loaded) = value { return loaded.item }
        return item
    }

    private var shown: WebPublishing.StateItem { currentItem }

    private var isGuestEntry: Bool {
        item.scope == WebPublishing.StateScope.guestAppend.rawValue
    }
}

/// A file to hand to the share sheet (an export).
struct WebPublishingExportFile: Identifiable {
    let id = UUID()
    let url: URL
}

/// The system share sheet for a file or link.
struct WebPublishingShareSheet: UIViewControllerRepresentable {
    let items: [Any]
    let onDismiss: @MainActor @Sendable () -> Void

    func makeUIViewController(context: Context) -> UIActivityViewController {
        let controller = UIActivityViewController(activityItems: items, applicationActivities: nil)
        let onDismiss = onDismiss
        controller.completionWithItemsHandler = { @Sendable _, _, _, _ in
            Task { @MainActor in onDismiss() }
        }
        return controller
    }

    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}
