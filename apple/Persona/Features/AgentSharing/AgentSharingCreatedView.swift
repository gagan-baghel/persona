import SwiftUI

/// Displays a newly created share link, auto-copies it once on appearance, and offers single-line Copy, Share, and Stop sharing actions.
struct AgentSharingCreatedView: View {
    let model: AgentSharingModel
    let onStop: (AgentShareMetadata) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.block) {
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.successFilled)
                        .font(Theme.Font.title)
                        .foregroundStyle(Theme.positive)
                    Text(model.copied
                         ? String(localized: "Link created and copied [Agent Sharing]")
                         : String(localized: "Link created [Agent Sharing]"))
                        .font(Theme.Font.heading)
                }

                Text("Copy this link now or anytime later until it expires or you stop sharing. [Agent Sharing]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityIdentifier("agentSharing.created.help")

                if let urlString = model.publicURL {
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
                    .accessibilityIdentifier("agentSharing.created.link")
                }

                HStack(spacing: Theme.Space.s) {
                    Button {
                        AgentSharingClipboard.copyPublicURL(model: model)
                    } label: {
                        Label {
                            Text(model.copied
                                 ? String(localized: "Copied [Agent Sharing]")
                                 : String(localized: "Copy [Agent Sharing]"))
                                .lineLimit(1)
                        } icon: {
                            ThemedIcon(model.copied ? Theme.Icon.success : Theme.Icon.copy)
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .themedButton(prominent: true)
                    .disabled(model.publicURL == nil || model.busy)
                    .accessibilityIdentifier("agentSharing.created.copy")

                    if let target = model.target, target.status == .active {
                        Button(role: .destructive) {
                            onStop(target)
                        } label: {
                            Text("Stop sharing [Agent Sharing]")
                                .lineLimit(1)
                                .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.created.stop")
                    }
                }

                HStack(spacing: Theme.Space.s) {
                    if let urlString = model.publicURL, let shareURL = URL(string: urlString) {
                        ShareLink(item: shareURL) {
                            Label { Text("Share").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.share) }
                                .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.created.systemShare")
                    }

                    Button {
                        Task { await model.list() }
                    } label: {
                        Text("All links [Agent Sharing]")
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(model.busy)
                    .accessibilityIdentifier("agentSharing.created.existingLinks")
                }
            }
            .padding(Theme.Space.l)
            .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
        }
        .task(id: model.publicURL) {
            if model.publicURL != nil, !model.copied {
                AgentSharingClipboard.copyPublicURL(model: model)
            }
        }
    }
}
