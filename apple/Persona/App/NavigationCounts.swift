import Foundation
import Observation
import PersonaWire

/// Owns the counts projection on the same actor as the app's socket and roster callbacks.
@Observable final class NavigationCounts {
    nonisolated static let cacheName = "navigation-counts"
    static let demo = "demo"

    private let folder: URL?
    private var store = CountsViewStore()
    private var demoStore = CountsViewStore()
    private var active: [String: String] = [:]
    @ObservationIgnored private var pairings: [String: [String]] = [:]
    @ObservationIgnored private var restored = false
    @ObservationIgnored private var reading: Task<CountsViewStore.Snapshot, Never>?

    init(folder: URL?) { self.folder = folder }

    nonisolated static func key(_ pairing: PairedHub) -> String {
        pairing.id + "-" + DeviceCredentialTrade.fingerprint(pairing.config.token)
    }

    func updatePairings(_ registry: HubRegistry) {
        let next = Dictionary(grouping: registry.hubs, by: \.group).mapValues { $0.map(Self.key) }
        guard next != pairings else { return }
        let allowed = Set(next.values.joined())
        let removed = Set(pairings.values.joined()).subtracting(allowed)
        let previous = store.snapshot
        for key in removed { store.signOut(of: key) }
        let selected = next.compactMapValues(\.first).merging(active.filter { group, key in
            next[group]?.contains(key) == true
        }) { _, current in current }
        pairings = next
        if selected != active { active = selected }
        if previous != store.snapshot { save() }
    }

    /// Reads on the write queue, so a reopen sees any preceding save or sign-out. Every socket waits for this read.
    func restore() async {
        guard !restored else { return }
        if reading == nil {
            reading = Task { [folder] in
                await withCheckedContinuation { continuation in
                    CacheWrites.enqueue {
                        continuation.resume(returning: StateCache.load(Self.cacheName, in: folder) ?? [:])
                    }
                }
            }
        }
        guard let snapshot = await reading?.value, !restored else { return }
        let allowed = Set(pairings.values.joined())
        let kept = snapshot.filter { allowed.contains($0.key) }
        store = CountsViewStore(snapshot: kept)
        reading = nil
        restored = true
        if kept != snapshot { save() }
    }

    func select(_ pairing: String, for group: String) {
        guard pairings[group]?.contains(pairing) == true, active[group] != pairing else { return }
        active[group] = pairing
    }

    func applyHello(_ hello: HubHello, for key: String) {
        if key == Self.demo {
            demoStore.applyHello(features: hello.features, for: key)
            return
        }
        let previous = store.snapshot
        store.applyHello(features: hello.features, for: key)
        if store.snapshot != previous { save() }
    }

    func receive(_ message: CountsViewMessage, from key: String) -> Bool {
        if key == Self.demo { return demoStore.receive(message, from: key) }
        var next = store
        guard next.receive(message, from: key) else { return false }
        store = next
        save()
        return true
    }

    @discardableResult
    func applyRoster(_ entries: [HubManager], for key: String) -> Bool {
        if key == Self.demo {
            demoStore.applyRoster(entries.map(\.countsRosterEntry), for: key)
            return true
        }
        var next = store
        next.applyRoster(entries.map(\.countsRosterEntry), for: key)
        guard next.snapshot != store.snapshot else { return false }
        store = next
        save()
        return true
    }

    func forgetDemo() { demoStore.signOut(of: Self.demo) }

    func resolve(_ ids: Set<CountsID>, in scopes: [String: CountsViewStore.Scope], demo: Bool) -> CountsResolution {
        if demo, let scope = scopes[""] { return demoStore.resolve(ids, in: [Self.demo: scope]) }
        var paired: [String: CountsViewStore.Scope] = [:]
        for (group, scope) in scopes {
            guard let key = active[group] else { return .unavailable }
            paired[key] = scope
        }
        return store.resolve(ids, in: paired)
    }

    private func save() {
        guard restored else { return }
        let snapshot = store.snapshot
        if snapshot.isEmpty {
            StateCache.removeInWriteOrder(Self.cacheName, in: folder)
        } else {
            StateCache.saveIfChanged(Self.cacheName, snapshot, in: folder)
        }
    }
}

extension AppModel {
    func syncCountsPairings() {
        #if os(iOS)
        guard !registryUnreadable else { return }
        navigationCounts.updatePairings(registry)
        countBadges()
        Task { [weak self] in
            guard let self else { return }
            await navigationCounts.restore()
            countBadges()
        }
        #endif
    }

    func prepareNavigationCounts(_ config: ServerConfig, group: String) async {
        await navigationCounts.restore()
        guard !Task.isCancelled, let key = countsKey(config, group: group) else { return }
        navigationCounts.select(key, for: group)
        countBadges()
    }

    /// An alternate address can use the pairing's bearer. An address learned from the mesh uses the token of a
    /// pairing in the same group. Never assign a superseded token to a new pairing's cache.
    private func countsKey(_ config: ServerConfig, group: String) -> String? {
        if config.isDemo { return NavigationCounts.demo }
        let candidates = registry.members(group).filter { $0.config.token == config.token }
        return (candidates.first { $0.configs.contains(config) } ?? candidates.first).map(NavigationCounts.key)
    }

    func countsHello(_ hello: HubHello, group: String) {
        guard let link = link(group), link.live.usesCountsView, let key = countsKey(link.config, group: group) else { return }
        link.countsHello = (link.live.generation, key)
        navigationCounts.select(key, for: group)
        navigationCounts.applyHello(hello, for: key)
        countBadges()
    }

    func countsKey(for link: HubLink) -> String? {
        guard let hello = link.countsHello, hello.generation == link.live.generation,
              countsKey(link.config, group: link.group) == hello.key else { return nil }
        return hello.key
    }

    /// The shell includes every other group and follows the selected assistant within the current group.
    func tabCount(_ id: CountsID) -> CountsResolution {
        resolveNavigationCounts([id], in: Dictionary(uniqueKeysWithValues: groupIDs.map { group in
            (group, group == hub?.group ? currentCountsScope : .allManagers)
        }))
    }

    private var currentCountsScope: CountsViewStore.Scope {
        if let current = assistantScope?.current { return .manager(current) }
        return .allManagers
    }

    func resolveNavigationCounts(_ ids: Set<CountsID>, in scopes: [String: CountsViewStore.Scope]) -> CountsResolution {
        #if os(iOS)
        navigationCounts.resolve(ids, in: scopes, demo: isDemo)
        #else
        .legacyHub
        #endif
    }

    /// The To-dos drawer follows the current hub and assistant, like its page.
    var todoNavigationCount: Int? {
        guard let group = hub?.group else { return nil }
        return resolveNavigationCounts([.todosNeedsYou], in: [group: currentCountsScope])
            .number { TodoStore.shared.legacySidebarCount }
    }

    func appIconCount(inboxUnread: () -> Int) -> Int {
        guard isPaired else { return 0 }
        let scopes = Dictionary(uniqueKeysWithValues: groupIDs.map { ($0, CountsViewStore.Scope.allManagers) })
        return resolveNavigationCounts([.agentsNeedsYou, .personaCards, .inboxUnread], in: scopes)
            .number {
                #if os(iOS)
                let unread = hiddenNavigationPages.contains(.inbox) ? 0 : inboxUnread()
                #else
                let unread = inboxUnread()
                #endif
                return AppIconBadge.count(badges, inboxUnread: unread, paired: true)
            } ?? 0
    }

    func usesLegacySwitcherCounts(in group: String) -> Bool {
        resolveNavigationCounts([.agentsNeedsYou], in: [group: .allManagers]) == .legacyHub
    }

    func resolvedTabBadges() -> TabBadges {
        let agents = tabCount(.agentsNeedsYou)
        let persona = tabCount(.personaCards)
        let legacy = agents == .legacyHub ? legacyTabBadges() : TabBadges()
        return TabBadges(assistant: persona.number { legacy.assistant }, agents: agents.number { legacy.agents })
    }

    private func legacyTabBadges() -> TabBadges {
        let scope = assistantScope
        func place(_ key: SessionKey) -> TabBadges.Place {
            TabBadges.place(key, session: latest(key), quiet: isQuiet(key), mutes: pinsStore(key.group)?.mutes)
        }
        let session = cardSessionResolver()
        var assistant = 0
        for ix in interactions.values where !ix.isDisplayMirror && session(ix.sessionKey)?.hiddenByDirectory != true && !ix.supervisorHeld {
            guard scope.has(ix.manager ?? session(ix.sessionKey)?.manager, group: ix.group) else { continue }
            switch place(ix.sessionKey) {
            case .assistant, .quiet: assistant += 1
            case .agents, .muted: break
            }
        }
        let waitingNow = waitingRows(scoped(allSessions), reading: session)
        let agents = AgentsNeedsYou.badge(AgentsNeedsYou.rows(cards: scopedInteractions, waiting: AgentsNeedsYou.waiting(waitingNow)),
                                         session: latest, place: place)
        return TabBadges(assistant: assistant, agents: agents)
    }

    func legacyWaitingAgents() -> [String: Int] {
        guard let group = hub?.group, let roster = managerRosters[group], roster.isMulti,
              usesLegacySwitcherCounts(in: group) else { return [:] }
        let rows = needsYou.flatMap { $0.group == group ? $0.rows : nil } ?? allSessions
        let resolve = cardSessionResolver()
        return AssistantBadges.waiting(roster: roster, group: group, sessions: waitingRows(rows, reading: resolve),
                                       interactions: directoryVisibleInteractions(reading: resolve),
                                       known: resolve) { key, session in
            if session?.hiddenByDirectory == true || resolve(key)?.hiddenByDirectory == true { return false }
            switch TabBadges.place(key, session: session, quiet: session?.quiet == true || isQuiet(key), mutes: pinsStore(key.group)?.mutes) {
            case .assistant, .agents: return true
            case .quiet, .muted: return false
            }
        }
    }
}

extension TodoStore {
    /// The previous sidebar count for an older hub. The list that was already open determines which rule it used.
    fileprivate var legacySidebarCount: Int {
        TodosV1.shared.isOn && !TodoWorkspace.shared.holdsToday ? countsSource.needsYou : badgeCount
    }
}
