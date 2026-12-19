import SwiftUI

/// On-demand full conversation preview sheet aligned with Web's `FullPreviewDialog`.
/// Loads newest messages first (`order=desc`) and prepends older batches while keeping scroll position anchored.
struct AgentSharingPreviewSheet: View {
    @Environment(\.dismiss) private var dismiss

    let model: AgentSharingModel
    let onSave: () -> Void

    @State private var initialScrolledPreviewID: String?
    @State private var pendingPrependAnchorID: String?

    private var isEditing: Bool { model.stage == .edit }

    var body: some View {
        NavigationStack {
            ScrollViewReader { scrollProxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: Theme.Space.m) {
                        if let errorCode = model.errorCode {
                            NoticeBanner(
                                text: AgentSharingGuidance.errorText(for: errorCode),
                                tone: .danger,
                                lineLimit: nil
                            ) {
                                Button("Check again [Agent Sharing]") {
                                    Task { await model.loadPreview() }
                                }
                                .disabled(model.busy)
                            }
                            .accessibilityIdentifier("agentSharing.preview.error")
                        }

                        if model.busy, model.preview == nil {
                            HStack(spacing: Theme.Space.s) {
                                ProgressView()
                                Text("Loading… [Agent Sharing]")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(.secondary)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .accessibilityIdentifier("agentSharing.preview.loading")
                        } else if let preview = model.preview {
                            previewContent(preview)
                        }
                    }
                    .padding(.horizontal, Theme.Space.page)
                    .padding(.vertical, Theme.Space.l)
                }
                .onChange(of: model.preview?.previewID, initial: true) { _, newID in
                    guard let newID, !newID.isEmpty,
                          initialScrolledPreviewID != newID,
                          let preview = model.preview,
                          !model.isPreviewEmptyAfterFilter,
                          let newestID = preview.messages.last?.messageID else {
                        return
                    }
                    initialScrolledPreviewID = newID
                    if preview.nextCursor != nil, preview.messages.count > 3 {
                        var tx = Transaction()
                        tx.disablesAnimations = true
                        withTransaction(tx) {
                            scrollProxy.scrollTo(newestID, anchor: .bottom)
                        }
                    }
                }
                .onChange(of: model.preview?.messages.first?.messageID) { _, _ in
                    guard let anchor = pendingPrependAnchorID else { return }
                    pendingPrependAnchorID = nil
                    var tx = Transaction()
                    tx.disablesAnimations = true
                    withTransaction(tx) {
                        scrollProxy.scrollTo(anchor, anchor: .top)
                    }
                }
            }
            .safeAreaInset(edge: .bottom) {
                bottomBar
            }
            .themedGroupedPage()
            .navigationTitle(Text("Preview [Agent Sharing]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "agentSharing.preview.close", disabled: model.busy) {
                    dismiss()
                }
            }
        }
        .interactiveDismissDisabled(model.busy)
        .accessibilityIdentifier("agentSharing.previewSheet")
    }

    @ViewBuilder
    private func previewContent(_ preview: AgentSharePreview) -> some View {
        if preview.automatedSummaryWarning {
            NoticeBanner(
                text: String(localized: "This is an automated scheduled summary and may include private facts, schedules, or workspace notes. Review every line carefully before sharing. [Agent Sharing]"),
                tone: .caution,
                lineLimit: nil
            )
            .accessibilityIdentifier("agentSharing.preview.automatedSummaryWarning")
        }

        if model.isPreviewEmptyAfterFilter {
            AgentSharingEmptyAfterFilterCard(
                omittedCount: preview.omittedCount,
                omissions: preview.omissions,
                omissionCounts: preview.omissionCounts,
                showTools: model.showTools
            )
        } else {
            Text("This is exactly what people with the link will see. Pictures, attachments, and private context are left out. [Agent Sharing]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("agentSharing.preview.note")

            Text(verbatim: "\(String(localized: "\(preview.selectedCount) messages selected [Agent Sharing]")) · \(String(localized: "\(preview.omittedCount) messages omitted [Agent Sharing]"))")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("agentSharing.preview.counts")

            if !preview.omissions.isEmpty {
                AgentSharingOmissionsBreakdownView(
                    omissions: preview.omissions,
                    counts: preview.omissionCounts,
                    showTools: model.showTools
                )
            }

            if preview.nextCursor != nil {
                if model.loadingOlderPreview {
                    HStack(spacing: Theme.Space.s) {
                        ProgressView()
                        Text("Loading older messages… [Agent Sharing]")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, Theme.Space.s)
                    .accessibilityIdentifier("agentSharing.preview.loadingOlder")
                } else {
                    Button {
                        loadOlder(from: preview)
                    } label: {
                        Text("Load older messages [Agent Sharing]")
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(model.busy)
                    .accessibilityIdentifier("agentSharing.preview.loadOlder")
                }
            }

            LazyVStack(alignment: .leading, spacing: Theme.Space.s) {
                ForEach(preview.messages) { message in
                    AgentSharingMessageCard(message: message, speaker: model.speaker(message.role, label: preview.agentLabel))
                        .id(message.messageID)
                }
            }
            .accessibilityIdentifier("agentSharing.preview.messages")
        }
    }

    private var bottomBar: some View {
        VStack(spacing: Theme.Space.flush) {
            Divider()
            HStack(spacing: Theme.Space.s) {
                Button {
                    dismiss()
                } label: {
                    Text("Close [Agent Sharing]")
                        .lineLimit(1)
                        .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(model.busy)
                .accessibilityIdentifier("agentSharing.preview.dismissButton")

                Button {
                    dismiss()
                    onSave()
                } label: {
                    Text(isEditing
                         ? String(localized: "Save changes [Agent Sharing]")
                         : String(localized: "Create link [Agent Sharing]"))
                        .lineLimit(1)
                        .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(!model.canSubmit)
                .accessibilityIdentifier("agentSharing.preview.saveButton")
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.vertical, Theme.Space.m)
            .background(Theme.groupedPage)
        }
    }

    private func loadOlder(from preview: AgentSharePreview) {
        guard !model.loadingOlderPreview, !model.busy else { return }
        pendingPrependAnchorID = preview.messages.first?.messageID
        Task { await model.morePreview() }
    }
}
