import PersonaWire
import SwiftUI

/// Folder breadcrumb trail and child folder pills (plus Unfiled) rendered under Inbox filter chips
/// when folders are enabled or at least one item is filed. Consumes a precomputed `InboxFolderBarSnapshot`
/// so SwiftUI `body` performs zero filtering or sorting.
struct InboxFolderBar: View {
    let snapshot: InboxFolderBarSnapshot
    let onPick: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            breadcrumbRow
            if snapshot.showsChildrenStrip {
                childrenStrip
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Text("Folders"))
        .accessibilityIdentifier("inbox.folderBar")
    }

    private var breadcrumbRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Theme.Space.xxs) {
                crumbButton(
                    title: String(localized: "All folders"),
                    symbol: Theme.Icon.folder,
                    current: snapshot.folder.isEmpty,
                    id: "inbox.folders.all"
                ) {
                    pick("")
                }
                if snapshot.isUnfiled {
                    pathSeparator
                    crumbButton(
                        title: String(localized: "Unfiled"),
                        current: true,
                        id: "inbox.folders.crumb.unfiled"
                    ) {
                        pick(InboxFolders.unfiledFilter)
                    }
                }
                ForEach(snapshot.crumbs, id: \.path) { crumb in
                    pathSeparator
                    crumbButton(
                        title: crumb.name,
                        current: crumb.path == snapshot.folder,
                        id: "inbox.folders.crumb." + crumb.path
                    ) {
                        pick(crumb.path)
                    }
                }
            }
            .padding(.horizontal, Theme.Space.page)
        }
    }

    private var pathSeparator: some View {
        ThemedIcon(Theme.Icon.pathSeparator)
            .font(Theme.Font.label)
            .foregroundStyle(.tertiary)
            .accessibilityHidden(true)
    }

    private func crumbButton(title: String, symbol: String? = nil, current: Bool, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: Theme.Space.xs) {
                if let symbol {
                    ThemedIcon(symbol)
                        .font(Theme.Font.label)
                        .accessibilityHidden(true)
                }
                Text(verbatim: title)
                    .font(current ? Theme.Font.captionStrong : Theme.Font.caption)
                    .lineLimit(1)
            }
            .foregroundStyle(current ? Color.primary : Color.secondary)
            .padding(.horizontal, Theme.Space.sm)
            .padding(.vertical, Theme.Space.xs)
            .background(current ? Theme.Fill.well : Color.clear, in: .rect(cornerRadius: Theme.Radius.badge, style: .continuous))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(current ? .isSelected : [])
        .accessibilityIdentifier(id)
    }

    private var childrenStrip: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Theme.Space.s) {
                ForEach(snapshot.children, id: \.path) { node in
                    Button { pick(node.path) } label: {
                        HStack(spacing: Theme.Space.xs) {
                            ThemedIcon(Theme.Icon.folder)
                                .font(Theme.Font.label)
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
                            Text(verbatim: node.name)
                                .font(Theme.Font.secondary)
                                .foregroundStyle(.primary)
                                .lineLimit(1)
                            if node.open > 0 {
                                CountBadge(count: node.open, look: .neutral)
                            }
                        }
                        .padding(.horizontal, Theme.Space.m)
                        .padding(.vertical, Theme.Space.sm)
                        .background(Theme.Fill.chip, in: .capsule)
                        .contentShape(.capsule)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("inbox.folders.child." + node.path)
                }
                if snapshot.folder.isEmpty && snapshot.unfiled.count > 0 {
                    Button { pick(InboxFolders.unfiledFilter) } label: {
                        HStack(spacing: Theme.Space.xs) {
                            Text("Unfiled")
                                .font(Theme.Font.secondary)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            if snapshot.unfiled.open > 0 {
                                CountBadge(count: snapshot.unfiled.open, look: .neutral)
                            }
                        }
                        .padding(.horizontal, Theme.Space.m)
                        .padding(.vertical, Theme.Space.sm)
                        .background(Theme.Fill.well, in: .capsule)
                        .contentShape(.capsule)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("inbox.folders.unfiled")
                }
            }
            .padding(.horizontal, Theme.Space.page)
        }
        .accessibilityLabel(Text("Subfolders"))
    }

    private func pick(_ target: String) {
        guard target != snapshot.folder else { return }
        Haptics.tap()
        withAnimation(Theme.Motion.standard) { onPick(target) }
    }
}

/// Move-to-Folder picker sheet: custom path input with live `InboxFolders.normalizeFolder` preview/validation,
/// existing folder suggestions, Manual Unfiled (`.unfiled` -> `""`), and Let AI decide (`.letAIDecide` -> JSON `null`).
struct InboxMoveFolderSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var model: InboxMoveFolderModel

    init(item: InboxItem, knownFolders: [String], store: InboxFoldersStore = .shared) {
        _model = State(initialValue: InboxMoveFolderModel(item: item, knownFolders: knownFolders, store: store))
    }

    var body: some View {
        @Bindable var model = model
        NavigationStack {
            Form {
                Section {
                    Text(verbatim: model.item.title)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                    TextField("e.g. work/alerts/engine", text: $model.pathInput)
                        .font(Theme.Font.body)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .disabled(model.busy)
                        .onSubmit { moveToTypedPath() }
                        .accessibilityIdentifier("inbox.moveFolder.path")
                } header: {
                    Text("Folder path")
                } footer: {
                    pathFooter
                }

                if !model.filteredSuggestions.isEmpty {
                    Section {
                        ForEach(model.filteredSuggestions, id: \.self) { folder in
                            Button {
                                Haptics.tap()
                                model.pathInput = folder
                            } label: {
                                HStack(spacing: Theme.Space.m) {
                                    ThemedIcon(Theme.Icon.folder)
                                        .font(Theme.Font.secondary)
                                        .foregroundStyle(.secondary)
                                        .accessibilityHidden(true)
                                    Text(verbatim: folder)
                                        .font(Theme.Font.body)
                                        .foregroundStyle(.primary)
                                        .lineLimit(1)
                                    Spacer(minLength: Theme.Space.s)
                                    if model.item.folder == folder {
                                        ThemedIcon(Theme.Icon.done)
                                            .font(Theme.Font.captionStrong)
                                            .foregroundStyle(Theme.accent)
                                            .accessibilityHidden(true)
                                    }
                                }
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .disabled(model.busy)
                            .accessibilityIdentifier("inbox.moveFolder.suggestion." + folder)
                        }
                    } header: {
                        Text("Folders in use")
                    }
                }

                Section {
                    Button { moveToUnfiled() } label: {
                        Label("No folder", systemImage: Theme.Icon.close)
                            .lineLimit(1)
                    }
                    .disabled(!model.canMarkUnfiled)
                    .accessibilityIdentifier("inbox.moveFolder.unfiled")

                    Button { letAIDecide() } label: {
                        Label("Let AI decide", systemImage: Theme.Icon.ai)
                            .lineLimit(1)
                    }
                    .disabled(!model.canLetAIDecide)
                    .accessibilityIdentifier("inbox.moveFolder.auto")
                } footer: {
                    Text("No folder keeps it out of every folder and stops AI from moving it. Let AI decide lets automatic filing place it.")
                }
            }
            .themedGroupedPage()
            .navigationTitle("Move to folder")
            #if os(iOS) || os(visionOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                SheetClose(id: "inbox.moveFolder.close", disabled: model.busy) { dismiss() }
                SheetConfirm(
                    id: "inbox.moveFolder.confirm",
                    name: String(localized: "Move"),
                    disabled: !model.canMoveToPath,
                    busy: model.busy
                ) {
                    moveToTypedPath()
                }
            }
            .onAppear { model.refreshSuggestions() }
            .onChange(of: model.pathInput) { _, _ in model.refreshSuggestions() }
        }
        .interactiveDismissDisabled(model.busy)
        .accessibilityIdentifier("inbox.moveFolder")
    }

    @ViewBuilder private var pathFooter: some View {
        let normalized = model.normalizedPath
        if model.hasRawInput && normalized.isEmpty {
            Text("Enter a valid folder path.")
                .foregroundStyle(Theme.danger)
                .accessibilityIdentifier("inbox.moveFolder.invalid")
        } else if !normalized.isEmpty && normalized != model.pathInput {
            Text("Will file under: \(normalized)")
                .accessibilityIdentifier("inbox.moveFolder.preview")
        } else {
            Text("Use / between levels. AI won't move it again once you file it.")
        }
    }

    private func moveToTypedPath() {
        Task {
            if await model.moveToTypedPath() {
                Haptics.success()
                dismiss()
            }
        }
    }

    private func moveToUnfiled() {
        Task {
            if await model.moveToUnfiled() {
                Haptics.success()
                dismiss()
            }
        }
    }

    private func letAIDecide() {
        Task {
            if await model.letAIDecide() {
                Haptics.success()
                dismiss()
            }
        }
    }
}

/// Inbox Folders settings sheet: toggles automatic folder filing (`enabled`) and edits folder rules (`rules`)
/// via `GET` / `PUT /api/v1/inbox/folders`.
struct InboxFolderSettingsSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var model: InboxFolderSettingsModel

    init(store: InboxFoldersStore = .shared) {
        _model = State(initialValue: InboxFolderSettingsModel(store: store))
    }

    var body: some View {
        @Bindable var model = model
        NavigationStack {
            Form {
                if model.loaded {
                    Section {
                        Toggle("File items automatically", isOn: $model.enabled)
                            .disabled(model.busy)
                            .accessibilityIdentifier("inbox.folderSettings.enabled")
                    } footer: {
                        Text("AI puts each new item in a folder such as work/alerts/engine, reusing the folders you already have. Uses the triage model.")
                    }

                    Section {
                        TextField(
                            "e.g. Messages from the build bot go to work/builds; reviews go to projects/<name>/reviews",
                            text: $model.rules,
                            axis: .vertical
                        )
                        .font(Theme.Font.body)
                        .lineLimit(4...8)
                        .disabled(model.busy)
                        .accessibilityIdentifier("inbox.folderSettings.rules")
                    } header: {
                        Text("Folder rules")
                    } footer: {
                        Text("In your own words. They come before AI's own choices.")
                    }
                } else if let error = model.error {
                    Section {
                        LoadProblem(text: error)
                        Button("Retry") { Task { await model.load(force: true) } }
                            .lineLimit(1)
                            .accessibilityIdentifier("inbox.folderSettings.retry")
                    }
                } else {
                    Section {
                        ProgressView().frame(maxWidth: .infinity)
                    }
                }
            }
            .themedGroupedPage()
            .navigationTitle("Folders")
            #if os(iOS) || os(visionOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                SheetClose(id: "inbox.folderSettings.close", disabled: model.busy) { dismiss() }
                SheetConfirm(
                    id: "inbox.folderSettings.save",
                    name: String(localized: "Save"),
                    disabled: !model.canSave,
                    busy: model.busy
                ) {
                    save()
                }
            }
            .task { await model.load() }
        }
        .interactiveDismissDisabled(model.busy)
        .accessibilityIdentifier("inbox.folderSettings")
    }

    private func save() {
        Task {
            if await model.save() {
                Haptics.success()
                dismiss()
            }
        }
    }
}
