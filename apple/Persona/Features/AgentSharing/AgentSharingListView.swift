import SwiftUI

/// Lists active sharing links as single-line rows (Copy, Stop sharing, Edit) and folds past links beneath a disclosure row.
struct AgentSharingListView: View {
    let model: AgentSharingModel
    let onStop: (AgentShareMetadata) -> Void
    let onEdit: (AgentShareMetadata) -> Void

    var body: some View {
        let active = model.activeShares
        let past = model.pastShares

        if !active.isEmpty || !past.isEmpty {
            VStack(alignment: .leading, spacing: Theme.Space.block) {
                if !active.isEmpty {
                    VStack(alignment: .leading, spacing: Theme.Space.m) {
                        Text("Active links [Agent Sharing]")
                            .font(Theme.Font.sectionHeader)
                            .foregroundStyle(.secondary)

                        ForEach(active) { share in
                            AgentSharingActiveLinkRow(
                                share: share,
                                model: model,
                                isHighlighted: model.createdShareID == share.shareID,
                                onStop: onStop,
                                onEdit: onEdit
                            )
                        }

                        if !model.creating, model.canCreate {
                            Button {
                                model.openNewLinkForm()
                            } label: {
                                Label { Text("New link [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.add) }
                                    .frame(maxWidth: .infinity)
                            }
                            .themedButton()
                            .disabled(model.busy)
                            .accessibilityIdentifier("agentSharing.newLink")
                        }
                    }
                }

                if !past.isEmpty {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        DisclosureSection {
                            VStack(alignment: .leading, spacing: Theme.Space.s) {
                                ForEach(past) { share in
                                    AgentSharingPastLinkRow(share: share)
                                }
                            }
                            .padding(.top, Theme.Space.xs)
                        } label: {
                            Text("Stopped and expired links (\(past.count)) [Agent Sharing]")
                                .font(Theme.Font.secondaryStrong)
                                .foregroundStyle(.secondary)
                                .accessibilityIdentifier("agentSharing.pastLinks.toggle")
                        }
                    }
                    .padding(Theme.Space.l)
                    .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
                    .accessibilityIdentifier("agentSharing.pastLinks")
                }
            }
        }
    }
}

private struct AgentSharingPastLinkRow: View {
    let share: AgentShareMetadata

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            Text(AgentSharingCopy.status(share.status))
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(share.status == .revoked ? Theme.danger : .secondary)
            Text(verbatim: "\(String(localized: "\(share.selection.count) messages shared [Agent Sharing]")) · \(String(localized: "Expires [Agent Sharing]")) \(AgentShareDates.displayTime(share.expiresAt))")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Theme.Space.m)
        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("agentSharing.pastRow.\(share.shareID)")
    }
}
