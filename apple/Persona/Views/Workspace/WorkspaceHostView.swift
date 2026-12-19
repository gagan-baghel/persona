#if os(iOS)
import SafariServices
import SwiftUI
import PersonaWire

struct WorkspacePresenter: ViewModifier {
    @Environment(AppModel.self) private var model
    private let store = WorkspaceStore.shared

    func body(content: Content) -> some View {
        content
            .sheet(item: Binding(get: { store.presentation }, set: { if $0 == nil { store.close() } })) { presentation in
                WorkspaceHostView(presentation: presentation, store: store)
            }
            .onChange(of: model.groupIDs, initial: true) { _, _ in store.pairedGroupsChanged(model) }
    }
}

/// The capability is advertised by its manifest. An older hub contributes no sidebar row.
struct WorkspaceAvailability<Entry: View>: View {
    let link: HubLink?
    @ViewBuilder var entry: (String) -> Entry
    @State private var availableGroup: String?

    private var probeID: String? {
        guard let link, !link.isDemo, link.live.state == .connected else { return nil }
        return link.group
    }

    var body: some View {
        VStack(spacing: Theme.Space.flush) {
            if let group = link?.group, availableGroup == group { entry(group) }
        }
        .task(id: probeID) {
            guard let group = probeID, let api = link?.api else { return }
            let prefixes = await WorkspaceEndpoint.discoverPrefixes(api: api)
            var found = false
            var sawNotFound = false
            for prefix in prefixes {
                guard let endpoint = WorkspaceEndpoint("/api/v1/\(prefix)/manifest", allowedPrefixes: prefixes) else { continue }
                do {
                    let manifest = try await endpoint.fetch(WorkspaceManifest.self, api: api)
                    try Task.checkCancellation()
                    if manifest.version == 1 { found = true; break }
                } catch let error as APIError where error.status == 404 || error.status == 403 {
                    sawNotFound = true
                } catch {
                    // Keep the last known place through a temporary connection failure.
                }
            }
            if !Task.isCancelled {
                if found { availableGroup = group }
                else if sawNotFound, availableGroup == group { availableGroup = nil }
            }
        }
    }
}

struct WorkspaceHostView: View {
    @Environment(AppModel.self) private var model
    let presentation: WorkspaceStore.Presentation
    let store: WorkspaceStore
    @State private var layout: WorkspaceLayoutUpdate?
    @State private var linkTarget: LinkTarget?

    private var link: HubLink? { model.link(presentation.group) }

    var body: some View {
        NavigationStack {
            WorkspaceActionSurface(store: store, presentation: presentation) { run in
                List {
                    if !store.tabs.isEmpty { tabPicker }
                    WorkspaceActionFeedback(store: store)
                    if let error = store.manifestError {
                        WorkspaceLoadError(message: error) { store.refresh() }
                    } else if link == nil {
                        Text("Workspace Unavailable").foregroundStyle(.secondary)
                    } else if store.manifest == nil {
                        ProgressView("Loading…")
                    } else if store.blocks.isEmpty {
                        Text("No blocks are shown on this page.").foregroundStyle(.secondary)
                    }
                    ForEach(store.blocks) { block in
                        let source = store.source(for: block)
                        WorkspaceBlockContent(source: source, baseSource: block.source, title: block.title, store: store,
                                              interactions: WorkspaceInteractions(invoke: run, filter: { store.selectFilter($0, for: block.source) },
                                                                                  isWriting: store.isWriting),
                                              link: $linkTarget)
                    }
                }
                .listStyle(.insetGrouped)
                .themedGroupedPage()
                .refreshable { _ = await store.refresh()?.value }
            }
            .navigationTitle(Text("Workspace"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose { store.close() }
                if let manifest = store.manifest {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            layout = WorkspaceLayoutUpdate(manifest)
                        } label: {
                            Text("Customize Layout").lineLimit(1)
                        }
                        .disabled(store.isWriting)
                    }
                }
            }
        }
        .task(id: link.map(ObjectIdentifier.init)) {
            store.attach(link, to: presentation.id)
        }
        .onChange(of: link?.live.state == .connected) { _, connected in
            if connected, store.presentation?.id == presentation.id { store.refresh() }
        }
        .sheet(isPresented: Binding(get: { layout != nil }, set: { if !$0 { layout = nil } })) {
            if let layout, let manifest = store.manifest {
                WorkspaceLayoutSheet(draft: layout, manifest: manifest, presentationID: presentation.id, store: store)
            }
        }
        .sheet(item: Binding(get: { store.detail }, set: { if $0 == nil { store.dismissDetail() } })) { _ in
            WorkspaceDetailView(store: store, presentation: presentation)
        }
        .pluginLinks($linkTarget)
    }

    private var tabPicker: some View {
        Picker(selection: Binding(get: { store.selectedTab?.key ?? "" }, set: { store.select($0) })) {
            ForEach(store.tabs) { tab in
                Text(tab.title).tag(tab.key)
            }
        } label: {
            Text("Workspace Tab")
        }
        .pickerStyle(.menu)
    }
}

private struct WorkspaceBlockContent: View {
    let source: String
    let baseSource: String
    let title: String
    let store: WorkspaceStore
    let interactions: WorkspaceInteractions
    @Binding var link: LinkTarget?

    var body: some View {
        let content = store.contents[source]
        if let error = content?.error {
            WorkspaceLoadError(message: error) { store.load(source, refresh: true) }
        }
        if let extView = content?.extensionView {
            ExtensionViewRenderer(
                view: extView,
                model: store.extensionController(for: source, baseSource: baseSource),
                heading: title,
                link: $link
            )
        } else if let view = content?.view {
            WorkspaceRendererView(view: view, interactions: interactions)
        } else if content?.error == nil {
            Section {
                ProgressView("Loading…")
            } header: {
                Text(title)
            }
        }
    }
}

private struct WorkspaceDetailView: View {
    let store: WorkspaceStore
    let presentation: WorkspaceStore.Presentation
    @State private var linkTarget: LinkTarget?

    var body: some View {
        NavigationStack {
            WorkspaceActionSurface(store: store, presentation: presentation) { run in
                List {
                    WorkspaceActionFeedback(store: store)
                    if let detail = store.detail {
                        WorkspaceBlockContent(source: detail.source, baseSource: detail.source, title: String(localized: "Details"), store: store,
                                              interactions: WorkspaceInteractions(invoke: run, filter: store.showDetail, isWriting: store.isWriting),
                                              link: $linkTarget)
                        .id(detail.source)
                    }
                }
                .listStyle(.insetGrouped)
                .themedGroupedPage()
            }
            .navigationTitle(Text("Details"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose { store.dismissDetail() } }
            .pluginLinks($linkTarget)
        }
    }
}

private struct WorkspaceLayoutSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State var draft: WorkspaceLayoutUpdate
    let manifest: WorkspaceManifest
    let presentationID: UUID
    let store: WorkspaceStore
    @State private var error: String?
    @State private var conflict = false

    var body: some View {
        NavigationStack {
            Form {
                if let error {
                    Text(error).foregroundStyle(.secondary)
                    if conflict {
                        Button("Reload Layout") {
                            if let latest = store.manifest {
                                draft = WorkspaceLayoutUpdate(latest)
                                self.error = nil
                                conflict = false
                            }
                        }
                    }
                }
                Section("Workspace Tabs") {
                    ForEach($draft.tabs) { $tab in
                        Toggle(isOn: $tab.enabled) { Text(tabTitle(tab.key)) }
                            .disabled(tab.key == manifest.defaultTab)
                    }
                    .onMove { draft.tabs.move(fromOffsets: $0, toOffset: $1) }
                }
                ForEach(manifest.orderedTabs) { tab in
                    routeLayout(tab.key, title: tab.title)
                }
                ForEach(otherRoutes, id: \.self) { route in
                    routeLayout(route, title: String(localized: "Workspace Blocks"))
                }
            }
            .themedGroupedPage()
            .disabled(store.isWriting)
            .navigationTitle(Text("Customize Layout"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(disabled: store.isWriting) { dismiss() }
                ToolbarItem(placement: .topBarTrailing) { EditButton().disabled(store.isWriting) }
                SheetConfirm(name: String(localized: "Save"), disabled: conflict, busy: store.isWriting, action: save)
            }
        }
        .interactiveDismissDisabled(store.isWriting)
    }

    private var otherRoutes: [String] {
        Set(draft.routes.keys).subtracting(manifest.tabs.map(\.key)).sorted()
    }

    private func tabTitle(_ key: String) -> String {
        manifest.tabs.first { $0.key == key }?.title ?? String(localized: "Workspace Tab")
    }

    @ViewBuilder private func routeLayout(_ route: String, title: String) -> some View {
        if draft.routes[route]?.isEmpty == false {
            let items = Binding(get: { draft.routes[route] ?? [] }, set: { draft.routes[route] = $0 })
            Section {
                ForEach(items) { $block in
                    let name = manifest.routes[route]?.first { $0.key == block.key }?.title
                    Toggle(isOn: $block.enabled) { Text(name ?? String(localized: "Workspace Block")) }
                }
                .onMove { draft.routes[route]?.move(fromOffsets: $0, toOffset: $1) }
            } header: {
                Text(title)
            }
        }
    }

    private func save() {
        Task {
            do {
                draft.updateOrder()
                try await store.save(draft, for: presentationID)
                dismiss()
            } catch {
                self.error = error.localizedDescription
                conflict = (error as? APIError)?.status == 409
            }
        }
    }
}

/// Scoped to one presentation surface so its dialog stays alive across a row refresh or a swipe.
private struct WorkspaceActionSurface<Content: View>: View {
    typealias Handler = (WorkspaceAction, String?, [String: JSONValue]) -> Void

    @Environment(AppModel.self) private var model
    let store: WorkspaceStore
    let presentation: WorkspaceStore.Presentation
    @ViewBuilder var content: (@escaping Handler) -> Content
    @State private var pending: WorkspaceActionPrompt?
    @State private var form: WorkspaceActionPrompt?
    @State private var browser: WorkspaceBrowserPage?

    var body: some View {
        content(invoke)
            .accessibleConfirmationDialog(Text(pending?.label ?? String(localized: "Confirm")),
                                          isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
                                          titleVisibility: .visible, presenting: pending) { prompt in
                Button(role: prompt.action.destructive == true ? .destructive : nil) {
                    submit(prompt)
                } label: {
                    Text(prompt.label).lineLimit(1)
                }
            } message: { prompt in
                if let message = prompt.action.confirm { Text(message) }
            }
            .sheet(item: $form) { prompt in
                WorkspaceActionForm(prompt: prompt, store: store)
            }
            .sheet(item: $browser) { page in
                WorkspaceSafariView(url: page.url, done: { browser = nil })
            }
            .environment(\.openURL, OpenURLAction { url in
                openWeb(url.absoluteString) ? .handled : .discarded
            })
    }

    private func invoke(_ action: WorkspaceAction, label: String?, values: [String: JSONValue]) {
        guard store.presentation?.id == presentation.id else { return }
        switch action.destination {
        case .openRoute:
            guard let path = action.route ?? action.path else { break }
            if let route = WorkspaceRoute(path) {
                store.openRoute(route, group: presentation.group)
                return
            }
            if let session = Self.sessionPath(path) {
                openSession(session.1, machine: session.0)
                return
            }
        case .openAgentSession:
            if let id = action.sessionID, !id.isEmpty {
                openSession(id, machine: action.machineID)
                return
            }
        case .openSheet:
            if let source = action.source ?? action.path { store.showDetail(source); return }
        case .openWeb:
            if let url = action.url, openWeb(url) { return }
        case .http, .post:
            guard !store.isWriting else { return }
            guard store.prepare(action, values: values) != nil else { break }
            let prompt = WorkspaceActionPrompt(presentationID: presentation.id, action: action,
                                               label: action.label ?? label ?? String(localized: "Confirm"), values: values)
            if action.inputs?.isEmpty == false { form = prompt } else { pending = prompt }
            return
        case nil:
            return
        }
        store.showError(WorkspaceStore.Failure.action)
    }

    private static func sessionPath(_ path: String) -> (String, String)? {
        guard WorkspaceRoute.isValid(path) else { return nil }
        let parts = path.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 4, parts[1] == "s",
              let machine = parts[2].removingPercentEncoding, !machine.isEmpty,
              let session = parts[3].removingPercentEncoding, !session.isEmpty else { return nil }
        return (machine, session)
    }

    private func openSession(_ id: String, machine: String?) {
        if let machine, !machine.isEmpty {
            land(model.linkedSession(presentation.group, machine: machine, session: id))
            return
        }
        let local = model.sessionsByMachine.lazy.filter { $0.key.group == presentation.group }
            .flatMap { $0.value }.filter { $0.sessionID == id }.map(\.key)
        if local.count == 1, let key = local.first {
            land(key)
        } else if let api = model.link(presentation.group)?.api {
            Task {
                do {
                    let matches = try await api.sessions().filter { $0.sessionID == id }
                    guard store.presentation?.id == presentation.id else { return }
                    if matches.count == 1, let match = matches.first { land(match.key) }
                    else { store.showError(WorkspaceStore.Failure.action) }
                } catch {
                    if store.presentation?.id == presentation.id { store.showError(error) }
                }
            }
        }
    }

    private func land(_ key: SessionKey) {
        guard store.presentation?.id == presentation.id, model.link(presentation.group) != nil else { return }
        store.close()
        model.openLinked(key, item: nil)
    }

    private func openWeb(_ raw: String) -> Bool {
        guard let parts = URLComponents(string: raw),
              let scheme = parts.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil,
              let url = parts.url else { return false }
        browser = WorkspaceBrowserPage(url: url)
        return true
    }

    private func submit(_ prompt: WorkspaceActionPrompt) {
        guard store.presentation?.id == prompt.presentationID else { return }
        guard let confirmed = store.prepare(prompt.action, values: prompt.values) else { return }
        Task {
            do {
                store.clearError()
                try await store.performConfirmed(confirmed)
            } catch {
                if store.presentation?.id == confirmed.presentationID { store.showError(error) }
            }
        }
    }
}

private struct WorkspaceActionPrompt: Identifiable {
    let id = UUID()
    let presentationID: UUID
    let action: WorkspaceAction
    let label: String
    let values: [String: JSONValue]
}

private struct WorkspaceActionForm: View {
    @Environment(\.dismiss) private var dismiss
    let prompt: WorkspaceActionPrompt
    let store: WorkspaceStore
    @State private var values: [String: String] = [:]
    @State private var options: [String: [WorkspaceOption]] = [:]
    @State private var optionsError: String?
    @State private var isLoadingOptions = false
    @State private var error: String?
    @State private var idempotencyKey = UUID().uuidString
    @State private var lockedAttempt = false

    var body: some View {
        NavigationStack {
            Form {
                if let message = prompt.action.confirm { Text(message) }
                if let error { Text(error).foregroundStyle(.secondary) }
                if let optionsError { WorkspaceLoadError(message: optionsError) { Task { await loadOptions() } } }
                if isLoadingOptions { ProgressView("Loading…") }
                ForEach(prompt.action.inputs ?? []) { input in
                    let value = Binding(get: { values[input.key] ?? "" }, set: { values[input.key] = $0 })
                    if input.type == "picker" {
                        if let choices = options[input.key] {
                            Picker(selection: value) {
                                ForEach(choices) { Text($0.label).tag($0.value) }
                            } label: {
                                Text(input.label)
                            }
                            .pickerStyle(.menu)
                        }
                    } else if input.type == "text" {
                        TextField(text: value) { Text(input.label) }
                    }
                }
            }
            .themedGroupedPage()
            .disabled(store.isWriting || lockedAttempt)
            .navigationTitle(Text(prompt.label))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(disabled: store.isWriting) { dismiss() }
                ToolbarItem(placement: .confirmationAction) {
                    if store.isWriting {
                        ProgressView().accessibilityLabel(Text("Applying Change…"))
                    } else {
                        Button(role: prompt.action.destructive == true ? .destructive : nil, action: submit) {
                            Text(prompt.label).lineLimit(1)
                        }
                        .disabled(isLoadingOptions || optionsError != nil)
                    }
                }
            }
        }
        .task { await loadOptions() }
        .interactiveDismissDisabled(store.isWriting)
    }

    private func loadOptions() async {
        guard !isLoadingOptions else { return }
        isLoadingOptions = true
        optionsError = nil
        defer { isLoadingOptions = false }
        do {
            for input in prompt.action.inputs ?? [] {
                switch input.type {
                case "picker":
                    let choices = try await store.options(for: input, presentationID: prompt.presentationID)
                    guard let first = choices.first else { throw WorkspaceStore.Failure.action }
                    options[input.key] = choices
                    values[input.key] = choices.first { $0.value == values[input.key] }?.value ?? first.value
                case "text":
                    break
                default:
                    throw WorkspaceStore.Failure.action
                }
            }
        } catch {
            if !Task.isCancelled { optionsError = error.localizedDescription }
        }
    }

    private func submit() {
        guard store.presentation?.id == prompt.presentationID else { return }
        var inputs = prompt.values.merging(values.mapValues(JSONValue.string)) { _, input in input }
        if inputs["idempotency_key"] == nil {
            inputs["idempotency_key"] = .string(idempotencyKey)
        }
        guard let confirmed = store.prepare(prompt.action, values: inputs) else {
            error = WorkspaceStore.Failure.action.localizedDescription
            return
        }
        lockedAttempt = true
        Task {
            do {
                try await store.performConfirmed(confirmed)
                dismiss()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

private struct WorkspaceActionFeedback: View {
    let store: WorkspaceStore

    var body: some View {
        if store.isWriting { ProgressView("Applying Change…") }
        if let error = store.actionError {
            Text(error).font(Theme.Font.secondary).foregroundStyle(.secondary)
        }
    }
}

private struct WorkspaceLoadError: View {
    let message: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text(message).font(Theme.Font.secondary).foregroundStyle(.secondary)
            Button("Try Again", action: retry).themedButton()
        }
    }
}

private struct WorkspaceBrowserPage: Identifiable {
    let url: URL
    var id: URL { url }
}

private struct WorkspaceSafariView: UIViewControllerRepresentable {
    let url: URL
    let done: () -> Void

    final class Coordinator: NSObject, SFSafariViewControllerDelegate {
        let done: () -> Void
        init(done: @escaping () -> Void) { self.done = done }
        func safariViewControllerDidFinish(_ controller: SFSafariViewController) { done() }
    }

    func makeCoordinator() -> Coordinator { Coordinator(done: done) }

    func makeUIViewController(context: Context) -> SFSafariViewController {
        let controller = SFSafariViewController(url: url)
        controller.delegate = context.coordinator
        return controller
    }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}
#endif
