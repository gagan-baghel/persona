import PersonaWire
import SwiftUI

/// Reusable outbound sender selector for permission cards, inbox suggestions/replies, and messaging composers.
/// Enforces Non-Auto-Promotion: displays both available and disabled identities with their scope and reasons,
/// never silently selects an alternate or personal sender, and highlights personal-send cues explicitly.
struct OutboundSenderPickerView: View {
    enum Style {
        case card
        case compact
    }

    var selection: OutboundSenderSelectionState
    var style: Style = .card
    var forApproval: Bool = false
    var busy: Bool = false
    var onSelect: (String) -> Void

    var body: some View {
        if selection.loading && !selection.hasOptions {
            HStack(spacing: Theme.Space.xs) {
                ProgressView().controlSize(.mini)
                Text("Checking available senders…")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
            .accessibilityIdentifier("outbound-sender.loading")
        } else if selection.hasOptions {
            VStack(alignment: .leading, spacing: style == .compact ? Theme.Space.xs : Theme.Space.sm) {
                if style == .card {
                    Text("Send as")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        ForEach(selection.options) { option in
                            cardOptionRow(option)
                        }
                    }
                } else {
                    HStack(spacing: Theme.Space.xs) {
                        Text("Send as")
                            .font(Theme.Font.labelMedium)
                            .foregroundStyle(.secondary)
                            .fixedSize()
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: Theme.Space.xs) {
                                ForEach(selection.options) { option in
                                    compactOptionChip(option)
                                }
                            }
                        }
                    }
                }
                if selection.showsPersonalSendCue {
                    personalCue(hint: selection.selected?.hint)
                } else if let selected = selection.selected, selected.isAvailable,
                          let hint = selected.hint?.trimmingCharacters(in: .whitespacesAndNewlines), !hint.isEmpty {
                    Label(hint, systemImage: Theme.Icon.info)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let blocking = selection.blockingHint(forApproval: forApproval) {
                    Label(blocking, systemImage: Theme.Icon.error)
                        .font(Theme.Font.caption)
                        .foregroundStyle(selection.allDisabled ? Theme.danger : Theme.caution)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("outbound-sender.blocking")
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("outbound-sender.picker")
        }
    }

    private func cardOptionRow(_ option: SenderOption) -> some View {
        let selected = selection.selectedKey == option.key
        let disabled = option.isDisabled || busy
        let scope = OutboundSenderRules.chatScopeLabel(option.chatScope)
        return Button {
            guard option.isAvailable, !busy else { return }
            Haptics.tap()
            onSelect(option.key)
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                ThemedIcon(selected ? Theme.Icon.successFilled : Theme.Icon.unchecked)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(option.isDisabled ? Color.secondary.opacity(0.6) : (selected ? Theme.accent : .secondary))
                    .padding(.top, Theme.Space.xxs)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    HStack(spacing: Theme.Space.xs) {
                        Text(option.label)
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(option.isDisabled ? .secondary : .primary)
                            .multilineTextAlignment(.leading)
                        if let scope {
                            Text(scope)
                                .font(Theme.Font.label)
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, Theme.Space.sm)
                                .padding(.vertical, Theme.Space.xxs)
                                .background(Theme.Fill.chip, in: .capsule)
                        }
                        if option.isDisabled {
                            Text("Unavailable")
                                .font(Theme.Font.label)
                                .foregroundStyle(Theme.caution)
                                .padding(.horizontal, Theme.Space.sm)
                                .padding(.vertical, Theme.Space.xxs)
                                .background(Theme.caution.opacity(0.14), in: .capsule)
                        }
                    }
                    if let detail = option.detail?.trimmingCharacters(in: .whitespacesAndNewlines), !detail.isEmpty {
                        Text(detail)
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if option.isDisabled, let reason = option.unavailableReason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty {
                        Text(reason)
                            .font(Theme.Font.caption)
                            .foregroundStyle(Theme.caution)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                selected && option.isAvailable ? Theme.accentTint : Theme.Fill.well,
                in: .rect(cornerRadius: Theme.Radius.control, style: .continuous)
            )
            .overlay {
                if selected && option.isAvailable {
                    RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous)
                        .strokeBorder(Theme.accent.opacity(0.45), lineWidth: Theme.Size.line)
                }
            }
            .opacity(option.isDisabled ? 0.65 : 1)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("outbound-sender.option.\(option.key)")
    }

    private func compactOptionChip(_ option: SenderOption) -> some View {
        let selected = selection.selectedKey == option.key
        return Button {
            guard option.isAvailable, !busy else { return }
            Haptics.tap()
            onSelect(option.key)
        } label: {
            HStack(spacing: Theme.Space.xs) {
                ThemedIcon(option.isUserIdentity ? Theme.Icon.person : Theme.Icon.ai)
                    .font(Theme.Font.label)
                Text(option.label)
                    .font(Theme.Font.labelMedium)
                    .lineLimit(1)
                if option.isDisabled {
                    Text("Unavailable")
                        .font(Theme.Font.label)
                        .foregroundStyle(Theme.caution)
                }
            }
            .foregroundStyle(option.isDisabled ? .secondary : (selected ? Theme.accent : .primary))
            .padding(.horizontal, Theme.Space.s)
            .padding(.vertical, Theme.Space.xs)
            .background(
                selected && option.isAvailable ? Theme.accentTint : Theme.Fill.chip,
                in: .capsule
            )
            .overlay {
                if selected && option.isAvailable {
                    Capsule().strokeBorder(Theme.accent.opacity(0.45), lineWidth: Theme.Size.line)
                }
            }
            .opacity(option.isDisabled ? 0.6 : 1)
        }
        .buttonStyle(.plain)
        .disabled(option.isDisabled || busy)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("outbound-sender.chip.\(option.key)")
    }

    private func personalCue(hint: String?) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            Label("This will send the message or reply as you.", systemImage: Theme.Icon.person)
                .font(Theme.Font.captionMedium)
                .foregroundStyle(Theme.caution)
                .fixedSize(horizontal: false, vertical: true)
            if let hint = hint?.trimmingCharacters(in: .whitespacesAndNewlines), !hint.isEmpty {
                Text(hint)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.caution.opacity(0.1), in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityIdentifier("outbound-sender.personal-cue")
    }
}

/// Interactive permission form for `IxPermission` cards carrying `sender_options`, `editable_text`, or voice-lint diagnostics.
/// Used across both Plain and BeautifulUI styles so voice-lint warnings, sender picking, Non-Auto-Promotion, inline editing,
/// edit reasons, deny-with-reason, and Always hiding work identically on every surface.
struct OutboundPermissionForm: View {
    @Environment(AppModel.self) private var model
    var interaction: Interaction

    @State private var draft: PermissionApprovalDraft
    @FocusState private var denyFieldFocused: Bool
    @FocusState private var textEditorFocused: Bool

    init(interaction: Interaction) {
        self.interaction = interaction
        _draft = State(initialValue: PermissionApprovalDraft(interaction: interaction))
    }

    private var busy: Bool {
        model.answerProgress(interaction.uid) == .sending || model.isAnswering(interaction.uid)
    }

    private var answerError: String? {
        model.answerFailure(interaction.uid)
    }

    private var allowTitle: String {
        interaction.agentName == nil
            ? String(localized: "Allow [Notification Actions ce7ef2]")
            : String(localized: "Approve [Interaction Views 905819]")
    }

    var body: some View {
        let tool = interaction.toolDisplayName ?? String(localized: "Tool")
        CardForm {
            VoiceLintBannerView(
                report: draft.lintReport,
                acked: $draft.ackHardBlocks,
                edited: draft.textChanged,
                disabled: busy
            )
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(ToolPresentation.symbol(interaction.toolName ?? "")).foregroundStyle(Theme.accent)
                Text(tool).font(Theme.Font.secondaryStrong)
            }
            if let reason = interaction.reason, !reason.isEmpty {
                Text(reason)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let diff = PermissionDiff(interaction) {
                PermissionDiffView(diff: diff, key: interaction.id)
            } else if interaction.format == "markdown" {
                CardMarkdown(text: interaction.permissionSubject ?? "", title: tool)
            } else if let subject = interaction.permissionSubject, !subject.isEmpty {
                CardCode(text: subject, title: tool, id: "permission-command")
            }
            if draft.hasEditableText {
                editableTextSection
            }
            if interaction.hasSenderOptions {
                OutboundSenderPickerView(
                    selection: draft.senderSelection,
                    style: .card,
                    forApproval: true,
                    busy: busy,
                    onSelect: { draft.senderSelection.select($0) }
                )
            }
            if draft.showsEditReasonChips {
                VoiceLintEditReasonChipsView(
                    selected: $draft.editReason,
                    disabled: busy
                )
            }
            if let answerError {
                Label(answerError, systemImage: Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("permission.answer-error")
            }
        } answers: {
            answers
        }
        .onChange(of: interaction) { _, updated in
            draft.sync(with: updated)
        }
    }

    @ViewBuilder private var editableTextSection: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.s) {
                Text("Message text")
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.secondary)
                if draft.textChanged {
                    Text("Edited")
                        .font(Theme.Font.label)
                        .foregroundStyle(Theme.accent)
                        .padding(.horizontal, Theme.Space.sm)
                        .padding(.vertical, Theme.Space.xxs)
                        .background(Theme.accentTint, in: .capsule)
                }
                Spacer(minLength: 0)
                if draft.textChanged {
                    Button("Reset [Permission Edit]") {
                        draft.editedText = draft.originalEditableText ?? ""
                    }
                    .font(Theme.Font.caption)
                    .disabled(busy)
                }
                Button(draft.editingText ? String(localized: "Done [Task Views 9b8ee8]") : String(localized: "Edit [Task Views 928324]")) {
                    withAnimation(Theme.Motion.standard) {
                        draft.editingText.toggle()
                    }
                    textEditorFocused = draft.editingText
                }
                .font(Theme.Font.captionMedium)
                .disabled(busy)
                .accessibilityIdentifier("permission.edit-text.toggle")
            }
            if draft.editingText {
                TextField(String(localized: "Edit message before allowing"), text: $draft.editedText, axis: .vertical)
                    .font(Theme.Font.secondary)
                    .lineLimit(2...8)
                    .focused($textEditorFocused)
                    .padding(Theme.Space.s)
                    .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .disabled(busy)
                    .accessibilityIdentifier("permission.edit-text.field")
            } else {
                Text(draft.editedText)
                    .font(Theme.Font.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(Theme.Space.s)
                    .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
            }
            if draft.editedTextEmpty {
                Label("Message text can't be empty.", systemImage: Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
            }
        }
    }

    @ViewBuilder private var answers: some View {
        HStack {
            Button {
                denyFieldFocused = false
                textEditorFocused = false
                let resolution = draft.denyResolution()
                Task { await model.resolve(interaction, resolution) }
            } label: {
                Text("Deny").lineLimit(1).minimumScaleFactor(0.8).frame(maxWidth: .infinity)
            }
            .themedButton()
            .disabled(busy)
            .accessibilityIdentifier("permission.outbound.deny")

            Button {
                denyFieldFocused = false
                textEditorFocused = false
                guard let resolution = draft.allowResolution(always: false, for: interaction, baseOffersAlways: interaction.offersAlways) else { return }
                Task { await model.resolve(interaction, resolution) }
            } label: {
                Text(allowTitle).lineLimit(1).minimumScaleFactor(0.8).frame(maxWidth: .infinity)
            }
            .themedButton(prominent: true)
            .disabled(!draft.canAllow || busy)
            .accessibilityIdentifier("permission.outbound.allow")
        }
        .controlSize(.large)

        if let phrase = interaction.ownerApprovalPhrase {
            Button {
                guard draft.canUseOwnerApprovalPhrase(for: interaction) else { return }
                Task { await model.resolve(interaction, Resolution(allow: true, ownerApprovalPhrase: phrase)) }
            } label: {
                Text(ownerApprovalReplyLabel(phrase))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
                    .frame(maxWidth: .infinity)
            }
            .themedButton()
            .disabled(!draft.canUseOwnerApprovalPhrase(for: interaction) || busy)
            .accessibilityIdentifier("owner-approval-exact-reply")
        }

        if draft.offersAlways(for: interaction, baseOffersAlways: interaction.offersAlways) {
            Button {
                guard let resolution = draft.allowResolution(always: true, for: interaction, baseOffersAlways: interaction.offersAlways) else { return }
                Task { await model.resolve(interaction, resolution) }
            } label: {
                Text(interaction.agentName == nil ? String(localized: "Always Allow in Session") : String(localized: "Always Approve"))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
                    .frame(maxWidth: .infinity)
            }
            .font(Theme.Font.caption)
            .disabled(busy)
            if let scope = interaction.alwaysScopeDetail {
                Text(scope).font(Theme.Font.caption).foregroundStyle(.secondary)
            }
        }

        denyReasonRow
    }

    @ViewBuilder private var denyReasonRow: some View {
        if draft.showingDenyReason {
            HStack(alignment: .center, spacing: Theme.Space.m) {
                TextField(String(localized: "Explain why you're denying…"), text: $draft.denyReason, axis: .vertical)
                    .lineLimit(1...4)
                    .focused($denyFieldFocused)
                    .disabled(busy)
                    .accessibilityIdentifier("permission.outbound.deny-reason")
                if draft.hasDenyReason {
                    Button {
                        denyFieldFocused = false
                        let resolution = draft.denyResolution()
                        Task { await model.resolve(interaction, resolution) }
                    } label: {
                        ThemedIcon(Theme.Icon.send)
                            .font(Theme.Font.labelHeavy)
                            .foregroundStyle(.white)
                            .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                            .background(Theme.accent, in: .circle)
                    }
                    .buttonStyle(.plain)
                    .disabled(busy)
                    .accessibilityLabel("Deny and send reason")
                }
            }
            .padding(.horizontal, Theme.Space.l)
            .padding(.vertical, Theme.Space.m)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        } else {
            Button {
                withAnimation(Theme.Motion.standard) { draft.showingDenyReason = true }
                denyFieldFocused = true
            } label: {
                Text("Deny and Explain…").lineLimit(1)
            }
            .font(Theme.Font.caption)
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity)
            .disabled(busy)
            .accessibilityIdentifier("permission.outbound.deny-explain")
        }
    }
}

/// Shared cache-backed `/senders` fetch helpers for Inbox and Messaging SwiftUI views.
@MainActor enum OutboundSenderLoader {
    static func cachedInbox(api: APIClient?, itemID: String, version: Int? = nil) -> OutboundSendersResponse? {
        guard let api else { return nil }
        let key = OutboundSendersCache.inboxKey(scope: api.outboundSenderScope, itemID: itemID, version: version)
        return OutboundSendersCache.shared.cached(for: key)
    }

    static func fetchInbox(api: APIClient?, itemID: String, version: Int? = nil) async -> OutboundSendersResponse {
        guard let api else { return OutboundSendersResponse() }
        let key = OutboundSendersCache.inboxKey(scope: api.outboundSenderScope, itemID: itemID, version: version)
        return (try? await OutboundSendersCache.shared.load(key: key) {
            try await api.inboxSenders(itemID, version: version)
        }) ?? OutboundSendersResponse()
    }

    static func cachedMessaging(api: APIClient?, source: String, conversationID: String, replyTo: String? = nil, thread: Bool = false) -> OutboundSendersResponse? {
        guard let api else { return nil }
        let key = OutboundSendersCache.messagingKey(scope: api.outboundSenderScope, source: source, conversationID: conversationID,
                                                    account: api.messagingAccount, replyTo: replyTo, thread: thread)
        return OutboundSendersCache.shared.cached(for: key)
    }

    static func fetchMessaging(api: APIClient?, source: String, conversationID: String, replyTo: String? = nil, thread: Bool = false) async -> OutboundSendersResponse {
        guard let api else { return OutboundSendersResponse() }
        let key = OutboundSendersCache.messagingKey(scope: api.outboundSenderScope, source: source, conversationID: conversationID,
                                                    account: api.messagingAccount, replyTo: replyTo, thread: thread)
        return (try? await OutboundSendersCache.shared.load(key: key) {
            try await api.messagingSenders(source, conversationID, replyTo: replyTo, thread: thread)
        }) ?? OutboundSendersResponse()
    }
}
