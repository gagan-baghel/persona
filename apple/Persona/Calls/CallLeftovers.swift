#if os(iOS)
import Foundation
import PersonaWire

// System calls the app no longer has (#28350). A LiveCommunicationKit conversation outlives the call that asked for it:
// it stays on the system's call UI (the in-call screen, the Dynamic Island) after the app's own call is over if nothing
// ends it, and it outlives the app's process too (a force-quit does not end it). Nothing but a manager of this app can
// end it, and the app makes its manager only when a call needs one (#9264), so a leftover from an earlier process had
// nobody to receive its End: only restarting the phone cleared it.
//
// So the app keeps the ids of the conversations the system may still hold (`CallLedger`): one goes in just before its
// Start is asked for or its ring is reported, and out when the system says it left. Once a call is over, a launch, or
// the app coming to the front, whatever is left over is ended (`PersonaCalls.sweepLeftovers`).

/// The conversations the system may still hold for this app: asked to start or reported ringing, and not seen to leave
/// since. Kept on disk (`StateCache`, read once, off the main actor) so a launch after the app was ended (a force-quit,
/// a crash) still knows what it left behind.
@MainActor final class CallLedger {
    nonisolated static let cacheName = "call-leftovers"

    private let persists: Bool
    private let folder: URL?
    private(set) var ids: Set<UUID> = []
    private var loaded = false
    /// Let go before what an earlier process left was read: not read back in.
    private var forgotten: Set<UUID> = []

    /// `persists`: kept on disk (the app's own ledger); the tests' stay in memory unless they give a `folder`.
    /// Nonisolated: it only stores them, so it can be `PersonaCalls.init`'s default argument.
    nonisolated init(persists: Bool = false, folder: URL? = nil) {
        self.persists = persists
        self.folder = folder
    }

    /// Reads what an earlier process left, once.
    func load() async {
        guard persists, !loaded else { return }
        let folder = folder
        let saved = await Task.detached(priority: .userInitiated) {
            StateCache.load(Self.cacheName, as: [String].self, in: folder) ?? []
        }.value
        guard !loaded else { return }
        loaded = true
        let before = ids
        ids.formUnion(Set(saved.compactMap(UUID.init(uuidString:))).subtracting(forgotten))
        forgotten = []
        if ids != before || ids.count != saved.count { save() }
    }

    func insert(_ id: UUID) {
        guard ids.insert(id).inserted else { return }
        // Written once what an earlier process left was read (`load` saves the union), so a call placed or rung first
        // thing after a launch is on disk too.
        if persists, !loaded { Task { await self.load() } }
        save()
    }

    func remove(_ id: UUID) {
        if !loaded { forgotten.insert(id) }
        guard ids.remove(id) != nil else { return }
        save()
    }

    func removeAll() {
        if !loaded { forgotten.formUnion(ids) }
        guard !ids.isEmpty else { return }
        ids = []
        save()
    }

    private func save() {
        // Not before what an earlier process left is read: that would be written over (`load` saves the union).
        guard persists, loaded else { return }
        if ids.isEmpty {
            StateCache.removeInWriteOrder(Self.cacheName, in: folder)
        } else {
            StateCache.saveIfChanged(Self.cacheName, ids.map(\.uuidString).sorted(), in: folder)
        }
    }
}

extension PersonaCalls {
    /// How long the system is given to let a conversation go after it was ended, before the next step.
    static let leftoverGrace: Duration = .seconds(3)

    /// The app launched or came to the front: a conversation an earlier process (or this one) left on the system is
    /// ended. A launch with nothing left over makes no manager (#9264).
    func recoverLeftovers() {
        Task { [weak self] in
            guard let self else { return }
            await self.ledger.load()
            guard self.systemMade || !self.ledger.ids.isEmpty else { return }
            await self.sweepLeftovers(why: "the app came to the front")
        }
    }

    /// A sweep a moment from now (`leftoverWait`): after a call ended, or when the system spoke of a conversation no call
    /// of ours holds. One at a time.
    func sweepSoon(why: String) {
        guard !sweepScheduled else { return }
        sweepScheduled = true
        let wait = leftoverWait
        Task { [weak self] in
            await wait(Self.leftoverGrace)
            guard let self else { return }
            self.sweepScheduled = false
            await self.sweepLeftovers(why: why)
        }
    }

    /// Ends every conversation the system may hold that no live call of ours has (`CallSystem.endLeftover`), then, if the
    /// system still holds one a moment later and no call of ours is live, invalidates its side (it ends every
    /// conversation of the app, even one it no longer lists) and lets the next call make a new one.
    func sweepLeftovers(why: String) async {
        guard !sweeping else { return }
        sweeping = true
        defer { sweeping = false }
        await ledger.load()
        if !systemMade {
            guard !ledger.ids.isEmpty else { return }
            await readySystem()
        }
        let system = system
        let leftovers = ledger.ids.union(system.conversationIDs).subtracting(liveCallIDs)
        guard !leftovers.isEmpty else { return }
        let fresh = leftovers.subtracting(leftoversEnded)
        Self.log.notice("call: \(leftovers.count, privacy: .public) conversations left over on the system (\(why, privacy: .public)), \(fresh.count, privacy: .public) to end")
        for id in fresh {
            // A call that just ended says why; one from an earlier process could not go on.
            let reason = call(id)?.endReason?.report ?? .failed
            leftoversEnded.insert(id)
            system.endLeftover(id, reason: reason)
        }
        await leftoverWait(Self.leftoverGrace)
        guard isCurrent(system) else { return }
        let still = ledger.ids.union(system.conversationIDs).subtracting(liveCallIDs)
        guard !still.isEmpty else { return }
        guard liveCallIDs.isEmpty else {
            Self.log.notice("call: \(still.count, privacy: .public) leftovers still on the system, kept while a call is on")
            return
        }
        Self.log.notice("call: \(still.count, privacy: .public) leftovers the system did not let go: its side is invalidated")
        retireSystem()
        ledger.removeAll()
        leftoversEnded = []
    }

    /// The ids of our calls that are on.
    var liveCallIDs: Set<UUID> { Set(calls.filter { $0.phase.isLive }.map(\.id)) }
}
#endif
