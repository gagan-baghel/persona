import PersonaKit
import SwiftUI

/// Composer-bound accessories fused into the top edge of `ShellComposerBar` for Assistant conversations:
/// queued messages (aligned with Web #5327 pending queue) and the task-routing banner, each separated from the input
/// field below by a hairline divider. Kept in its own child views so `Composer` avoids extra observation reads (P5).
struct ComposerTopSlot: View {
    let key: SessionKey

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ComposerQueuedTop(key: key)
            ComposerRouteTop(conversation: key.sessionID)
        }
    }
}

/// Queued messages docked inside the top edge of the Assistant's `ShellComposerBar` card, separated from the input
/// field by a hairline divider and spacing. The collapsed header gives the first-message preview its own line under
/// the count, with a separate Send Now button. Expanding discloses the interactive queue inside the composer card.
struct ComposerQueuedTop: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    @State private var busy = false
    @State private var expanded = false
    @State private var relayedExpanded = false
    @State private var rowHeight: CGFloat = 0
    @Environment(\.dynamicTypeSize) private var typeSize
    private static let visibleRows: CGFloat = 3

    var body: some View {
        let session = model.session(key)
        let chat = model.chat(key)
        let queued = session?.queued ?? []
        let own = session?.ownQueuedCount ?? queued.count
        let sending = QueuePlacement.split(chat.arriving + chat.pending, working: session?.status.isActive == true,
                                           queued: queued, stripShown: true).strip
        if !queued.isEmpty || !sending.isEmpty {
            let relays = queued.dropFirst(own).map { QueuedRelay($0) }
            let unconfirmedState = QueueUnconfirmedState(own: own, positions: session?.unconfirmedQueuedPositions ?? [])
            let sendsNow = session?.steersQueue == true
            let showsSendNow = unconfirmedState.showsSendNow(sendsNow: sendsNow)
            let canDeliverRelays = model.canDeliverQueuedRelays(key)
            let deliveringRelays = model.deliveringRelays.contains(key)
            let deliverInHeader = canDeliverRelays && !showsSendNow
            let photoMarks = chat.queuePhotoMarks
            let persona = model.assistantShownName
            let total = queued.count + sending.count
            let relayedCount = max(queued.count - own, 0)
            let allUnconfirmed = unconfirmedState.showsAllUnconfirmedHeader(sendingCount: sending.count, relayedCount: relayedCount)
            let previewIsUnconfirmed = unconfirmedState.firstOwnIsUnconfirmed
            let drawnCount = own + sending.count + (relayedCount > 0 ? (relayedExpanded ? relayedCount : 1) : 0)
            let preview = Self.collapsedPreview(queued: queued, own: own, sending: sending, photoMarks: photoMarks)
            let relayedSubtitle = preview == nil && relayedCount > 0 ? Self.collapsedRelayedSubtitle(relays: relays, count: relayedCount) : nil

            VStack(alignment: .leading, spacing: 0) {
                header(
                    total: total,
                    preview: preview,
                    relayedSubtitle: relayedSubtitle,
                    allUnconfirmed: allUnconfirmed,
                    previewIsUnconfirmed: previewIsUnconfirmed,
                    showsSendNow: showsSendNow,
                    deliverInHeader: deliverInHeader,
                    deliveringRelays: deliveringRelays,
                    persona: persona
                )
                if expanded {
                    ScrollView {
                        QueueRowsView(
                            key: key,
                            queued: queued,
                            own: own,
                            unconfirmed: unconfirmedState.positions,
                            relays: relays,
                            sending: sending,
                            photoMarks: photoMarks,
                            reorders: session?.reordersQueue == true,
                            edits: session?.canEditQueue == true,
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
                    .fixedSize(horizontal: false, vertical: rowHeight == 0)
                    .frame(height: rowHeight > 0 ? rowHeight * min(CGFloat(drawnCount), Self.visibleRows) : nil)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.bottom, Theme.Space.s)
                    .transition(.opacity)
                }
                Rectangle()
                    .fill(Theme.Shell.composerStroke)
                    .frame(height: Theme.Size.hairline)
                    .padding(.bottom, Theme.Space.xs)
            }
            .transition(.opacity)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("queue-strip")
            #if DEBUG
            // `-openQueue YES`: the queue starts opened (screenshots of its rows).
            .onAppear { if UserDefaults.standard.bool(forKey: "openQueue") { expanded = true } }
            #endif
        }
    }

    private func header(total: Int, preview: QueuedDraft?, relayedSubtitle: Text?, allUnconfirmed: Bool,
                        previewIsUnconfirmed: Bool, showsSendNow: Bool, deliverInHeader: Bool,
                        deliveringRelays: Bool, persona: String) -> some View {
        let layout = typeSize >= Theme.interfaceLargestTypeSize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Theme.Space.xs))
            : AnyLayout(HStackLayout(spacing: Theme.Space.m))
        return layout {
            toggleButton(
                total: total,
                preview: preview,
                relayedSubtitle: relayedSubtitle,
                allUnconfirmed: allUnconfirmed,
                previewIsUnconfirmed: previewIsUnconfirmed
            )
            headerAction(showsSendNow: showsSendNow, deliverInHeader: deliverInHeader,
                         deliveringRelays: deliveringRelays, persona: persona)
        }
        .padding(.horizontal, Theme.Space.xl)
        .padding(.vertical, Theme.Space.sm)
    }

    private func toggleButton(total: Int, preview: QueuedDraft?, relayedSubtitle: Text?, allUnconfirmed: Bool,
                              previewIsUnconfirmed: Bool) -> some View {
        Button {
            Haptics.tap()
            withAnimation(Theme.Motion.reduced ? nil : Theme.Motion.state) { expanded.toggle() }
        } label: {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.time)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(allUnconfirmed ? Theme.cautionText : .secondary)
                        .accessibilityHidden(true)
                    Text("\(total) queued [Queue Strip]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(allUnconfirmed ? Theme.cautionText : .secondary)
                        .monospacedDigit()
                        .lineLimit(1)
                    DisclosureChevron(open: expanded)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
                if !expanded, allUnconfirmed || previewIsUnconfirmed {
                    Chip(
                        text: String(localized: "Delivery unconfirmed [Queue Strip]"),
                        look: .review(.caution),
                        shrinks: true
                    )
                    .accessibilityIdentifier("queue-strip-unconfirmed")
                }
                if !expanded, let preview {
                    QueuedPreviewLine(draft: preview)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                } else if !expanded, let relayedSubtitle {
                    relayedSubtitle
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(typeSize >= Theme.interfaceLargestTypeSize ? 2 : 1)
                        .multilineTextAlignment(.leading)
                } else if !expanded, allUnconfirmed {
                    Text("Check the chat before sending again. [Queue Strip]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(typeSize >= Theme.interfaceLargestTypeSize ? 2 : 1)
                        .multilineTextAlignment(.leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .tapTargetHeight(alignment: .leading)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(allUnconfirmed
            ? Text("\(total) queued, delivery unconfirmed [Queue Strip]")
            : Text("\(total) queued [Queue Strip]"))
        .accessibilityValue(expanded ? String(localized: "Expanded") : String(localized: "Collapsed"))
        .accessibilityIdentifier("queue-strip.toggle")
    }

    @ViewBuilder
    private func headerAction(showsSendNow: Bool, deliverInHeader: Bool, deliveringRelays: Bool, persona: String) -> some View {
        if busy || (deliverInHeader && deliveringRelays) {
            ProgressView()
                .controlSize(.mini)
                .tapTargetFrame()
                .accessibilityLabel(deliverInHeader && deliveringRelays ? Text("Queuing… [Queue Strip]") : Text("Sending… [Queue Strip]"))
        } else if showsSendNow {
            Button(action: sendNow) {
                Text("Send Now [Queue Strip]")
                    .font(Theme.Font.captionStrong)
                    .lineLimit(1)
                    .tapTargetHeight()
            }
            .themedButton()
            .fixedSize(horizontal: true, vertical: false)
            .accessibilityHint(QueueStripHint.sendNow(persona: persona))
            .accessibilityIdentifier("queue-send-now")
        } else if deliverInHeader {
            Button(action: deliverRelays) {
                Text("Deliver now [Queue Strip]")
                    .font(Theme.Font.captionStrong)
                    .lineLimit(1)
                    .tapTargetHeight()
            }
            .themedButton()
            .fixedSize(horizontal: true, vertical: false)
            .accessibilityHint(QueueStripHint.deliverRelays())
            .accessibilityIdentifier("queue-deliver-relays")
        }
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

    /// Collapsed subtitle when only relayed messages are waiting in the queue.
    private static func collapsedRelayedSubtitle(relays: [QueuedRelay?], count: Int) -> Text {
        if !relays.isEmpty, relays.allSatisfy({ $0?.deferred == true }) {
            return Text("Arrives later or with the next message [Queue Strip]")
        }
        if !relays.isEmpty, relays.allSatisfy({ $0?.delivery == .quiet }) {
            return Text("Arrives with the next message [Queue Strip]")
        }
        return Text("\(count) messages from other conversations are waiting [Queue Strip]")
    }

    /// The first own or sending queued message, for the collapsed top edge's one line (`QueuedPreviewLine`); nil when
    /// it has nothing to say.
    private static func collapsedPreview(queued: [String], own: Int, sending: [PendingMessage], photoMarks: [Int]) -> QueuedDraft? {
        let draft: QueuedDraft
        if own > 0, let first = queued.first {
            draft = QueuedDraft(first, photoCount: photoMarks.first ?? 0)
        } else if let first = sending.first {
            draft = QueuedDraft(first.text, photoCount: first.images.count)
        } else {
            return nil
        }
        // nothing typed and nothing carried: `QueuedWords.spoken` would be empty
        return draft.text.isEmpty && draft.wordsOnly ? nil : draft
    }
}

/// Task-routing banner fused into the top edge of `ShellComposerBar` while the next message is routed to a specific task.
struct ComposerRouteTop: View {
    var conversation: String
    private var store: TasksStore { .shared }

    var body: some View {
        if let id = store.routes[conversation], let todo = store.todos[id] {
            VStack(spacing: 0) {
                HStack(spacing: Theme.Space.s) {
                    Label("Message “\(todo.title)”", systemImage: Theme.Icon.routeToTask)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.accent)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer(minLength: Theme.Space.xs)
                    Button {
                        withAnimation(Theme.Motion.state) { store.routes[conversation] = nil }
                    } label: {
                        ThemedIcon(Theme.Icon.close)
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(.secondary)
                            .scaledFrame(width: Theme.Size.badge, height: Theme.Size.badge)
                            // A finger's size around the glyph without a taller chip (as the web's route ×, #24716).
                            .tapTargetOutset(.all)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Hand to Persona")
                }
                .padding(.horizontal, Theme.Space.l)
                .padding(.vertical, Theme.Space.sm)
                Rectangle()
                    .fill(Theme.Shell.composerStroke)
                    .frame(height: Theme.Size.hairline)
            }
            .transition(.opacity)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("composer-route-top")
        }
    }
}
