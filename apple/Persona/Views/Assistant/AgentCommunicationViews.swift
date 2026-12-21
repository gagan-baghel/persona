import SwiftUI

// Native SwiftUI controls for owner-confirmed scoped Agent communication (#31885):
// - Default-off communication switch with owner-approval pending banner and status checks (Settings).
// - Reusable complete-scope grant card and section for Settings, Task Detail, and exact Agent Session Info.
// Interface text stays capped at `.xxxLarge` via `RootView` (no lifted reading cap, no AX-size branches).

/// Settings section exposing the default-off `assistant.agent_communication` toggle and owner-approval state.
struct AgentCommunicationSwitchSection: View {
    var model: AgentCommunicationSwitchModel

    var body: some View {
        switch model.availability {
        case .unsupported, .forbidden, .loading:
            EmptyView()
        case .failed(let message):
            Section {
                NoticeBanner(text: message, tone: .danger, symbol: Theme.Icon.error) {
                    Button(String(localized: "Retry [Components b8784c]")) {
                        Task { await model.load() }
                    }
                    .accessibilityIdentifier("agent-comm.switch.retry")
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            } header: {
                Text("Agent communication [Agent Communication]")
            }
        case .ready:
            Section {
                Toggle(isOn: Binding(
                    get: { model.enabled },
                    set: { next in Task { await model.requestToggle(next) } }
                )) {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Allow Agent communication [Agent Communication]")
                            .font(Theme.Font.body)
                        Text("Off by default. Requires one confirmation on your phone before changing. [Agent Communication]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                .disabled(!model.isInteractive)
                .accessibilityIdentifier("agent-comm.switch")

                if let notice = model.notice {
                    noticeBanner(notice)
                        .listRowInsets(EdgeInsets(top: Theme.Space.xs, leading: Theme.Space.flush, bottom: Theme.Space.xs, trailing: Theme.Space.flush))
                        .listRowBackground(Color.clear)
                }
            } header: {
                Text("Agent communication [Agent Communication]")
            } footer: {
                Text("Allow Agents to communicate on your behalf within scopes authorized in the main chat. Off by default. Changing this setting requires one confirmation on your phone. [Agent Communication]")
            }
        }
    }

    @ViewBuilder
    private func noticeBanner(_ notice: AgentCommunicationSwitchModel.Notice) -> some View {
        switch notice {
        case .pending:
            NoticeBanner(
                text: String(localized: "Waiting for your permission card. No setting changes before you approve. [Agent Communication]"),
                tone: .caution,
                symbol: Theme.Icon.time,
                lineLimit: nil
            ) {
                Button(String(localized: "Check Status [Agent Communication]")) {
                    Task { await model.checkPendingApproval() }
                }
                .accessibilityIdentifier("agent-comm.pending.check")
            }
        case .saved:
            NoticeBanner(
                text: String(localized: "Approved setting read back from the Persona server. [Agent Communication]"),
                tone: .neutral,
                symbol: Theme.Icon.success,
                lineLimit: nil
            )
            .accessibilityIdentifier("agent-comm.saved")
        case .declined:
            NoticeBanner(
                text: String(localized: "Not approved. Nothing changed. [Agent Communication]"),
                tone: .caution,
                symbol: Theme.Icon.denied,
                lineLimit: nil
            )
            .accessibilityIdentifier("agent-comm.declined")
        case .failed(let message):
            NoticeBanner(
                text: message,
                tone: .danger,
                symbol: Theme.Icon.error,
                lineLimit: nil
            ) {
                Button(String(localized: "Refresh [Agent Communication]")) {
                    Task { await model.load() }
                }
                .accessibilityIdentifier("agent-comm.failed.refresh")
            }
            .accessibilityIdentifier("agent-comm.failed")
        }
    }
}

/// Complete active Agent communication grant scope card with owner-confirmed revocation trigger.
struct AgentCommunicationGrantCard: View {
    var grant: StandingAuthorization
    var revoking: Bool = false
    var showAgent: Bool = true
    var showTask: Bool = true
    var onRevoke: () -> Void

    var body: some View {
        if let messages = grant.messages, let scope = messages.delegation {
            let status = scope.deadlineStatus()
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                Text(scope.topic.isEmpty ? StandingAuthorizationText.channel(messages.channel) : scope.topic)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(.primary)
                    .accessibilityIdentifier("agent-comm.grant.\(grant.id)")

                FlowLayoutRow(spacing: Theme.Space.xs) {
                    statusChip(status)
                    Chip(
                        text: StandingAuthorizationText.senderIdentity(messages.identity),
                        symbol: messages.identity == "user" ? Theme.Icon.person : Theme.Icon.persona,
                        look: messages.identity == "user" ? .review(.caution) : .neutral,
                        shrinks: true
                    )
                    if !messages.channel.isEmpty {
                        Chip(text: StandingAuthorizationText.channel(messages.channel), look: .outline, shrinks: true)
                    }
                    if scope.allowGroups {
                        Chip(text: String(localized: "Group messages allowed [Agent Communication]"), look: .neutral, shrinks: true)
                    }
                    if scope.allowEveryone {
                        Chip(text: String(localized: "Everyone mentions allowed [Agent Communication]"), look: .review(.caution), shrinks: true)
                    }
                }

                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    if !scope.recipients.isEmpty {
                        detailRow(
                            label: String(localized: "Recipients [Agent Communication]"),
                            value: scope.recipients.joined(separator: ", "),
                            mono: true
                        )
                    }
                    if let expiresAt = scope.expiresAt {
                        detailRow(
                            label: String(localized: "Expires [Agent Communication]"),
                            value: expiresAt.formatted(date: .abbreviated, time: .shortened)
                        )
                    }
                    if showAgent, !scope.machineID.isEmpty || !scope.sessionID.isEmpty {
                        let machine = scope.machineID.isEmpty ? "" : TaskPlace.machineName(scope.machineID)
                        let agentText = [machine, scope.sessionID].filter { !$0.isEmpty }.joined(separator: " · ")
                        detailRow(
                            label: String(localized: "Agent session [Agent Communication]"),
                            value: agentText,
                            mono: true
                        )
                    }
                    if showTask, !scope.todoID.isEmpty {
                        detailRow(
                            label: String(localized: "Task [Agent Communication]"),
                            value: scope.todoID,
                            mono: true
                        )
                    }
                    if !grant.quote.isEmpty {
                        detailRow(
                            label: String(localized: "Your words [Standing Authorization]"),
                            value: grant.quote
                        )
                    }
                }

                HStack {
                    Spacer(minLength: 0)
                    Button(role: .destructive) {
                        onRevoke()
                    } label: {
                        if revoking {
                            RowProgress()
                        } else {
                            HStack(spacing: Theme.Space.xs) {
                                ThemedIcon(Theme.Icon.revoke)
                                Text("Revoke… [Standing Authorizations]").lineLimit(1)
                            }
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(Theme.danger)
                        }
                    }
                    .buttonStyle(.borderless)
                    .tint(Theme.danger)
                    .tapTargetHeight()
                    .disabled(revoking)
                    .accessibilityIdentifier("agent-comm.revoke.\(grant.id)")
                }
            }
            .padding(.vertical, Theme.Space.xs)
        }
    }

    @ViewBuilder
    private func statusChip(_ status: AgentCommunicationDeadlineStatus) -> some View {
        switch status {
        case .active:
            Chip(
                text: String(localized: "Active [Agent Communication]"),
                symbol: Theme.Icon.success,
                look: .review(.positive),
                shrinks: true
            )
        case .expired:
            Chip(
                text: String(localized: "Expired [Agent Communication]"),
                symbol: Theme.Icon.error,
                look: .review(.danger),
                shrinks: true
            )
        case .none:
            EmptyView()
        }
    }

    private func detailRow(label: String, value: String, mono: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Text(label)
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
            Text(value)
                .font(mono ? Theme.Font.code : Theme.Font.secondary)
                .foregroundStyle(.primary)
                .textSelection(.enabled)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Reusable list section showing scoped Agent communication grants on Task Detail and Agent Session Info surfaces.
/// Loads from the selected Manager and confirms revocation through `.accessibleConfirmationDialog`.
struct AgentCommunicationGrantsSection: View {
    var filter: AgentCommunicationFilter
    var manager: String? = nil
    var api: APIClient? = nil

    @State private var page = AgentCommunicationGrantsModel()
    @State private var confirming: StandingAuthorization?

    private struct ScopeKey: Equatable {
        var filter: AgentCommunicationFilter
        var manager: String?
    }

    private var showAgentMetadata: Bool {
        if case .agent = filter { return false }
        return true
    }

    private var showTaskMetadata: Bool {
        if case .task = filter { return false }
        return true
    }

    var body: some View {
        Group {
            if !page.unavailable {
                if let grants = page.grants, !grants.isEmpty {
                    Section {
                        ForEach(grants) { grant in
                            AgentCommunicationGrantCard(
                                grant: grant,
                                revoking: page.revoking.contains(grant.id),
                                showAgent: showAgentMetadata,
                                showTask: showTaskMetadata
                            ) {
                                confirming = grant
                            }
                            .themedRow()
                        }
                    } header: {
                        Text("Agent communication [Agent Communication]")
                    } footer: {
                        Text("Communication scopes authorized in the main chat. Revoke a scope here to stop future use. [Agent Communication]")
                    }
                    .accessibilityIdentifier("agent-comm.section")
                } else if case .unavailable(let text) = page.failure {
                    Section {
                        NoticeBanner(text: text, tone: .danger, symbol: Theme.Icon.error) {
                            Button(String(localized: "Retry [Components b8784c]")) {
                                Task { await page.load(filter: filter, manager: manager, api: api) }
                            }
                        }
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                    } header: {
                        Text("Agent communication [Agent Communication]")
                    }
                }
            }
        }
        .task(id: ScopeKey(filter: filter, manager: manager)) {
            await page.load(filter: filter, manager: manager, api: api)
        }
        .accessibleConfirmationDialog(
            String(localized: "Revoke this authorization?"),
            isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
            titleVisibility: .visible,
            hasCancel: true,
            presenting: confirming
        ) { grant in
            Button(String(localized: "Revoke Authorization"), role: .destructive) {
                Task { await page.revoke(grant) }
            }
            .accessibilityIdentifier("standing.confirm")
            Button(String(localized: "Cancel"), role: .cancel) {}
        } message: { grant in
            Text(StandingAuthorizationText.revokeMessage(grant, machine: TaskPlace.machineName(grant.machineID)))
        }
    }
}
