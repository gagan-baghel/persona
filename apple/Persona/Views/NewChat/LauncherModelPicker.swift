import SwiftUI
import PersonaWire

/// New Agent's model: the launcher's list (`LauncherModels`) and what is picked from it. Picking nothing ("") is the
/// default — what the launcher runs, or Model Settings › New Agent's model when that applies — and sends no model.
/// A concrete model marked `default` by the launcher stays selectable so the user can pin it explicitly without
/// drifting when the launcher's default changes (#18912). An ID the list doesn't have can be typed (#1644, Claude Code
/// and Codex take any `--model`): it stays picked and goes as it is.
nonisolated struct LauncherModelChoice: Equatable {
    /// The synthetic catalog entry that stands for following the launcher's own default (e.g. Claude Code's `default`).
    static let defaultModelID = "default"

    var list: LauncherModels
    /// The picked model's id; "": the default.
    var picked = ""
    /// Model Settings › New Agent's model when it is what runs with no pick (the launcher is the one it names); "": none.
    var configured = ""
    /// How Default's line names [configured]: Model Settings (New Agent), Inherited (Model Settings itself, where empty inherits).
    var configuredLabel = String(localized: "Model Settings [Launcher Model Picker 8cbcf7]")
    /// An Agent preset explicitly chose the synthetic `default` alias: send it instead of collapsing to nil.
    var presetDefault = false
    /// The launcher New Agent will actually start. A shared settings picker leaves this nil.
    var startLauncher: Launcher? = nil
    var startsInOmpModelHost = false

    private var supportsTyping: Bool {
        if let launcher = startLauncher, launcher.startsOmp || launcher.runtimeAgent == "omp" { return launcher.startsOmp }
        return LauncherModels.takesTypedModel(agent: list.agent)
    }
    /// Only the native launcher in herdr or Orca can apply an omp start model, even when a different host's catalog has rows.
    var startAllowsModel: Bool {
        guard startLauncher?.startsOmp == true else { return true } // other runtimes keep their advertised lists
        return startsInOmpModelHost && list.supportsStartModel == true && list.locked == nil
    }
    private var offersModels: Bool { startAllowsModel && (!list.models.isEmpty || supportsTyping) }
    /// A pick can reach the agent even when the list is empty if the launcher accepts a typed ID.
    var canPick: Bool { list.locked == nil && offersModels }
    /// An ID the list doesn't have can be typed in: "Other Model…" (#1644).
    var takesTyped: Bool { canPick && supportsTyping }
    var typedStartNote: String {
        startLauncher?.startsOmp == true ? String(localized: "Not in the list; this start uses the ID as typed")
            : String(localized: "Used for this start only. Once it runs, it's listed under Typed Before.")
    }
    /// New Agent shows the locked row: the launcher passes its own --model where a model could otherwise be picked
    /// or typed, even when the list is empty.
    var showsLocked: Bool {
        guard list.locked != nil else { return false }
        return startLauncher?.startsOmp == true ? startsInOmpModelHost : offersModels
    }
    /// The model the agent runs when it is given none: prefers a concrete default model when the synthetic `default`
    /// placeholder has no resolved model, otherwise the first entry marked `default`.
    var defaultModel: AgentModel? {
        list.models.first { $0.isDefault && ($0.id != Self.defaultModelID || $0.resolved != nil) }
            ?? list.models.first(where: \.isDefault)
    }
    /// Concrete models that can be pinned: the agent's own models (including its current default when it has a concrete
    /// ID rather than the synthetic `default` placeholder), then the IDs typed before.
    var choices: [AgentModel] { list.models.filter { $0.id != Self.defaultModelID } }
    /// Whether the catalog lists any concrete non-custom model (beyond the synthetic `default` placeholder).
    var hasCatalogModels: Bool { choices.contains { !$0.custom } }
    /// Whether a listed concrete model is the launcher's current default (shown with a badge in the picker).
    func isCurrentDefault(_ model: AgentModel) -> Bool {
        model.isDefault && model.id != Self.defaultModelID && !model.custom
    }
    /// The IDs typed before that ran here, most recent first (`custom`, remembered by the hub).
    var remembered: [AgentModel] { list.models.filter(\.custom) }
    /// The listed row for a saved ID: exact row IDs win, then the hub's folded aliases (both case-sensitive, as on the
    /// web). A saved alias keeps its original value until the user deliberately picks the canonical row.
    func listed(_ id: String) -> AgentModel? {
        list.models.first { $0.id == id } ?? list.models.first { ($0.aliases ?? []).contains(id) }
    }
    var selected: AgentModel? { picked.isEmpty ? nil : listed(picked) }

    /// The `model` a start sends: nil for follow-default (`picked == ""`); any explicitly picked concrete model (including
    /// the launcher's current default) sends its concrete ID; a typed ID the list lacks goes as it is when the agent takes
    /// one. Claude Code's synthetic `default` placeholder collapses to nil unless overriding Model Settings or chosen by a
    /// preset (`presetDefault`).
    var sent: String? {
        guard canPick, !picked.isEmpty else { return nil }
        if let m = selected {
            if m.id == Self.defaultModelID {
                return presetDefault || (!configured.isEmpty && configured != picked) ? picked : nil
            }
            return picked
        }
        return takesTyped && ModelID.isValid(picked) ? picked : nil
    }

    /// The typed ID that is picked (not in the list) and will be sent; nil: none.
    var typed: String? { selected == nil && sent != nil ? picked : nil }

    /// The row's title: the picked model's name, the typed ID, else Default.
    var title: String {
        selected.map(\.displayName) ?? typed.map { SessionModes.gptModelName($0) ?? $0 } ?? String(localized: "Default [Prompt Composer 844b8c]")
    }
    /// The row's second line: the picked model's (`AgentModel.detail`), that a typed ID is one, or what the default runs.
    var detail: String? {
        if let m = selected { return m.custom ? String(localized: "Typed model ID") : m.detail }
        if let id = typed { return id != title ? String(localized: "Typed model ID: \(id)") : String(localized: "Typed model ID") }
        return defaultDetail
    }
    /// What runs with no pick: Model Settings' model, or the one the agent defaults to.
    var defaultDetail: String? {
        if !configured.isEmpty { return String(localized: "\(configuredLabel): \(SessionModes.gptModelName(configured) ?? configured)") }
        return defaultModel.flatMap { model in
            if let resolved = model.resolved { return SessionModes.gptModelName(resolved) ?? resolved }
            return model.id == Self.defaultModelID ? nil : model.displayName
        }
    }

    /// Server-declared effort rule on this catalog ("any", "listed", "none"), or nil when omitted.
    var effortRule: String? { list.effortRule }

    /// Whether the active non-custom model row carries server-supplied `effort_options`.
    var hasServerEffortOptions: Bool {
        if unlisted != nil { return false }
        let running = selected ?? (configured.isEmpty ? defaultModel : listed(configured))
        guard let running, !running.custom else { return false }
        return running.effortOptions != nil
    }

    /// The thinking efforts the model that will run takes; nil: not known (every level stays offered): a typed ID's.
    var efforts: [String]? {
        if unlisted != nil { return nil }
        let running = selected ?? (configured.isEmpty ? defaultModel : listed(configured))
        guard let running, !running.custom else { return nil }
        return running.selectableEfforts ?? []
    }

    /// What is typed, as an id to use when no model has exactly that id and the hub would take it (`ModelID`); nil: none.
    func customModelID(_ query: String) -> String? {
        let id = ModelID.cleaned(query)
        guard ModelID.isValid(id), listed(id) == nil else { return nil }
        return id
    }

    /// Why what is typed can't be used as a model ID; nil: it can, it is listed, or nothing is typed.
    func customProblem(_ query: String) -> String? {
        let id = ModelID.cleaned(query)
        guard !id.isEmpty, listed(id) == nil else { return nil }
        return ModelID.problem(id)?.text
    }

    /// Suggests a valid model slug when `query` looks like a display name or has outer whitespace.
    func suggestedCustomID(_ query: String) -> String? {
        guard customProblem(query) != nil else { return nil }
        return ModelID.suggestedSlug(for: query, candidates: list.models.map { ($0.id, $0.displayName) })
    }

    /// The picked id when the list does not have it (Model Settings' from before, or one typed in); nil: none.
    var unlisted: String? { !picked.isEmpty && selected == nil ? picked : nil }

    /// Models whose name, id, resolved model or description has the query.
    func matching(_ query: String) -> [AgentModel] {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return choices }
        return choices.filter { m in
            ([m.displayName, m.name, m.id, m.resolved ?? "", m.description ?? ""] + (m.aliases ?? [])).contains { $0.localizedCaseInsensitiveContains(q) }
        }
    }
}

extension AgentModel {
    /// A separate name is a custom alias and takes precedence over id formatting (without a trailing context-window
    /// qualifier, #26534). When the catalog names a row only by its raw or bare id, format it through `ModelNames`.
    /// Stored and wire fields stay raw.
    nonisolated var displayName: String {
        let raw = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let bareID = Fmt.model(id) ?? id
        guard raw.isEmpty || raw.caseInsensitiveCompare(id) == .orderedSame
                || raw.caseInsensitiveCompare(bareID) == .orderedSame else {
            return ModelNames.withoutContextQualifier(name).name
        }
        let formatted = ModelNames.displayName(id)
        return formatted.isEmpty ? (raw.isEmpty ? id : name) : formatted
    }

    /// Its second line: the id when the displayed name is another word for it, and the model an alias stands for.
    nonisolated var detail: String? {
        var parts: [String] = []
        if id != displayName { parts.append(id) }
        if let r = resolved, r != name, r != id { parts.append("→ \(r)") }
        if let cw = contextWindow, cw > 0 { parts.append(contextWindowShort(cw)) }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

/// Short token-window label for a model row: "128K", "1M", "1.5M", etc.
/// Must stay nonisolated: LauncherModelChoice.detail is nonisolated on a MainActor-isolated target.
nonisolated private func contextWindowShort(_ tokens: Int) -> String {
    if tokens >= 1_000_000 {
        let m = Double(tokens) / 1_000_000
        let formatted = m == round(m) ? String(format: "%.0fM", m) : String(format: "%.1fM", m)
        return formatted
    }
    let k = tokens / 1000
    return "\(k)K"
}

/// A model row names its launcher without dropping the ID, resolved model or typed-model explanation.
nonisolated func launcherModelRowDetail(owner: String?, detail: String?) -> String? {
    let parts = [owner, detail].compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    return parts.isEmpty ? nil : parts.joined(separator: " · ")
}

/// The list behind New Agent's Model row: Default first, then every model the launcher's agent offers, the IDs typed
/// before (each can be forgotten), and "Other Model…" for one the list doesn't have (#1644); searchable.
struct LauncherModelPicker: View {
    @Environment(AppModel.self) private var app
    var choice: LauncherModelChoice
    @Binding var picked: String
    /// Asks the CLI again (pull to refresh).
    var refresh: () async -> Void
    /// New Agent's owning launcher, repeated on every row; Model Settings leaves this nil.
    var owner: String? = nil
    /// Model Settings: an id the list does not have can be used (what is typed), and the current one stays shown.
    var allowsCustom = false
    /// New Agent: "Other Model…" opens a field for a model ID (`TypedModelSheet`), and a typed pick stays shown.
    var offersTyping = false
    var agyProfiles: AgyProfilesModel? = nil
    /// The startLauncher wrapped in `choice` (or nil on a bare model settings page); convenience to detect Agy.
    private var boundLauncher: Launcher? { choice.startLauncher }
    private var isAgyLauncher: Bool {
        guard let l = boundLauncher else { return false }
        return AgyAccountChoice.matches(l.name)
    }
    /// Forgets an ID typed before (`DELETE …/models/custom`); nil: those rows can't be forgotten here.
    var forget: ((String) async -> Void)? = nil
    /// Why the last Forget didn't go through.
    var forgetError: String? = nil
    /// Under Default: what picking nothing means here.
    var defaultFooter = String(localized: "No model chosen: runs with the launcher's own settings.")
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var typing = false
    /// What "Other Model…" gave back: picked once its sheet is gone, then this page closes too.
    @State private var typedPick: String?

    var body: some View {
        let shown = choice.matching(query)
        let own = shown.filter { !$0.custom }
        let remembered = shown.filter(\.custom)
        let typingOffered = offersTyping && choice.takesTyped
        List {
            if query.isEmpty {
                Section {
                    row(title: String(localized: "Default [Prompt Composer 844b8c]"), detail: choice.defaultDetail, description: nil, id: "")
                    if allowsCustom || typingOffered, let id = choice.unlisted {
                        row(title: SessionModes.gptModelName(id) ?? id,
                            detail: typingOffered ? String(localized: "Typed model ID: \(id)") : String(localized: "Current setting, not in the list: \(id)"),
                            description: nil, id: id, mono: typingOffered)
                    }
                } footer: {
                    Text(defaultFooter)
                }
            }
            Section {
                ForEach(own) { m in
                    row(title: m.displayName, detail: m.detail, description: m.description, id: m.id,
                        badge: choice.isCurrentDefault(m) ? String(localized: "Current Default") : nil)
                }
            } header: {
                if !own.isEmpty { Text("\(own.count) models") }
            }
            if !remembered.isEmpty {
                Section {
                    ForEach(remembered) { m in
                        rememberedRow(m)
                    }
                } header: {
                    Text("Typed Before")
                } footer: {
                    if let forgetError {
                        Text(forgetError).foregroundStyle(Theme.danger).accessibilityIdentifier("newChat.model.forgetError")
                    } else if forget != nil {
                        Text("Model IDs you typed that ran on this computer. Swipe left on one to forget it.")
                    }
                }
            }
            if allowsCustom || typingOffered, let id = choice.customModelID(query) {
                Section {
                    row(title: String(localized: "Use “\(id)”"), detail: nil,
                        description: allowsCustom ? String(localized: "Not in the list; save this ID as is") : String(localized: "Not in the list; this start uses the ID as typed"), id: id)
                }
            } else if allowsCustom || typingOffered, let problem = choice.customProblem(query), shown.isEmpty {
                Section {
                    Label(problem, systemImage: Theme.Icon.error)
                        .font(Theme.Font.secondary).foregroundStyle(Theme.cautionText)
                        .accessibilityIdentifier("newChat.model.problem")
                    if let suggestion = choice.suggestedCustomID(query) {
                        Button {
                            picked = suggestion
                            Haptics.tap()
                            dismiss()
                        } label: {
                            Label(String(localized: "Use “\(suggestion)”"), systemImage: Theme.Icon.done)
                                .lineLimit(1)
                        }
                        .accessibilityIdentifier("newChat.model.suggestion")
                    }
                }
            } else if shown.isEmpty && !query.isEmpty {
                ContentUnavailableView.search(text: query)
            }
            if typingOffered, query.isEmpty {
                Section {
                    Button { typing = true } label: {
                        Label { Text(choice.hasCatalogModels ? String(localized: "Other Model…") : String(localized: "Enter Model ID…")).lineLimit(1) }
                            icon: { ThemedIcon(Theme.Icon.keyboard) }
                    }
                    .accessibilityIdentifier("newChat.model.other")
                } footer: {
                    Text("A model the list doesn't show, by its ID, such as one your gateway serves.")
                }
            }
        }
        .pageSearchable(text: $query, prompt: allowsCustom || typingOffered ? String(localized: "Search or enter a model ID") : String(localized: "Name or ID"))
        .refreshable { await refresh() }
        .themedPage()
        .navigationTitle("Model [Assistant View c98e11]")
        #if os(iOS) || os(visionOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if query.isEmpty, isAgyLauncher, let launcher = boundLauncher {
                agyFooter(launcher)
            }
        }
        .sheet(isPresented: $typing, onDismiss: {
            guard let id = typedPick else { return }
            typedPick = nil
            picked = id
            dismiss()
        }) {
            TypedModelSheet(initial: choice.unlisted ?? "", note: choice.typedStartNote) { id in
                typedPick = id
            }
        }
    }

    /// `mono`: a model ID typed by hand, drawn as the field and the other lists draw one.
    private func row(title: String, detail: String?, description: String?, id: String, badge: String? = nil, mono: Bool = false) -> some View {
        let second = launcherModelRowDetail(owner: owner, detail: detail)
        let isSelected = id == picked || (!id.isEmpty && id == choice.selected?.id)
        return Button {
            picked = id
            Haptics.tap()
            dismiss()
        } label: {
            HStack(spacing: Theme.Space.m) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    HStack(spacing: Theme.Space.xs) {
                        Text(title).font(mono ? Theme.Font.heading.monospaced() : Theme.Font.heading).foregroundStyle(Color.primary)
                            .lineLimit(1).truncationMode(mono ? .middle : .tail)
                        if let badge {
                            Chip(text: badge, look: isSelected ? .tint(Theme.accent) : .neutral, compact: true)
                        }
                    }
                    if let second {
                        Text(second).font(Theme.Font.label.monospaced()).foregroundStyle(Color.secondary)
                            .lineLimit(1).truncationMode(.middle)
                    }
                    if let description, !description.isEmpty {
                        Text(description).font(Theme.Font.label).foregroundStyle(.tertiary).lineLimit(2)
                    }
                }
                Spacer(minLength: Theme.Space.s)
                if isSelected {
                    ThemedIcon(Theme.Icon.done).foregroundStyle(Theme.accent).fontWeight(.semibold)
                }
            }
            .contentShape(.rect)
        }
        .accessibilityIdentifier("newChat.model.\(id.isEmpty ? "default" : id)")
    }

    /// An ID typed before: picked like the others; swiped (or right-clicked on a Mac) it can be forgotten.
    @ViewBuilder private func rememberedRow(_ m: AgentModel) -> some View {
        let r = row(title: m.displayName, detail: m.id != m.displayName ? m.id : nil, description: nil, id: m.id, mono: true)
        if let forget {
            r.swipeActions(edge: .trailing, allowsFullSwipe: true) {
                Button(role: .destructive) { Task { await forget(m.id) } } label: { Label("Forget", systemImage: Theme.Icon.delete) }
                    .accessibilityIdentifier("newChat.model.forget.\(m.id)")
            }
            .contextMenu {
                Button(role: .destructive) { Task { await forget(m.id) } } label: { Label("Forget", systemImage: Theme.Icon.delete) }
            }
        } else {
            r
        }
    }
}

extension LauncherModelPicker {
    /// When New Agent runs on an Antigravity launcher, surface the bound profile plus pool_mode context under the model list.
    /// Antigravity's pool mode is a scheduling hint, not storage isolation — the wording keeps that distinction explicit.
    @ViewBuilder private func agyFooter(_ launcher: Launcher) -> some View {
        let list = agyProfiles?.list
        let profile = list?.profiles.first { $0.launcher == launcher.name }
        let identity = launcher.name == "agy" ? String(localized: "Default account") : launcher.name
        let mode = (list?.poolMode ?? profile?.poolMode)?.schedulingLabel ?? String(localized: "Unknown scheduling mode")
        Text(verbatim: "\(identity) · \(mode)")
            .font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
            .padding(Theme.Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .task(id: agyProfiles?.machine) { await agyProfiles?.load(app) }
    }
}

/// "Other Model…" (#1644): a model ID typed by hand, checked as it is typed with the hub's rule (`ModelID`, the reason
/// under the field), and the IDs typed before on this computer and launcher under it: tap one to use it, swipe it to
/// forget it. New Agent's picker lists those itself and only asks for the field.
struct TypedModelSheet: View {
    @Environment(AppModel.self) private var app
    /// The computer and launcher whose typed IDs are listed (and can be forgotten); nil: the field alone.
    var machine: MachineRef? = nil
    var launcher: String? = nil
    /// Assistant chats use the shell launcher even when an Agent runtime has a provider of the same name.
    var purpose: String? = nil
    var initial = ""
    /// Under the rule: what using it does here.
    var note: String? = nil
    var use: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var models = LauncherModelsModel()
    @FocusState private var focused: Bool

    private var id: String { ModelID.cleaned(text) }
    /// Why the field's ID can't be used; nil while empty (the rule is shown instead) or fine.
    private var problem: String? { id.isEmpty ? nil : ModelID.problem(id)?.text }
    private var canUse: Bool { !id.isEmpty && problem == nil && models.list?.locked == nil }
    private var catalogSource: String {
        guard let machine, let launcher else { return "" }
        let api = app.api(machine.group)
        let manager = purpose == "assistant" ? api?.currentAssistantSettings().managerID : api?.managerID
        let revision = purpose == "assistant" ? app.assistantLauncherRequestRevision : 0
        return LauncherModelsModel.key(machine, launcher, purpose: purpose, manager: manager) + "|\(revision)"
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField(String(localized: "Model ID"), text: $text, prompt: Text(verbatim: "vendor/model-name"))
                        .font(Theme.Font.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .focused($focused)
                        .onSubmit(commit)
                        .accessibilityIdentifier("typedModel.field")
                } footer: {
                    if let problem {
                        Label(problem, systemImage: Theme.Icon.error)
                            .foregroundStyle(Theme.cautionText)
                            .accessibilityIdentifier("typedModel.problem")
                    } else {
                        Text([ModelID.rule, note].compactMap { $0 }.joined(separator: "\n"))
                            .accessibilityIdentifier("typedModel.rule")
                    }
                }
                if problem != nil,
                   let suggestion = ModelID.suggestedSlug(for: text, candidates: (models.list?.models ?? []).map { ($0.id, $0.displayName) }) {
                    Section {
                        Button {
                            text = suggestion
                            Haptics.tap()
                        } label: {
                            Label(String(localized: "Use “\(suggestion)”"), systemImage: Theme.Icon.done)
                                .lineLimit(1)
                        }
                        .accessibilityIdentifier("typedModel.suggestion")
                    }
                }
                if let locked = models.list?.locked {
                    Section {
                        Label(locked, systemImage: Theme.Icon.locked).foregroundStyle(.secondary)
                            .accessibilityIdentifier("typedModel.locked")
                    }
                }
                if !models.remembered.isEmpty, let machine, let launcher {
                    Section {
                        ForEach(models.remembered) { m in
                            Button {
                                Haptics.tap()
                                use(m.id)
                                dismiss()
                            } label: {
                                HStack(spacing: Theme.Space.m) {
                                    Text(m.displayName).font(Theme.Font.body.monospaced()).foregroundStyle(Color.primary).lineLimit(1).truncationMode(.middle)
                                    Spacer(minLength: Theme.Space.s)
                                    if m.id == id { ThemedIcon(Theme.Icon.done).foregroundStyle(Theme.accent).fontWeight(.semibold) }
                                }
                                .contentShape(.rect)
                            }
                            .disabled(models.list?.locked != nil)
                            .accessibilityIdentifier("typedModel.remembered.\(m.id)")
                            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                                Button(role: .destructive) { Task { await models.forget(m.id, machine: machine, launcher: launcher, purpose: purpose) } } label: {
                                    Label("Forget", systemImage: Theme.Icon.delete)
                                }
                            }
                            .contextMenu {
                                Button(role: .destructive) { Task { await models.forget(m.id, machine: machine, launcher: launcher, purpose: purpose) } } label: {
                                    Label("Forget", systemImage: Theme.Icon.delete)
                                }
                            }
                        }
                    } header: {
                        Text("Typed Before")
                    } footer: {
                        if let error = models.forgetError {
                            Text(error).foregroundStyle(Theme.danger).accessibilityIdentifier("typedModel.forgetError")
                        } else {
                            Text("Model IDs you typed that ran on this computer. Swipe left on one to forget it.")
                        }
                    }
                }
            }
            .themedPage()
            .navigationTitle("Other Model")
            .navigationBarTitleDisplayMode(.inline)
            .sheetCancel(unsaved: false) { dismiss() }
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button(action: commit) { Text("Use [Typed Model Sheet 5d2e7a]").lineLimit(1) }
                        .bold()
                        .disabled(!canUse)
                        .accessibilityIdentifier("typedModel.use")
                }
            }
        }
        .presentationDetents([.medium, .large])
        .onAppear {
            if text.isEmpty { text = initial }
            focused = true
        }
        .task(id: catalogSource) {
            if let machine, let launcher { await models.load(machine, launcher: launcher, purpose: purpose) }
        }
    }

    private func commit() {
        guard canUse else { return }
        Haptics.tap()
        use(id)
        dismiss()
    }
}
