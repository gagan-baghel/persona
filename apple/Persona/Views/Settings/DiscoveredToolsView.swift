import Observation
import PersonaWire
import SwiftUI

/// Pushes Settings › Models › Discovered local tools (aligned with Web's `DiscoveredToolsCard.tsx`).
struct DiscoveredToolsRoute: Hashable {}

/// State and network logic for Settings › Models › Discovered local tools.
@Observable final class DiscoveredToolsModel {
    struct Deps {
        var api: () -> APIClient?
        var updated: () async -> Void = {}

        static var live: Deps {
            let app = AppModel.shared
            let scope = AssistantSettingsRequestScope(app)
            return .init(
                api: { scope.api(app) },
                updated: {
                    app.launchersChanged()
                    app.launcherDefaultsChanged()
                    await app.refreshAssistant()
                }
            )
        }
    }

    private(set) var machines: [DiscoveredMachineView] = []
    private(set) var loaded = false
    private(set) var loading = false
    private(set) var unsupported = false
    private(set) var error: String?
    private(set) var busyKey: String?
    private(set) var notice: String?
    @ObservationIgnored private let deps: Deps?

    init(deps: Deps? = nil) { self.deps = deps }

    private var resolvedDeps: Deps { deps ?? .live }

    static func isCoreAutoEnabled(_ tool: DiscoveredToolView) -> Bool {
        let launcher = tool.launcher.trimmingCharacters(in: .whitespacesAndNewlines)
        let agent = tool.agent?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let source = tool.source.trimmingCharacters(in: .whitespacesAndNewlines)
        return launcher == "cursor"
            && (agent.isEmpty || agent == "cursor")
            && (source.isEmpty || source == "builtin" || source == "zshrc" || source == "path")
    }

    var machinesWithTools: [DiscoveredMachineView] {
        machines.compactMap { machine in
            let filtered = machine.tools.filter { !Self.isCoreAutoEnabled($0) }
            guard !filtered.isEmpty else { return nil }
            var copy = machine
            copy.tools = filtered
            return copy
        }
    }

    func load() async {
        guard !loading else { return }
        guard let api = resolvedDeps.api() else { return }
        loading = true
        defer { loading = false }
        do {
            if let res = try await api.executionDiscovered() {
                machines = res.machines ?? []
                unsupported = false
                error = nil
            } else {
                machines = []
                unsupported = true
                error = nil
            }
            loaded = true
        } catch {
            self.error = error.shown
            loaded = true
        }
    }

    func toggle(_ tool: DiscoveredToolView, enabled: Bool) async -> Bool {
        guard tool.hidden != true, busyKey == nil else { return false }
        guard let api = resolvedDeps.api() else { return false }
        busyKey = tool.rowKey
        notice = nil
        defer { busyKey = nil }
        do {
            let updated = try await api.saveExecutionDiscovered(
                DiscoveredOptInUpdate(
                    machine: tool.machine,
                    source: tool.source,
                    launcher: tool.launcher,
                    enabled: enabled
                )
            )
            machines = updated.machines ?? []
            unsupported = false
            error = nil
            notice = enabled
                ? String(localized: "Enabled \(tool.title) in Persona")
                : String(localized: "Disabled \(tool.title) in Persona")
            await resolvedDeps.updated()
            return true
        } catch {
            notice = error.shown
            return false
        }
    }

    static func sourceKindLabel(_ kind: String) -> String {
        switch kind {
        case "runtime_socket": String(localized: "Runtime socket")
        case "desktop_app": String(localized: "Desktop app")
        default: String(localized: "Shell / PATH")
        }
    }
}

/// Settings › Models › Discovered local tools (aligned with Web's `DiscoveredToolsCard.tsx`).
struct DiscoveredToolsView: View {
    @State private var page = DiscoveredToolsModel()

    var body: some View {
        SettingsForm {
            if let notice = page.notice {
                Section {
                    Text(notice)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                }
            }
            if page.unsupported {
                Section {
                    Text("This hub does not expose discovered local tools yet.")
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                }
            } else if let error = page.error, !page.loaded || page.machinesWithTools.isEmpty {
                Section {
                    LoadProblem(text: error)
                    Button("Reload [Lark Chat Pins View 7bdd5c]") { Task { await page.load() } }
                        .lineLimit(1)
                }
            } else if page.loading && !page.loaded {
                Section {
                    ProgressView().frame(maxWidth: .infinity).padding(.vertical, Theme.Space.xl)
                }
                .listRowBackground(Color.clear)
            } else if page.machinesWithTools.isEmpty {
                EmptyStateView(
                    symbol: Theme.Icon.machines,
                    title: String(localized: "Discovered local tools"),
                    message: String(localized: "No external local tools have been discovered on your computers.")
                )
                .listRowBackground(Color.clear)
            } else {
                ForEach(page.machinesWithTools) { machine in
                    Section {
                        ForEach(machine.tools) { tool in
                            DiscoveredToolRow(
                                tool: tool,
                                busy: page.busyKey == tool.rowKey,
                                onToggle: { next in
                                    Task {
                                        let ok = await page.toggle(tool, enabled: next)
                                        if ok { Haptics.success() }
                                    }
                                }
                            )
                        }
                    } header: {
                        HStack(spacing: Theme.Space.sm) {
                            Text(machine.title).lineLimit(1)
                            if let name = machine.name, !name.isEmpty, name != machine.machine {
                                Text(machine.machine).font(Theme.Font.code).foregroundStyle(.tertiary).lineLimit(1)
                            }
                            Spacer(minLength: 0)
                            Chip(
                                text: machine.online ? String(localized: "Online") : String(localized: "Offline"),
                                look: .tint(machine.online ? Theme.positive : Theme.caution),
                                compact: true
                            )
                        }
                    } footer: {
                        if machine.id == page.machinesWithTools.last?.id {
                            Text("External tools found on your computers stay off by default so they don't clutter Persona's model list or health checks. Turn on only the ones you want to use in Persona.")
                        }
                    }
                }
            }
        }
        .themedPage()
        .detailTitle(String(localized: "Discovered local tools"))
        .navigationBarTitleDisplayMode(.inline)
        .accessibilityIdentifier("settings.discoveredTools")
        .task { await page.load() }
        .refreshable { await page.load() }
    }
}

private struct DiscoveredToolRow: View {
    let tool: DiscoveredToolView
    let busy: Bool
    let onToggle: (Bool) -> Void

    var body: some View {
        Toggle(isOn: Binding(get: { tool.enabled }, set: { onToggle($0) })) {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.xs) {
                    Text(tool.title)
                        .font(Theme.Font.heading)
                        .lineLimit(1)
                    if let display = tool.displayName, !display.isEmpty, display != tool.launcher {
                        Text(tool.launcher)
                            .font(Theme.Font.code)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                HStack(spacing: Theme.Space.xs) {
                    Chip(text: DiscoveredToolsModel.sourceKindLabel(tool.sourceKind), look: .neutral, compact: true)
                    if !tool.source.isEmpty {
                        Text(tool.source)
                            .font(Theme.Font.code)
                            .foregroundStyle(.tertiary)
                            .lineLimit(1)
                    }
                    if tool.autoGrandfathered == true {
                        Chip(text: String(localized: "Auto-enabled for existing bindings"), look: .tint(Theme.caution), compact: true)
                    }
                    if tool.hidden == true {
                        Chip(text: String(localized: "Hidden in Providers"), look: .tint(Theme.caution), compact: true)
                    }
                }
                if let refs = tool.references, !refs.isEmpty {
                    Text("Referenced by: \(refs.joined(separator: ", "))")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                if tool.autoGrandfathered == true {
                    Text("Kept active automatically because an existing schedule, purpose, or profile references it. Turning it off removes it from Persona's model list.")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.tertiary)
                }
            }
        }
        .disabled(busy || tool.hidden == true)
        .accessibilityIdentifier("discovered-tool-\(tool.machine)-\(tool.launcher)")
    }
}
