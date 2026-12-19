import Foundation
import PersonaWire

// Messages Claude Code took back before answering them (#24231, docs/protocol/protocol.md "Withdrawn messages"): Esc on
// a turn Claude has not answered yet (the app's Interrupt sends the same key) puts the words back into Claude's own
// input box, and the hub marks every item of the message `withdrawn` (`Item.withdrawn`). Every device stops drawing it
// (`ChatStore.buildRows`); the device that sent it also puts its words back into its own composer, once.

/// This device's own recent sends, kept past the moment their transcript copy took the bubble's place (the
/// `PendingMessage` goes then, before Claude can take the message back), and the withdrawn ones already handled.
///
/// On disk with the app's state (`own-sends`, beside the outbox): ids, words and how many pictures went, so a relaunch
/// neither puts a message back twice nor forgets one sent before it. The pictures themselves are kept in memory only, for
/// the newest few sends (`withImages`): after a relaunch only the words come back (a picture-only message's stand-in
/// words go with its pictures, as `QueuedDraft` drops them), and the pictures are still in Claude's input box.
nonisolated struct OwnSends: Codable, Sendable {
    struct Entry: Codable, Sendable {
        /// The client_msg_id it went with (`PendingMessage.id`).
        var id: String
        /// As it went: quoted context and file tags included (`QueuedDraft` takes them apart again).
        var text: String
        var imageCount: Int
        var at: Date
        /// Memory only: never written to disk.
        var images: [ImagePayload] = []

        enum CodingKeys: String, CodingKey {
            case id, text, at
            case imageCount = "image_count"
        }
    }

    private(set) var entries: [Entry] = []
    /// Withdrawn messages of this device's already handled (put back, or no longer the newest): never again.
    private(set) var handled: [String] = []

    static let limit = 50
    static let handledLimit = 200
    /// The newest sends whose pictures stay in memory (a withdrawal comes seconds after the send).
    static let withImages = 4
    /// A send older than this is forgotten.
    static let keep: TimeInterval = 86_400

    init() {}

    /// The message's copy reached the transcript: from now on it is remembered as this device's.
    mutating func record(_ p: PendingMessage, now: Date = .now) {
        let id = p.id.uuidString
        entries.removeAll { $0.id.caseInsensitiveCompare(id) == .orderedSame || now.timeIntervalSince($0.at) > Self.keep }
        entries.append(Entry(id: id, text: p.text, imageCount: p.images.count, at: p.createdAt ?? now, images: p.images))
        if entries.count > Self.limit { entries.removeFirst(entries.count - Self.limit) }
        for i in entries.indices.dropLast(Self.withImages) where !entries[i].images.isEmpty { entries[i].images = [] }
    }

    /// The send with this id when it is this device's and was not handled yet. It is handled from now on.
    mutating func take(_ id: String) -> Entry? {
        guard !handled.contains(where: { $0.caseInsensitiveCompare(id) == .orderedSame }),
              let i = entries.lastIndex(where: { $0.id.caseInsensitiveCompare(id) == .orderedSame }) else { return nil }
        let entry = entries.remove(at: i)
        handled.append(entry.id)
        if handled.count > Self.handledLimit { handled.removeFirst(handled.count - Self.handledLimit) }
        return entry
    }

    /// What was saved before this launch, under what this run has recorded since (the read finishes after launch).
    mutating func adopt(_ saved: OwnSends, now: Date = .now) {
        let known = Set(entries.map { $0.id.uppercased() } + handled.map { $0.uppercased() })
        let older = saved.entries.filter { !known.contains($0.id.uppercased()) && now.timeIntervalSince($0.at) <= Self.keep }
        entries = older + entries
        if entries.count > Self.limit { entries.removeFirst(entries.count - Self.limit) }
        let handledHere = Set(handled.map { $0.uppercased() })
        handled = saved.handled.filter { !handledHere.contains($0.uppercased()) } + handled
        if handled.count > Self.handledLimit { handled.removeFirst(handled.count - Self.handledLimit) }
        // One handled before the relaunch is not this run's to put back.
        let done = Set(handled.map { $0.uppercased() })
        entries.removeAll { done.contains($0.id.uppercased()) }
    }
}

nonisolated enum WithdrawnMessages {
    /// The withdrawn message `id` is still the newest of the owner's in its chat: after its items the transcript has no
    /// message of the owner's that Claude did not take back (one typed on the computer counts; text Persona typed in for
    /// the model and another session's messages do not), and no message of this device's written after it (`sentAt`) is
    /// still on its way.
    static func isNewest(_ id: String, items: [Item], pending: [PendingMessage], sentAt: Date?) -> Bool {
        func isIt(_ other: String?) -> Bool { other?.caseInsensitiveCompare(id) == .orderedSame }
        guard let last = items.lastIndex(where: { isIt($0.clientMsgID) }) else { return false }
        let later = items[items.index(after: last)...].contains { it in
            it.isUserInput && !it.isWithdrawn && !isIt(it.clientMsgID) && it.from == nil && Injected.of(it) == nil
        }
        guard !later else { return false }
        return !pending.contains { p in !isIt(p.id.uuidString) && (p.createdAt ?? .distantFuture) >= (sentAt ?? .distantPast) }
    }
}

extension AppModel {
    private static let ownSendsName = "own-sends"

    /// Messages of this device's reached their chat's transcript (`ChatStore.onArrivedMessages`): remembered, in case
    /// Claude takes one back.
    func recordOwnSends(_ messages: [PendingMessage]) {
        guard !messages.isEmpty else { return }
        for message in messages { ownSends.record(message) }
        saveOwnSends()
    }

    private func saveOwnSends() {
        ownSendsWriter.run { [weak self] in // one write at a time, the latest last
            guard let self else { return }
            StateCache.save(Self.ownSendsName, self.ownSends, in: self.stateFolder)
        }
    }

    /// At launch, read off the main actor (P1); a withdrawal that comes meanwhile waits for it (`messagesWithdrawn`).
    func restoreOwnSends() {
        let folder = stateFolder
        let name = Self.ownSendsName
        ownSendsLoad = Task { [weak self] in
            let saved = await Task.detached(priority: .userInitiated) {
                StateCache.load(name, as: OwnSends.self, in: folder)
            }.value
            guard let self, let saved else { return }
            self.ownSends.adopt(saved)
        }
    }

    /// Claude Code took these messages of the chat back unanswered (`ChatStore.onWithdrawn`): the chat no longer draws
    /// them, and one this device sent comes back into its composer. Handled one after another.
    func messagesWithdrawn(_ key: SessionKey, ids: [String]) {
        let before = withdrawals
        withdrawals = Task { [weak self] in
            await before?.value
            await self?.ownSendsLoad?.value
            await self?.restoreWithdrawn(key, ids: ids)
        }
    }

    /// Puts each withdrawn message back into the composer (`restoreQueued`: words under what the box holds, pictures,
    /// videos and quotes in their bars) when this device sent it, it was not handled before, and it is still the newest
    /// message of the owner's in the chat (`WithdrawnMessages.isNewest`): with a later one, its words are no longer
    /// what comes next.
    ///
    /// A message this device cannot tell it sent (no record of its client_msg_id: typed on the computer, sent from
    /// another device, or before this record was kept) puts nothing back. Its words are still in the terminal's input
    /// box (a message typed on the computer has no sending device), and two composers holding them could send them
    /// twice.
    private func restoreWithdrawn(_ key: SessionKey, ids: [String]) async {
        for id in ids {
            guard let store = existingChat(key), let sent = ownSends.take(id) else { continue }
            saveOwnSends()
            let items: [Item] = store.items, pending: [PendingMessage] = store.pending
            let newest: Bool = WithdrawnMessages.isNewest(id, items: items, pending: pending, sentAt: sent.at)
            guard newest else { continue }
            let draft = QueuedDraft(sent.text, photoCount: sent.imageCount)
            guard !draft.text.isEmpty || !draft.wordsOnly || !sent.images.isEmpty else { continue }
            _ = await restoreQueued(key, draft, sent: sent.images, preservePayloads: true)
            let agent = session(key)?.agentLabel ?? "Claude"
            toast = Toast(String(localized: "Interrupted before \(agent) replied. Your message is back in the input box."), style: .info)
        }
    }
}
