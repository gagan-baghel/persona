import SwiftUI

/// Create and edit form aligned with `web/src/sharing/SharingDialog.tsx`.
struct AgentSharingFormView: View {
    let model: AgentSharingModel
    let onRequestRevokeConfirmation: () -> Void

    @State private var linkSettingsOpen = false

    private var isEditing: Bool { model.stage == .edit }
    private var isCreateMode: Bool { model.stage == .create || model.showsCreateFormOnHome }
    private var blocked: Bool { model.busy || !model.isActiveTarget }
    private var disabledWiden: Bool { blocked || !model.canWiden || !model.removedIDs.isEmpty }
    private var futureUnavailable: Bool {
        if isCreateMode || model.replacing {
            return model.catalog?.canIncludeFuture != true
        }
        return !model.canWiden
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.block) {
            if isEditing, let target = model.target {
                targetStatusCard(target)
            }

            if isCreateMode || model.replacing {
                catalogSection
            } else {
                sealedSection
            }

            if showsPolicyControls {
                policySection
                linkSettingsSection
                if isEditing || model.replacing {
                    editSecondaryActions
                }
            }
        }
        #if DEBUG
        .onAppear {
            if UserDefaults.standard.string(forKey: "agentSharingDebugStep") == "createOpenAt" {
                linkSettingsOpen = true
            }
        }
        #endif
    }

    private var showsPolicyControls: Bool {
        if isCreateMode {
            return model.catalog?.canShare == true && !model.isClaimingCandidate && model.missingPrerequisites.isEmpty
        }
        return true
    }

    // MARK: - Target Status (Edit)

    private func targetStatusCard(_ target: AgentShareMetadata) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(AgentSharingCopy.status(target.status))
                    .font(Theme.Font.heading)
                    .foregroundStyle(target.status == .revoked ? Theme.danger : .primary)
                Text(AgentSharingCopy.publicationStatus(target.publicationStatus))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                if target.publicationStatus == .paused {
                    Text(AgentSharingGuidance.pauseReasonResource(for: target.pauseReason))
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.caution)
                }
            }

            AgentSharingLinkControl(share: target, model: model)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
    }

    // MARK: - Compact Summary & Catalog Selection (Create / Replace)

    @ViewBuilder private var catalogSection: some View {
        if let catalog = model.catalog {
            if !catalog.canShare {
                if catalog.reason == "empty_after_filter" {
                    AgentSharingEmptyAfterFilterCard(
                        omittedCount: catalog.omittedMessages,
                        omissions: catalog.omissions,
                        omissionCounts: catalog.omissionCounts,
                        showTools: model.showTools
                    )
                } else {
                    switch model.ownershipExtensionSlot {
                    case .candidateClaim:
                        AgentSharingCandidateClaimCard(model: model)
                    case .none:
                        if let guidance = AgentSharingGuidance.forCode(catalog.reason) {
                            AgentSharingOwnershipGuidanceCard(
                                guidance: guidance,
                                isAlert: false,
                                extensionSlot: .none,
                                busy: model.busy
                            ) {
                                Task { await model.refreshCatalog() }
                            }
                        } else {
                            NoticeBanner(
                                text: AgentSharingGuidance.errorText(for: catalog.reason ?? "unavailable"),
                                tone: .caution,
                                lineLimit: nil
                            ) {
                                Button("Check again [Agent Sharing]") {
                                    Task { await model.refreshCatalog() }
                                }
                                .disabled(model.busy)
                            }
                        }
                    }
                }
            } else {
                VStack(alignment: .leading, spacing: Theme.Space.m) {
                    if catalog.automatedSummaryWarning {
                        NoticeBanner(
                            text: String(localized: "This is an automated scheduled summary and may include private facts, schedules, or workspace notes. Review every line carefully before sharing. [Agent Sharing]"),
                            tone: .caution,
                            lineLimit: nil
                        )
                        .accessibilityIdentifier("agentSharing.catalog.automatedSummaryWarning")
                    }

                    Text("Messages to share [Agent Sharing]")
                        .font(Theme.Font.sectionHeader)
                        .foregroundStyle(.secondary)

                    Picker(
                        String(localized: "Messages to share [Agent Sharing]"),
                        selection: Binding(
                            get: { model.selection.mode },
                            set: { model.setSelectionMode($0) }
                        )
                    ) {
                        ForEach(AgentShareSelection.Mode.allCases) { mode in
                            Text(AgentSharingCopy.selectionMode(mode)).tag(mode)
                        }
                    }
                    .pickerStyle(.segmented)
                    .disabled(blocked)
                    .accessibilityIdentifier("agentSharing.selectionMode")

                    compactSummaryCard(catalog)

                    if model.selection.mode != .all {
                        catalogMessagePicker(catalog)
                    }
                }
            }
        }
    }

    private func compactSummaryCard(_ catalog: AgentShareCatalog) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text(verbatim: summaryMetadataLine(catalog))
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("agentSharing.summaryMeta")

            if model.selection.mode != .all, let count = model.selectedCount {
                Text("\(count) messages selected [Agent Sharing]")
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                    .accessibilityIdentifier("agentSharing.selectedCount")
            }

            if !catalog.omissions.isEmpty {
                AgentSharingOmissionsBreakdownView(
                    omissions: catalog.omissions,
                    counts: catalog.omissionCounts,
                    showTools: model.showTools,
                    nested: true
                )
            }

            if !catalog.complete {
                NoticeBanner(
                    text: String(localized: "Persona couldn't read the whole conversation. Check again before sharing. [Agent Sharing]"),
                    tone: .caution,
                    lineLimit: nil
                ) {
                    Button("Check again [Agent Sharing]") {
                        Task { await model.refreshCatalog() }
                    }
                    .disabled(model.busy)
                }
            }

            if model.selection.mode == .all, !model.recentMessages.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text("Latest messages [Agent Sharing]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                    ForEach(model.recentMessages) { item in
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(model.speaker(item.role, label: catalog.agentLabel))
                                .font(Theme.Font.captionStrong)
                                .foregroundStyle(.secondary)
                            AgentSharingMarkdown(text: item.text, compact: true)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(Theme.Space.s)
                        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                    }
                }
                .padding(.top, Theme.Space.xxs)
                .accessibilityIdentifier("agentSharing.recentMessages")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.summaryCard")
    }

    private func summaryMetadataLine(_ catalog: AgentShareCatalog) -> String {
        var parts: [String] = [String(localized: "\(model.catalogTotalCount) messages [Agent Sharing]")]
        if let timeRange = model.catalogTimeRange, !timeRange.isEmpty {
            parts.append(timeRange)
        }
        if catalog.omittedMessages > 0 {
            parts.append(String(localized: "\(catalog.omittedMessages) messages omitted [Agent Sharing]"))
        }
        return parts.joined(separator: " · ")
    }

    private func catalogMessagePicker(_ catalog: AgentShareCatalog) -> some View {
        LazyVStack(alignment: .leading, spacing: Theme.Space.s) {
            ForEach(catalog.messages) { message in
                let isSelected = isCatalogMessageSelected(message.messageID)
                let atLimit: Bool = {
                    if case .individual(let ids) = model.selection {
                        return ids.count >= 1000 && !isSelected
                    }
                    return false
                }()
                AgentSharingSelectableRow(
                    id: message.messageID,
                    speaker: model.speaker(message.role, label: catalog.agentLabel),
                    text: message.text,
                    control: model.selection.mode == .from ? .radio : .checkbox,
                    selected: isSelected,
                    disabled: blocked || !message.selectable || atLimit
                ) {
                    model.toggleIndividualMessage(message.messageID)
                }
                .equatable()
            }

            if catalog.nextCursor != nil {
                if model.loadingMoreCatalog {
                    HStack(spacing: Theme.Space.s) {
                        ProgressView()
                        Text("Loading… [Agent Sharing]")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, Theme.Space.s)
                } else {
                    Button {
                        Task { await model.moreCatalog() }
                    } label: {
                        Text("Load more [Agent Sharing]").lineLimit(1)
                            .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(model.busy)
                    .accessibilityIdentifier("agentSharing.catalog.more")
                }
            }
        }
        .accessibilityIdentifier("agentSharing.catalog.picker")
    }

    private func isCatalogMessageSelected(_ id: String) -> Bool {
        switch model.selection {
        case .all:
            true
        case .from(let startID):
            startID == id
        case .individual(let ids):
            ids.contains(id)
        }
    }

    // MARK: - Sealed Messages (Edit)

    private var sealedSection: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            Text("Shared messages [Agent Sharing]")
                .font(Theme.Font.sectionHeader)
                .foregroundStyle(.secondary)
            Text("Select shared messages to remove. Removing messages or stopping a link works even while the source computer is offline. [Agent Sharing]")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)

            if let sealed = model.sealed {
                LazyVStack(alignment: .leading, spacing: Theme.Space.s) {
                    ForEach(sealed.messages) { message in
                        let marked = model.removedIDs.contains(message.messageID)
                        let atLimit = model.removedIDs.count >= 1000 && !marked
                        AgentSharingSelectableRow(
                            id: message.messageID,
                            speaker: model.speaker(message.role, label: sealed.agentLabel),
                            text: message.text,
                            control: .checkbox,
                            selected: marked,
                            disabled: blocked || atLimit
                        ) {
                            model.toggleRemovedMessage(message.messageID)
                        }
                        .equatable()
                    }
                    if sealed.nextCursor != nil {
                        if model.loadingMoreSealed {
                            HStack(spacing: Theme.Space.s) {
                                ProgressView()
                                Text("Loading… [Agent Sharing]")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(.secondary)
                            }
                            .frame(maxWidth: .infinity, alignment: .center)
                            .padding(.vertical, Theme.Space.s)
                        } else {
                            Button {
                                Task { await model.moreSealed() }
                            } label: {
                                Text("Load more [Agent Sharing]").lineLimit(1)
                                    .frame(maxWidth: .infinity)
                            }
                            .themedButton()
                            .disabled(blocked)
                            .accessibilityIdentifier("agentSharing.sealed.more")
                        }
                    }
                }
            }

            HStack(spacing: Theme.Space.s) {
                Button {
                    Task { await model.replaceSelection() }
                } label: {
                    Text("Replace selection… [Agent Sharing]").lineLimit(1)
                        .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(disabledWiden)
                .accessibilityIdentifier("agentSharing.replaceSelection")

                if !model.removedIDs.isEmpty {
                    Button {
                        model.clearRemoved()
                    } label: {
                        Text("Clear [Agent Sharing]").lineLimit(1)
                    }
                    .themedButton()
                    .disabled(blocked)
                }
            }

            if !model.canWiden {
                Text(AgentSharingGuidance.errorText(for: model.widenReason ?? "authority_unavailable"))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }

    // MARK: - Policy Options (Work Details + Future Messages)

    private var policySection: some View {
        VStack(spacing: Theme.Space.flush) {
            Toggle(
                isOn: Binding(
                    get: { model.showTools },
                    set: { model.setShowTools($0) }
                )
            ) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Include work details [Agent Sharing]")
                        .font(Theme.Font.body)
                    Text(model.isAssistant
                         ? String(localized: "Include tool calls, agent reports, and intermediate steps. Readers expand them manually. [Agent Sharing]")
                         : String(localized: "Include associated tool calls and intermediate work. Readers expand them manually. [Agent Sharing]"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .disabled(blocked || (!model.showTools && isEditing && (!model.canWiden || !model.removedIDs.isEmpty)))
            .padding(Theme.Space.l)
            .accessibilityIdentifier("agentSharing.toggle.tools")

            Divider()

            Toggle(
                isOn: Binding(
                    get: { model.includeFuture },
                    set: { model.setIncludeFuture($0) }
                )
            ) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Keep adding new messages [Agent Sharing]")
                        .font(Theme.Font.body)
                    Text("New completed replies appear on this link automatically. Turning it off pauses updates. [Agent Sharing]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .disabled(blocked || (!model.includeFuture && (futureUnavailable || !model.removedIDs.isEmpty)))
            .padding(Theme.Space.l)
            .accessibilityIdentifier("agentSharing.toggle.future")
        }
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
    }

    // MARK: - Folded Link Settings (Expires & Opens at)

    private var linkSettingsSummary: String {
        let expiryLabel = isEditing
            ? AgentSharingCopy.editExpiry(model.editExpiry)
            : AgentSharingCopy.lifetime(model.lifetime)
        return "\(expiryLabel) · \(AgentSharingCopy.openAt(model.openAt))"
    }

    private var linkSettingsSection: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            DisclosureSection(isExpanded: $linkSettingsOpen) {
                VStack(alignment: .leading, spacing: Theme.Space.l) {
                    Divider()
                    lifetimeControls
                    openAtControls
                }
            } label: {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Link settings [Agent Sharing]")
                        .font(Theme.Font.bodyStrong)
                        .foregroundStyle(.primary)
                    Text(verbatim: linkSettingsSummary)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                .accessibilityIdentifier("agentSharing.linkSettings.toggle")
            }
        }
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .id("agentSharing.lifetimeAnchor")
    }

    private var lifetimeControls: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text("Expires [Agent Sharing]")
                .font(Theme.Font.sectionHeader)
                .foregroundStyle(.secondary)

            if isEditing {
                HStack(spacing: Theme.Space.xs) {
                    ForEach(AgentShareEditExpiry.allCases) { option in
                        let allowed = model.isEditExpiryAllowed(option)
                        let selected = model.editExpiry == option
                        Button {
                            model.setEditExpiry(option)
                        } label: {
                            Text(AgentSharingCopy.editExpiry(option))
                                .font(Theme.Font.captionStrong)
                                .lineLimit(1)
                                .frame(maxWidth: .infinity)
                        }
                        .themedButton(prominent: selected)
                        .disabled(blocked || !allowed)
                        .accessibilityIdentifier("agentSharing.editExpiry.\(option.rawValue)")
                    }
                }
                .accessibilityIdentifier("agentSharing.expiryPicker")

                Text(verbatim: "\(String(localized: "Expires [Agent Sharing]")) \(AgentShareDates.displayTime(model.expiresAt))")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            } else {
                Picker(
                    String(localized: "Expires [Agent Sharing]"),
                    selection: Binding(
                        get: { model.lifetime },
                        set: { model.setLifetime($0) }
                    )
                ) {
                    ForEach(AgentShareLifetime.allCases) { option in
                        Text(AgentSharingCopy.lifetime(option)).tag(option)
                    }
                }
                .pickerStyle(.segmented)
                .disabled(blocked)
                .accessibilityIdentifier("agentSharing.lifetimePicker")
            }

            Text("A link can last at most 30 days from its creation. Create a new link for a longer period. [Agent Sharing]")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
        }
    }

    private var openAtControls: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text("Opens at [Agent Sharing]")
                .font(Theme.Font.sectionHeader)
                .foregroundStyle(.secondary)

            Picker(
                String(localized: "Opens at [Agent Sharing]"),
                selection: Binding(
                    get: { model.openAt },
                    set: { model.setOpenAt($0) }
                )
            ) {
                ForEach(AgentShareOpenAt.allCases) { option in
                    Text(AgentSharingCopy.openAt(option)).tag(option)
                }
            }
            .pickerStyle(.segmented)
            .disabled(blocked)
            .accessibilityIdentifier("agentSharing.openAtPicker")

            Text("Choose where the shared page opens for readers. [Agent Sharing]")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
        }
        .id("agentSharing.openAtAnchor")
    }

    // MARK: - Edit Secondary Actions

    private var editSecondaryActions: some View {
        VStack(spacing: Theme.Space.s) {
            if model.replacing {
                Button {
                    model.keepSealedSelection()
                } label: {
                    Text("Keep current messages [Agent Sharing]").lineLimit(1)
                        .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(model.busy)
            }

            if isEditing, let target = model.target, target.status == .active {
                Button(role: .destructive) {
                    onRequestRevokeConfirmation()
                } label: {
                    Label { Text("Stop sharing [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.delete) }
                        .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(model.busy)
                .accessibilityIdentifier("agentSharing.revokeButton")
            }
        }
    }
}
