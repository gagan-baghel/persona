import Foundation
import Observation
import PersonaWire

/// Per-hub Agents display settings (`GET`/`PUT /api/v1/agents/display-settings`), and the Changed files card's switch
/// (`GET`/`PUT /api/v1/agents/turn-changes/settings`, #23287).
@Observable @MainActor
final class AgentsDisplayStore {
    nonisolated struct Cached: Codable, Equatable, Sendable { var useHerdrTabName: Bool?; var hideAgentIntroducedUnread: Bool? = nil; var sort: String? = nil; var turnChangesShown: Bool? = nil }
    struct Deps { var api: () -> APIClient?; var loadCache: () -> Cached? = { nil }; var saveCache: (Cached?) -> Void = { _ in } }
    private struct FieldState { var saving = false; var error: String?; var pending: Bool? }

    private(set) var useHerdrTabName: Bool? { didSet { if useHerdrTabName != oldValue { onChange?() } } }
    private(set) var hideAgentIntroducedUnread: Bool? { didSet { if hideAgentIntroducedUnread != oldValue { onChange?() } } }
    /// The hub's word for the Agents list's order (#18750, #21953): nil from an older hub (no `sort`), "" while nobody
    /// chose one there. Not `onChange`: the list reads it through `sort`.
    private(set) var sortWord: String?
    /// The order the hub keeps, every device's; nil where it keeps none or cannot keep one (an older hub), and the
    /// device's own (`dev.sort`) shows.
    var sort: AgentSort? { AgentSort(hubWord: sortWord) }
    /// Whether choosing an order saves it on the hub (it has `sort`, chosen or not).
    var keepsSort: Bool { sortWord != nil }
    private var herdr = FieldState(); private var quiet = FieldState()
    private var sortSaving = false
    @ObservationIgnored private var sortRevision = 0
    var saving: Bool { herdr.saving }; var error: String? { herdr.error }; var pendingSave: Bool? { herdr.pending }
    var savingHideAgentIntroducedUnread: Bool { quiet.saving }; var hideAgentIntroducedUnreadError: String? { quiet.error }; var pendingHideAgentIntroducedUnreadSave: Bool? { quiet.pending }
    /// Settings › Agent › "Changed files after each reply" (#23287): whether a finished Agent reply ends with the card of
    /// the files it changed, the hub's switch every device follows. nil until the hub answered, and on a hub without the
    /// switch: the card stays off either way (`turnChangesOn`).
    private(set) var turnChangesShown: Bool?
    /// The hub has no such switch (an older one, 404): Settings shows it off and unavailable, and nothing is saved.
    private(set) var turnChangesUnsupported = false
    /// Whether this device may change the switch (`can_write`).
    private(set) var turnChangesCanWrite = true
    private var turn = FieldState()
    @ObservationIgnored private var turnRevision = 0
    /// Whether the chat draws, and counts, the Changed files card: only once the hub said it is on.
    var turnChangesOn: Bool { turnChangesShown == true }
    var savingTurnChanges: Bool { turn.saving }; var turnChangesError: String? { turn.error }; var pendingTurnChangesSave: Bool? { turn.pending }

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored var onChange: (() -> Void)?
    @ObservationIgnored private var revision = 0
    @ObservationIgnored private var readingTask: Task<Void, Never>?

    init(deps: Deps) { self.deps = deps; if let c = deps.loadCache() { useHerdrTabName = c.useHerdrTabName; hideAgentIntroducedUnread = c.hideAgentIntroducedUnread; sortWord = c.sort; turnChangesShown = c.turnChangesShown } }
    static func cacheName(_ group: String) -> String { group.isEmpty ? "agents-display" : "agents-display." + group }
    static func forget(group: String, in folder: URL? = nil) { StateCache.remove(cacheName(group), in: folder) }

    func refresh() async {
        if let existing = readingTask { await existing.value; return }
        let mine = revision, mineSort = sortRevision
        let task = Task { [weak self] in
            guard let self, let api = self.deps.api() else { return }
            // the two routes side by side: an older hub answers one and not the other
            async let turnRead: Void = self.readTurnChanges(api)
            await self.readDisplay(api, mine: mine, mineSort: mineSort)
            await turnRead
        }
        readingTask = task; await task.value; if readingTask == task { readingTask = nil }
    }

    private func readDisplay(_ api: APIClient, mine: Int, mineSort: Int) async {
        do {
            let s = try await api.agentsDisplaySettings()
            guard mine == revision else { return }
            // a choice being saved, or saved since this read began, is newer than what it says
            if !sortSaving && mineSort == sortRevision { sortWord = s.sort }
            applyAcknowledged(herdr.saving ? useHerdrTabName : s.useHerdrTabName, quiet.saving ? hideAgentIntroducedUnread : s.hideAgentIntroducedUnread)
            if !herdr.saving && herdr.pending == nil { herdr.error = nil }
            if !quiet.saving && quiet.pending == nil { quiet.error = nil }
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == revision else { return }
            if !sortSaving { sortWord = nil }
            applyAcknowledged(herdr.saving ? useHerdrTabName : nil, quiet.saving ? hideAgentIntroducedUnread : nil)
            if !herdr.saving { herdr = FieldState() }; if !quiet.saving { quiet = FieldState() }
        } catch {}
    }

    /// Reads the Changed files switch; a save on its way, or one made since this read began, is newer than what it says.
    private func readTurnChanges(_ api: APIClient) async {
        let mine = turnRevision
        do {
            let s = try await api.turnChangesSettings()
            guard mine == turnRevision, !turn.saving else { return }
            applyTurnChanges(s.shown, unsupported: false, canWrite: s.canWrite ?? true)
            if turn.pending == nil { turn.error = nil }
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == turnRevision, !turn.saving else { return }
            applyTurnChanges(nil, unsupported: true, canWrite: false); turn = FieldState()
        } catch {}
    }

    /// Turns the Changed files card on or off for every device: kept only once the hub acknowledges it. A hub without
    /// the switch (404) keeps it off and says so (`turnChangesUnsupported`); any other failure keeps the last
    /// acknowledged value and offers Retry.
    @discardableResult func setTurnChangesShown(_ shown: Bool) async -> Bool {
        guard !turn.saving else { return false }
        guard let api = deps.api() else { turn.error = String(localized: "Not connected to the hub yet"); turn.pending = shown; return false }
        turnRevision &+= 1; let mine = turnRevision
        turn = FieldState(saving: true, error: nil, pending: shown)
        defer { if mine == turnRevision { turn.saving = false } }
        do {
            let ack = try await api.setTurnChangesShown(shown); guard mine == turnRevision else { return false }
            applyTurnChanges(ack.shown, unsupported: false, canWrite: ack.canWrite ?? true); turn = FieldState(); return true
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == turnRevision else { return false }
            applyTurnChanges(nil, unsupported: true, canWrite: false); turn = FieldState(); return false
        } catch {
            guard mine == turnRevision else { return false }
            if !error.isCancellation { turn.error = error.shown ?? error.localizedDescription }
            return false
        }
    }
    func retryTurnChanges() async { if let v = turn.pending { await setTurnChangesShown(v) } else { await refresh() } }

    private func applyTurnChanges(_ shown: Bool?, unsupported: Bool, canWrite: Bool) {
        if turnChangesShown != shown { turnChangesShown = shown }
        if turnChangesUnsupported != unsupported { turnChangesUnsupported = unsupported }
        if turnChangesCanWrite != canWrite { turnChangesCanWrite = canWrite }
        saveCache()
    }

    @discardableResult func setUseHerdrTabName(_ enabled: Bool) async -> Bool { await saveField(enabled, state: \.herdr) { try await $0.setAgentsUseHerdrTabName(enabled) } }
    func retry() async { if let v = herdr.pending { await setUseHerdrTabName(v) } else { await refresh() } }
    @discardableResult func setHideAgentIntroducedUnread(_ enabled: Bool) async -> Bool { await saveField(enabled, state: \.quiet) { try await $0.setAgentsHideAgentIntroducedUnread(enabled) } }
    func retryHideAgentIntroducedUnread() async { if let v = quiet.pending { await setHideAgentIntroducedUnread(v) } else { await refresh() } }

    /// Saves `next` as the hub's order (#21953): shown at once, kept once the hub acknowledges it, put back when the hub
    /// refuses it (an answer-only device's 403) or cannot be reached. Nothing on a hub that keeps no order (an older
    /// one): the device's own choice is the order there.
    @discardableResult func setSort(_ next: AgentSort) async -> Bool {
        guard keepsSort, let api = deps.api() else { return false }
        sortRevision &+= 1; let mine = sortRevision
        let before = sortWord
        sortSaving = true; sortWord = next.hubWord
        defer { if mine == sortRevision { sortSaving = false } }
        do {
            let ack = try await api.setAgentsSort(next.hubWord); guard mine == sortRevision else { return false }
            sortWord = ack.sort ?? next.hubWord; saveCache(); return true
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == sortRevision else { return false }
            sortWord = nil; saveCache(); return false
        } catch {
            guard mine == sortRevision else { return false }
            sortWord = before; return false
        }
    }

    private func saveField(_ enabled: Bool, state kp: ReferenceWritableKeyPath<AgentsDisplayStore, FieldState>, send: (APIClient) async throws -> APIClient.AgentsDisplaySettings) async -> Bool {
        guard !self[keyPath: kp].saving else { return false }
        guard let api = deps.api() else { self[keyPath: kp].error = String(localized: "Not connected to the hub yet"); self[keyPath: kp].pending = enabled; return false }
        revision &+= 1; let mine = revision
        self[keyPath: kp] = FieldState(saving: true, error: nil, pending: enabled)
        defer { if mine == revision { self[keyPath: kp].saving = false } }
        do {
            let ack = try await send(api); guard mine == revision else { return false }
            applyAcknowledged(ack.useHerdrTabName, ack.hideAgentIntroducedUnread); self[keyPath: kp] = FieldState(); return true
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == revision else { return false }
            applyAcknowledged(kp == \.herdr ? nil : useHerdrTabName, kp == \.quiet ? nil : hideAgentIntroducedUnread); self[keyPath: kp] = FieldState(); return false
        } catch {
            guard mine == revision else { return false }
            if !error.isCancellation { self[keyPath: kp].error = error.shown ?? error.localizedDescription }
            return false
        }
    }

    private func applyAcknowledged(_ nextHerdr: Bool?, _ nextHide: Bool?) {
        if useHerdrTabName != nextHerdr { useHerdrTabName = nextHerdr }
        if hideAgentIntroducedUnread != nextHide { hideAgentIntroducedUnread = nextHide }
        saveCache()
    }

    /// What the hub last acknowledged, for the next launch's first frame; nothing when it acknowledged none of them.
    private func saveCache() {
        let c = Cached(useHerdrTabName: useHerdrTabName, hideAgentIntroducedUnread: hideAgentIntroducedUnread, sort: sortWord, turnChangesShown: turnChangesShown)
        deps.saveCache(c == Cached(useHerdrTabName: nil) ? nil : c)
    }
}

extension APIClient {
    /// The Changed files card's switch (`GET`/`PUT /api/v1/agents/turn-changes/settings`, #23287;
    /// `server/internal/assistant/turnchanges`): one per hub, off until someone turns it on. 404 on a hub from before it.
    nonisolated struct TurnChangesSettings: Decodable, Equatable, Sendable {
        var shown: Bool
        var configured: Bool? = nil
        var canWrite: Bool? = nil

        enum CodingKeys: String, CodingKey {
            case shown, configured
            case canWrite = "can_write"
        }
    }

    func turnChangesSettings() async throws -> TurnChangesSettings {
        try JSON.decoder.decode(TurnChangesSettings.self, from: await request("GET", "/api/v1/agents/turn-changes/settings"))
    }

    /// Saves the switch for every device (`PUT {"shown": …}`), returning what the hub keeps now.
    func setTurnChangesShown(_ shown: Bool) async throws -> TurnChangesSettings {
        try JSON.decoder.decode(TurnChangesSettings.self, from: await request("PUT", "/api/v1/agents/turn-changes/settings", body: ["shown": shown]))
    }
}
