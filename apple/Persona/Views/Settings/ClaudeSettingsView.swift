import SwiftUI
import PersonaWire

/// Claude Code's /config options (a whitelist of ~/.claude/settings.json keys) on each machine.
/// Which agent's settings a page edits: Claude Code's settings.json, Codex's config.toml, or Antigravity's settings.json
/// (the node keeps a whitelist of each, claudeconfig.go / codexconfig.go / agyompconfig.go).
enum AgentSettingsKind {
    case claude, codex, agy

    var title: String {
        switch self {
        case .claude: String(localized: "Claude Code Settings")
        case .codex: String(localized: "Codex Settings")
        case .agy: String(localized: "Antigravity Settings")
        }
    }

    var footer: String {
        switch self {
        case .claude: String(localized: "This edits ~/.claude/settings.json on that machine and changes only the settings below. New Claude sessions pick them up; running sessions usually need a restart.")
        case .codex: String(localized: "This edits ~/.codex/config.toml on that machine and changes only the settings below; everything else in the file (model providers, project trust, and so on) stays as is. New Codex sessions pick them up.")
        case .agy: String(localized: "This edits ~/.gemini/antigravity-cli/settings.json on that machine and changes only the settings below. New Antigravity (agy) sessions pick them up.")
        }
    }

    func read(from api: APIClient, machine: String) async throws -> [APIClient.ClaudeSetting] {
        switch self {
        case .claude: try await api.claudeSettings(machine: machine)
        case .codex: try await api.codexSettings(machine: machine)
        case .agy: try await api.agySettings(machine: machine)
        }
    }

    func write(to api: APIClient, machine: String, key: String, value: JSONValue) async throws -> [APIClient.ClaudeSetting] {
        switch self {
        case .claude: try await api.setClaudeSetting(machine: machine, key: key, value: value)
        case .codex: try await api.setCodexSetting(machine: machine, key: key, value: value)
        case .agy: try await api.setAgySetting(machine: machine, key: key, value: value)
        }
    }
}

struct ClaudeSettingsView: View {
    @Environment(AppModel.self) private var model
    var agent: AgentSettingsKind = .claude
    var initialMachine: MachineRef? = nil
    private let requestScope = AssistantSettingsRequestScope(AppModel.shared)
    /// Selection is local to this page; a saved computer from another assistant must never start a request.
    @State private var machineID = ""
    private var ref: MachineRef { MachineRef(path: machineID) }
    private var onlineMachines: [Machine] { requestScope.machines(model).filter(\.online) }
    @StoredValue("claudeSettings.applyAll") private var applyAll = true
    @State private var settings: [APIClient.ClaudeSetting] = []
    @State private var settingsRef: MachineRef?
    @State private var loading = false
    @State private var error: String?
    @State private var strings: [String: String] = [:]
    /// Live Replies of the machine shown (Claude Code only; nil before it loads, and gone on a hub without it).
    @State private var liveReplies: LiveRepliesModel?

    var body: some View {
        SettingsForm {
            Section {
                Picker(String(localized: "picker.machine", defaultValue: "Machine"), selection: $machineID) {
                    ForEach(onlineMachines, id: \.ref) { m in Text(m.title).tag(m.ref.path) }
                }
                Toggle("Apply to All Online Machines", isOn: $applyAll)
            } footer: {
                Text(agent.footer)
            }
            if onlineMachines.isEmpty {
                Section {
                    Text("This assistant has no online computers. Connect one to change its Agent settings.")
                        .font(Theme.Font.label).foregroundStyle(.secondary)
                }
            }
            if let error {
                Section { Text(error).foregroundStyle(Theme.danger).font(Theme.Font.caption) }
            }
            Section {
                ForEach(settings) { s in row(s) }
            }
            if agent == .claude, let live = liveReplies, live.ref == ref, !live.unsupported {
                LiveRepliesSection(model: live, others: applyAll ? onlineMachines.filter { $0.ref != ref }.map(\.ref) : [])
            }
            // `.id(ref)` drops the previous computer's rows, input and busy at once; without it Block / Unblock
            // would build a list from the old state and send it to the computer just picked (#9276).
            if agent == .claude, !machineID.isEmpty { ClaudeDirsSection(ref: ref).id(ref) }
            if agent == .agy, !machineID.isEmpty, requestScope.api(model) != nil {
                AgyProfilesSection(machine: ref, inSettings: true).id(ref)
            }
        }
        .themedPage()
        .detailTitle(agent.title)
        .onChange(of: onlineMachines, initial: true) { _, available in
            guard !available.contains(where: { $0.ref == ref }) else { return }
            if machineID.isEmpty, let initialMachine, available.contains(where: { $0.ref == initialMachine }) {
                machineID = initialMachine.path
                return
            }
            machineID = available.first(where: { $0.id == model.hubMachineID })?.ref.path ?? available.first?.ref.path ?? ""
        }
        .overlay { if loading && settings.isEmpty { ProgressView() } }
        .task(id: machineID) { await load() }
        .task(id: agent == .claude ? machineID : "") { await loadLiveReplies() }
        .refreshable {
            await load()
            await liveReplies?.load()
        }
    }

    /// The machine's Live Replies switch, read again whenever another machine is picked.
    private func loadLiveReplies() async {
        guard agent == .claude, !machineID.isEmpty, onlineMachines.contains(where: { $0.ref == ref }) else { return }
        let api = requestScope.api(model)
        let group = requestScope.group
        let live = LiveRepliesModel(ref: ref, deps: .init(
            api: { $0.group == group ? api : nil },
            name: { model.machine($0)?.title ?? $0.id }, toast: { model.toast = $0 }))
        liveReplies = live
        await live.load()
    }

    @ViewBuilder private func row(_ s: APIClient.ClaudeSetting) -> some View {
        let value = s.value ?? s.default
        let includesDefault = s.key == "model" || s.default == nil || s.default == .null || s.default?.string == ""
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            switch s.type {
            case "bool":
                Toggle(isOn: Binding(get: { value?.bool ?? false }, set: { v in Task { await set(s.key, .bool(v)) } })) {
                    title(s)
                }
            case "enum":
                let current = value?.string ?? ""
                let options = AgentSettingOptions.enumOptions(for: s, currentValue: value?.string)
                Picker(selection: Binding(
                    get: { current },
                    set: { v in Task { await set(s.key, v.isEmpty ? .null : .string(v)) } }
                )) {
                    if includesDefault { Text("Default [Prompt Composer 844b8c]").tag("") }
                    ForEach(options, id: \.value) { option in
                        Text(option.label).tag(option.value)
                    }
                } label: { title(s) }
                .lineLimit(1)
            default:
                title(s)
                let draft = strings[s.key] ?? value?.string ?? ""
                let cleaned = ModelID.cleaned(draft)
                let isRoleField = s.key == "orchestrator.planner" || s.key == "orchestrator.executor"
                let isModelField = s.key == "model" || isRoleField
                let canSubmit = !isModelField || cleaned.isEmpty
                    || (ModelID.isValid(cleaned) && (!isRoleField || !OrchestratorModelLogic.isOrchestratorModelID(cleaned)))
                TextField(s.default?.string.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "Not set"),
                          text: Binding(get: { strings[s.key] ?? value?.string ?? "" }, set: { strings[s.key] = $0 }))
                    .onSubmit {
                        guard canSubmit else { return }
                        Task { await set(s.key, cleaned.isEmpty ? .null : .string(cleaned)) }
                    }
                    .submitLabel(.done)
                if isModelField {
                    ModelIDValidationHint(text: draft, accessibilityPrefix: "claude-setting-model-\(s.key)") { slug in
                        strings[s.key] = slug
                        Task { await set(s.key, .string(slug)) }
                    }
                    if isRoleField && OrchestratorModelLogic.isOrchestratorModelID(cleaned) {
                        Label("Planner and Executor cannot use an Orchestrator model.", systemImage: Theme.Icon.error)
                            .font(Theme.Font.label)
                            .foregroundStyle(Theme.danger)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            if let ignored = s.ignoredValue, !ignored.isEmpty {
                HStack(spacing: Theme.Space.m) {
                    if let suggestion = ignoredSuggestion(s) {
                        Button {
                            Task { await set(s.key, .string(suggestion)) }
                        } label: {
                            Text("Use “\(suggestion)”").lineLimit(1)
                        }
                        .buttonStyle(.borderless)
                        .font(Theme.Font.label)
                        .accessibilityIdentifier("claude-setting-ignored-fix-\(s.key)")
                    }
                    Button {
                        Task { await set(s.key, .null) }
                    } label: {
                        Text("Reset to Default").lineLimit(1)
                    }
                    .buttonStyle(.borderless)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("claude-setting-ignored-reset-\(s.key)")
                }
            }
        }
        .padding(.vertical, Theme.Space.xxs)
        .disabled(settingsRef != ref || loading)
    }

    private func ignoredSuggestion(_ s: APIClient.ClaudeSetting) -> String? {
        guard s.key == "model", let ignored = s.ignoredValue, !ignored.isEmpty else { return nil }
        return ModelID.suggestedSlug(for: ignored, candidates: (s.options ?? []).map { ($0, $0) })
    }

    private func ignoredDetail(_ s: APIClient.ClaudeSetting, ignored: String) -> String {
        guard s.key == "model" else { return s.detail }
        if let suggestion = ignoredSuggestion(s) {
            return String(localized: "Saved model \"\(ignored)\" in config.toml is invalid and cannot be sent by Codex. Use \"\(suggestion)\" instead, or reset to default.")
        }
        return String(localized: "Saved model \"\(ignored)\" in config.toml is invalid and cannot be sent by Codex. Choose a valid model or reset to default.")
    }

    private func title(_ s: APIClient.ClaudeSetting) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(spacing: Theme.Space.sm) {
                Text(s.title)
                if s.value == nil { Text("Default [Prompt Composer 844b8c]").font(Theme.Font.label).foregroundStyle(.tertiary) }
            }
            if let ignored = s.ignoredValue, !ignored.isEmpty {
                Label(ignoredDetail(s, ignored: ignored), systemImage: Theme.Icon.error)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.danger)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text(s.detail).font(Theme.Font.label).foregroundStyle(.secondary)
            }
        }
    }

    private func load() async {
        let available = onlineMachines
        if !available.contains(where: { $0.ref == self.ref }) {
            machineID = available.first(where: { $0.id == model.hubMachineID })?.ref.path ?? available.first?.ref.path ?? ""
            settings = []
            strings = [:]
            liveReplies = nil
        }
        let ref = ref
        guard !machineID.isEmpty, let api = requestScope.api(model) else { return }
        loading = true
        defer { loading = false }
        do {
            let result = try await agent.read(from: api, machine: ref.id)
            guard ref == self.ref, !Task.isCancelled else { return }
            settings = result
            settingsRef = ref
            strings = [:]
            error = nil
        } catch {
            guard ref == self.ref, !Task.isCancelled else { return }
            self.error = error.shown
        }
    }

    private func set(_ key: String, _ value: JSONValue) async {
        let selected = ref
        guard settingsRef == selected, onlineMachines.contains(where: { $0.ref == selected }), let api = requestScope.api(model) else { return }
        let targets = applyAll ? onlineMachines.map(\.ref) : [selected]
        var failed: [String] = []
        for target in targets {
            do {
                let list = try await agent.write(to: api, machine: target.id, key: key, value: value)
                if target == selected, selected == ref { settings = list }
            } catch {
                if !error.isCancellation { failed.append(String(localized: "\(model.machine(target)?.title ?? target.id): \(error.localizedDescription)")) }
            }
        }
        if failed.isEmpty {
            Haptics.success()
            model.toast = Toast(targets.count > 1 ? String(localized: "Applied to \(targets.count) machines") : String(localized: "Saved"), style: .success)
        } else {
            Haptics.error()
            error = failed.joined(separator: "\n")
        }
    }
}

