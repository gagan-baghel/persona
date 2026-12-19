import PersonaModuleAPI
import SwiftUI
import PersonaWire

// Agents › ⋯ › Archived Agents (#19202): the hub's archived Agents (docs/protocol/protocol.md "Agent session archives"),
// newest first, each restored on its own. Archiving moves nothing and deletes nothing: restoring lists it again, and a
// message to it resumes it. Closed spaces' Agents land here once their Undo has gone.

/// The Archived Agents page.
nonisolated struct ArchivedAgentsRoute: Hashable {}

extension Session {
    var archiveSourceLabel: String { archiveSource?.localizedLabel ?? String(localized: "Not recorded [Archive Source]") }
}

extension AgentArchiveSource {
    private var location: String {
        let client = client?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let platform = switch client.lowercased() {
        case "web": String(localized: "Web")
        case "ios", "ios-app": "iOS"
        case "macos", "macos-app": String(localized: "Mac")
        case "watchos", "watchos-app": "Apple Watch"
        case "visionos", "visionos-app": "visionOS"
        case "android", "android-app": String(localized: "Android")
        case "harmony", "harmony-app": "HarmonyOS"
        default: client
        }
        return [platform, device?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var localizedLabel: String {
        switch kind {
        case .user:
            let label = switch action {
            case .archiveClose: String(localized: "Closed and archived manually")
            case .forceArchive: String(localized: "Force-archived manually")
            default: String(localized: "Archived manually")
            }
            return withLocation(label)
        case .spaceClose:
            return withLocation(String(localized: "Archived when the space closed"))
        case .assistant:
            return String(localized: "Archived by the assistant")
        case .idleAPI:
            if let name = extensionName, !name.isEmpty {
                return String(localized: "Archived by extension “\(name)”")
            }
            return withLocation(String(localized: "Archived while idle"))
        case .autoClosed:
            return String(localized: "Automatically archived after closing")
        case .taskRetired:
            return String(localized: "Automatically archived after the task finished")
        case .autoActive:
            return String(localized: "Automatically restored on new activity")
        case .unknown:
            return String(localized: "Not recorded [Archive Source]")
        }
    }

    private func withLocation(_ label: String) -> String {
        let suffix = location
        return suffix.isEmpty ? label : label + " · " + suffix
    }
}

extension ArchivedAgentsModel.Deps {
    /// The app's hubs.
    @MainActor static var shared: Self {
        Self(hubs: { AppModel.shared.groupIDs.compactMap { g in AppModel.shared.api(g).map { (group: g, api: $0) } } },
             refresh: { await AppModel.shared.refresh() }, toast: { AppModel.shared.toast = $0 })
    }
}

@MainActor @Observable
final class ArchivedAgentsModel {
    struct Deps {
        /// Each group of hubs and its client.
        var hubs: () -> [(group: String, api: APIClient)]
        var refresh: () async -> Void
        var toast: (Toast) -> Void
    }

    private let deps: Deps
    private(set) var state: Loadable<[Session]> = .loading
    private(set) var restoring: Set<SessionKey> = []

    init(deps: Deps) { self.deps = deps }

    /// Every hub's archived Agents, newest first; a hub that fails fails the list (a partial one would look complete).
    func load() async {
        do {
            var all: [Session] = []
            for hub in deps.hubs() {
                all += try await hub.api.archivedAgents().map { var s = $0; s.group = hub.group; return s }
            }
            state = .loaded(all.sorted { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) })
        } catch {
            state = .failed(error.shown ?? error.localizedDescription)
        }
    }

    func restore(_ s: Session) async {
        guard let api = deps.hubs().first(where: { $0.group == s.group })?.api, !restoring.contains(s.key) else { return }
        restoring.insert(s.key)
        defer { restoring.remove(s.key) }
        do {
            try await api.unarchiveAgent(s.key)
            if case .loaded(let list) = state { state = .loaded(list.filter { $0.key != s.key }) }
            Haptics.success()
            deps.toast(Toast(String(localized: "archivedAgents.restored", defaultValue: "Restored"), style: .success))
            await deps.refresh()
        } catch {
            Haptics.error()
            deps.toast(Toast(error.shown ?? error.localizedDescription, style: .error))
        }
    }
}

struct ArchivedAgentsView: View {
    @Environment(AppModel.self) private var model
    @State private var page: ArchivedAgentsModel
    let open: (SessionKey) -> Void

    init(deps: ArchivedAgentsModel.Deps, open: @escaping (SessionKey) -> Void) {
        self.open = open
        _page = State(initialValue: ArchivedAgentsModel(deps: deps))
    }

    var body: some View {
        LoadableContent(state: page.state, retry: { Task { await page.load() } }) { list in
            List {
                ForEach(list) { s in row(s).themedRow() }
            }
            .listStyle(.plain)
            .overlay {
                if list.isEmpty {
                    EmptyStateView(symbol: Theme.Icon.archive, title: String(localized: "archivedAgents.empty", defaultValue: "No archived Agents"),
                                   message: String(localized: "archivedAgents.emptyHint",
                                                   defaultValue: "Agents you archive, or close with their space, show up here."))
                }
            }
            .refreshable { await page.load() }
        }
        .themedPage()
        .navigationTitle(String(localized: "archivedAgents.title", defaultValue: "Archived Agents"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await page.load() }
    }

    private func row(_ s: Session) -> some View {
        let layout = SecondaryLayout<AgentHistoryPlacement>(model.link(s.group))
        return HStack(spacing: Theme.Space.m) {
            Button {
                model.holdArchivedAgent(s)
                open(s.key)
            } label: {
                HStack(spacing: Theme.Space.s) {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text(s.displayTitle).font(Theme.Font.body).foregroundStyle(Color.primary)
                        Text([model.machine(s.machineRef)?.title, s.folderName.isEmpty ? nil : s.folderName, s.updatedAt.map { WhenText.text(of: $0) }]
                            .compactMap { $0 }.joined(separator: " · "))
                            .font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                        Text(s.archiveSourceLabel).font(Theme.Font.label).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    ThemedIcon(Theme.Icon.disclosure).font(Theme.Font.label).foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
                .scaledFrame(minHeight: Theme.Size.tapTarget)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("archived-agent")
            if page.restoring.contains(s.key) {
                ProgressView()
            } else if layout.shows(.restore) {
                Button { Task { await page.restore(s) } } label: {
                    Text("Restore").lineLimit(1)
                }
                .themedButton()
                .accessibilityIdentifier("archivedAgents.restore")
            } else if layout.choice(.restore) == .more {
                LayoutMore { restoreMenuItem(s) }
            }
        }
        .padding(.vertical, Theme.Space.xs)
        .contextMenu {
            if layout.choice(.restore) == nil { restoreMenuItem(s) }
        }
    }

    private func restoreMenuItem(_ s: Session) -> some View {
        Button { Task { await page.restore(s) } } label: { Label("Restore", systemImage: Theme.Icon.unarchive) }
    }
}
