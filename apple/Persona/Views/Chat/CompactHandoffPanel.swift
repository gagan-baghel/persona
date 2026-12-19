import PersonaWire
import SwiftUI

#if canImport(PersonaAgentSwitch)
import PersonaAgentSwitch

/// The persisted handoff is read when its divider opens. The inline context still works when the record is unavailable.
struct CompactHandoffPanel<Footer: View>: View {
    let reference: EngineHandoff.CompactReference
    let handoff: EngineHandoff
    let sourceKey: SessionKey
    let client: APIClient
    let fallback: String
    let allowsActions: Bool
    let allowsRoles: Bool
    @ViewBuilder let fallbackFooter: () -> Footer

    @State private var record: TodoContextHandoff?
    @State private var loaded = false

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text("Handoff summary")
                .font(Theme.Font.labelMedium)
                .foregroundStyle(.secondary)
            LabeledContent {
                Text(verbatim: endpoint(tier: record?.metadata.sourceTier ?? reference.fromTier, engine: handoff.from))
            } label: {
                Text("From")
            }
            LabeledContent {
                Text(verbatim: endpoint(tier: record?.metadata.targetTier ?? reference.toTier, engine: handoff.to))
            } label: {
                Text("To [Handoff]")
            }

            let summary = record?.summary.nonEmpty ?? fallback
            if !summary.isEmpty {
                Text(verbatim: summary)
                    .font(Theme.Font.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            } else if !loaded {
                ProgressView("Loading…")
            } else {
                Text("Handoff details are unavailable.")
                    .foregroundStyle(.secondary)
            }
            if record?.summary.nonEmpty == nil { fallbackFooter() }

            if let record {
                TodoHandoffReceipt(record: record)
                if let budget = record.metadata.budget, budget.limitTokens > 0 {
                    budgetView(budget)
                }
                if !record.sourceRanges.isEmpty {
                    // Headers that name their sections: the shared fold's header and chevron, in the conversation's
                    // quiet gray (3.10.1, #23900).
                    DisclosureSection {
                        ForEach(record.sourceRanges, id: \.self) { range in
                            CompactHandoffSourceView(range: range, client: client)
                        }
                    } label: {
                        Text("Source transcript")
                    }
                    .inConversation()
                }
            }
            executionDetails(source: record?.metadata.sourceModel, target: record?.metadata.targetModel ?? handoff.model)

            if allowsActions, let record, record.targetSession == sourceKey.sessionID,
               record.targetMachine == nil || record.targetMachine == sourceKey.machineID {
                CompactHandoffActions(todoID: reference.todoID, sourceKey: sourceKey,
                                      targetMachine: record.targetMachine ?? sourceKey.machineID, client: client,
                                      allowsRoles: allowsRoles)
            }
        }
        .font(Theme.Font.caption)
        .task(id: reference) {
            do {
                let records = try await client.todoHandoffRecords(reference.todoID)
                try Task.checkCancellation()
                record = records.first { $0.id == reference.handoffID }
            } catch {
                if Task.isCancelled { return }
                record = nil
            }
            loaded = true
        }
    }

    private func endpoint(tier: String?, engine: AgentSwitchEngine) -> String {
        if allowsRoles, let tier = tier?.nonEmpty { return "@" + tier }
        return AgentSwitchAdapter.engineDisplayName(engine)
    }

    private func budgetView(_ budget: TodoHandoffBudget) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            ProgressView(value: Double(min(max(0, budget.keptTokens), budget.limitTokens)), total: Double(budget.limitTokens)) {
                Text("\(budget.keptTokens) of \(budget.limitTokens) context tokens")
            }
            if let reserved = budget.reservedTokens, reserved > 0 {
                Text("\(reserved) tokens reserved")
            }
            if budget.omittedItems > 0 {
                Text("Items omitted or shortened \(budget.omittedItems)")
            }
        }
        .foregroundStyle(.secondary)
        .accessibilityIdentifier("chat.handoff.budget")
    }

    @ViewBuilder private func executionDetails(source: String?, target: String?) -> some View {
        if source?.nonEmpty != nil || target?.nonEmpty != nil {
            DisclosureSection {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    LabeledContent {
                        Text(verbatim: engineAndModel(handoff.from, source))
                    } label: {
                        Text("From")
                    }
                    LabeledContent {
                        Text(verbatim: engineAndModel(handoff.to, target))
                    } label: {
                        Text("To [Handoff]")
                    }
                }
                .foregroundStyle(.secondary)
            } label: {
                Text("Models and engines")
            }
            .inConversation()
        }
    }

    private func engineAndModel(_ engine: AgentSwitchEngine, _ model: String?) -> String {
        let name = AgentSwitchAdapter.engineDisplayName(engine)
        guard let model = model?.nonEmpty else { return name }
        return name + " · " + (SessionModes.modelName(model) ?? model)
    }
}

private struct TodoHandoffReceipt: View {
    let record: TodoContextHandoff

    var body: some View {
        if let status = record.deliveryStatus {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(title(status))
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(status == .rejected ? Theme.danger : .secondary)
                if let date = record.deliveredAt {
                    Text(date, format: .dateTime.month().day().hour().minute())
                        .foregroundStyle(.secondary)
                }
                if let detail = record.deliveryError?.nonEmpty {
                    Text(verbatim: detail)
                        .foregroundStyle(status == .rejected ? Theme.danger : .secondary)
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("chat.handoff.delivery")
        }
    }

    private func title(_ status: TodoHandoffDeliveryStatus) -> String {
        switch status {
        case .pending: String(localized: "Handoff pending")
        case .accepted: String(localized: "Handoff delivered")
        case .rejected: String(localized: "Handoff rejected")
        case .unknown: String(localized: "Delivery status unknown")
        }
    }
}

private struct CompactHandoffSourceView: View {
    let range: HandoffSourceRange
    let client: APIClient
    @State private var open = false
    @State private var page: TodoHandoffSourcePage?
    @State private var nextStartSequence: Int?
    @State private var error: String?
    @State private var attempt = 0

    private struct PageRequest: Equatable {
        let from: Int?
        let attempt: Int
    }

    var body: some View {
        DisclosureSection(isExpanded: $open) {
            if open {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    if let error {
                        Text(error)
                            .foregroundStyle(Theme.danger)
                        Button("Retry") { attempt += 1 }
                            .themedButton()
                    } else if nextStartSequence != nil || page == nil {
                        ProgressView("Loading…")
                    } else if let page {
                        ForEach(page.items) { item in
                            Text(verbatim: item.text?.nonEmpty ?? item.toolName ?? "")
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        if page.items.isEmpty {
                            Text("Handoff details are unavailable.")
                                .foregroundStyle(.secondary)
                        }
                        if let next = page.next {
                            Button("Next transcript page") { nextStartSequence = next }
                                .themedButton()
                        }
                    }
                }
                .task(id: PageRequest(from: nextStartSequence, attempt: attempt)) {
                    guard let from = nextStartSequence ?? (page == nil ? range.fromSeq : nil) else { return }
                    await load(from)
                }
            }
        } label: {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text("Items \(range.fromSeq)–\(range.toSeq)")
                    .font(Theme.Font.captionStrong)
                if range.omitted == true {
                    Text("Omitted from handoff")
                        .foregroundStyle(.secondary)
                }
            }
        }
        .inConversation()
    }

    private func load(_ from: Int) async {
        error = nil
        do {
            let result = try await client.todoHandoffSource(range, from: from)
            try Task.checkCancellation()
            page = result
            nextStartSequence = nil
        } catch {
            if Task.isCancelled { return }
            self.error = error.shown ?? error.localizedDescription
        }
    }
}

private struct CompactHandoffActions: View {
    @Environment(AppModel.self) private var model
    let todoID: String
    let sourceKey: SessionKey
    let targetMachine: String
    let client: APIClient
    let allowsRoles: Bool

    @State private var mode: Mode?
    @State private var engines: [Launcher] = []
    @State private var selected = ""
    @State private var operationID: UUID?
    @State private var preview: String?
    @State private var result: TodoContextHandoff?
    @State private var error: String?
    @State private var loading = false
    @State private var loadAttempt = 0
    @State private var request: Task<Void, Never>?

    private struct Choice: Identifiable {
        let id: String
        let title: String
    }

    private enum Mode: CaseIterable {
        case rerun, role, engine

        var title: String {
            switch self {
            case .rerun: String(localized: "Rerun with a role")
            case .role: String(localized: "Continue with a role")
            case .engine: String(localized: "Change engine")
            }
        }
    }

    private var availableModes: [Mode] { allowsRoles ? Mode.allCases : [.engine] }

    private var choices: [Choice] {
        if mode == .engine { return engines.map { Choice(id: $0.name, title: $0.title) } }
        guard allowsRoles else { return [] }
        let roles = model.modelRoles.catalog?.roles ?? [:]
        return roles.sorted { $0.key < $1.key }.compactMap { id, role in
            guard !role.isSystem(id: id) else { return nil }
            let name = role.displayName.nonEmpty
            let title = name.map { "@\(id) · \($0)" } ?? "@\(id)"
            return Choice(id: id, title: title)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let result {
                TodoHandoffReceipt(record: result)
                if result.deliveryStatus == nil { Text("Handoff requested") }
            }
            if result == nil || result?.deliveryStatus == .rejected {
                Menu {
                    ForEach(availableModes, id: \.self) { mode in
                        Button(mode.title) { choose(mode) }
                    }
                } label: {
                    Text("Handoff actions").lineLimit(1)
                }
                .themedButton()
                .disabled(request != nil)

                if let mode, availableModes.contains(mode) { targetControls(mode) }
            }
            if let error = error ?? (allowsRoles && mode != nil && mode != .engine ? model.modelRoles.error : nil) {
                Text(error)
                    .foregroundStyle(Theme.danger)
            }
        }
        .accessibilityIdentifier("chat.handoff.actions")
        .task(id: loadAttempt) {
            guard let mode else { return }
            await loadTargets(mode)
        }
        .onDisappear { request?.cancel() }
    }

    @ViewBuilder private func targetControls(_ mode: Mode) -> some View {
        let choices = choices
        if loading || (mode != .engine && model.modelRoles.isLoading) {
            ProgressView("Loading…")
        } else if choices.isEmpty {
            Text("Unavailable")
                .foregroundStyle(.secondary)
            Button("Retry") { choose(mode) }
                .themedButton()
        } else {
            Picker(mode.title, selection: $selected) {
                Text("Choose a target").tag("")
                ForEach(choices) { choice in
                    Text(verbatim: choice.title).tag(choice.id)
                }
            }
            .pickerStyle(.menu)
            .disabled(request != nil)
            .onChange(of: selected) {
                preview = nil
                operationID = nil
                error = nil
            }
            if let preview {
                Text(verbatim: preview)
                    .font(Theme.Font.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button {
                request = Task { await submit(mode) }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    if request != nil { ProgressView().controlSize(.mini) }
                    Text(preview == nil ? String(localized: "Preview") : String(localized: "Confirm"))
                        .lineLimit(1)
                }
            }
            .themedButton(prominent: preview != nil)
            .disabled(!choices.contains { $0.id == selected } || request != nil)
        }
    }

    private func choose(_ mode: Mode) {
        self.mode = mode
        engines = []
        selected = ""
        operationID = nil
        preview = nil
        result = nil
        error = nil
        loading = true
        loadAttempt += 1
    }

    private func loadTargets(_ mode: Mode) async {
        guard mode == .engine || model.collaborationRolesEnabled(for: sourceKey) else { return }
        do {
            if mode == .engine {
                let catalog = try await client.launcherList(machine: targetMachine, purpose: "agent.new")
                try Task.checkCancellation()
                engines = catalog.launchers
            } else {
                await model.modelRoles.load()
            }
        } catch {
            if Task.isCancelled { return }
            self.error = error.shown ?? error.localizedDescription
        }
        loading = false
    }

    private func submit(_ mode: Mode) async {
        defer { request = nil }
        guard mode == .engine || model.collaborationRolesEnabled(for: sourceKey),
              choices.contains(where: { $0.id == selected }) else { return }
        error = nil
        let id = operationID ?? UUID()
        operationID = id
        let target: TodoHandoffRequest.Target = mode == .engine
            ? .engine(selected, machine: targetMachine) : .role(selected, rerun: mode == .rerun)
        let previews = preview == nil
        do {
            let record = try await client.submitTodoHandoff(todoID, TodoHandoffRequest(operationID: id, target: target, preview: previews))
            try Task.checkCancellation()
            if previews, let summary = record?.summary.nonEmpty {
                preview = summary
            } else if !previews, let record {
                result = record
                if record.deliveryStatus == .rejected { self.mode = nil }
            } else {
                error = String(localized: "Handoff details are unavailable.")
            }
        } catch {
            if Task.isCancelled { return }
            self.error = error.shown ?? error.localizedDescription
            if !previews {
                // An error reply can still carry a persisted delivery receipt. Resolve this operation once before offering another.
                let records = try? await client.todoHandoffRecords(todoID)
                guard !Task.isCancelled else { return }
                if let record = records?.first(where: { $0.operationID.flatMap(UUID.init(uuidString:)) == id }) {
                    result = record
                    self.mode = nil
                    self.error = nil
                }
            }
        }
    }
}

private extension String {
    var nonEmpty: String? { isEmpty ? nil : self }
}
#endif
