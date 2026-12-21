import SwiftUI
#if os(iOS)
import PersonaModuleAPI
#endif

/// What a reply's footer says of the model that wrote it (#26534, `web/src/views/chat/ReplyModel.tsx`,
/// `docs/design/DESIGN_SYSTEM.md` "Reply model label"): all display strings are derived once during chat-line
/// projection (`ModelChanges.markReplyModels`), never inside a SwiftUI `body` (P4).
nonisolated struct ReplyModel: Equatable, Hashable, Sendable {
    /// Raw model ID reported by the transcript or gateway (copied verbatim in the detail sheet).
    var answered: String
    /// Raw model ID picked for this reply, where known.
    var picked: String? = nil
    /// Model ID a `model_switch` notice just before this exchange switched to.
    var switched: String? = nil
    /// True when the answering model differs from the picked model and should show the warning style.
    var off: Bool = false

    /// Precomputed friendly display names (P4: never formatted in SwiftUI `body`).
    var answeredName: String
    var pickedName: String? = nil
    var switchedName: String? = nil
    /// Cleaned picked ID for the detail sheet, omitted when identical to `answered`.
    var pickedDetailID: String? = nil

    init(answered: String, picked: String? = nil, switched: String? = nil, off: Bool = false) {
        self.answered = answered
        self.picked = picked
        self.switched = switched
        self.off = off
        self.answeredName = replyModelName(answered)
        self.pickedName = picked.map(replyModelName)
        self.switchedName = switched.map(replyModelName)
        let cleanPick = ModelNames.cleanRef(picked)
        self.pickedDetailID = (!cleanPick.isEmpty && cleanPick != answered) ? cleanPick : nil
    }
}

/// Pure text and visibility rules for `ReplyModelLabel`, unit-tested independently of views.
nonisolated enum ReplyModelText {
    /// What the label says: the answering model's friendly name, "Switched to …" after a switch,
    /// or "Answered by X (you picked Y)" when the answering model differs from the picked model.
    static func label(_ model: ReplyModel) -> String {
        if model.off, let picked = model.pickedName {
            return String(localized: "Answered by \(model.answeredName) (you picked \(picked)) [Reply Model]")
        }
        if let switched = model.switchedName {
            return String(localized: "Switched to \(switched) [Reply Model]")
        }
        return model.answeredName
    }

    static func accessibilityLabel(_ model: ReplyModel) -> String {
        let shown = label(model)
        return String(localized: "\(shown). Show model details [Reply Model]")
    }

    /// Quiet answering-model labels are suppressed when the reply's cost card already names the model (or while
    /// prices are pending, #28697); switch markers and mismatch warnings stay visible because the card does not say them.
    static func shouldShow(model: ReplyModel, hasCostCard: Bool, usagePending: Bool) -> Bool {
        if model.off || model.switched != nil { return true }
        return !hasCostCard && !usagePending
    }
}

/// Under a finished reply (or under finished work when a reply has no words, #26534): quiet answering model name,
/// "Switched to …" after a `model_switch` notice, or a caution-tinted mismatch banner when the answering model differs
/// from the picked model. Tapping opens `ReplyModelDetailSheet` with the exact reported ID and one-tap Copy.
struct ReplyModelLabel: View, Equatable {
    var model: ReplyModel
    /// Item ID of the assistant reply (for cost-card suppression); nil on work-only exchanges.
    var itemID: String?

    nonisolated static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.model == rhs.model && lhs.itemID == rhs.itemID
    }

    @Environment(\.replyUsage) private var usage
    @Environment(\.replyUsagePending) private var pendingUsage
    #if os(iOS)
    @Environment(\.messagePlacementHub) private var hub
    #endif
    @State private var showDetail = false

    private var showsUsage: Bool {
        #if os(iOS)
        hub?.uiPlacementProjection(in: MessageFooterPlacement.region.id)?
            .deviceVisibility(of: MessageFooterPlacement.turnUsage.id) == nil
        #else
        true
        #endif
    }

    private var visible: Bool {
        let hasCostCard = itemID.flatMap { showsUsage ? usage[$0]?.detail.model : nil } != nil
        let usagePending = itemID.map { showsUsage && pendingUsage.contains($0) } ?? false
        return ReplyModelText.shouldShow(model: model, hasCostCard: hasCostCard, usagePending: usagePending)
    }

    var body: some View {
        if visible {
            let text = ReplyModelText.label(model)
            let aria = ReplyModelText.accessibilityLabel(model)
            Group {
                if model.off {
                    mismatchButton(text: text, aria: aria)
                } else {
                    quietButton(text: text, aria: aria)
                }
            }
            .padding(.top, Theme.Space.s)
            .sheet(isPresented: $showDetail) {
                ReplyModelDetailSheet(model: model)
            }
        }
    }

    private func quietButton(text: String, aria: String) -> some View {
        Button {
            Haptics.tap()
            showDetail = true
        } label: {
            HStack(spacing: Theme.Space.xs) {
                ThemedIcon(model.switched != nil ? Theme.Icon.switchAgents : Theme.Icon.persona)
                    .font(Theme.Font.caption)
                    .accessibilityHidden(true)
                Text(verbatim: text)
                    .font(Theme.Font.caption)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .foregroundStyle(Theme.Reply.secondaryInk)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .tapTargetOutset()
        .accessibilityLabel(aria)
        .accessibilityIdentifier(model.switched != nil ? "chat.replyModel.switched" : "chat.replyModel.quiet")
    }

    private func mismatchButton(text: String, aria: String) -> some View {
        Button {
            Haptics.tap()
            showDetail = true
        } label: {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.sm) {
                ThemedIcon(Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.caution)
                    .accessibilityHidden(true)
                Text(verbatim: text)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.cautionText)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Details [Reply Model]")
                    .font(Theme.Font.labelMedium)
                    .foregroundStyle(Theme.cautionText)
                    .lineLimit(1)
                    .fixedSize()
            }
            .padding(.horizontal, Theme.Space.s)
            .padding(.vertical, Theme.Space.sm)
            .background(Theme.Reply.cautionWash, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(aria)
        .accessibilityIdentifier("chat.replyModel.off")
    }
}

/// Compact detail sheet opened by tapping `ReplyModelLabel` (#26534, `web/src/views/chat/ReplyModelDetail.tsx`):
/// shows the answering model's friendly name and exact provider-reported ID with one-tap Copy, the picked model
/// when known, and an explanation note when the two differ.
struct ReplyModelDetailSheet: View {
    var model: ReplyModel
    @Environment(\.dismiss) private var dismiss
    @State private var copiedID: String?
    @State private var height: CGFloat = 0

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                HStack(spacing: Theme.Space.s) {
                    Text("Model [Assistant View c98e11]")
                        .font(Theme.Font.heading)
                        .foregroundStyle(Theme.primaryText)
                        .lineLimit(1)
                    Spacer(minLength: Theme.Space.s)
                    Button { dismiss() } label: {
                        ThemedIcon(Theme.Icon.close)
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .tapTargetOutset()
                    .accessibilityLabel(String(localized: "Close"))
                    .accessibilityIdentifier("chat.replyModel.detail.close")
                }

                VStack(alignment: .leading, spacing: Theme.Space.m) {
                    modelRow(
                        title: String(localized: "Answered by [Reply Model]"),
                        name: model.answeredName,
                        rawID: model.answered,
                        idIdentifier: "chat.replyModel.detail.answeredID",
                        copyIdentifier: "chat.replyModel.detail.copyAnswered"
                    )
                    if let pickedID = model.pickedDetailID {
                        Divider()
                        modelRow(
                            title: String(localized: "You picked [Reply Model]"),
                            name: model.pickedName ?? pickedID,
                            rawID: pickedID,
                            idIdentifier: "chat.replyModel.detail.pickedID",
                            copyIdentifier: "chat.replyModel.detail.copyPicked"
                        )
                    }
                }
                .padding(Theme.Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.groupedCard, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))

                if model.off {
                    Text("Your provider answered with a different model than the one you picked. This happens when a gateway re-routes a request or falls back to another model. [Reply Model]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(Theme.cautionText)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(Theme.Space.m)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Theme.Reply.cautionWash, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                        .accessibilityIdentifier("chat.replyModel.detail.offNote")
                }
            }
            .padding(Theme.Space.page)
            .onGeometryChange(for: CGFloat.self, of: { $0.size.height.rounded(.up) }) { height = $0 }
        }
        .scrollBounceBehavior(.basedOnSize)
        .themedGroupedPage()
        .presentationDetents(height > 0 ? [.height(height)] : [.medium])
        .presentationDragIndicator(.visible)
        .accessibilityIdentifier("chat.replyModel.detail")
    }

    private func modelRow(title: String, name: String, rawID: String, idIdentifier: String, copyIdentifier: String) -> some View {
        let isCopied = copiedID == rawID
        return VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(title)
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Text(verbatim: name)
                .font(Theme.Font.heading)
                .foregroundStyle(Theme.primaryText)
                .fixedSize(horizontal: false, vertical: true)
            HStack(alignment: .center, spacing: Theme.Space.s) {
                Text(verbatim: rawID)
                    .font(Theme.Font.code)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier(idIdentifier)
                Button {
                    copy(rawID)
                } label: {
                    HStack(spacing: Theme.Space.xs) {
                        ThemedIcon(isCopied ? Theme.Icon.done : Theme.Icon.copy)
                            .font(Theme.Font.caption)
                            .accessibilityHidden(true)
                        Text(isCopied ? String(localized: "Copied [Agent Sharing]") : String(localized: "Copy [Agent Sharing]"))
                            .font(Theme.Font.captionMedium)
                            .lineLimit(1)
                    }
                    .foregroundStyle(isCopied ? Theme.positive : Theme.accent)
                    .padding(.horizontal, Theme.Space.s)
                    .padding(.vertical, Theme.Space.xs)
                    .background(Theme.Fill.chip, in: .capsule)
                }
                .buttonStyle(.plain)
                .tapTargetOutset()
                .accessibilityLabel(String(localized: "Copy model name [Reply Model]"))
                .accessibilityIdentifier(copyIdentifier)
            }
        }
    }

    private func copy(_ rawID: String) {
        UIPasteboard.general.string = rawID
        Haptics.success()
        withAnimation(Theme.Motion.state) { copiedID = rawID }
    }
}
