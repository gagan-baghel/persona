import SwiftUI
import PersonaWire
#if canImport(PersonaAgentSwitch)
import PersonaAgentSwitch
#endif

#if canImport(PersonaAgentSwitch)
/// Compact banner above the Agents composer reflecting `SwitchState.ViewState` phases.
/// Reads only this conversation's `AgentSwitchCell` so other chats' switch updates never redraw this view (P5).
struct AgentSwitchStatusBanner: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    var openPicker: () -> Void

    var body: some View {
        let cell = model.agentSwitch.cell(for: key)
        if let state = cell.viewState {
            content(state: state, dismissed: cell.dismissedTerminal)
        }
    }

    @ViewBuilder
    private func content(state: SwitchState.ViewState, dismissed: Bool) -> some View {
        switch state.phase {
        case .idle:
            if state.isReconciling {
                bannerShell(tint: .secondary) {
                    ProgressView().controlSize(.mini)
                    Text("Updating Agent switch status…")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    Spacer(minLength: Theme.Space.xs)
                }
                .accessibilityIdentifier("chat.agentSwitch.reconciling")
            }
        case .pending(let target):
            let summary = AgentSwitchAdapter.targetSummary(target)
            bannerShell(tint: Theme.accent) {
                ProgressView().controlSize(.mini)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Scheduling switch to \(summary)…")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: Theme.Space.xs)
            }
            .accessibilityIdentifier("chat.agentSwitch.pending")
        case .scheduled(let pick):
            let summary = AgentSwitchAdapter.targetSummary(pick.target)
            bannerShell(tint: Theme.accent) {
                ThemedIcon(Theme.Icon.switchAgents)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(Theme.accent)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Next message switches to \(summary)")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if state.sending != nil {
                        Text("Sending handoff message…")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                    } else if pick.recordedAt == nil || state.isReconciling {
                        Text("Confirming with computer…")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                    } else if let failure = state.failure {
                        Text(AgentSwitchAdapter.failureMessage(failure))
                            .font(Theme.Font.label)
                            .foregroundStyle(Theme.danger)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: Theme.Space.xs)
                if state.isCancelling {
                    ProgressView().controlSize(.mini)
                } else if state.canCancel {
                    Button {
                        Task { await model.cancelAgentSwitch(key) }
                    } label: {
                        Text("Cancel")
                            .font(Theme.Font.captionStrong)
                            .lineLimit(1)
                    }
                    .themedButton()
                    .accessibilityIdentifier("chat.agentSwitch.cancel")
                }
            }
            .accessibilityIdentifier("chat.agentSwitch.scheduled")
        case .applied(let target, _):
            if !dismissed {
                let summary = AgentSwitchAdapter.targetSummary(target)
                bannerShell(tint: Theme.positive) {
                    ThemedIcon(Theme.Icon.success)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.positive)
                    Text("Switched to \(summary)")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: Theme.Space.xs)
                    dismissButton
                }
                .accessibilityIdentifier("chat.agentSwitch.applied")
            }
        case .cancelled(let target):
            if !dismissed {
                let name = AgentSwitchAdapter.engineDisplayName(target.engine)
                bannerShell(tint: .secondary) {
                    ThemedIcon(Theme.Icon.info)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    Text("Switch to \(name) cancelled")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: Theme.Space.xs)
                    dismissButton
                }
                .accessibilityIdentifier("chat.agentSwitch.cancelled")
            }
        case .failed(let target, let failure):
            if !dismissed {
                let name = AgentSwitchAdapter.engineDisplayName(target.engine)
                bannerShell(tint: Theme.danger) {
                    ThemedIcon(Theme.Icon.error)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.danger)
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Couldn't switch to \(name)")
                            .font(Theme.Font.captionStrong)
                            .foregroundStyle(Theme.danger)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(AgentSwitchAdapter.failureMessage(failure))
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: Theme.Space.xs)
                    Button(action: openPicker) {
                        Text("Try Again")
                            .font(Theme.Font.captionStrong)
                            .lineLimit(1)
                    }
                    .themedButton()
                    .accessibilityIdentifier("chat.agentSwitch.retry")
                    dismissButton
                }
                .accessibilityIdentifier("chat.agentSwitch.failed")
            }
        }
    }

    private var dismissButton: some View {
        Button {
            model.agentSwitch.dismissTerminal(for: key)
        } label: {
            ThemedIcon(Theme.Icon.close)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                .contentShape(.circle)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(String(localized: "Dismiss"))
        .accessibilityIdentifier("chat.agentSwitch.dismiss")
    }

    private func bannerShell<Content: View>(tint: Color, @ViewBuilder _ content: () -> Content) -> some View {
        HStack(alignment: .center, spacing: Theme.Space.s) {
            content()
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(tint == .secondary ? Theme.Fill.well : Theme.softTint(tint), in: .rect(cornerRadius: Theme.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Theme.Radius.card).strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline))
        .transition(.opacity)
    }
}

/// Sheet for switching a running terminal Agent between Claude Code and Codex (#23393, Refs #5302).
struct AgentEngineSwitchSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @StoredValue("agent.engineSwitch.skipConfirm") private var skipConfirm = false

    let key: SessionKey

    @State private var launchers: [Launcher] = []
    @State private var modelLists: [String: LauncherModels] = [:]
    @State private var loadingCatalog = false
    @State private var catalogError: String? = nil
    @State private var selectedLauncherName = ""
    @State private var selectedModelID = ""
    @State private var customModelID = ""
    @State private var useCustomModel = false
    @State private var selectedEffort = ""
    @State private var inlineError: String? = nil
    @State private var submitting = false
    @State private var pendingConfirmation: PendingChoice? = nil
    @State private var skipInDialog = false

    private struct PendingChoice: Identifiable {
        let id = UUID()
        let launcherName: String
        let model: String?
        let effort: String?
        let targetEngine: AgentSwitchEngine
    }

    private var session: Session? { model.session(key) }
    private var switchSession: SwitchSession? { session.map(AgentSwitchAdapter.session) }
    private var viewState: SwitchState.ViewState? { model.agentSwitch.cell(for: key).viewState }

    private var currentEngineName: String {
        switchSession.map { AgentSwitchAdapter.engineDisplayName($0.engine) } ?? (session?.agentLabel ?? "Agent")
    }

    private var targetEngine: AgentSwitchEngine? {
        switchSession.flatMap { AgentSwitchAdapter.oppositeEngine(for: $0.engine) }
    }

    private var targetEngineName: String {
        targetEngine.map(AgentSwitchAdapter.engineDisplayName) ?? String(localized: "Other Agent")
    }

    private var candidateLaunchers: [Launcher] {
        guard let switchSession, let targetEngine else { return [] }
        return launchers.filter { row in
            guard !row.startsInDesktopApp, row.name != switchSession.launcher else { return false }
            let adapted = AgentSwitchAdapter.launcher(row, models: modelLists[row.name])
            let resolved = adapted.engine ?? adapted.modelListEngine
            return resolved == targetEngine
        }
    }

    private var selectedLauncher: Launcher? {
        candidateLaunchers.first { $0.name == selectedLauncherName } ?? candidateLaunchers.first
    }

    private var selectedModels: LauncherModels? {
        selectedLauncher.flatMap { modelLists[$0.name] }
    }

    private var effortOptions: [SessionModes.Option] {
        guard let targetEngine else { return [] }
        if let models = selectedModels, !selectedModelID.isEmpty,
           let model = models.models.first(where: { $0.id == selectedModelID }),
           let ids = model.efforts, !ids.isEmpty {
            return ids.map { id in
                SessionModes.effort(id) ?? SessionModes.Option(id: id, title: id, detail: "", symbol: Theme.Icon.effort)
            }
        }
        return targetEngine == .codex ? SessionModes.codexEffortLevels : SessionModes.startEffortLevels
    }

    var body: some View {
        NavigationStack {
            Form {
                if let state = viewState, case .scheduled(let scheduled) = state.phase {
                    scheduledSection(scheduled: scheduled, state: state)
                }
                targetSection
                if let selectedLauncher {
                    modelSection(for: selectedLauncher)
                    if !effortOptions.isEmpty {
                        effortSection
                    }
                }
                if let inlineError {
                    Section {
                        Label {
                            Text(inlineError)
                                .font(Theme.Font.caption)
                                .foregroundStyle(Theme.danger)
                                .fixedSize(horizontal: false, vertical: true)
                        } icon: {
                            ThemedIcon(Theme.Icon.error)
                                .foregroundStyle(Theme.danger)
                        }
                    }
                }
            }
            .navigationTitle(String(localized: "Switch Agent"))
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                SheetClose(id: "agentSwitch.close") { dismiss() }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        beginSelection()
                    } label: {
                        if submitting {
                            ProgressView().controlSize(.mini)
                        } else {
                            Text("Switch")
                                .lineLimit(1)
                        }
                    }
                    .disabled(submitting || selectedLauncher == nil || loadingCatalog)
                    .accessibilityIdentifier("agentSwitch.confirm")
                }
            }
            .task(id: key) {
                await loadCatalog()
            }
            .sheet(item: $pendingConfirmation) { choice in
                EngineSwitchConfirmationSheet(
                    targetName: AgentSwitchAdapter.engineDisplayName(choice.targetEngine),
                    skipReminder: $skipInDialog,
                    busy: submitting,
                    onConfirm: {
                        let rememberSkip = skipInDialog
                        pendingConfirmation = nil
                        Task { await commitSwitch(choice: choice, persistSkip: rememberSkip) }
                    },
                    onKeep: {
                        pendingConfirmation = nil
                    }
                )
            }
        }
        .presentationDetents([.medium, .large])
        .accessibilityIdentifier("agentSwitch.sheet")
    }

    private func scheduledSection(scheduled: ScheduledSwitch, state: SwitchState.ViewState) -> some View {
        Section(String(localized: "Scheduled Switch")) {
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.switchAgents)
                    .foregroundStyle(Theme.accent)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(AgentSwitchAdapter.targetSummary(scheduled.target))
                        .font(Theme.Font.bodyStrong)
                    Text("Takes effect on your next message")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
            Button(role: .destructive) {
                Task {
                    submitting = true
                    let ok = await model.cancelAgentSwitch(key)
                    submitting = false
                    if ok { dismiss() }
                }
            } label: {
                Label {
                    Text("Keep \(currentEngineName)")
                        .lineLimit(1)
                } icon: {
                    ThemedIcon(Theme.Icon.close)
                }
            }
            .disabled(!state.canCancel || submitting)
            .accessibilityIdentifier("agentSwitch.keepCurrent")
        }
    }

    private var targetSection: some View {
        Section {
            if loadingCatalog && candidateLaunchers.isEmpty {
                HStack(spacing: Theme.Space.s) {
                    ProgressView().controlSize(.small)
                    Text("Loading launchers…")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            } else if let catalogError, candidateLaunchers.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text(catalogError)
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.danger)
                    Button("Retry") { Task { await loadCatalog() } }
                        .themedButton()
                }
            } else if candidateLaunchers.isEmpty {
                Text("No \(targetEngineName) launcher is available on this computer.")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(candidateLaunchers) { launcher in
                    let isSelected = launcher.name == selectedLauncher?.name
                    Button {
                        selectLauncher(launcher)
                    } label: {
                        HStack(spacing: Theme.Space.m) {
                            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                                Text(launcher.title)
                                    .font(Theme.Font.body)
                                    .foregroundStyle(.primary)
                                    .lineLimit(1)
                                if launcher.title != launcher.name {
                                    Text(verbatim: launcher.name)
                                        .font(Theme.Font.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer(minLength: Theme.Space.s)
                            if isSelected {
                                ThemedIcon(Theme.Icon.done)
                                    .font(Theme.Font.bodyStrong)
                                    .foregroundStyle(Theme.accent)
                            }
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("agentSwitch.launcher.\(launcher.name)")
                }
            }
        } header: {
            Text("Switch to \(targetEngineName)")
        } footer: {
            Text("Switching engines rebuilds context and may lose content.")
        }
    }

    @ViewBuilder
    private func modelSection(for launcher: Launcher) -> some View {
        let catalog = modelLists[launcher.name]
        let locked = catalog?.locked != nil
        Section {
            Button {
                useCustomModel = false
                selectedModelID = ""
                inlineError = nil
            } label: {
                modelRow(title: String(localized: "Default"), detail: catalog?.models.first(where: \.isDefault)?.name, selected: !useCustomModel && selectedModelID.isEmpty)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("agentSwitch.model.default")

            if !locked, let rows = catalog?.models {
                ForEach(rows.filter { !$0.isDefault }) { row in
                    Button {
                        useCustomModel = false
                        selectedModelID = row.id
                        inlineError = nil
                    } label: {
                        modelRow(title: row.name, detail: row.description, selected: !useCustomModel && selectedModelID == row.id)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("agentSwitch.model.\(row.id)")
                }
            }

            if !locked, catalog?.takesTypedModel == true {
                Button {
                    useCustomModel = true
                    inlineError = nil
                } label: {
                    modelRow(title: String(localized: "Other Model…"), detail: nil, selected: useCustomModel)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("agentSwitch.model.customToggle")
                if useCustomModel {
                    TextField(String(localized: "Model ID"), text: $customModelID)
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                        .autocorrectionDisabled()
                        .font(Theme.Font.code)
                        .accessibilityIdentifier("agentSwitch.model.customField")
                }
            }
        } header: {
            Text("Model [Assistant View c98e11]")
        } footer: {
            if let reason = catalog?.locked, !reason.isEmpty {
                Text(reason)
            }
        }
    }

    private func modelRow(title: String, detail: String?, selected: Bool) -> some View {
        HStack(spacing: Theme.Space.m) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(title)
                    .font(Theme.Font.body)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                if let detail, !detail.isEmpty {
                    Text(detail)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: Theme.Space.s)
            if selected {
                ThemedIcon(Theme.Icon.done)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(Theme.accent)
            }
        }
        .contentShape(.rect)
    }

    private var effortSection: some View {
        Section(String(localized: "Thinking Effort")) {
            Picker(String(localized: "Thinking Effort"), selection: $selectedEffort) {
                Text("Use Launcher's").tag("")
                ForEach(effortOptions) { option in
                    Text(option.title).tag(option.id)
                }
            }
            .pickerStyle(.menu)
            .accessibilityIdentifier("agentSwitch.effort")
        }
    }

    private func selectLauncher(_ launcher: Launcher) {
        selectedLauncherName = launcher.name
        selectedModelID = ""
        customModelID = ""
        useCustomModel = false
        selectedEffort = ""
        inlineError = nil
    }

    private func loadCatalog() async {
        guard !loadingCatalog else { return }
        loadingCatalog = true
        catalogError = nil
        defer { loadingCatalog = false }
        do {
            let list = try await model.launchers(key.machineRef)
            launchers = list
            if let api = model.api(key.group) {
                let currentLauncher = switchSession?.launcher
                let candidates = list.filter { !$0.startsInDesktopApp && $0.name != currentLauncher }
                for item in candidates {
                    if let models = try? await api.launcherModels(machine: key.machineID, launcher: item.name, refresh: false) {
                        modelLists[item.name] = models
                    }
                }
            }
            if selectedLauncherName.isEmpty {
                if case .scheduled(let scheduled) = viewState?.phase,
                   candidateLaunchers.contains(where: { $0.name == scheduled.target.launcher }) {
                    selectedLauncherName = scheduled.target.launcher
                    selectedModelID = scheduled.target.model ?? ""
                    selectedEffort = scheduled.target.effort ?? ""
                } else if let first = candidateLaunchers.first {
                    selectedLauncherName = first.name
                }
            }
        } catch {
            catalogError = error.shown ?? error.localizedDescription
        }
    }

    private func chosenModelInput() -> String? {
        if useCustomModel {
            let trimmed = customModelID.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : trimmed
        }
        return selectedModelID.isEmpty ? nil : selectedModelID
    }

    private func beginSelection() {
        inlineError = nil
        guard let row = model.latest(key), let launcherRow = selectedLauncher else { return }
        let switchRow = AgentSwitchAdapter.session(row)
        let access = AgentSwitchAdapter.access(for: row, hubFeatures: model.features(key.group))
        let adaptedLauncher = AgentSwitchAdapter.launcher(launcherRow, models: modelLists[launcherRow.name])
        let modelInput = chosenModelInput()
        let effortInput = selectedEffort.isEmpty ? nil : selectedEffort
        do {
            let resolved = try SwitchPick.resolve(
                session: switchRow,
                access: access,
                launcher: adaptedLauncher,
                model: modelInput,
                effort: effortInput
            )
            let currentScheduled: ScheduledSwitch? = if case .scheduled(let scheduled) = viewState?.phase {
                scheduled
            } else {
                switchRow.scheduled
            }
            let choice = PendingChoice(
                launcherName: launcherRow.name,
                model: modelInput,
                effort: effortInput,
                targetEngine: resolved.target.engine
            )
            if resolved.needsConfirmation(scheduled: currentScheduled, skipConfirmation: skipConfirm) {
                skipInDialog = false
                pendingConfirmation = choice
            } else {
                Task { await commitSwitch(choice: choice, persistSkip: false) }
            }
        } catch {
            inlineError = AgentSwitchAdapter.rejectionMessage(error)
        }
    }

    /// Re-resolves the selection against the latest session row and capabilities after confirmation (per contract).
    private func commitSwitch(choice: PendingChoice, persistSkip: Bool) async {
        guard !submitting else { return }
        submitting = true
        inlineError = nil
        defer { submitting = false }

        guard let latestRow = model.latest(key),
              let launcherRow = launchers.first(where: { $0.name == choice.launcherName }) else {
            inlineError = String(localized: "This conversation is no longer available.")
            return
        }
        let adapted = AgentSwitchAdapter.launcher(launcherRow, models: modelLists[launcherRow.name])
        let outcome = await model.pickAgentSwitch(
            key,
            session: latestRow,
            launcher: adapted,
            model: choice.model,
            effort: choice.effort
        )
        switch outcome {
        case .acknowledged:
            if persistSkip { skipConfirm = true }
            dismiss()
        case .refused(let message), .rejected(let message):
            inlineError = message
        case .uncertain:
            dismiss()
        }
    }
}

/// Confirmation sheet matching Web's `EngineSwitchDialog` copy and controls.
private struct EngineSwitchConfirmationSheet: View {
    let targetName: String
    @Binding var skipReminder: Bool
    let busy: Bool
    let onConfirm: () -> Void
    let onKeep: () -> Void

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: Theme.Space.l) {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text("Switch Agent?")
                        .font(Theme.Font.title)
                        .foregroundStyle(.primary)
                    Text("The new Agent engine continues through a handoff summary, so reasoning and other content cannot be guaranteed to carry over perfectly; switching back still lets you continue the original engine's session. Switching also interrupts the prompt cache once and may increase token usage.")
                        .font(Theme.Font.body)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Button {
                    Haptics.tap()
                    skipReminder.toggle()
                } label: {
                    HStack(spacing: Theme.Space.s) {
                        ThemedIcon(skipReminder ? Theme.Icon.checkedBox : Theme.Icon.uncheckedBox)
                            .font(Theme.Font.body)
                            .foregroundStyle(skipReminder ? Theme.accent : .secondary)
                        Text("Don't remind me again")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                    }
                    .tapTargetHeight(alignment: .leading)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(busy)
                .accessibilityIdentifier("agentSwitch.confirm.skip")

                Spacer(minLength: Theme.Space.s)

                VStack(spacing: Theme.Space.s) {
                    Button(action: onConfirm) {
                        Text("Switch to \(targetName)")
                            .font(Theme.Font.bodyStrong)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                            .tapTargetHeight()
                    }
                    .themedButton(prominent: true)
                    .disabled(busy)
                    .accessibilityIdentifier("agentSwitch.confirm.proceed")

                    Button(action: onKeep) {
                        Text("Keep Current Agent")
                            .font(Theme.Font.body)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                            .tapTargetHeight()
                    }
                    .themedButton()
                    .disabled(busy)
                    .accessibilityIdentifier("agentSwitch.confirm.keep")
                }
            }
            .padding(Theme.Space.page)
            .themedPage()
        }
        .presentationDetents([.medium])
        .accessibilityIdentifier("agentSwitch.confirm.sheet")
    }
}
/// Zero-draw watcher that observes only this conversation's follow target so `ChatView` avoids observing switch state (P5).
struct AgentSwitchFollowWatcher: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    let onFollow: (SessionKey) -> Void

    var body: some View {
        let followed = model.agentSwitch.cell(for: key).followed
        Color.clear
            .onChange(of: followed, initial: true) { _, next in
                guard let next, next != key else { return }
                if let target = model.agentSwitch.consumeFollow(for: key) {
                    onFollow(target)
                }
            }
    }
}
#endif
