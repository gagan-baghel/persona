import PersonaKit
import SwiftUI

/// A queued message moved one place (#6088): the `keep` of `/queue` that re-queues them in the new order.
nonisolated enum QueueOrder {
    /// The original indexes in their new order with the one at `index` moved `step` places (-1 up, 1 down); nil when
    /// that is past either end.
    static func moved(count: Int, index: Int, by step: Int) -> [Int]? {
        let to = index + step
        guard step != 0, (0..<count).contains(index), (0..<count).contains(to) else { return nil }
        var order = Array(0..<count)
        order.remove(at: index)
        order.insert(index, at: to)
        return order
    }
}

/// Normalized delivery-unconfirmed state for a session's own queued rows (#31848, #32222).
nonisolated struct QueueUnconfirmedState: Equatable, Sendable {
    let positions: Set<Int>
    let ownCount: Int

    init(own: Int, positions: Set<Int>) {
        let clampedOwn = max(own, 0)
        self.ownCount = clampedOwn
        self.positions = positions.filter { $0 >= 0 && $0 < clampedOwn }
    }

    static let empty = QueueUnconfirmedState(own: 0, positions: [])

    var hasUnconfirmed: Bool { !positions.isEmpty }
    var sendableOwnCount: Int { max(ownCount - positions.count, 0) }
    var hasSendableOwn: Bool { sendableOwnCount > 0 }
    var allOwnUnconfirmed: Bool { ownCount > 0 && !hasSendableOwn }
    var firstOwnIsUnconfirmed: Bool { ownCount > 0 && positions.contains(0) }

    func isUnconfirmed(_ index: Int) -> Bool { positions.contains(index) }

    /// Send Now is offered only when the session supports it and at least one own queued message is not unconfirmed.
    func showsSendNow(sendsNow: Bool) -> Bool { sendsNow && hasSendableOwn }

    /// Collapsed header shows an unconfirmed-delivery notice when every queued message is unconfirmed.
    func showsAllUnconfirmedHeader(sendingCount: Int, relayedCount: Int) -> Bool {
        allOwnUnconfirmed && sendingCount == 0 && relayedCount == 0
    }
}

/// Shared Send Now VoiceOver hint text for both `QueueStrip` and `ComposerQueuedTop`.
nonisolated enum QueueStripHint {
    static func sendNow(persona: String?) -> Text {
        if let persona {
            return Text("\(persona) gets them right away instead of at its next step. What it is doing now stops, or goes on in the background when it can, and it starts again with your messages. [Queue Strip]")
        }
        return Text("Sends the queued messages to the agent now. A command it is running keeps running in the background; a reply it is writing starts again with your message. [Queue Strip]")
    }

    static func deliverRelays() -> Text {
        Text("Queues waiting messages from other conversations for delivery without interrupting what is running. [Queue Strip]")
    }
}

/// Input typed while Claude works and not yet taken, shown above the composer instead of in the chat.
/// Folded to its one-line summary by default; opened, it shows about three rows and scrolls past them.
/// Editing pulls it back (like ↑ in the terminal); the other queued messages are re-queued in order.
/// Where the node says so, or an older node's agent can (`Session.steersQueue`, #6088, #27885), they are also taken now
/// (Send Now, at one tap since #7169; its VoiceOver hint says what happens to what it is doing); a Claude in a terminal
/// or a Persona conversation (`Session.reordersQueue`) also moves each up or down.
struct QueueStrip: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    var queued: [String]
    /// The user's own messages come first; relayed ones are only shown and copied.
    var own: Int
    /// Zero-based own-queue positions whose delivery is unconfirmed (#31848, #32222).
    var unconfirmed: Set<Int> = []
    /// Messages sent from this phone while the agent worked that Claude has not reported queued yet (#1461): drawn
    /// after the queued ones as sending, waiting for the network or failed, with the actions each state has.
    var sending: [PendingMessage] = []
    private var total: Int { queued.count + sending.count }
    /// Local photo counts derived by `ChatStore` for the own rows; Agent attachment marks come from `QueuedDraft`.
    var photoMarks: [Int] = []
    /// Send Now (`Session.steersQueue`).
    var sendsNow = false
    /// Move Up / Down (`Session.reordersQueue`).
    var reorders = false
    /// Take Back to Edit / Delete (`Session.canEditQueue`, `capabilities.queue_edit`).
    var edits = false
    /// Deliver kept quiet or deferred relays (`AppModel.canDeliverQueuedRelays`).
    var canDeliverRelays = false
    /// A Persona chat names the persona; an Agent chat names its agent (`agentName`).
    var persona: String? = nil
    /// The Agent chat's agent as its row names it (`Session.agentLabel`): Claude, Codex, a Paseo provider such as Grok
    /// (#8144).
    var agentName = "Claude"
    private var agent: String { persona ?? agentName }
    private let relays: [QueuedRelay?]
    private let unconfirmedState: QueueUnconfirmedState
    private var showsSendNow: Bool { unconfirmedState.showsSendNow(sendsNow: sendsNow) }
    private var allUnconfirmedHeader: Bool {
        unconfirmedState.showsAllUnconfirmedHeader(sendingCount: sending.count, relayedCount: relayedCount)
    }
    private var deliverInHeader: Bool { canDeliverRelays && !showsSendNow }
    private var deliveringRelays: Bool { model.deliveringRelays.contains(key) }
    @State private var busy = false
    @State private var expanded = false
    /// Messages from other conversations collapse into one line until the owner opens them (#6394).
    @State private var relayedExpanded = false
    /// One row's height with its spacing, as drawn (it follows the text size and the rows' line counts).
    @State private var rowHeight: CGFloat = 0
    @Environment(\.dynamicTypeSize) private var typeSize
    private static let visibleRows: CGFloat = 3

    init(key: SessionKey, queued: [String], own: Int, unconfirmed: Set<Int> = [], sending: [PendingMessage] = [],
         photoMarks: [Int] = [], sendsNow: Bool = false, reorders: Bool = false, edits: Bool = false,
         canDeliverRelays: Bool = false, persona: String? = nil, agentName: String = "Claude") {
        self.key = key
        self.queued = queued
        self.own = own
        self.unconfirmed = unconfirmed
        self.sending = sending
        self.photoMarks = photoMarks
        self.sendsNow = sendsNow
        self.reorders = reorders
        self.edits = edits
        self.canDeliverRelays = canDeliverRelays
        self.persona = persona
        self.agentName = agentName
        relays = queued.dropFirst(own).map { QueuedRelay($0) }
        unconfirmedState = QueueUnconfirmedState(own: own, positions: unconfirmed)
    }

    var body: some View {
        DisclosureSection(isExpanded: $expanded) {
            ScrollView {
                QueueRowsView(
                    key: key,
                    queued: queued,
                    own: own,
                    unconfirmed: unconfirmedState.positions,
                    relays: relays,
                    sending: sending,
                    photoMarks: photoMarks,
                    reorders: reorders,
                    edits: edits,
                    relayedCount: relayedCount,
                    drawnCount: drawnCount,
                    canDeliverRelays: canDeliverRelays && !deliverInHeader,
                    deliveringRelays: deliveringRelays,
                    onDeliverRelays: deliverRelays,
                    relayedExpanded: $relayedExpanded,
                    rowHeight: $rowHeight,
                    busy: $busy
                )
            }
            .scrollBounceBehavior(.basedOnSize)
            // Its rows' own height until one is measured, not what it is offered: the footer is laid out first (#3703).
            .fixedSize(horizontal: false, vertical: rowHeight == 0)
            .frame(height: rowHeight > 0 ? rowHeight * min(CGFloat(drawnCount), Self.visibleRows) : nil)
            .padding(.top, Theme.Space.sm)
        } label: {
            Group {
                if typeSize >= Theme.interfaceLargestTypeSize {
                    // At the interface's largest size, where the accessibility sizes land too, Send Now (which keeps its
                    // width) left the title a few characters and took the tap that opens the strip (#4846, #7730):
                    // unless both fit on one line, the title wraps and Send Now has the line under it. Smaller sizes
                    // keep the one line, the title cut short where it must be.
                    ViewThatFits(in: .horizontal) {
                        oneLine
                        VStack(alignment: .leading, spacing: Theme.Space.sm) {
                            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.sm) {
                                tray
                                title.multilineTextAlignment(.leading) // the label centers wrapped lines
                            }
                            sendNowButton
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                } else {
                    oneLine
                }
            }
            .font(Theme.Font.labelStrong)
            .foregroundStyle(allUnconfirmedHeader ? Theme.cautionText : .secondary)
            .contentShape(.rect)
        }
        .tint(.secondary)
        .padding(Theme.Space.m)
        .surface(in: .rect(cornerRadius: Theme.Radius.panel, style: .continuous))
        .transition(.move(edge: .bottom).combined(with: .opacity))
        .accessibilityIdentifier("queue-strip")
        #if DEBUG
        .onAppear { if UserDefaults.standard.bool(forKey: "openQueue") { expanded = true } }
        #endif
    }

    private var tray: some View { ThemedIcon("tray.and.arrow.down").accessibilityHidden(true) }
    private var title: Text {
        if allUnconfirmedHeader {
            return Text("\(total) queued · Delivery unconfirmed [Queue Strip]")
        }
        if unconfirmedState.hasUnconfirmed || relays.contains(where: { $0?.noWake == true }) {
            return Text("\(total) queued [Queue Strip]")
        }
        return Text("\(total) queued · \(agent) will handle them in order [Queue Strip]")
    }

    /// The tray, the title on one line and Send Now at the end.
    private var oneLine: some View {
        HStack(spacing: Theme.Space.sm) {
            tray
            title.lineLimit(1)
            Spacer(minLength: 0)
            sendNowButton
        }
    }

    /// Send Now when the session takes it (`sendsNow`) and has the user's own messages queued, or the spinner while the
    /// queue is being handed over. It sends at one tap, as on the web (#7169, #7154): nothing is lost, the messages only
    /// go now rather than at the next step, and Delete and Stop act at one tap too (`docs/design/DESIGN_SYSTEM.md` 4.4).
    @ViewBuilder private var sendNowButton: some View {
        if busy || (deliverInHeader && deliveringRelays) {
            ProgressView().controlSize(.mini)
                .accessibilityLabel(deliverInHeader && deliveringRelays ? Text("Queuing… [Queue Strip]") : Text("Sending… [Queue Strip]"))
        } else if showsSendNow {
            Button(action: sendNow) {
                Label("Send Now [Queue Strip]", systemImage: Theme.Icon.sendNow).lineLimit(1).fixedSize()
            }
            .buttonStyle(.plain)
            .foregroundStyle(Theme.accent)
            .accessibilityHint(QueueStripHint.sendNow(persona: persona))
            .accessibilityIdentifier("queue-send-now")
        } else if deliverInHeader {
            Button(action: deliverRelays) {
                Label("Deliver now [Queue Strip]", systemImage: Theme.Icon.sendNow).lineLimit(1).fixedSize()
            }
            .buttonStyle(.plain)
            .foregroundStyle(Theme.accent)
            .accessibilityHint(QueueStripHint.deliverRelays())
            .accessibilityIdentifier("queue-deliver-relays")
        }
    }

    /// Messages other conversations sent in, behind the owner's own in the queue (#4342).
    private var relayedCount: Int { max(queued.count - own, 0) }
    /// How many rows the opened strip actually draws, for measuring one row's height (a folded relayed block is one line).
    private var drawnCount: Int {
        own + sending.count + (relayedCount > 0 ? (relayedExpanded ? relayedCount : 1) : 0)
    }

    private func sendNow() {
        busy = true
        Task {
            await model.sendQueuedNow(key)
            busy = false
        }
    }

    private func deliverRelays() {
        Haptics.tap()
        Task {
            await model.deliverQueuedRelays(key)
        }
    }
}

/// Shared expanded list of own, relayed, and locally pending queued rows used by both `QueueStrip` and `ComposerQueuedTop`.
struct QueueRowsView: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    var queued: [String]
    var own: Int
    var unconfirmed: Set<Int> = []
    var relays: [QueuedRelay?]
    var sending: [PendingMessage]
    var photoMarks: [Int]
    /// Move Up / Down (`Session.reordersQueue`).
    var reorders: Bool
    /// Take Back to Edit / Delete (`Session.canEditQueue`, `capabilities.queue_edit`).
    var edits: Bool = true
    var relayedCount: Int
    var drawnCount: Int
    var canDeliverRelays: Bool = false
    var deliveringRelays: Bool = false
    var onDeliverRelays: (() -> Void)? = nil
    @Binding var relayedExpanded: Bool
    @Binding var rowHeight: CGFloat
    @Binding var busy: Bool
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.sm) {
            ForEach(0..<own, id: \.self) { i in
                ownRow(i)
            }
            if relayedCount > 0 {
                relayedSummaryRow
                if relayedExpanded {
                    ForEach(own..<queued.count, id: \.self) { i in
                        relayedRow(i)
                    }
                }
            }
            ForEach(Array(sending.enumerated()), id: \.element.id) { j, msg in
                sendingRow(msg, number: queued.count + j + 1)
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
            if drawnCount > 0 { rowHeight = h / CGFloat(drawnCount) }
        }
    }

    private var relayedSummaryRow: some View {
        let layout = typeSize >= Theme.interfaceLargestTypeSize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Theme.Space.xs))
            : AnyLayout(HStackLayout(spacing: Theme.Space.s))
        return layout {
            Button {
                withAnimation(Theme.Motion.state) { relayedExpanded.toggle() }
            } label: {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.sendNow).font(Theme.Font.label).foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("\(relayedCount) messages from other conversations are waiting [Queue Strip]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .lineLimit(typeSize >= Theme.interfaceLargestTypeSize ? 2 : 1)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 0)
                    DisclosureChevron(open: relayedExpanded)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Theme.Space.m)
                .padding(.vertical, Theme.Space.s)
                .tapTargetHeight(alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("queue-relayed-summary")
            .accessibilityLabel(Text("\(relayedCount) messages from other conversations are waiting [Queue Strip]"))
            if canDeliverRelays, let onDeliverRelays {
                if deliveringRelays {
                    ProgressView()
                        .controlSize(.mini)
                        .tapTargetFrame()
                        .accessibilityLabel(Text("Queuing… [Queue Strip]"))
                } else {
                    Button(action: onDeliverRelays) {
                        Text("Deliver now [Queue Strip]")
                            .font(Theme.Font.captionStrong)
                            .lineLimit(1)
                            .tapTargetHeight()
                    }
                    .themedButton()
                    .fixedSize(horizontal: true, vertical: false)
                    .disabled(busy || deliveringRelays)
                    .accessibilityHint(QueueStripHint.deliverRelays())
                    .accessibilityIdentifier("queue-deliver-relays")
                }
            }
        }
    }

    /// One of the owner's own queued messages: edit, reorder, copy or delete.
    /// When marked delivery-unconfirmed (#31848, #32222), shows the caution badge, Delivery unconfirmed chip, and
    /// review guidance while reusing the single row menu for Take Back to Edit and Delete.
    private func ownRow(_ i: Int) -> some View {
        let q = queued[i]
        let photos = photoMarks.indices.contains(i) ? photoMarks[i] : 0
        let draft = QueuedDraft(q, photoCount: photos)
        let isUnconfirmed = unconfirmed.contains(i)
        return Menu {
            if edits {
                Button { act(i, delete: false) } label: { Label("Take Back to Edit", systemImage: Theme.Icon.edit) }
            }
            if edits && reorders, own > 1 {
                Button { move(i, by: -1) } label: { Label("Move Up [Queue Strip]", systemImage: Theme.Icon.queueUp) }
                    .disabled(i == 0)
                    .accessibilityIdentifier("queue-move-up")
                Button { move(i, by: 1) } label: { Label("Move Down [Queue Strip]", systemImage: Theme.Icon.queueDown) }
                    .disabled(i == own - 1)
                    .accessibilityIdentifier("queue-move-down")
            }
            Button { UIPasteboard.general.string = draft.text.isEmpty ? q : draft.text } label: { Label("Copy [Readiness Views d37380]", systemImage: Theme.Icon.copy) }
            if edits {
                Button(role: .destructive) { act(i, delete: true) } label: { Label("Delete", systemImage: Theme.Icon.delete) }
            }
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                Text("\(i + 1)")
                    .font(Theme.Font.labelHeavy.monospacedDigit())
                    .foregroundStyle(isUnconfirmed ? Theme.cautionText : Theme.accent)
                    .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                    .background(isUnconfirmed ? Theme.softTint(Theme.caution) : Theme.accent.opacity(0.14), in: .circle)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    if isUnconfirmed {
                        Chip(
                            text: String(localized: "Delivery unconfirmed [Queue Strip]"),
                            look: .review(.caution),
                            shrinks: true
                        )
                    }
                    QueuedWords(draft: draft)
                    if photos > 0 {
                        HStack(spacing: Theme.Space.xs) {
                            ThemedIcon(Theme.Icon.photo)
                            Text("\(photos) images")
                        }
                        .font(Theme.Font.caption).foregroundStyle(Color.secondary)
                    }
                    if isUnconfirmed {
                        (edits
                            ? Text("Check the chat before sending again. Tap to edit or delete. [Queue Strip]")
                            : Text("Check the chat before sending again. [Queue Strip]"))
                            .font(Theme.Font.caption)
                            .foregroundStyle(Color.secondary)
                            .multilineTextAlignment(.leading)
                    }
                }
                Spacer(minLength: 0)
                ThemedIcon(Theme.Icon.more).font(Theme.Font.label).foregroundStyle(Color.secondary).padding(.top, Theme.Space.xs)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        }
        .disabled(busy)
        .accessibilityLabel(isUnconfirmed
            ? Self.unconfirmedAccessibilityLabel(index: i, draft: draft, photos: photos)
            : Text("Item \(i + 1): \(QueuedWords.spoken(draft))"))
        .accessibilityIdentifier("queue-item")
        .accessibilityHint(edits ? Text("Edit, copy or delete") : Text("Copy"))
        .accessibilityValue(photos > 0 ? Text("\(photos) images") : Text(""))
    }

    private static func unconfirmedAccessibilityLabel(index: Int, draft: QueuedDraft, photos: Int) -> Text {
        let spoken = QueuedWords.spoken(draft)
        if photos > 0 {
            return Text("Item \(index + 1): Delivery unconfirmed, \(spoken), \(photos) images [Queue Strip]")
        }
        return Text("Item \(index + 1): Delivery unconfirmed, \(spoken) [Queue Strip]")
    }

    /// One message relayed from another conversation: shown only, the only action is copy (#4342).
    private func relayedRow(_ i: Int) -> some View {
        let q = queued[i]
        let relay = relays[i - own]
        let draft = QueuedDraft(relay?.text ?? q)
        let source = relay.map { String(localized: "From \($0.source)") }
        let body = QueuedWords.spoken(draft)
        let words = [source, body].compactMap { $0 }.joined(separator: " · ")
        let delivery = relay?.delivery ?? .normal
        return Menu {
            Button {
                let copy = QueuedDraft(q).text
                UIPasteboard.general.string = copy.isEmpty ? q : copy
            } label: { Label("Copy [Readiness Views d37380]", systemImage: Theme.Icon.copy) }
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                Text("\(i + 1)")
                    .font(Theme.Font.labelHeavy.monospacedDigit())
                    .foregroundStyle(Theme.accent)
                    .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                    .background(Theme.accent.opacity(0.14), in: .circle)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    if let source { Text(source).font(Theme.Font.labelStrong).lineLimit(1) }
                    QueuedWords(draft: draft)
                    Self.relayedTimingText(delivery)
                        .font(Theme.Font.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
                ThemedIcon(Theme.Icon.more).font(Theme.Font.label).foregroundStyle(.secondary).padding(.top, Theme.Space.xs)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        }
        .disabled(busy)
        .accessibilityLabel(Self.relayedAccessibilityLabel(index: i, words: words, delivery: delivery))
        .accessibilityIdentifier("queue-item")
        .accessibilityHint(Text("Copy [Readiness Views d37380]"))
    }

    private static func relayedTimingText(_ delivery: QueuedRelay.Delivery) -> Text {
        switch delivery {
        case .normal:
            Text("Arrives when this turn ends [Queue Strip]")
        case .quiet:
            Text("Arrives with the next message [Queue Strip]")
        case .deferred:
            Text("Arrives later or with the next message [Queue Strip]")
        }
    }

    private static func relayedAccessibilityLabel(index: Int, words: String, delivery: QueuedRelay.Delivery) -> Text {
        switch delivery {
        case .normal:
            Text("Item \(index + 1): \(words), arrives when this turn ends [Queue Strip]")
        case .quiet:
            Text("Item \(index + 1): \(words), arrives with the next message [Queue Strip]")
        case .deferred:
            Text("Item \(index + 1): \(words), arrives later or with the next message [Queue Strip]")
        }
    }

    /// A message of this phone's not yet reported queued (#1461): its words, and what became of the send.
    private func sendingRow(_ msg: PendingMessage, number: Int) -> some View {
        let draft = QueuedDraft(msg.text, photoCount: msg.images.count)
        return Menu {
            switch msg.state {
            case .failed:
                Button { model.retry(key, msg) } label: { Label("Resend", systemImage: Theme.Icon.retry) }
            case .waiting:
                Button { model.retry(key, msg) } label: { Label("Retry Now [Message Views f40f4f]", systemImage: Theme.Icon.retry) }
            case .sending, .sent:
                EmptyView()
            }
            Button { UIPasteboard.general.string = draft.text.isEmpty ? msg.text : draft.text } label: { Label("Copy [Readiness Views d37380]", systemImage: Theme.Icon.copy) }
            if msg.onlyHere {
                if msg.state == .waiting {
                    Button(role: .destructive) { model.discard(key, msg) } label: { Label("Don't Send", systemImage: Theme.Icon.delete) }
                } else {
                    Button(role: .destructive) { model.discard(key, msg) } label: { Label("Delete", systemImage: Theme.Icon.delete) }
                }
            }
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                Text("\(number)")
                    .font(Theme.Font.labelHeavy.monospacedDigit())
                    .foregroundStyle(Theme.accent)
                    .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                    .background(Theme.accent.opacity(0.14), in: .circle)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    QueuedWords(draft: draft)
                    if !msg.images.isEmpty {
                        HStack(spacing: Theme.Space.xs) {
                            ThemedIcon(Theme.Icon.photo)
                            Text("\(msg.images.count) images")
                        }
                        .font(Theme.Font.caption).foregroundStyle(.secondary)
                    }
                    switch msg.state {
                    case .sending:
                        Text("Sending… [Queue Strip]").font(Theme.Font.caption).foregroundStyle(.secondary)
                    case .waiting:
                        Text("Sends when connected").font(Theme.Font.caption).foregroundStyle(.secondary)
                    case .failed:
                        Text("Not sent. Tap to resend [Queue Strip]").font(Theme.Font.caption).foregroundStyle(Theme.danger)
                    case .sent:
                        EmptyView()
                    }
                }
                Spacer(minLength: 0)
                ThemedIcon(msg.state == .failed ? Theme.Icon.errorFilled : Theme.Icon.more).font(Theme.Font.label)
                    .foregroundStyle(msg.state == .failed ? Theme.danger : .secondary).padding(.top, Theme.Space.xs)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .opacity(msg.state == .failed || msg.state == .waiting ? 0.8 : 1)
        }
        .accessibilityLabel(Text("Item \(number): \(QueuedWords.spoken(draft))"))
        .accessibilityIdentifier("queue-sending-item")
    }

    private func act(_ i: Int, delete: Bool) {
        busy = true
        Task {
            await model.editQueued(key, index: i, delete: delete)
            busy = false
        }
    }

    private func move(_ i: Int, by step: Int) {
        busy = true
        Task {
            await model.moveQueued(key, index: i, by: step)
            busy = false
        }
    }
}

/// A queued message in its row (#3022): a mark for the photos, videos and quotes it carries, then its words; never the
/// text Claude's queue keeps of them (`[Image #n]`, the photos' tag and paths). The quotes and comments it leads with
/// are drawn as the sent bubble reads them, a line each (#27291), never their `> Comment 1` blocks.
struct QueuedWords: View {
    var draft: QueuedDraft
    /// Quote lines a row draws; past them "+N".
    private static let shownQuotes = 2

    var body: some View {
        if let lead = QueuedQuote.lead(draft.text) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                ForEach(Array(lead.quotes.prefix(Self.shownQuotes).enumerated()), id: \.offset) { i, quote in
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                        QueuedQuoteLine(quote: quote)
                        if i == Self.shownQuotes - 1, lead.quotes.count > Self.shownQuotes {
                            Text(verbatim: "+\(lead.quotes.count - Self.shownQuotes)").foregroundStyle(Color.secondary).fixedSize()
                        }
                    }
                    .font(Theme.Font.secondary)
                    // a Color, not `.primary`: the row is a Menu's label, whose hierarchical styles take the tint
                    .foregroundStyle(Color.primary)
                }
                if !lead.rest.isEmpty || !draft.wordsOnly { words(lead.rest, lines: 1) }
            }
            .accessibilityElement(children: .combine)
        } else {
            words(draft.text, lines: 2)
                .accessibilityElement(children: .combine)
        }
    }

    /// The marks of what it carries, then `text` (what it carries, in words, when `text` is empty).
    private func words(_ text: String, lines: Int) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            if !draft.imagePaths.isEmpty { mark(Theme.Icon.photo, draft.imagePaths.count, beside: text) }
            if !draft.files.isEmpty { mark(Theme.Icon.video, draft.files.count, beside: text) }
            if !draft.contexts.isEmpty { mark(Theme.Icon.quote, draft.contexts.count, beside: text) }
            Text(text.isEmpty ? Self.carried(draft) : text)
                .font(Theme.Font.secondary)
                .foregroundStyle(text.isEmpty ? Color.secondary : Color.primary)
                .lineLimit(lines)
                .multilineTextAlignment(.leading)
        }
    }

    /// The count beside the mark only next to words: without them the words' place says it ("3 images").
    private func mark(_ icon: String, _ count: Int, beside text: String) -> some View {
        HStack(spacing: Theme.Space.xxs) {
            ThemedIcon(icon)
            if count > 1, !text.isEmpty { Text(count, format: .number) }
        }
        .font(Theme.Font.label)
        .foregroundStyle(.secondary)
        .fixedSize()
    }

    /// What VoiceOver reads, and the folded queue's line: what it carries, its quotes, then its words.
    static func spoken(_ draft: QueuedDraft) -> String {
        var parts = carriedParts(draft)
        if let lead = QueuedQuote.lead(draft.text) {
            parts += lead.quotes.map(\.spoken)
            if !lead.rest.isEmpty { parts.append(lead.rest) }
        } else if !draft.text.isEmpty {
            parts.append(draft.text)
        }
        return ListFormatter.localizedString(byJoining: parts)
    }

    /// The row's words when it has none: what it carries ("3 images").
    private static func carried(_ draft: QueuedDraft) -> String {
        ListFormatter.localizedString(byJoining: carriedParts(draft))
    }

    private static func carriedParts(_ draft: QueuedDraft) -> [String] {
        var parts: [String] = []
        if !draft.imagePaths.isEmpty { parts.append(String(localized: "\(draft.imagePaths.count) images")) }
        if !draft.files.isEmpty { parts.append(String(localized: "\(draft.files.count) videos [Queue Strip]")) }
        if !draft.contexts.isEmpty { parts.append(ContextRef.summary(draft.contexts)) }
        return parts
    }
}

/// A quote or comment a queued message leads with (#27291), as its sent bubble reads it (`MessageComments.split`): its
/// kind's mark, what it quotes (a comment's place or picked words, a plain quote's words) and the note on it.
struct QueuedQuote: Hashable {
    var icon: String
    var quoted: String
    var note: String

    /// The quotes and comments `text` leads with, and the words after them; nil when it does not start with one.
    static func lead(_ text: String) -> (quotes: [QueuedQuote], rest: String)? {
        guard let split = MessageComments.split(text) else { return nil }
        var quotes: [QueuedQuote] = []
        if let quote = split.quote { quotes.append(QueuedQuote(icon: Theme.Icon.quote, quoted: flat(quote), note: "")) }
        quotes += split.comments.map {
            QueuedQuote(icon: $0.icon, quoted: $0.shortLocation, note: flat($0.note))
        }
        return quotes.isEmpty ? nil : (quotes, split.rest)
    }

    /// For VoiceOver and the folded queue's line: what it quotes, in quotation marks, then the note.
    var spoken: String {
        String(localized: "“\(quoted)” \(note) [Queue Strip]").trimmingCharacters(in: .whitespaces)
    }

    private static func flat(_ s: String) -> String {
        s.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
            .joined(separator: " ")
    }
}

/// One quote of a queued message on one line, as the web's queued rows and sent bubbles draw it: the mark, what it
/// quotes in the accent, cut to a few words, then the note. The two share the line when neither fits (larger text), so
/// the note always shows. The caller sets the font and the note's color.
struct QueuedQuoteLine: View {
    var quote: QueuedQuote

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
            ThemedIcon(quote.icon).foregroundStyle(Color.secondary)
            Text(quote.note.isEmpty ? quote.quoted : Self.cut(quote.quoted)).foregroundStyle(Theme.accent).lineLimit(1)
            if !quote.note.isEmpty { Text(quote.note).lineLimit(1) }
        }
    }

    /// How much of what it quotes shows before a note, in columns: a Chinese or Japanese character takes two.
    private static let quotedColumns = 12

    /// `s` cut to `quotedColumns` columns, with an ellipsis when cut (the web caps it at 10 em).
    static func cut(_ s: String) -> String {
        var columns = 0
        var end = s.startIndex
        for i in s.indices {
            columns += s[i].unicodeScalars.first.map(isWide) == true ? 2 : 1
            if columns > quotedColumns { return String(s[..<end]) + "…" }
            end = s.index(after: i)
        }
        return s
    }

    private static func isWide(_ u: Unicode.Scalar) -> Bool {
        switch u.value {
        case 0x1100...0x115F, 0x2E80...0x303E, 0x3041...0x33FF, 0x3400...0x4DBF, 0x4E00...0x9FFF, 0xA000...0xA4CF,
             0xAC00...0xD7A3, 0xF900...0xFAFF, 0xFE30...0xFE4F, 0xFF00...0xFF60, 0xFFE0...0xFFE6: return true
        default: return false
        }
    }
}

/// The folded queue's line for its first message (#20412): its first quote as the rows draw it and "+N" for the
/// others (#27291), its words left for the opened rows; a message without quotes says what it carries and its words
/// (`QueuedWords.spoken`).
struct QueuedPreviewLine: View {
    var draft: QueuedDraft

    var body: some View {
        if let lead = QueuedQuote.lead(draft.text) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                QueuedQuoteLine(quote: lead.quotes[0])
                if lead.quotes.count > 1 { Text(verbatim: "+\(lead.quotes.count - 1)").fixedSize() }
            }
        } else {
            Text(QueuedWords.spoken(draft)).lineLimit(1)
        }
    }
}
