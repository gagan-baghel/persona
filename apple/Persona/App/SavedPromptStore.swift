import PersonaWire
import SwiftUI

/// The current assistant's saved prompts (#9436, docs/apple/ios.md "Saved prompts"): what every chat's "/" list offers
/// after its own commands, and what Assistant Profile › Saved Prompts shows and changes. One list for both, read again on
/// hello, on `assistant_saved_prompts` (another device changed it, only the shown assistant's) and when another
/// assistant becomes the current one; until it is in, the "/" list has none. The hub's routes are the web's
/// (docs/protocol/protocol.md, `/api/v1/assistant/saved-prompts`).
@MainActor @Observable final class SavedPromptStore {
    static let shared = SavedPromptStore(deps: .live)

    private(set) var prompts: [SavedPrompt] = []
    /// A read has answered for the assistant shown (the page shows its empty state only then).
    private(set) var loaded = false
    /// False on an assistant from before saved prompts (404): the page says so and the "/" list has none.
    private(set) var supported = true
    /// Why the latest read failed; the page shows it only when it has no list to show.
    private(set) var error: String?
    /// The prompts a delete or a move is on its way for (their rows wait).
    private(set) var pending: Set<String> = []

    @ObservationIgnored private let deps: AssistantDeps
    /// The latest read: an older one that answers after it does not land, nor one from before a change made here.
    @ObservationIgnored private var reads = 0
    @ObservationIgnored private var libraryRead: Task<Void, Never>?
    /// Which assistant the list is: `forget()` moves it on, and a change that answers after that leaves the list alone
    /// (the assistant before's prompts would show in the new one's chats).
    private(set) var epoch = 0
    /// Prompts deleted here (on their way or done): a move that answers after a delete does not bring one back.
    @ObservationIgnored private var deleted: Set<String> = []

    #if os(iOS)
    @ObservationIgnored lazy var placements = UIPlacementReader(scope: HubLink.placementScope, region: SavedPromptPlacement.region)
    private(set) var placementManager: String?
    @ObservationIgnored private var placementClient: APIClient?

    func matchesDraft(_ key: SessionKey, model: AppModel) -> Bool {
        guard key.group == model.hub?.group, let row = model.session(key),
              !row.assistant || key == model.assistantCurrent else { return false }
        guard let placementManager else { return true }
        let owner = row.manager.flatMap { $0.isEmpty ? nil : $0 } ?? model.managerRoster?.defaultID
        return placementManager == model.promptPlacementManager && placementManager == owner
    }

    func draftText(_ id: String, epoch: Int, pinned: Bool) -> String? {
        guard epoch == self.epoch else { return nil }
        let visibility = SavedPromptPlacement.visibility(id, in: placements.projection)
        guard pinned ? visibility == .pinned : visibility != .hidden else { return nil }
        return prompts.first { $0.id == id }?.text
    }

    func followPlacements(hub: HubLink?, manager: String?, reconnect: Bool) {
        guard let hub, !hub.isDemo else { return }
        let hello = UIPlacementHello(features: hub.hello.features, owner: hub.hello.readOnly ? nil : hub.hello.uiPlacementsOwner)
        guard let manager, hello.owner != nil else {
            if placementManager != nil { forget(); reload() }
            if hub.surfaceCapabilitiesConfig != nil, hello.owner == nil {
                placements.hello(hello) { throw CancellationError() }
            }
            return
        }
        let client = hub.placementAPI
        let changed = placementManager != manager || placementClient?.config != client.config || placementClient?.group != client.group
        guard changed || reconnect else { return }
        if changed { forget() }
        placementManager = manager
        placementClient = client.manager(manager)
        let id = UIPlacementManagerID(manager)
        placements.hello(hello, privateManager: id, write: { try await client.requestUIPlacements($0, privateManager: id) }) {
            try await client.requestUIPlacements(privateManager: id)
        }
        reload()
    }
    #endif

    init(deps: AssistantDeps) { self.deps = deps }

    /// Reads the list again (hello, the event, the page's pull to refresh); a read already under way is overtaken.
    @discardableResult
    func reload() -> Task<Void, Never> {
        libraryRead?.cancel()
        let task = Task { await load() }
        libraryRead = task
        return task
    }

    private var api: APIClient? {
        #if os(iOS)
        if let placementClient { return placementClient }
        #endif
        return deps.api()
    }

    func load() async {
        guard !Task.isCancelled, let api else { return }
        reads += 1
        let read = reads
        do {
            let list = try await api.savedPrompts()
            guard read == reads, !Task.isCancelled else { return }
            prompts = list.filter { !pending.contains($0.id) || !deleted.contains($0.id) }
            supported = true
            error = nil
        } catch {
            guard read == reads, !Task.isCancelled else { return }
            if TodosLogic.isOldHub(error) {
                prompts = []
                supported = false
                self.error = nil
            } else {
                self.error = error.shown ?? self.error
            }
        }
        loaded = true
    }

    /// Another hub or assistant: nothing of the one before stays (its list would be offered in the wrong chats).
    func forget() {
        libraryRead?.cancel()
        libraryRead = nil
        reads += 1
        epoch += 1
        #if os(iOS)
        placementManager = nil
        placementClient = nil
        placements.reset()
        #endif
        deleted = []
        prompts = []
        loaded = false
        supported = true
        error = nil
        pending = []
    }

    /// Adds a prompt (`id` nil) or changes one; the hub's refusal is thrown so the editor keeps what was typed.
    @discardableResult
    func save(id: String?, name: String, text: String) async throws -> SavedPrompt {
        guard let api else { throw APIError(status: 0, message: String(localized: "Not connected to the hub.")) }
        let mine = epoch
        let saved = try await api.saveSavedPrompt(id: id, name: SavedPromptRules.cleanName(name), text: text)
        guard mine == epoch else { return saved }
        reads += 1 // a read under way from before this change would put the old list back
        if let i = prompts.firstIndex(where: { $0.id == saved.id }) { prompts[i] = saved } else { prompts.append(saved) }
        #if os(iOS)
        placements.recommendationChanged()
        #endif
        return saved
    }

    /// Moves a prompt one place up (-1) or down (+1): at once on screen, back with the reason if the hub refuses. A list
    /// that changed elsewhere in the meantime (409) is read again.
    func move(_ id: String, by step: Int) async {
        guard let api, let from = prompts.firstIndex(where: { $0.id == id }) else { return }
        let to = from + step
        guard prompts.indices.contains(to), pending.isEmpty else { return }
        let before = prompts, mine = epoch, deletedBefore = deleted
        prompts.swapAt(from, to)
        pending.insert(id)
        reads += 1
        defer { if mine == epoch { pending.remove(id) } }
        do {
            let answer = try await api.orderSavedPrompts(prompts.map(\.id))
            guard mine == epoch else { return }
            prompts = answer.filter { !deleted.contains($0.id) }
        } catch {
            guard mine == epoch else { return }
            prompts = before.filter { !deleted.contains($0.id) }
            if (error as? APIError)?.status == 409 {
                // a delete made here meanwhile changed the ids the order was sent with: nothing to tell
                if deleted == deletedBefore {
                    deps.toast(Toast(String(localized: "The list changed on another device. Here it is as it is now.")))
                }
                await load()
            } else {
                deps.report(error)
            }
        }
    }

    /// Deletes a prompt: gone at once, back in its place with the reason if the hub refuses.
    func delete(_ id: String) async {
        guard let api, let at = prompts.firstIndex(where: { $0.id == id }) else { return }
        let removed = prompts.remove(at: at), mine = epoch
        pending.insert(id)
        deleted.insert(id)
        reads += 1
        defer { if mine == epoch { pending.remove(id) } }
        do {
            try await api.deleteSavedPrompt(id)
            guard mine == epoch else { return }
            reads += 1
            #if os(iOS)
            placements.recommendationChanged()
            #endif
        } catch {
            guard mine == epoch else { return }
            deleted.remove(id)
            prompts.insert(removed, at: min(at, prompts.count))
            deps.report(error)
        }
    }

    /// Whether an `assistant_saved_prompts` event is about the assistant shown: one without `manager` is the default
    /// assistant's, one with it only that assistant's (docs/protocol/protocol.md, the event's row).
    static func concerns(eventManager: String?, shownManager: String?) -> Bool {
        (eventManager?.isEmpty == false ? eventManager : nil) == (shownManager?.isEmpty == false ? shownManager : nil)
    }
}
