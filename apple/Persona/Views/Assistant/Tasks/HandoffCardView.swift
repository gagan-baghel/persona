import SwiftUI

// A hand-off conversation's write-back as a card in the chat (#5932, docs/assistant/inbox.md "Item actions"): the
// item's summary, the reply or conclusion, and Send / Got It, which confirm the item's suggestion. The item is the one
// home of the request: the card reads it for whether it can still be sent and how it ended, and is not counted in
// Needs you. Mirrors web/src/views/assistant/HandoffCard.tsx.

struct HandoffCardView: View {
    var item: FeedItem
    var card: HandoffCardBody
    var itemID: String
    @State private var editing = false
    @State private var text = ""
    @State private var openRecap = false
    /// Whether the recap runs past its three lines (`ClampMeasure`).
    @State private var recapCut: Set<Int> = []
    /// The item read by id when neither the list nor the history has it (an older, done one).
    @State private var fetched: InboxItem?
    @State private var model: InboxSuggestionModel?
    @State private var senderState = OutboundSenderSelectionState()
    @Environment(\.chatPin) private var pin
    private var inbox: InboxStore { .shared }
    private var tasks: TasksStore { .shared }
    private var pinKey: String { "handoff-card-" + item.id }

    private var inboxItem: InboxItem? {
        inbox.items.first { $0.id == itemID } ?? inbox.history.first { $0.id == itemID } ?? fetched
    }

    /// No later card about the item in this conversation: only the newest says how the item ended.
    private var newest: Bool {
        let last = tasks.feeds[item.conversation]?.last { $0.kind == .inboxSuggestion && $0.ref == itemID }
        return last == nil || last?.id == item.id
    }

    var body: some View {
        let state = HandoffCardState.of(card, conversation: item.conversation, item: inboxItem, newest: newest)
        if state == .live && tasks.isLater(item) {
            laterLine
        } else {
            full(state)
        }
    }

    private func eligibleSenders(for state: HandoffCardState) -> Bool {
        guard state == .live, card.isReply, let it = inboxItem else { return false }
        return OutboundSenderRules.isEligibleInboxItem(it) && (it.suggestion?.changes ?? []).isEmpty
    }

    private func full(_ state: HandoffCardState) -> some View {
        let resolved = state != .live && state != .unknown
        let showSenders = eligibleSenders(for: state)
        let senderTaskKey = "\(itemID)|\(card.version)|\(inboxItem?.manager ?? "")|\(showSenders)|\(OutboundSendersCache.shared.revision)"
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(card.source == "mail" ? Theme.Icon.mail : Theme.Icon.inbox)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(Theme.loop)
                Text([card.title, sourceName].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(Theme.Font.captionStrong).foregroundStyle(.secondary).lineLimit(1)
            }
            if let recap = card.recap, !recap.isEmpty {
                // Unfolding keeps the card's top where it is in the chat (DESIGN_SYSTEM.md 4.7.1), as Edit does.
                Button { toggleInPlace(pin, pinKey, animation: Theme.Motion.state, closing: openRecap) { openRecap.toggle() } } label: {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Summary [Hand-Off Card]").font(Theme.Font.captionStrong).foregroundStyle(.secondary)
                        Text(recap).font(Theme.Font.body).lineLimit(openRecap ? nil : 3).multilineTextAlignment(.leading)
                            .background { ClampMeasure(text: AttributedString(recap), lines: 3, font: Theme.Font.body, cuts: $recapCut) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("handoffCard.recap")
                // A recap cut to three lines says so: the shared Full Text fold (3.10.1 `.full`, #23900).
                if !recapCut.isEmpty || openRecap {
                    FoldToggle(open: openRecap, prefix: "handoffCard.recap") {
                        toggleInPlace(pin, pinKey, animation: Theme.Motion.state, closing: openRecap) { openRecap.toggle() }
                    }
                }
            }
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Label(heading(state), systemImage: icon(state))
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(tint(state))
                    .lineLimit(1)
                if editing && state == .live {
                    TextField(String(localized: "Reply"), text: $text, axis: .vertical)
                        .font(Theme.Font.body)
                        .lineLimit(2...8)
                } else {
                    Text(shown(state))
                        .font(Theme.Font.body)
                        .foregroundStyle(resolved ? .secondary : .primary)
                }
            }
            .padding(Theme.Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(resolved && !sent(state) ? Theme.Fill.well : tint(state).opacity(0.12),
                        in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
            .accessibilityIdentifier("handoffCard.suggestion")
            if let note = card.note, !note.isEmpty, !resolved {
                Text(note).font(Theme.Font.caption).foregroundStyle(.secondary)
            }
            if showSenders {
                OutboundSenderPickerView(selection: senderState, style: .card, forApproval: false, busy: model?.busy != nil) {
                    senderState.select($0)
                }
            }
            if let error = model?.error ?? model?.notice {
                Text(error).font(Theme.Font.caption).foregroundStyle(model?.error != nil ? Theme.danger : .secondary)
            }
            if state == .live, let it = inboxItem, let s = it.suggestion {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Theme.Space.s) { buttons(it, s, showSenders: showSenders) }
                    VStack(spacing: Theme.Space.s) { buttons(it, s, showSenders: showSenders) }
                }
                .disabled(model?.busy != nil)
            }
        }
        .card(padding: Theme.Space.l)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("handoffCard")
        .animation(Theme.Motion.state, value: state)
        .chatPinned(pinKey)
        .task(id: itemID) { await fetchIfMissing() }
        .task(id: senderTaskKey) { await loadSenders(enabled: showSenders) }
    }

    @ViewBuilder private func buttons(_ it: InboxItem, _ s: InboxItem.Suggestion, showSenders: Bool) -> some View {
        Button {
            Task { await confirm(it, s, selectedSender: showSenders ? senderState.effectiveSelected : nil) }
        } label: {
            Text(card.isReply ? String(localized: "Send") : String(localized: "Got It"))
                .lineLimit(1).fixedSize(horizontal: true, vertical: false).frame(maxWidth: .infinity)
        }
        .draftDecisionButton(prominent: true)
        .disabled(showSenders && !senderState.canSend)
        .accessibilityIdentifier("handoffCard.confirm")
        if card.isReply {
            Button {
                if text.isEmpty { text = card.text }
                toggleInPlace(pin, pinKey, animation: Theme.Motion.state, closing: editing) { editing.toggle() }
            } label: {
                Text(editing ? String(localized: "Done [Task Views 9b8ee8]") : String(localized: "Edit [Task Views 928324]"))
                    .lineLimit(1).fixedSize(horizontal: true, vertical: false)
            }
            .draftDecisionButton()
            .accessibilityIdentifier("handoffCard.edit")
        }
        // Later in the ⋯ under Put It Aside (#24224, #24536, as the web's): every write-back the hub offers can be put
        // aside (`offers.actions`).
        CardMoreMenu(id: "handoffCard.more") {
            Section(String(localized: "Put It Aside")) {
                Button { withAnimation(Theme.Motion.state) { tasks.later(item.id) } } label: { Text("Later [Task Views 9d2ca2]") }
            }
        }
    }

    /// Later: one line until it is opened again; the item waits in the Inbox meanwhile.
    private var laterLine: some View {
        Button { withAnimation(Theme.Motion.state) { tasks.unlater(item.id) } } label: {
            Label(String(localized: "Waiting in your Inbox: \(card.title)"), systemImage: Theme.Icon.inbox)
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .padding(.horizontal, Theme.Space.m)
                .padding(.vertical, Theme.Space.xs)
                .background(Theme.Fill.well, in: .capsule)
        }
        .buttonStyle(.plain)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityIdentifier("handoffCard.later")
    }

    private func loadSenders(enabled: Bool) async {
        let scope = "\(itemID)#\(card.version)"
        guard enabled, let it = inboxItem else {
            senderState.update(scopeKey: scope, options: [], defaultSender: nil, loading: false)
            return
        }
        let api = AppModel.shared.api?.manager(AppModel.shared.itemManager(it.manager))
        if let hit = OutboundSenderLoader.cachedInbox(api: api, itemID: it.id, version: card.version) {
            senderState.update(scopeKey: scope, options: hit.options, defaultSender: hit.defaultSender, loading: false)
            return
        }
        let keep = senderState.scopeKey == scope
        senderState.update(scopeKey: scope, options: keep ? senderState.options : [], defaultSender: keep ? senderState.defaultSender : nil, loading: true)
        let response = await OutboundSenderLoader.fetchInbox(api: api, itemID: it.id, version: card.version)
        guard !Task.isCancelled else { return }
        senderState.update(scopeKey: scope, options: response.options, defaultSender: response.defaultSender, loading: false)
    }

    private func confirm(_ it: InboxItem, _ s: InboxItem.Suggestion, selectedSender: String?) async {
        let m = model ?? InboxSuggestionModel.live(itemID, manager: it.manager)
        model = m
        let edited = editing && !text.isEmpty && text != card.text ? text : nil
        if case .done? = await m.confirm(s, text: edited, selectedSender: selectedSender) { editing = false }
    }

    private func fetchIfMissing() async {
        guard inbox.items.first(where: { $0.id == itemID }) == nil, inbox.history.first(where: { $0.id == itemID }) == nil,
              fetched == nil, let api = AppModel.shared.api else { return }
        fetched = try? await api.inboxItem(itemID)
    }

    /// The account it came in on (Feishu, the mail address), else the source's id.
    private var sourceName: String { card.account ?? card.source }

    private func sent(_ state: HandoffCardState) -> Bool {
        if case .sent = state { return true }
        return false
    }

    private func shown(_ state: HandoffCardState) -> String {
        if case .sent(let text) = state { return text }
        return editing && !text.isEmpty ? text : card.text
    }

    private func heading(_ state: HandoffCardState) -> String {
        switch state {
        case .sent: String(localized: "Replied as you")
        case .selfReplied: String(localized: "You replied at the source [Hand-Off Card]")
        case .filed: card.isReply ? String(localized: "Handled; this reply wasn't sent [Hand-Off Card]") : String(localized: "Conclusion · handled [Hand-Off Card]")
        case .replaced: String(localized: "No longer current; nothing was sent [Hand-Off Card]")
        case .live, .unknown: card.isReply ? String(localized: "Reply to \(card.title) as you") : String(localized: "Conclusion [Hand-Off Card]")
        }
    }

    private func icon(_ state: HandoffCardState) -> String {
        switch state {
        case .sent, .selfReplied: Theme.Icon.done
        case .filed, .replaced: Theme.Icon.handledElsewhere
        case .live, .unknown: card.isReply ? Theme.Icon.draftReply : Theme.Icon.concluded
        }
    }

    private func tint(_ state: HandoffCardState) -> Color {
        switch state {
        case .sent: Theme.positive
        case .selfReplied, .filed, .replaced: .secondary
        case .live, .unknown: Theme.accent
        }
    }
}

/// Shared hand-off wrap-up request (#5932): asks the main conversation for the final summary and reply back to the
/// handed-off Inbox item.
private enum HandoffWrapUpRequest {
    @MainActor static func send(_ item: InboxItem) async throws {
        guard let api = AppModel.shared.api?.manager(AppModel.shared.itemManager(item.manager)) else { return }
        _ = try await api.inboxHandoff(
            item.id,
            text: String(localized: "Let's wrap this up: write the final summary and reply back to this Inbox item."),
            clientID: UUID()
        )
    }
}

/// Neutral entry in the main conversation's action bar for open Inbox items handed off to this conversation (#5932).
/// Keeps `InboxStore.shared.items` reads scoped to this child view (P5) and collapses to zero height when empty.
struct WrapUpEntry: View {
    var conversation: String
    var open: Bool
    var toggle: () -> Void
    private var inbox: InboxStore { .shared }

    var body: some View {
        let items = HandoffWrapUp.items(inbox.items, sessionID: conversation)
        if !items.isEmpty || open {
            Button {
                Haptics.tap()
                toggle()
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    ActionBarEntryMark(kind: .dot(Theme.Hue.gray), quiet: items.isEmpty) // the web's grey dot (#26826)
                    Text("Wrap Up [Action Bar]")
                    if let count = CountBadge.text(items.count) { Text(count).monospacedDigit() }
                }
                .dockCapsule(open ? .selected : .plain)
                .background(Theme.pageBackground, in: .capsule)
                .fixedSize()
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(open ? .isSelected : [])
            .accessibilityIdentifier("action-bar.wrap-up")
        }
    }
}

/// Tray opened from `WrapUpEntry` in the action bar's shared tray slot: lists open Inbox items handed off to the main
/// conversation, each with a one-tap Wrap Up action and inline error feedback.
struct WrapUpTray: View {
    var conversation: String
    var close: () -> Void
    @State private var busy: String?
    @State private var error: String?
    private var inbox: InboxStore { .shared }

    var body: some View {
        let items = HandoffWrapUp.items(inbox.items, sessionID: conversation)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Theme.Space.s) {
                Text("Wrap Up [Action Bar]")
                    .font(Theme.Font.sectionHeader)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                Button(action: close) {
                    ThemedIcon(Theme.Icon.close)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                        .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                        .tapTargetFrame()
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Close")
                .accessibilityIdentifier("action-tray.wrap-up.close")
            }
            .padding(.leading, Theme.Space.m)

            if let error {
                Text(error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.bottom, Theme.Space.s)
                    .accessibilityIdentifier("action-tray.wrap-up.error")
            }

            if items.isEmpty {
                Text("Nothing to wrap up [Action Bar]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.bottom, Theme.Space.m)
                    .accessibilityIdentifier("action-tray.wrap-up.empty")
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        ForEach(items) { item in
                            row(item)
                        }
                    }
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.bottom, Theme.Space.m)
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(maxHeight: Theme.Size.box280)
            }
        }
        .surface(in: .rect(cornerRadius: Theme.Radius.panel, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("action-tray.wrap-up")
        .onChange(of: items.isEmpty) { _, empty in if empty { close() } }
    }

    private func row(_ item: InboxItem) -> some View {
        let isBusy = busy == item.id
        return HStack(spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.inbox)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .scaledFrame(width: Theme.Size.markM)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(item.title)
                    .font(Theme.Font.secondaryMedium)
                    .foregroundStyle(.primary)
                    .lineLimit(2)
                Text("Handed off from Inbox [Action Bar]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: Theme.Space.s)
            Button { Task { await wrapUp(item) } } label: {
                Text("Wrap Up [Action Bar]")
                    .lineLimit(1)
                    .fixedSize()
                    .opacity(isBusy ? 0 : 1)
                    .overlay { if isBusy { ProgressView().controlSize(.mini) } }
            }
            .themedButton(prominent: true)
            .disabled(busy != nil)
            .accessibilityLabel(String(localized: "Wrap up: \(item.title)"))
            .accessibilityIdentifier("wrapUp.chip")
        }
        .padding(Theme.Space.m)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
    }

    private func wrapUp(_ item: InboxItem) async {
        guard busy == nil else { return }
        busy = item.id
        error = nil
        defer { busy = nil }
        do {
            try await HandoffWrapUpRequest.send(item)
        } catch {
            self.error = String(localized: "Couldn't ask to wrap up: \(error.localizedDescription)")
        }
    }
}
