import SwiftUI

/// Wraps an extension page with a native collaboration host mounted through
/// `.environment(\.extensionConversationHost, host)`.
///
/// - Compact / narrow windows: presents a native `.sheet` with `.fraction(0.6)` and `.large` detents.
/// - Wide regular-width windows (iPad / Mac): presents a side-by-side trailing panel without changing
///   the extension page's structural identity, preserving local edits and scroll position on open/close.
struct ExtensionConversationHostContainer<Content: View>: View {
    @Environment(\.extensionConversationHost) private var externalHost
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var host = ExtensionConversationHostController()
    @State private var detent: PresentationDetent = .fraction(0.6)
    var defaultTitle: String
    @ViewBuilder var content: () -> Content

    var body: some View {
        let usesOwnHost = externalHost == nil
        let showsSidePanel = usesOwnHost && host.isPresentingSidePanel
        let panelWidth = ExtensionConversationLayout.resolvedPanelWidth(for: host.containerWidth)

        HStack(spacing: Theme.Space.flush) {
            content()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .environment(\.extensionConversationHost, externalHost ?? host)

            if showsSidePanel, let visit = host.activeVisit {
                Divider()
                ExtensionConversationSheet(
                    controller: host,
                    visit: visit,
                    mode: .sidePanel,
                    onClose: { host.dismiss() }
                )
                .frame(width: panelWidth)
                .transition(.move(edge: .trailing).combined(with: .opacity))
            }
        }
        .animation(reduceMotion ? nil : Theme.Motion.layout, value: showsSidePanel)
        .onGeometryChange(for: CGFloat.self) { $0.size.width.rounded() } action: { width in
            host.defaultTitle = defaultTitle
            host.updateLayout(horizontalSizeClass: horizontalSizeClass, width: width)
        }
        .onChange(of: horizontalSizeClass, initial: true) { _, next in
            host.defaultTitle = defaultTitle
            host.updateLayout(horizontalSizeClass: next, width: host.containerWidth)
        }
        .onChange(of: defaultTitle, initial: true) { _, next in
            host.defaultTitle = next
        }
        .sheet(
            isPresented: Binding(
                get: { usesOwnHost && host.isPresentingSheet },
                set: { presented in
                    if !presented { host.handleSheetDismiss() }
                }
            ),
            onDismiss: { host.handleSheetDismiss() }
        ) {
            if let visit = host.activeVisit {
                ExtensionConversationSheet(
                    controller: host,
                    visit: visit,
                    mode: .sheet,
                    onClose: { host.dismiss() }
                )
                .presentationDetents([.fraction(0.6), .large], selection: $detent)
                .presentationDragIndicator(.visible)
                .presentationBackgroundInteraction(.enabled(upThrough: .fraction(0.6)))
            }
        }
    }
}

/// Platform-shared native collaboration surface for extension discussions.
/// Reuses `ChatView` independently for verified bound conversations without inheriting
/// `SideSessions` parent-child permission semantics, and presents an everyday-user
/// collapsible context summary and five plain-language states.
struct ExtensionConversationSheet: View {
    @Bindable var controller: ExtensionConversationHostController
    let visit: ExtensionConversation
    let mode: ExtensionConversationLayoutMode
    var onClose: () -> Void
    /// Optional chat container builder for deterministic SwiftUI tests; defaults to native `ChatView`.
    var embeddedChat: ((SessionKey, String) -> AnyView)? = nil

    @Environment(\.shellRailEdge) private var railEdge
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var scopeExpanded = false

    var body: some View {
        let state = controller.displayState
        Group {
            if mode == .sheet {
                NavigationStack {
                    surfaceContent(state)
                        .navigationBarTitleDisplayMode(.inline)
                        .toolbar {
                            SheetClose(id: "ext-collab-close") { onClose() }
                            ToolbarItem(placement: .principal) {
                                headerTitleView(state)
                            }
                            if state.canOpenFull {
                                ToolbarItem(placement: .topBarTrailing) {
                                    Button {
                                        Haptics.tap()
                                        Task { await controller.openFullConversation() }
                                    } label: {
                                        ToolbarIcon(Theme.Icon.enlarge)
                                    }
                                    .accessibilityLabel(String(localized: "Open full conversation [Extension Collaboration]"))
                                    .accessibilityIdentifier("ext-collab-open-full")
                                }
                            }
                        }
                }
            } else {
                VStack(spacing: Theme.Space.flush) {
                    sidePanelHeader(state)
                    Divider()
                    surfaceContent(state)
                }
            }
        }
        .background(Theme.pageBackground)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("ext-collab-container")
    }

    private func headerTitleView(_ state: ExtensionConversationDisplayState) -> some View {
        VStack(spacing: Theme.Space.xxs) {
            Text(state.headerTitle)
                .font(Theme.Font.heading)
                .foregroundStyle(.primary)
                .lineLimit(1)
            if let subtitle = state.subtitle {
                Text(subtitle)
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func sidePanelHeader(_ state: ExtensionConversationDisplayState) -> some View {
        HStack(spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.conversation)
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(Theme.accent)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(state.headerTitle)
                    .font(Theme.Font.heading)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                if let subtitle = state.subtitle {
                    Text(subtitle)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: Theme.Space.s)
            if state.canOpenFull {
                Button {
                    Haptics.tap()
                    Task { await controller.openFullConversation() }
                } label: {
                    ThemedIcon(Theme.Icon.enlarge)
                        .font(Theme.Font.secondaryStrong)
                        .scaledFrame(width: Theme.Size.well, height: Theme.Size.well)
                }
                .themedButton()
                .clipShape(.circle)
                .accessibilityLabel(String(localized: "Open full conversation [Extension Collaboration]"))
                .accessibilityIdentifier("ext-collab-open-full")
            }
            Button {
                Haptics.tap()
                onClose()
            } label: {
                ThemedIcon(Theme.Icon.close)
                    .font(Theme.Font.secondaryStrong)
                    .scaledFrame(width: Theme.Size.well, height: Theme.Size.well)
            }
            .themedButton()
            .clipShape(.circle)
            .keyboardShortcut(.cancelAction)
            .accessibilityLabel(String(localized: "Close"))
            .accessibilityIdentifier("ext-collab-close")
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func surfaceContent(_ state: ExtensionConversationDisplayState) -> some View {
        VStack(spacing: Theme.Space.flush) {
            ExtensionConversationScopeBar(
                context: controller.contextSummary,
                titleShownInHeader: state.titleShownInHeader,
                expanded: $scopeExpanded
            )

            if let verifiedKey = state.verifiedSessionKey, state.showsEmbeddedChat {
                if state.binding.showsArchivedBanner {
                    archivedBanner(state)
                }
                embeddedChatContainer(key: verifiedKey, manager: visit.origin.owner.manager)
            } else if state.verifyingSession {
                VStack(spacing: Theme.Space.m) {
                    ProgressView()
                    Text("Loading… [Personal Agent Session View 4927a5]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .accessibilityIdentifier("ext-collab-loading")
            } else {
                ScrollView {
                    VStack(spacing: Theme.Space.l) {
                        switch state.binding {
                        case .unbound:
                            unboundStage(state)
                        case .invalidated:
                            invalidatedCard(state)
                        case .unsupported:
                            unsupportedCard(state)
                        case .active, .archived:
                            // Bound states await verification or transition to invalidated on mismatch.
                            EmptyView()
                        }
                    }
                    .padding(.horizontal, Theme.Space.page)
                    .padding(.vertical, Theme.Space.xl)
                    .frame(maxWidth: .infinity)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)

                if state.binding.showsDraftDock {
                    draftDock(state)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder
    private func embeddedChatContainer(key: SessionKey, manager: String) -> some View {
        Group {
            if let embeddedChat {
                embeddedChat(key, manager)
            } else {
                ChatView(key: key, style: .assistant, itemManager: manager)
                    .id(key)
                    .environment(\.shellChat, false)
                    .environment(\.shell, nil)
                    .environment(\.assistantTopExtra, -AssistantTopBar.room(railEdge))
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityIdentifier("ext-collab-embedded-chat")
    }

    // MARK: - Five-State Views

    private func archivedBanner(_ state: ExtensionConversationDisplayState) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .center, spacing: Theme.Space.m) {
                archivedBannerCopy
                Spacer(minLength: Theme.Space.s)
                startNewButton(state, prominent: false)
            }
            if let feedback = state.feedback {
                ExtensionConversationFeedbackBanner(feedback: feedback)
            }
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.well)
        .overlay(alignment: .bottom) { Divider() }
        .accessibilityIdentifier("ext-collab-state-archived")
    }

    private var archivedBannerCopy: some View {
        HStack(alignment: .top, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.archive)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text("This discussion is archived. You can continue reading its history. [Extension Collaboration]")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func unboundStage(_ state: ExtensionConversationDisplayState) -> some View {
        VStack(spacing: Theme.Space.l) {
            stateMedallion(symbol: Theme.Icon.conversation, ink: Theme.accent, wash: Theme.accentTint)

            VStack(spacing: Theme.Space.s) {
                Text("Start a discussion about this content [Extension Collaboration]")
                    .font(Theme.Font.heading)
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Write a question or describe what you'd like to refine. Nothing is sent until you choose to send it. [Extension Collaboration]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: Theme.Size.box380)

            if let suggestion = state.binding.suggestedPrompt {
                Button {
                    Haptics.selection()
                    controller.useSuggestedPrompt(suggestion)
                } label: {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        HStack(spacing: Theme.Space.s) {
                            Text("Suggested starter [Extension Collaboration]")
                                .font(Theme.Font.labelStrong)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            Spacer(minLength: Theme.Space.s)
                            Text("Use in draft [Extension Collaboration]")
                                .font(Theme.Font.labelStrong)
                                .foregroundStyle(Theme.accent)
                                .lineLimit(1)
                        }
                        Text(suggestion)
                            .font(Theme.Font.body)
                            .foregroundStyle(.primary)
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .card()
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("ext-collab-suggestion")
            }
        }
        .frame(maxWidth: .infinity)
        .accessibilityIdentifier("ext-collab-state-unbound")
    }

    private func invalidatedCard(_ state: ExtensionConversationDisplayState) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.l) {
            HStack(alignment: .top, spacing: Theme.Space.m) {
                stateMedallion(symbol: Theme.Icon.link, ink: Theme.caution, wash: Theme.softTint(Theme.caution))
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text("Discussion link needs an update [Extension Collaboration]")
                        .font(Theme.Font.heading)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    Text("This item changed or the previous link expired. Your draft is safely kept below. [Extension Collaboration]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let reason = state.binding.reasonText {
                        Text(reason)
                            .font(Theme.Font.caption)
                            .foregroundStyle(Theme.cautionText)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }

            StackingButtonRow {
                Button {
                    Haptics.tap()
                    Task { await controller.reconnect() }
                } label: {
                    actionButtonLabel(
                        title: String(localized: "Reconnect [Extension Collaboration]"),
                        busy: state.busyAction == .reconnect,
                        prominent: true
                    )
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(state.busyAction != nil)
                .accessibilityIdentifier("ext-collab-reconnect")

                startNewButton(state, prominent: false, fullWidth: true)
            }

            if let feedback = state.feedback {
                ExtensionConversationFeedbackBanner(feedback: feedback)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
        .accessibilityIdentifier("ext-collab-state-invalidated")
    }

    private func unsupportedCard(_ state: ExtensionConversationDisplayState) -> some View {
        let isError = state.binding.isErrorVariant
        return VStack(alignment: .leading, spacing: Theme.Space.l) {
            HStack(alignment: .top, spacing: Theme.Space.m) {
                stateMedallion(
                    symbol: isError ? Theme.Icon.error : Theme.Icon.info,
                    ink: isError ? Theme.danger : Color.secondary,
                    wash: isError ? Theme.softTint(Theme.danger) : Theme.Fill.chip
                )
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(
                        isError
                            ? String(localized: "Couldn't load this discussion [Extension Collaboration]")
                            : String(localized: "Live discussion isn't available here yet [Extension Collaboration]")
                    )
                    .font(Theme.Font.heading)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)

                    Text(
                        state.binding.reasonText
                            ?? String(localized: "Draft only. You can't send messages here yet. Leaving this page clears the draft. [Extension Collaboration]")
                    )
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }

            StackingButtonRow {
                Button {
                    Haptics.tap()
                    Task { await controller.retry() }
                } label: {
                    actionButtonLabel(
                        title: String(localized: "Try again"),
                        busy: state.busyAction == .retry,
                        prominent: false
                    )
                    .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(state.busyAction != nil)
                .accessibilityIdentifier("ext-collab-retry")
            }

            if let feedback = state.feedback {
                ExtensionConversationFeedbackBanner(feedback: feedback)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
        .accessibilityIdentifier("ext-collab-state-unsupported")
    }

    private func startNewButton(_ state: ExtensionConversationDisplayState, prominent: Bool, fullWidth: Bool = false) -> some View {
        Button {
            Haptics.tap()
            Task { await controller.startNew() }
        } label: {
            actionButtonLabel(
                title: String(localized: "Start new discussion [Extension Collaboration]"),
                busy: state.busyAction == .startNew,
                prominent: prominent
            )
            .frame(maxWidth: fullWidth ? .infinity : nil)
        }
        .themedButton(prominent: prominent)
        .disabled(state.busyAction != nil)
        .accessibilityIdentifier("ext-collab-start-new")
    }

    private func actionButtonLabel(title: String, busy: Bool, prominent: Bool) -> some View {
        HStack(spacing: Theme.Space.xs) {
            if busy {
                ProgressView()
                    .controlSize(.small)
                    .tint(prominent ? Theme.onSolid : Theme.accent)
            }
            Text(title).buttonLabelLine()
        }
    }

    private func stateMedallion(symbol: String, ink: Color, wash: Color) -> some View {
        ThemedIcon(symbol)
            .font(Theme.Font.heading)
            .foregroundStyle(ink)
            .scaledFrame(width: Theme.Size.avatar, height: Theme.Size.avatar)
            .background(wash, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .accessibilityHidden(true)
    }

    // MARK: - Bottom Draft Dock

    private func draftDock(_ state: ExtensionConversationDisplayState) -> some View {
        let draftBinding = Binding(
            get: { visit.isCurrent ? visit.draft : "" },
            set: { controller.setDraft($0) }
        )
        return VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Divider()
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if state.binding.showsSendAction, let feedback = state.feedback {
                    ExtensionConversationFeedbackBanner(feedback: feedback)
                }

                if state.binding.showsDraftPreservedNotice {
                    HStack(spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.edit)
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                        Text("Your draft is preserved below. [Extension Collaboration]")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityIdentifier("ext-collab-draft-preserved")
                }

                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    TextField(
                        String(localized: "Write your question or notes… [Extension Collaboration]"),
                        text: draftBinding,
                        axis: .vertical
                    )
                    .font(Theme.Font.body)
                    .lineLimit(3...6)
                    .textFieldStyle(.plain)
                    .disabled(state.busyAction == .sendDraft)
                    .accessibilityLabel(String(localized: "Message draft [Extension Collaboration]"))
                    .accessibilityIdentifier("ext-collab-draft-input")

                    if state.binding.showsSendAction {
                        HStack(alignment: .center, spacing: Theme.Space.s) {
                            draftStatusLabel(state)
                            Spacer(minLength: Theme.Space.s)
                            sendDraftButton(state)
                        }
                    }
                }
                .card()
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.vertical, Theme.Space.m)
        }
        .background(Theme.pageBackground)
        .accessibilityIdentifier("ext-collab-dock")
    }

    private func draftStatusLabel(_ state: ExtensionConversationDisplayState) -> some View {
        Text(
            state.canSendDraft
                ? String(localized: "Draft stays saved while you remain on this page. [Extension Collaboration]")
                : String(localized: "Draft saved locally; sending isn't connected yet. [Extension Collaboration]")
        )
        .font(Theme.Font.label)
        .foregroundStyle(.secondary)
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityIdentifier("ext-collab-draft-status")
    }

    private func sendDraftButton(_ state: ExtensionConversationDisplayState) -> some View {
        Button {
            Haptics.tap()
            Task { await controller.sendDraft() }
        } label: {
            actionButtonLabel(title: String(localized: "Send"), busy: state.busyAction == .sendDraft, prominent: true)
        }
        .themedButton(prominent: true)
        .disabled(!state.canSubmitDraft)
        .accessibilityIdentifier("ext-collab-send")
    }
}

/// Collapsible everyday-user context boundary summary bar ("Only accesses selected content").
private struct ExtensionConversationScopeBar: View {
    var context: ExtensionConversationContextSummary?
    var titleShownInHeader: Bool
    @Binding var expanded: Bool

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var summaryLine: String {
        let selectedOnly = String(localized: "Only accesses selected content [Extension Collaboration]")
        if !titleShownInHeader, let title = context?.trimmedTitle {
            return "\(title) · \(selectedOnly)"
        }
        return selectedOnly
    }

    private var includedItems: [String] {
        let items = context?.included.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty } ?? []
        return items.isEmpty ? [String(localized: "Selected content from this page [Extension Collaboration]")] : items
    }

    private var excludedItems: [String] {
        let items = context?.excluded.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty } ?? []
        return items.isEmpty ? [String(localized: "Other pages and unselected notes [Extension Collaboration]")] : items
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Button {
                Haptics.selection()
                withAnimation(reduceMotion ? nil : Theme.Motion.standard) {
                    expanded.toggle()
                }
            } label: {
                HStack(alignment: .center, spacing: Theme.Space.s) {
                    summaryContent
                    Spacer(minLength: Theme.Space.s)
                    DisclosureLabel(kind: .details, open: expanded, tint: .secondary)
                }
                .padding(.horizontal, Theme.Space.page)
                .padding(.vertical, Theme.Space.s)
                .frame(maxWidth: .infinity, minHeight: Theme.Size.tapTarget, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Discussion context [Extension Collaboration]"))
            .accessibilityValue(expanded ? String(localized: "Expanded") : String(localized: "Collapsed [Readiness Card ee6046]"))
            .accessibilityIdentifier("ext-collab-scope-toggle")

            if expanded {
                VStack(alignment: .leading, spacing: Theme.Space.m) {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        Text("Shared here [Extension Collaboration]")
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(.secondary)
                        FlowLayoutRow(spacing: Theme.Space.sm) {
                            ForEach(Array(includedItems.enumerated()), id: \.offset) { _, item in
                                Chip(text: item, look: .tint(Theme.accent), shrinks: true)
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        Text("Not shared [Extension Collaboration]")
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(.secondary)
                        FlowLayoutRow(spacing: Theme.Space.sm) {
                            ForEach(Array(excludedItems.enumerated()), id: \.offset) { _, item in
                                Chip(text: item, look: .neutral, shrinks: true)
                            }
                        }
                    }

                    Text("Closing this panel keeps your page unchanged and never sends anything automatically. [Extension Collaboration]")
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(.horizontal, Theme.Space.page)
                .padding(.bottom, Theme.Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                .transition(.opacity)
                .accessibilityIdentifier("ext-collab-scope-details")
            }

            Divider()
        }
        .background(Theme.Fill.well)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("ext-collab-scope")
    }

    private var summaryContent: some View {
        HStack(alignment: .center, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.permissions)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(Theme.accent)
                .accessibilityHidden(true)
            Text(summaryLine)
                .font(Theme.Font.captionMedium)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

private struct ExtensionConversationFeedbackBanner: View {
    let feedback: ExtensionConversationFeedback

    var body: some View {
        let isError = feedback.tone == .error
        HStack(alignment: .top, spacing: Theme.Space.s) {
            ThemedIcon(isError ? Theme.Icon.error : Theme.Icon.info)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(isError ? Theme.danger : Theme.accent)
                .accessibilityHidden(true)
            Text(feedback.message)
                .font(Theme.Font.caption)
                .foregroundStyle(isError ? Theme.danger : Color.primary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            isError ? Theme.softTint(Theme.danger) : Theme.accentTint,
            in: .rect(cornerRadius: Theme.Radius.control, style: .continuous)
        )
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("ext-collab-feedback")
    }
}
