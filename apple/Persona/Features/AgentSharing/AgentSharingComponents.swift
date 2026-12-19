import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// Localized display strings for Agent sharing enums and metadata.
enum AgentSharingCopy {
    static func status(_ status: AgentShareMetadata.Status) -> String {
        switch status {
        case .active: String(localized: "Active [Agent Sharing]")
        case .revoked: String(localized: "Stopped [Agent Sharing]")
        case .expired: String(localized: "Expired [Agent Sharing]")
        }
    }

    static func publicationStatus(_ status: AgentShareMetadata.PublicationStatus) -> String {
        switch status {
        case .frozen: String(localized: "Does not update [Agent Sharing]")
        case .live: String(localized: "Updates with new messages [Agent Sharing]")
        case .paused: String(localized: "Updates paused [Agent Sharing]")
        }
    }

    /// The speaker word before a shared message, as the web's dialog and public page say it (#27435, #27354). The
    /// owner's messages say the user word. In an assistant-conversation share the assistant's say the name frozen on
    /// the share (`agent_label` of the catalog, preview or sealed messages they came from), Persona when the hub sent
    /// none; never the owner's current assistant name, which a frozen share may not match. An Agent session's say the
    /// generic Agent word, whatever label it carries.
    static func role(_ role: String, kind: AgentShareTargetKind, assistantName: String?) -> String {
        if role == "user" { return String(localized: "User [Agent Sharing]") }
        guard kind == .assistant else { return String(localized: "Assistant [Agent Sharing]") }
        let name = assistantName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return name.isEmpty ? PersonaBrandLockup.product : name
    }

    static func selectionMode(_ mode: AgentShareSelection.Mode) -> String {
        switch mode {
        case .all: String(localized: "All [Agent Sharing]")
        case .from: String(localized: "From a message [Agent Sharing]")
        case .individual: String(localized: "Choose [Agent Sharing]")
        }
    }

    static func openAt(_ value: AgentShareOpenAt) -> String {
        switch value {
        case .start: String(localized: "Beginning [Agent Sharing]")
        case .latest: String(localized: "Latest message [Agent Sharing]")
        }
    }

    static func lifetime(_ value: AgentShareLifetime) -> String {
        if value == .oneDay {
            return String(localized: "1 day [Agent Sharing]")
        }
        let count = value.rawValue
        return String(localized: "\(count) days [Agent Sharing]")
    }

    static func editExpiry(_ value: AgentShareEditExpiry) -> String {
        switch value {
        case .keep: String(localized: "Keep [Agent Sharing]")
        case .oneDay: String(localized: "1 day [Agent Sharing]")
        case .threeDays: String(localized: "\(3) days [Agent Sharing]")
        case .sevenDays: String(localized: "\(7) days [Agent Sharing]")
        case .thirtyDays: String(localized: "\(30) days [Agent Sharing]")
        }
    }

    static func toolsState(_ enabled: Bool) -> String {
        enabled
            ? String(localized: "Work details shown [Agent Sharing]")
            : String(localized: "Work details hidden [Agent Sharing]")
    }
}

/// Shared clipboard helper for active share URLs.
@MainActor
enum AgentSharingClipboard {
    static func copy(url: String, shareID: String, model: AgentSharingModel) {
        #if canImport(UIKit)
        let ok = model.copyShareURL(url, shareID: shareID) { UIPasteboard.general.string = $0 }
        #else
        let ok = model.copyShareURL(url, shareID: shareID) { _ in }
        #endif
        #if os(iOS)
        if ok { Haptics.success() } else { Haptics.error() }
        #else
        _ = ok
        #endif
    }

    static func copyPublicURL(model: AgentSharingModel) {
        #if canImport(UIKit)
        let ok = model.copyPublicURL { UIPasteboard.general.string = $0 }
        #else
        let ok = model.copyPublicURL { _ in }
        #endif
        #if os(iOS)
        if ok { Haptics.success() } else { Haptics.error() }
        #else
        _ = ok
        #endif
    }
}

/// Compact single-line active link row with Copy, Stop sharing, and Edit actions.
/// Never displays a link for stopped or expired shares.
struct AgentSharingActiveLinkRow: View {
    let share: AgentShareMetadata
    let model: AgentSharingModel
    var isHighlighted = false
    let onStop: (AgentShareMetadata) -> Void
    let onEdit: (AgentShareMetadata) -> Void

    private var isCopied: Bool { model.copiedShareID == share.shareID }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            if isHighlighted {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.successFilled)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.positive)
                    Text("Link created and copied [Agent Sharing]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.positive)
                }
                .accessibilityIdentifier("agentSharing.row.justCreated.\(share.shareID)")
            }

            if let urlString = share.publicURL {
                HStack(spacing: Theme.Space.s) {
                    Text(verbatim: urlString)
                        .font(Theme.Font.code)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, Theme.Space.m)
                        .padding(.vertical, Theme.Space.s)
                        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                        .accessibilityIdentifier("agentSharing.link.\(share.shareID)")

                    HStack(spacing: Theme.Space.s) {
                        Button {
                            AgentSharingClipboard.copy(url: urlString, shareID: share.shareID, model: model)
                        } label: {
                            Text(isCopied
                                 ? String(localized: "Copied [Agent Sharing]")
                                 : String(localized: "Copy [Agent Sharing]"))
                                .lineLimit(1)
                                .tapTargetHeight()
                        }
                        .themedButton(prominent: isHighlighted)
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.copy.\(share.shareID)")

                        Button(role: .destructive) {
                            onStop(share)
                        } label: {
                            Text("Stop sharing [Agent Sharing]")
                                .lineLimit(1)
                                .tapTargetHeight()
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.stop.\(share.shareID)")
                    }
                    .font(Theme.Font.captionStrong)
                    .fixedSize(horizontal: true, vertical: false)
                }

                if model.issuedLinkIDs.contains(share.shareID) {
                    Text("Copyable link ready. Your previous link keeps working until this share expires or is stopped. [Agent Sharing]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("agentSharing.legacyIssued.\(share.shareID)")
                }
            } else if !model.linkRecoveryUnavailable {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text("Created before link recovery was added. Get a copyable link—your existing link keeps working until this share expires or is stopped. [Agent Sharing]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("agentSharing.legacyHelp.\(share.shareID)")

                    HStack(spacing: Theme.Space.s) {
                        Button {
                            Task { await model.issueLink(shareID: share.shareID) }
                        } label: {
                            HStack(spacing: Theme.Space.xs) {
                                if model.issuingLinkID == share.shareID {
                                    ProgressView()
                                } else {
                                    ThemedIcon(Theme.Icon.link)
                                }
                                Text("Get copyable link [Agent Sharing]")
                                    .lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(model.busy || model.issuingLinkID != nil)
                        .accessibilityIdentifier("agentSharing.issueLink.\(share.shareID)")

                        Button(role: .destructive) {
                            onStop(share)
                        } label: {
                            Text("Stop sharing [Agent Sharing]")
                                .lineLimit(1)
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.stop.\(share.shareID)")
                    }
                }
            }

            HStack(alignment: .center, spacing: Theme.Space.s) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(verbatim: metadataLine)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                    if share.publicationStatus == .paused {
                        Text(AgentSharingGuidance.pauseReasonResource(for: share.pauseReason))
                            .font(Theme.Font.caption)
                            .foregroundStyle(Theme.caution)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                if let urlString = share.publicURL, let shareURL = URL(string: urlString) {
                    ShareLink(item: shareURL) {
                        ThemedIcon(Theme.Icon.share)
                    }
                    .themedButton()
                    .disabled(model.busy)
                    .accessibilityLabel(Text("Share"))
                    .accessibilityIdentifier("agentSharing.share.\(share.shareID)")
                }

                Button {
                    onEdit(share)
                } label: {
                    Text("Edit [Agent Sharing]").lineLimit(1)
                }
                .themedButton()
                .disabled(model.busy)
                .accessibilityIdentifier("agentSharing.edit.\(share.shareID)")
            }
        }
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.row.\(share.shareID)")
    }

    private var metadataLine: String {
        var parts: [String] = [
            String(localized: "\(share.selection.count) messages shared [Agent Sharing]"),
            "\(String(localized: "Expires [Agent Sharing]")) \(AgentShareDates.displayTime(share.expiresAt))",
            AgentSharingCopy.publicationStatus(share.publicationStatus),
        ]
        if share.showTools {
            parts.append(AgentSharingCopy.toolsState(true))
        }
        return parts.joined(separator: " · ")
    }
}

/// Active-share link control used inside Edit view's target status card.
/// Never renders for stopped or expired shares.
struct AgentSharingLinkControl: View {
    let share: AgentShareMetadata
    let model: AgentSharingModel

    private var isCopied: Bool { model.copiedShareID == share.shareID }

    var body: some View {
        if share.status == .active {
            if let urlString = share.publicURL {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    HStack(spacing: Theme.Space.s) {
                        ThemedIcon(Theme.Icon.link)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                        Text(verbatim: urlString)
                            .font(Theme.Font.code)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.vertical, Theme.Space.s)
                    .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                    .accessibilityIdentifier("agentSharing.link.\(share.shareID)")

                    HStack(spacing: Theme.Space.s) {
                        Button {
                            AgentSharingClipboard.copy(url: urlString, shareID: share.shareID, model: model)
                        } label: {
                            Label {
                                Text(isCopied
                                     ? String(localized: "Copied [Agent Sharing]")
                                     : String(localized: "Copy [Agent Sharing]"))
                                    .lineLimit(1)
                            } icon: {
                                ThemedIcon(isCopied ? Theme.Icon.success : Theme.Icon.copy)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.copy.\(share.shareID)")

                        if let shareURL = URL(string: urlString) {
                            ShareLink(item: shareURL) {
                                Label { Text("Share").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.share) }
                                    .frame(maxWidth: .infinity)
                            }
                            .themedButton()
                            .disabled(model.busy)
                            .accessibilityIdentifier("agentSharing.share.\(share.shareID)")
                        }
                    }

                    if model.issuedLinkIDs.contains(share.shareID) {
                        Text("Copyable link ready. Your previous link keeps working until this share expires or is stopped. [Agent Sharing]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .accessibilityIdentifier("agentSharing.legacyIssued.\(share.shareID)")
                    }
                }
            } else if !model.linkRecoveryUnavailable {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text("Created before link recovery was added. Get a copyable link—your existing link keeps working until this share expires or is stopped. [Agent Sharing]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("agentSharing.legacyHelp.\(share.shareID)")

                    Button {
                        Task { await model.issueLink(shareID: share.shareID) }
                    } label: {
                        HStack(spacing: Theme.Space.xs) {
                            if model.issuingLinkID == share.shareID {
                                ProgressView()
                            } else {
                                ThemedIcon(Theme.Icon.link)
                            }
                            Text("Get copyable link [Agent Sharing]")
                                .lineLimit(1)
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(model.busy || model.issuingLinkID != nil)
                    .accessibilityIdentifier("agentSharing.issueLink.\(share.shareID)")
                }
            }
        }
    }
}

/// Prerequisite-first checklist shown when one or more requirements block creating a new sharing link.
struct AgentSharingPrerequisitesCard: View {
    let model: AgentSharingModel
    let computerName: String

    var body: some View {
        let items = model.missingPrerequisites
        if !items.isEmpty {
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.info)
                        .font(Theme.Font.bodyStrong)
                        .foregroundStyle(Theme.accent)
                        .accessibilityHidden(true)
                    Text("Before you can share [Agent Sharing]")
                        .font(Theme.Font.heading)
                        .foregroundStyle(.primary)
                }

                if items.count > 1 {
                    Text("Complete these steps to create a sharing link. [Agent Sharing]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }

                VStack(alignment: .leading, spacing: Theme.Space.l) {
                    ForEach(Array(items.enumerated()), id: \.element.kind) { index, item in
                        prerequisiteRow(item, number: items.count > 1 ? index + 1 : nil)
                        if index + 1 < items.count {
                            Divider()
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Theme.Space.l)
            .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("agentSharing.prerequisites")
        }
    }

    @ViewBuilder
    private func prerequisiteRow(_ item: AgentSharePrerequisite, number: Int?) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                if let number {
                    Text(verbatim: "\(number).")
                        .font(Theme.Font.bodyStrong)
                        .foregroundStyle(Theme.accent)
                }
                Text(AgentSharingGuidance.prerequisiteTitle(for: item, computer: computerName, site: model.site))
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(.primary)
            }

            switch item.kind {
            case .site:
                AgentSharingSitePrerequisiteView(model: model)
            case .claim:
                Text(AgentSharingGuidance.prerequisiteBody(for: item, computer: computerName))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                Button {
                    Task { await model.confirmClaim() }
                } label: {
                    Text("It's mine [Agent Sharing]")
                        .lineLimit(1)
                        .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(!model.canConfirmClaim)
                .accessibilityIdentifier("agentSharing.claim.confirm")
            case .empty:
                Text(AgentSharingGuidance.prerequisiteBody(for: item, computer: computerName))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                if let catalog = model.catalog, !catalog.omissions.isEmpty {
                    AgentSharingOmissionsBreakdownView(
                        omissions: catalog.omissions,
                        counts: catalog.omissionCounts,
                        showTools: model.showTools,
                        nested: true
                    )
                }
            case .offline, .outdated, .unavailable:
                Text(AgentSharingGuidance.prerequisiteBody(for: item, computer: computerName))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                Button {
                    Task { await model.list() }
                } label: {
                    Label { Text("Check again [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.retry) }
                }
                .themedButton()
                .disabled(model.busy)
                .accessibilityIdentifier("agentSharing.prerequisites.recheck")
            case .device, .ownership, .assistant, .mesh, .notOwner, .unsupported:
                Text(AgentSharingGuidance.prerequisiteBody(for: item, computer: computerName))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.prerequisite.\(item.kind)")
    }
}

/// Inline sharing-address setup control inside the prerequisite list (including private-network explanation and one-click "Use this address").
private struct AgentSharingSitePrerequisiteView: View {
    let model: AgentSharingModel

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var draftOrigin = ""
    @State private var showManualInput = false

    private var trimmedDraft: String {
        draftOrigin.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        let site = model.site
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if site?.origin.isEmpty == false {
                Text(AgentSharingGuidance.siteUnready)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            } else if site?.canEdit == true {
                if model.isPrivateNetwork {
                    Text("This hub is currently using a private network address. People outside your network won't be able to open links until you set a public internet address that reaches this hub. [Agent Sharing]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("agentSharing.site.privateNetworkNote")
                } else {
                    Text("Sharing links need a public internet address that reaches this hub. [Agent Sharing]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }

                if let suggested = model.suggestedPublicOrigin {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        Text(verbatim: suggested)
                            .font(Theme.Font.code)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, Theme.Space.m)
                            .padding(.vertical, Theme.Space.s)
                            .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                            .accessibilityIdentifier("agentSharing.site.suggestedOrigin")

                        Button {
                            Task { await model.saveSite(origin: suggested) }
                        } label: {
                            HStack(spacing: Theme.Space.xs) {
                                if model.siteBusy {
                                    ProgressView()
                                }
                                Text("Use this address [Agent Sharing]")
                                    .lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton(prominent: true)
                        .disabled(model.busy || model.siteBusy)
                        .accessibilityIdentifier("agentSharing.site.useThisAddress")

                        Button {
                            withAnimation(reduceMotion ? nil : Theme.Motion.standard) { showManualInput.toggle() }
                        } label: {
                            Text(showManualInput
                                 ? String(localized: "Hide custom address [Agent Sharing]")
                                 : String(localized: "Use a different address [Agent Sharing]"))
                                .font(Theme.Font.captionStrong)
                                .foregroundStyle(Theme.accent)
                                .lineLimit(1)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("agentSharing.site.toggleManual")
                    }
                }

                if model.suggestedPublicOrigin == nil || showManualInput {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        TextField(
                            String(localized: "https://persona.example.com [Agent Sharing]"),
                            text: $draftOrigin
                        )
                        .font(Theme.Font.code)
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        .keyboardType(.URL)
                        #endif
                        .autocorrectionDisabled()
                        .padding(.horizontal, Theme.Space.m)
                        .padding(.vertical, Theme.Space.s)
                        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                        .disabled(model.busy || model.siteBusy)
                        .accessibilityIdentifier("agentSharing.site.input")

                        Button {
                            Task { await model.saveSite(origin: trimmedDraft) }
                        } label: {
                            HStack(spacing: Theme.Space.xs) {
                                if model.siteBusy {
                                    ProgressView()
                                }
                                Text("Save address [Agent Sharing]")
                                    .lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton(prominent: model.suggestedPublicOrigin == nil)
                        .disabled(model.busy || model.siteBusy || trimmedDraft.isEmpty)
                        .accessibilityIdentifier("agentSharing.site.save")

                        if trimmedDraft.isEmpty, !model.siteBusy {
                            Text("Enter a web address such as https://persona.example.com to save. [Agent Sharing]")
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                                .accessibilityIdentifier("agentSharing.site.saveHint")
                        }
                    }
                }

                if let siteError = model.siteErrorCode {
                    Text(AgentSharingGuidance.siteErrorResource(for: siteError))
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.danger)
                        .accessibilityIdentifier("agentSharing.site.error")
                }
            } else {
                Text(AgentSharingGuidance.siteReadOnlyResource(for: site?.reason))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityIdentifier("agentSharing.site.readOnly")
            }
        }
    }

}

/// Plain-language guidance card for ownership or outdated-hub errors outside the prerequisite list.
struct AgentSharingOwnershipGuidanceCard: View {
    let guidance: AgentSharingGuidance
    var isAlert = false
    var extensionSlot: AgentSharingOwnershipExtensionSlot = .none
    var busy = false
    var onRefresh: (() -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(isAlert ? Theme.Icon.errorFilled : Theme.Icon.info)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(isAlert ? Theme.danger : Theme.caution)
                    .accessibilityHidden(true)
                Text(guidance.title)
                    .font(Theme.Font.heading)
                    .foregroundStyle(isAlert ? Theme.danger : .primary)
            }
            Text(guidance.why)
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
            Text(guidance.nextStep)
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
            reservedExtensionSlot
            if let onRefresh {
                Button {
                    onRefresh()
                } label: {
                    Label { Text("Check again [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.retry) }
                }
                .themedButton()
                .disabled(busy)
                .accessibilityIdentifier("agentSharing.guidance.refresh")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.guidance.\(guidance.code.rawValue)")
    }

    @ViewBuilder private var reservedExtensionSlot: some View {
        switch extensionSlot {
        case .none, .candidateClaim:
            EmptyView()
        }
    }
}

/// Itemized list of structurally hidden categories and per-category counts, aligned with Web's `OmissionBreakdown`.
struct AgentSharingOmissionsBreakdownView: View {
    let omissions: [String]
    let counts: [String: Int]
    var showTools = false
    var nested = false

    private var uniqueOmissions: [String] {
        var seen: Set<String> = []
        return omissions.filter { code in
            if showTools && code == "tool_output" { return false }
            return seen.insert(code).inserted
        }
    }

    var body: some View {
        let items = uniqueOmissions
        if !items.isEmpty {
            let content = VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text("Some records aren't included in shared links: [Agent Sharing]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                ForEach(items, id: \.self) { code in
                    Text(verbatim: "• \(AgentSharingGuidance.omissionLine(for: code, count: counts[code]))")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Group {
                if nested {
                    content
                        .padding(Theme.Space.s)
                        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                } else {
                    content
                        .padding(Theme.Space.m)
                        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("agentSharing.omissions")
        }
    }
}

/// Plain-language refusal card when filtering leaves no publishable messages (`empty_after_filter`).
struct AgentSharingEmptyAfterFilterCard: View {
    let omittedCount: Int
    let omissions: [String]
    let omissionCounts: [String: Int]
    var showTools = false

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.info)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(Theme.caution)
                    .accessibilityHidden(true)
                Text("Nothing here can be shared yet [Agent Sharing]")
                    .font(Theme.Font.heading)
                    .foregroundStyle(.primary)
            }

            Text("Everything in this conversation is kept out of shared links, such as private context and automated messages. [Agent Sharing]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)

            Text(verbatim: "\(String(localized: "\(0) messages selected [Agent Sharing]")) · \(String(localized: "\(omittedCount) messages omitted [Agent Sharing]"))")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)

            AgentSharingOmissionsBreakdownView(
                omissions: omissions,
                counts: omissionCounts,
                showTools: showTools,
                nested: true
            )
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.emptyAfterFilter")
    }
}

/// Multi-member candidate ownership claim card with a single confirm button (`POST /ownership-claim` with `{ confirmed: true }`).
struct AgentSharingCandidateClaimCard: View {
    let model: AgentSharingModel

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.info)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(Theme.accent)
                    .accessibilityHidden(true)
                Text("Confirm this conversation is yours [Agent Sharing]")
                    .font(Theme.Font.heading)
                    .foregroundStyle(.primary)
            }

            Text("It was started outside the Persona app, so Persona checks with you before sharing it. [Agent Sharing]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)

            Button {
                Task { await model.confirmClaim() }
            } label: {
                Text("It's mine [Agent Sharing]")
                    .lineLimit(1)
                    .frame(maxWidth: .infinity)
            }
            .themedButton(prominent: true)
            .disabled(!model.canConfirmClaim)
            .accessibilityIdentifier("agentSharing.claim.confirm")
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.l)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("agentSharing.claim.card")
    }
}

/// Read-only preview card for one sanitized shared message; renders Markdown losslessly and keeps work details collapsed by default (Super Rule 2).
struct AgentSharingMessageCard: View {
    let message: AgentSharePublicMessage
    /// The speaker word above it (`AgentSharingModel.speaker`).
    let speaker: String
    @State private var workExpanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(speaker)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
            AgentSharingMarkdown(text: message.text)
            if let execution = message.execution, !execution.isEmpty {
                DisclosureButton(
                    kind: .details,
                    open: workExpanded,
                    identifier: "agentSharing.work.\(message.messageID)"
                ) {
                    withAnimation(Theme.Motion.standard) { workExpanded.toggle() }
                }
                if workExpanded {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        ForEach(Array(execution.enumerated()), id: \.offset) { _, item in
                            AgentSharingExecutionRow(item: item)
                        }
                    }
                    .padding(.top, Theme.Space.xs)
                }
            }
        }
        .padding(Theme.Space.m)
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
    }
}

/// One execution step of a shared message (internal so the preview's rendering can be checked in tests).
struct AgentSharingExecutionRow: View {
    let item: AgentShareExecution

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            switch item {
            case .text(let text):
                AgentSharingMarkdown(text: text)
            case .agent(_, let text):
                Text("Agent report [Agent Sharing]")
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                AgentSharingMarkdown(text: text)
            case .tool(_, let name, let arguments, let results):
                Text(verbatim: name)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                if !arguments.isEmpty {
                    Text("Arguments [Agent Sharing]")
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                    Text(verbatim: arguments)
                        .font(Theme.Font.code)
                        .foregroundStyle(.secondary)
                }
                let shown = AgentShareToolResult.shown(results)
                if !shown.isEmpty {
                    Text("Results [Agent Sharing]")
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                    ForEach(Array(shown.enumerated()), id: \.offset) { _, result in
                        Text(verbatim: result.text)
                            .font(Theme.Font.code)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.s)
        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.badge, style: .continuous))
    }
}

/// Selectable row for picking messages from the catalog or marking sealed messages for removal.
/// Renders lossless Markdown in compact mode so tapping selects the row reliably.
struct AgentSharingSelectableRow: View, Equatable {
    enum ControlStyle: Equatable { case radio, checkbox }

    let id: String
    /// The speaker word above the message (`AgentSharingModel.speaker`).
    let speaker: String
    let text: String
    let control: ControlStyle
    let selected: Bool
    let disabled: Bool
    let onTap: () -> Void

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.id == rhs.id && lhs.speaker == rhs.speaker && lhs.text == rhs.text
            && lhs.control == rhs.control && lhs.selected == rhs.selected && lhs.disabled == rhs.disabled
    }

    var body: some View {
        Button {
            onTap()
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.m) {
                ThemedIcon(iconName)
                    .font(Theme.Font.body)
                    .foregroundStyle(selected ? Theme.accent : .secondary)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(speaker)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    AgentSharingMarkdown(text: text, compact: true)
                }
            }
            .padding(Theme.Space.m)
            .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
            .opacity(disabled ? 0.5 : 1)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("agentSharing.message.\(id)")
    }

    private var iconName: String {
        switch control {
        case .radio:
            selected ? Theme.Icon.successFilled : Theme.Icon.unchecked
        case .checkbox:
            selected ? Theme.Icon.checkedBox : Theme.Icon.uncheckedBox
        }
    }
}
