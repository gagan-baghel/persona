import SwiftUI
import PersonaWire

/// Concurrent multi-source conversation store for all enabled `contributes.messaging` sources on a hub.
/// Each source keeps its own pagination cursor, pinned snapshot, and error state; failed refreshes retain the last
/// known conversations (failed reads are unknown, never empty).
@MainActor @Observable
final class MessagingMultiSourceModel {
    typealias ClientFactory = (ServerConfig, Int?, String) -> APIClient

    private struct SourceBucket {
        var conversations: [LarkConversation] = []
        var pinned: [LarkConversation] = []
        var nextCursor: String?
        var loadedPages = 1
        var failed = false
        var pageFailed = false
        var loadingMore = false
    }

    private nonisolated struct RefreshPayload: Sendable {
        let conversations: [LarkConversation]
        let nextCursor: String?
        let loadedPages: Int
        let pinned: [LarkConversation]?
    }

    private(set) var conversations: [LarkConversation] = []
    private(set) var pinned: [LarkConversation] = []
    private(set) var filter: LarkConversationsModel.Filter = .all
    private(set) var loading = false
    private(set) var failed = false
    private(set) var pageFailed = false
    private(set) var hasMore = false

    @ObservationIgnored private var config: ServerConfig
    @ObservationIgnored private var account: Int?
    @ObservationIgnored private var accountName: String?
    @ObservationIgnored private let makeClient: ClientFactory
    @ObservationIgnored private var activeSources: [ExtensionMessagingSource] = []
    @ObservationIgnored private var buckets: [String: SourceBucket] = [:]
    @ObservationIgnored private var revision = 0

    init(
        config: ServerConfig,
        account: Int? = nil,
        accountName: String? = nil,
        makeClient: @escaping ClientFactory = { cfg, account, sourceID in
            APIClient(config: cfg).lark(account).messaging(sourceID)
        }
    ) {
        self.config = config
        self.account = account
        self.accountName = accountName
        self.makeClient = makeClient
    }

    func hasMore(for sourceID: String) -> Bool {
        buckets[sourceID]?.nextCursor != nil
    }

    func configure(config: ServerConfig, sources: [ExtensionMessagingSource], account: Int? = nil, accountName: String? = nil) async {
        let contextChanged = self.config != config || self.account != account
        let changed = contextChanged || activeSources.map(\.id) != sources.map(\.id)
        self.config = config
        self.account = account
        self.accountName = accountName
        self.activeSources = sources
        if contextChanged {
            buckets = [:]
        } else {
            let allowed = Set(sources.map(\.id))
            buckets = buckets.filter { allowed.contains($0.key) }
        }
        rebuild()
        if changed {
            await refresh()
        }
    }

    func select(_ value: LarkConversationsModel.Filter) async {
        guard value != filter else { return }
        filter = value
        rebuild()
    }

    func refresh() async {
        guard !activeSources.isEmpty else {
            buckets = [:]
            loading = false
            rebuild()
            return
        }
        revision += 1
        let rev = revision
        if conversations.isEmpty { loading = true }
        let snapshotSources = activeSources
        let baseConfig = config
        let reqAccount = snapshotSources.count == 1 ? account : nil
        let reqAccountName = snapshotSources.count == 1 ? accountName : nil
        let targetPagesBySource = Dictionary(uniqueKeysWithValues: snapshotSources.map {
            ($0.id, max(1, buckets[$0.id]?.loadedPages ?? 1))
        })

        let results: [(String, Result<RefreshPayload, Error>)] = await withTaskGroup(
            of: (String, Result<RefreshPayload, Error>).self
        ) { group in
            for source in snapshotSources {
                let caps = MessagingCapabilities(source: source)
                // Only the Lark source uses numeric Lark gateway accounts (`choice`); generic sources use opaque account IDs.
                let useLarkAccount = source.id == "lark" && caps.hasAccounts
                let api = makeClient(baseConfig, useLarkAccount ? reqAccount : nil, source.id)
                let stampAccount = useLarkAccount ? reqAccount : nil
                let stampAccountName = useLarkAccount ? reqAccountName : nil
                let targetPages = targetPagesBySource[source.id] ?? 1
                group.addTask {
                    let stamp: ([LarkConversation]) -> [LarkConversation] = { items in
                        items.map { item in
                            var copy = item
                            copy.sourceID = source.id
                            copy.sourceName = source.name
                            if let stampAccount { copy.account = stampAccount }
                            if let stampAccountName { copy.accountName = stampAccountName }
                            return copy
                        }
                    }
                    do {
                        var rows: [LarkConversation] = []
                        var seenKeys = Set<String>()
                        var seenCursors = Set<String>()
                        var cursor: String?
                        var fetchedPages = 0
                        repeat {
                            let page = try await api.messagingConversations(source.id, cursor: cursor, pinned: false)
                            for item in stamp(page.conversations) where seenKeys.insert(item.key).inserted {
                                rows.append(item)
                            }
                            fetchedPages += 1
                            cursor = page.nextCursor.flatMap { $0.isEmpty || !seenCursors.insert($0).inserted ? nil : $0 }
                        } while cursor != nil && fetchedPages < targetPages

                        let pinnedList: [LarkConversation]?
                        if caps.hasPinned {
                            do {
                                pinnedList = stamp(try await api.messagingConversations(source.id, cursor: nil, pinned: true).conversations)
                            } catch {
                                // Failed reads are unknown: preserve the last known pinned snapshot on transient errors.
                                pinnedList = nil
                            }
                        } else {
                            pinnedList = []
                        }
                        return (source.id, .success(RefreshPayload(
                            conversations: rows,
                            nextCursor: cursor,
                            loadedPages: fetchedPages,
                            pinned: pinnedList
                        )))
                    } catch {
                        return (source.id, .failure(error))
                    }
                }
            }
            var collected: [(String, Result<RefreshPayload, Error>)] = []
            for await entry in group {
                collected.append(entry)
            }
            return collected
        }

        guard rev == revision else { return }
        for (sourceID, outcome) in results {
            var bucket = buckets[sourceID] ?? SourceBucket()
            switch outcome {
            case .success(let payload):
                bucket.conversations = payload.conversations
                bucket.nextCursor = payload.nextCursor
                bucket.loadedPages = max(1, payload.loadedPages)
                if let pins = payload.pinned {
                    bucket.pinned = pins
                }
                bucket.failed = false
                bucket.pageFailed = false
            case .failure:
                // Failed reads are unknown: preserve last known conversations for this source.
                bucket.failed = true
            }
            buckets[sourceID] = bucket
        }
        loading = false
        rebuild()
    }

    func more(sourceID: String? = nil) async {
        let targets = activeSources.filter { source in
            if let sourceID, source.id != sourceID { return false }
            guard let bucket = buckets[source.id] else { return false }
            return bucket.nextCursor != nil && !bucket.loadingMore
        }
        guard !targets.isEmpty else { return }
        let rev = revision
        for source in targets { buckets[source.id]?.loadingMore = true }
        let baseConfig = config
        let reqAccount = activeSources.count == 1 ? account : nil
        let reqAccountName = activeSources.count == 1 ? accountName : nil

        let results: [(String, Result<([LarkConversation], String?), Error>)] = await withTaskGroup(
            of: (String, Result<([LarkConversation], String?), Error>).self
        ) { group in
            for source in targets {
                guard let cursor = buckets[source.id]?.nextCursor else { continue }
                let caps = MessagingCapabilities(source: source)
                let useLarkAccount = source.id == "lark" && caps.hasAccounts
                let api = makeClient(baseConfig, useLarkAccount ? reqAccount : nil, source.id)
                let stampAccount = useLarkAccount ? reqAccount : nil
                let stampAccountName = useLarkAccount ? reqAccountName : nil
                group.addTask {
                    do {
                        let page = try await api.messagingConversations(source.id, cursor: cursor, pinned: false)
                        let stamped = page.conversations.map { item -> LarkConversation in
                            var copy = item
                            copy.sourceID = source.id
                            copy.sourceName = source.name
                            if let stampAccount { copy.account = stampAccount }
                            if let stampAccountName { copy.accountName = stampAccountName }
                            return copy
                        }
                        let cleanNext = page.nextCursor.flatMap { $0.isEmpty || $0 == cursor ? nil : $0 }
                        return (source.id, .success((stamped, cleanNext)))
                    } catch {
                        return (source.id, .failure(error))
                    }
                }
            }
            var collected: [(String, Result<([LarkConversation], String?), Error>)] = []
            for await entry in group {
                collected.append(entry)
            }
            return collected
        }

        for source in targets { buckets[source.id]?.loadingMore = false }
        guard rev == revision else { return }
        for (sourceID, outcome) in results {
            var bucket = buckets[sourceID] ?? SourceBucket()
            switch outcome {
            case .success(let (items, next)):
                var seen = Set(bucket.conversations.map(\.key))
                for item in items where seen.insert(item.key).inserted {
                    bucket.conversations.append(item)
                }
                bucket.nextCursor = next
                bucket.loadedPages += 1
                bucket.pageFailed = false
            case .failure:
                bucket.pageFailed = true
            }
            buckets[sourceID] = bucket
        }
        rebuild()
    }

    private func rebuild() {
        let lists = activeSources.compactMap { buckets[$0.id]?.conversations }
        let pinLists = activeSources.compactMap { buckets[$0.id]?.pinned }
        conversations = LarkAgentFeed.mergeSources(lists)
        pinned = LarkAgentFeed.mergeSources(pinLists)
        failed = activeSources.contains { buckets[$0.id]?.failed == true }
        pageFailed = activeSources.contains { buckets[$0.id]?.pageFailed == true }
        hasMore = activeSources.contains { buckets[$0.id]?.nextCursor != nil }
    }

    /// Source-key-safe version of `LarkConversationsModel.listed` so identical conversation ids across two sources
    /// never collide when merging pinned conversations into the feed.
    nonisolated static func listed(_ conversations: [LarkConversation], pinned: [LarkConversation], query: String,
                                   more: Bool = false) -> [LarkConversation] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard q.isEmpty else {
            return conversations.filter {
                $0.name.localizedStandardContains(q)
                    || $0.preview.localizedStandardContains(q)
                    || ($0.sourceName?.localizedStandardContains(q) == true)
            }
        }
        guard !pinned.isEmpty else { return conversations }
        let shelf = Set(pinned.map(\.key))
        let rest = conversations.filter { !shelf.contains($0.key) }
        let loaded = Dictionary(conversations.map { ($0.key, $0) }, uniquingKeysWith: { a, _ in a })
        let oldest = rest.last?.updatedAt
        var pins = pinned.map { loaded[$0.key] ?? $0 }.filter { pin in
            guard more else { return true }
            guard let time = pin.updatedAt, let oldest else { return false }
            return time >= oldest
        }
        pins.sort { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }
        var out: [LarkConversation] = []
        out.reserveCapacity(rest.count + pins.count)
        var next = pins.startIndex
        for row in rest {
            let time = row.updatedAt ?? .distantPast
            while next < pins.endIndex, (pins[next].updatedAt ?? .distantPast) >= time {
                out.append(pins[next]); next += 1
            }
            out.append(row)
        }
        out.append(contentsOf: pins[next...])
        return out
    }
}

/// One extra entry, not a second messaging implementation: destinations are the inbox's native chat.
struct LarkConversationsView: View {
    @Environment(AppModel.self) private var model
    var close: (() -> Void)? = nil

    var body: some View {
        if let config = model.config {
            LarkAccountsPage(config: config, close: close).id(config)
        }
    }
}

/// The Feishu accounts on the hub's Lark gateway (docs/extensions/feishu.md「Multiple accounts」): with more than one signed in, chips over the
/// list pick whose chats it shows; each account keeps its own list and cache.
private struct LarkAccountsPage: View {
    @State private var choice: LarkAccountChoice

    let close: (() -> Void)?

    init(config: ServerConfig, close: (() -> Void)?) {
        self.close = close
        _choice = State(initialValue: LarkAccountChoice(deps: .live(config)))
    }

    var body: some View {
        LarkConversationsPage(config: choice.config, choice: choice, close: close).id(choice.requestAccount)
    }
}

private nonisolated struct MultiSourceTaskKey: Equatable, Hashable, Sendable {
    var online: Bool
    var usesMultiSource: Bool
    var usesLegacyLark: Bool
    var sourceIDs: [String]
    var account: Int?
}

private struct LarkConversationsPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.shell) private var shell
    /// iPhone Duo's bars down the side: the shell's bar is the side rail there (`ShellSideRail`).
    @Environment(\.shellRailEdge) private var railEdge
    @Environment(\.scenePhase) private var phase
    private let config: ServerConfig
    @State private var store: LarkConversationsModel
    @State private var multiStore: MessagingMultiSourceModel
    @State private var path = NavigationPath()
    /// The personal Agents listed with the chats (`LarkAgentFeed`), while Settings › Messages › AI Assistants in Messages is on.
    @State private var agentFeed = LarkAgentFeedModel()
    /// Which source slice is selected (`all`, `.source(id)`, `agents`, or `coding`), orthogonal to the Unread filter.
    @State private var scope: LarkFeedScope = .all
    @State private var query = ""
    @State private var pins = LarkPinnedInteraction()
    @State private var canExpandPins = false
    @State private var scroll = LarkConversationScroll()
    /// The end of the list (the spinner) is on screen: pages keep coming while it stays there.
    @State private var endVisible = false
    /// State stays live across a scan's awaits, including when the shell retains a hidden tab.
    @State private var pageVisible = false
    @State private var sceneActive = false
    /// Pages a search has asked for since the query last changed (`searchPageLimit`).
    @State private var searchPages = 0
    var choice: LarkAccountChoice
    let close: (() -> Void)?

    /// A search reads on through this many pages by itself, then asks before going further back (#2823).
    private static let searchPageLimit = 8
    /// At least this long between two refreshes of the list: a busy account sends an event for every message (#2823),
    /// and one that page 1 cannot answer reads every loaded page again.
    private static let refreshGap: Duration = .seconds(1)
    /// The next page is asked for when the row this far from the end comes on screen.
    private static let prefetchRows = 10

    init(config: ServerConfig, choice: LarkAccountChoice, close: (() -> Void)?) {
        self.config = config
        self.close = close
        self.choice = choice
        _store = State(initialValue: LarkConversationsModel(deps: .live(config, account: choice.requestAccount,
                                                                          accountName: choice.selectedName)))
        _multiStore = State(initialValue: MessagingMultiSourceModel(config: config, account: choice.requestAccount,
                                                                    accountName: choice.selectedName))
    }
    private var display: LarkMessageDisplay { model.hub?.larkDisplay.policy ?? .hidden }

    private var discoveredSources: [ExtensionMessagingSource] { model.hub?.messagingSources ?? [] }
    private var enabledSources: [ExtensionMessagingSource] {
        discoveredSources.filter { MessagesPreference.shared.isSourceEnabled($0.id) }
    }
    private var usesMultiSource: Bool { !discoveredSources.isEmpty }
    private var usesLegacyLark: Bool { !usesMultiSource && model.larkFeatures.chats }
    private var isSingleLarkMessagingSource: Bool {
        enabledSources.count == 1
            && enabledSources[0].id == "lark"
            && MessagingCapabilities(source: enabledSources[0]).hasAccounts
    }
    private var supportsAccountChips: Bool {
        if usesLegacyLark { return choice.accounts.count > 1 }
        return isSingleLarkMessagingSource && choice.accounts.count > 1
    }
    private var activeFilter: LarkConversationsModel.Filter { usesMultiSource ? multiStore.filter : store.filter }
    private var activeLoaded: [LarkConversation] {
        usesMultiSource ? multiStore.conversations : (usesLegacyLark ? store.conversations : [])
    }
    private var activePinned: [LarkConversation] {
        usesMultiSource ? multiStore.pinned : (usesLegacyLark ? store.pinned : [])
    }
    private var activeHasMore: Bool {
        if usesMultiSource {
            if case .source(let sid) = activeScope { return multiStore.hasMore(for: sid) }
            return multiStore.hasMore
        }
        return usesLegacyLark ? store.nextCursor != nil : false
    }
    private var activeFailed: Bool { usesMultiSource ? multiStore.failed : (usesLegacyLark ? store.failed : false) }
    private var activePageFailed: Bool { usesMultiSource ? multiStore.pageFailed : (usesLegacyLark ? store.pageFailed : false) }
    private var activeLoading: Bool { usesMultiSource ? multiStore.loading : (usesLegacyLark ? store.loading : false) }
    private var hasAnyEnabledStream: Bool { !enabledSources.isEmpty || usesLegacyLark || mixesAgents || mixesCodingAgents }

    private var filtered: [LarkConversation] {
        if usesMultiSource {
            let base = multiStore.filter == .unread ? multiStore.conversations.filter { $0.badge > 0 } : multiStore.conversations
            return MessagingMultiSourceModel.listed(base, pinned: multiStore.filter == .all ? multiStore.pinned : [],
                                                    query: query, more: multiStore.hasMore)
        }
        guard usesLegacyLark else { return [] }
        return LarkConversationsModel.listed(store.conversations, pinned: store.filter == .all ? store.pinned : [],
                                             query: query, more: store.nextCursor != nil)
    }

    private var mixesAgents: Bool { MessagesPreference.shared.agentsInMessages }
    private var mixesCodingAgents: Bool { MessagesPreference.shared.codingAgentsInMessages }
    private var agents: [PersonalAgentSession] { mixesAgents ? agentFeed.sessions : [] }
    /// The coding Agents the Agents list shows (`RuntimeSessionLists.sessions`, every session until a hub's paged list
    /// lands), not `model.allSessions` itself, which redraws this page on every push about any Agent
    /// (`AllSessionsReadersTests`).
    private var codingAgents: [Session] {
        guard mixesCodingAgents else { return [] }
        return LarkAgentFeed.eligibleCoding(model.sessionLists.sessions)
    }
    private var activeScope: LarkFeedScope {
        switch scope {
        case .agents: agents.isEmpty ? .all : .agents
        case .coding: codingAgents.isEmpty ? .all : .coding
        case .source(let id): enabledSources.contains(where: { $0.id == id }) ? .source(id) : .all
        case .all: .all
        }
    }
    private var onlyNonLark: Bool { activeScope == .agents || activeScope == .coding }
    private var scopedSourceID: String? {
        if case .source(let id) = activeScope { id } else { nil }
    }
    private var showSourceBadge: Bool {
        enabledSources.count > 1 || (!enabledSources.isEmpty && (!agents.isEmpty || !codingAgents.isEmpty))
    }
    private var mutedCodingKeys: Set<SessionKey> {
        Set(codingAgents.compactMap { model.isMuted($0) ? $0.key : nil })
    }
    private var pinnedCodingKeys: Set<SessionKey> {
        Set(codingAgents.compactMap { model.isPinned($0.key) ? $0.key : nil })
    }

    /// The list: conversations from enabled messaging sources interleaved with personal Agents and active coding Agents.
    private func feed(_ chats: [LarkConversation]) -> [LarkFeedRow] {
        LarkAgentFeed.rows(chats: chats, loaded: activeLoaded, more: activeHasMore,
                           agents: agents, coding: codingAgents, mutedCoding: mutedCodingKeys,
                           query: query, scope: activeScope, unreadOnly: activeFilter == .unread)
    }

    /// The shelf: pinned chats, pinned personal Agents, and pinned coding Agents, on the "All" list without a search.
    private var shelf: [LarkFeedRow] {
        guard activeFilter == .all, query.isEmpty else { return [] }
        return LarkAgentFeed.shelf(chats: activePinned, agents: agents, pins: PersonalAgentPrefsStore.shared.prefs.pins,
                                   coding: codingAgents, codingPins: pinnedCodingKeys, scope: activeScope)
    }

    private var multiTaskKey: MultiSourceTaskKey {
        MultiSourceTaskKey(online: model.connection.shown == .online,
                           usesMultiSource: usesMultiSource,
                           usesLegacyLark: usesLegacyLark,
                           sourceIDs: enabledSources.map(\.id),
                           account: choice.requestAccount)
    }

    private func refreshActive() async {
        if usesMultiSource {
            await multiStore.refresh()
        } else if usesLegacyLark {
            await store.refresh()
        }
    }

    private func moreActive() async {
        if usesMultiSource {
            await multiStore.more(sourceID: scopedSourceID)
        } else if usesLegacyLark {
            await store.more()
        }
    }

    var body: some View {
        NavigationStack(path: $path) {
            ScrollViewReader { proxy in
            List {
                if query.isEmpty, supportsAccountChips {
                    LarkAccountChips(choice: choice)
                        .listRowInsets(EdgeInsets(top: Theme.Space.s, leading: 0, bottom: Theme.Space.s, trailing: 0))
                        .listRowSeparator(.hidden)
                        .themedRow()
                }
                if !shelf.isEmpty {
                    LarkPinnedShelf(conversations: shelf, interaction: $pins, expandable: $canExpandPins) { open($0) }
                        .id("feishu-pins")
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { scroll.shelfChanged($0) }
                        .background(LarkConversationScroll.Finder(scroll: scroll))
                        .listRowInsets(EdgeInsets(top: 0, leading: Theme.Space.page, bottom: 0, trailing: Theme.Space.page))
                        .listRowSeparator(.hidden)
                        .themedRow()
                }
                Section {
                    if !hasAnyEnabledStream {
                        empty
                            .listRowSeparator(.hidden)
                    } else if activeScope == .agents
                        ? !agents.contains(where: { activeFilter != .unread || $0.unreadCount > 0 })
                        : activeScope == .coding
                            ? !codingAgents.contains(where: { activeFilter != .unread || LarkAgentFeed.isUnreadCoding($0, muted: mutedCodingKeys.contains($0.key)) })
                            : (scopedSourceID != nil
                               ? filtered.filter { $0.sourceID == scopedSourceID }.isEmpty && !activeHasMore
                               : activeLoaded.isEmpty && !activeHasMore && agents.isEmpty && codingAgents.isEmpty) {
                        empty
                            .listRowSeparator(.hidden)
                    } else {
                        // Once per update: with a query it filters every loaded chat (`listed`), and three places read it.
                        let rows = feed(onlyNonLark ? [] : filtered)
                        if activeFailed, !onlyNonLark {
                            Button { Task { await refreshActive() } } label: {
                                Label(!usesMultiSource && store.needsUpgrade ? String(localized: "Update the hub to sync pinned chats · Check Again") : String(localized: "Not updated · Retry"), systemImage: Theme.Icon.retry)
                                    .font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                            }
                            .listRowSeparator(.hidden)
                        }
                        let prefetch = query.isEmpty && activeFilter == .all && !onlyNonLark ? rows.dropLast(Self.prefetchRows).last?.id : nil
                        ForEach(rows) { row in
                            feedLink(row)
                                .id(row.id)
                                .onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).minY } action: { scroll.reader.row(row.id, top: $0) }
                                .onDisappear { scroll.reader.gone(row.id) }
                                .onScrollVisibilityChange(threshold: 0.01) { visible in
                                    if visible, row.id == prefetch { Task { await moreActive() } }
                                }
                                .listRowInsets(EdgeInsets(top: 0, leading: Theme.Space.page, bottom: 0, trailing: Theme.Space.page))
                                .themedRow()
                        }
                        if rows.isEmpty, !query.isEmpty, !searchingOn {
                            EmptyStateView(symbol: Theme.Icon.search, title: String(localized: "No Results for “\(query)”"),
                                           message: !activeHasMore ? String(localized: "You can search chat names and recent messages. Try another word.")
                                                                   : String(localized: "Searched the latest \(activeLoaded.count) chats."))
                                .listRowSeparator(.hidden)
                                .listRowBackground(Color.clear)
                        }
                        if activeHasMore, !onlyNonLark {
                            Group {
                                if activePageFailed {
                                    Button("Retry [Lark Conversations View 8924c7]") { Task { await moreActive() } }.lineLimit(1)
                                } else if scansPages, searchPages >= Self.searchPageLimit {
                                    Button(activeFilter == .unread ? String(localized: "lark.filter.continue") : String(localized: "Search Older Chats")) {
                                        searchPages = 0; endVisible = true; resumePaging()
                                    }.lineLimit(1)
                                    .accessibilityIdentifier("feishu-filter-continue")
                                } else {
                                    VStack(spacing: Theme.Space.xs) {
                                        ProgressView()
                                        if !query.isEmpty {
                                            Text("Searched \(activeLoaded.count) chats, looking further back")
                                                .font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
                                        }
                                    }
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, Theme.Space.s)
                                    // Loads while it is on screen and goes on while it stays there (a short search's
                                    // results leave it in view); a task keyed on the cursor ran off screen too (#1034).
                                    .onScrollVisibilityChange(threshold: 0.01) { visible in
                                        endVisible = visible
                                        if visible { resumePaging() }
                                    }
                                    .onDisappear { endVisible = false }
                                }
                            }
                            .frame(maxWidth: .infinity)
                            .listRowSeparator(.hidden)
                        }
                    }
                } header: {
                    filters(proxy: proxy)
                        .id("feishu-filters")
                        .textCase(nil)
                        .listRowInsets(EdgeInsets())
                }
            }
            .listStyle(.plain)
            .listSectionSpacing(0)
            .accessibilityIdentifier("feishu-conversations")
            .onAppear {
                store.willChange = { [weak scroll] in scroll?.reader.willChange() }
                scroll.reader.reveal = { id, at in proxy.scrollTo(id, anchor: UnitPoint(x: 0.5, y: at)) }
            }
            .task {
                // Read once; a change comes as a settings event (AppModel).
                if let link = model.hub, link.larkDisplay.snapshot == nil { await link.larkDisplay.refresh(using: link.api) }
            }
            .onScrollGeometryChange(for: Double.self) { Double($0.contentOffset.y + $0.contentInsets.top) } action: { _, offset in
                updatePins(offset)
            }
            .onScrollPhaseChange { old, phase, context in
                let offset = Double(context.geometry.contentOffset.y + context.geometry.contentInsets.top)
                if phase != .idle { scroll.reader.cancel() }
                store.holdScrolling(phase != .idle)
                if (phase == .tracking || phase == .interacting) && old != .tracking && old != .interacting {
                    pins.beginDrag(scrollOffset: offset, shelfPassed: shelfPassed(offset), canExpand: activeFilter == .all && canExpandPins && query.isEmpty)
                }
                if old == .interacting && phase != .interacting && phase != .tracking {
                    updatePins(offset)
                    withAnimation(Theme.Motion.expand) { _ = pins.endDrag(canExpand: activeFilter == .all && canExpandPins && query.isEmpty) }
                } else if old == .tracking && phase != .interacting { pins.cancelDrag() }
            }
            .themedPage()
            .pageSearchable(text: $query, prompt: String(localized: "lark.searchChats", defaultValue: "Search chats", comment: "Search field over the Lark chats list"))
            .navigationTitle("Messages [Quote Views 4da199]")
            .navigationBarTitleDisplayMode(.inline)
            // Under the Duo's side bars Messages Settings stands with the system's items at the column's top, as on the open
            // Duo's tab, and the rail keeps the foot for the face and the system's search (#9837); no title there.
            .toolbar(shell == nil || railEdge != nil ? .visible : .hidden, for: .navigationBar)
            .toolbar(removing: shell != nil && railEdge != nil ? .title : nil)
            .safeAreaInset(edge: .top, spacing: 0) {
                if let shell, railEdge == nil { topBar(shell) }
            }
            .overlay {
                if let shell, let railEdge { sideRail(shell, edge: railEdge) }
            }
            .pageToolbar {
                if let close { SheetClose(action: close) }
                ToolbarItem(placement: .topBarTrailing) {
                    Button { openConnectionSettings() } label: {
                        Label(String(localized: "messages.settings.button", defaultValue: "Messages Settings", comment: "Button opening Settings › Messages"), systemImage: Theme.Icon.settings)
                    }
                    .accessibilityIdentifier("feishu-settings")
                }
            }
            }
            .navigationDestination(for: LarkConversation.self) { LarkChatView(conversation: $0, messageComposer: true) }
            .navigationDestination(for: PersonalAgentSession.self) { PersonalAgentSessionView(session: $0).id($0.id) }
            .navigationDestination(for: SessionKey.self) { key in ChatView(key: key).id(key) }
        }
        .onChange(of: store.accountID) { _, _ in path = NavigationPath(); pins = LarkPinnedInteraction() }
        .onChange(of: query) { _, _ in
            pins = LarkPinnedInteraction(); scroll.resetShelf()
            searchPages = 0
            resumePaging()
        }
        // A page held for a moving list lands when it rests: the end may still be on screen and want the next one.
        .onChange(of: store.nextCursor) { _, cursor in if cursor != nil { resumePaging() } }
        .onTabVisibility(appear: { pageVisible = true; resumePaging() }, disappear: { pageVisible = false })
        .onChange(of: phase, initial: true) { _, value in
            sceneActive = VisibleScenePolicy.permits(value)
            resumePaging()
        }
        .onChange(of: shelf.isEmpty) { _, empty in
            if empty { pins = LarkPinnedInteraction(); scroll.resetShelf() }
        }
        // The Agents and their pins, read again on the hub's `agents` events (PersonalAgentSync).
        .tabActiveTask(id: (model.connection.shown == .online) && mixesAgents) {
            guard mixesAgents, let api = model.hub?.api else { return }
            async let pinsRead: Void = PersonalAgentPrefsStore.shared.load(api)
            await agentFeed.watch(api)
            await pinsRead
        }
        .onDisappear { pins.cancelDrag(); store.holdScrolling(false); store.willChange = {} }
        .onChange(of: path.isEmpty, initial: true) { _, root in
            shell?.messagesAtRoot = root
            if root { resumePaging() }
        }
        .tabActiveTask(id: multiTaskKey) {
            guard model.connection.shown == .online else { return }
            if usesMultiSource {
                let changes = LarkSync.shared.listChanges()
                await multiStore.configure(config: config, sources: enabledSources,
                                           account: isSingleLarkMessagingSource ? choice.requestAccount : nil,
                                           accountName: isSingleLarkMessagingSource ? choice.selectedName : nil)
                if isSingleLarkMessagingSource {
                    await choice.load()
                }
                for await _ in changes {
                    guard !Task.isCancelled else { return }
                    await multiStore.refresh()
                    try? await Task.sleep(for: Self.refreshGap)
                }
            } else if usesLegacyLark {
                let changes = LarkSync.shared.listChanges()
                async let accounts: Void = choice.load()
                await store.refresh()
                await accounts
                for await change in changes {
                    guard !Task.isCancelled else { return }
                    if change.everything {
                        async let accounts: Void = choice.load()
                        await store.refresh()
                        await accounts
                    } else {
                        // Most events are new messages: page 1 alone, of this account's chats only.
                        await store.refreshHead(change.feeds(of: choice.requestAccount))
                    }
                    // Events that come meanwhile fold into one (the stream keeps the newest), and the next page gets its turn.
                    try? await Task.sleep(for: Self.refreshGap)
                }
            }
        }

    }

    /// A search with too little to show is still reading on through older pages.
    private var scansPages: Bool { !query.isEmpty || activeFilter == .unread }

    private var searchingOn: Bool {
        activeHasMore && !activePageFailed && searchPages < Self.searchPageLimit
    }

    /// Pages while the end of the list is on screen; a search counts its pages and stops at `searchPageLimit`.
    private func resumePaging() {
        guard pageVisible, sceneActive, path.isEmpty, endVisible else { return }
        Task { await loadAtEnd() }
    }

    private func loadAtEnd() async {
        let selected = activeFilter
        while !onlyNonLark, pageVisible, sceneActive, path.isEmpty, selected == activeFilter, endVisible, activeHasMore, !activePageFailed, !Task.isCancelled {
            let searching = scansPages
            if searching, searchPages >= Self.searchPageLimit { return }
            let beforeCount = activeLoaded.count
            let beforeCursor = store.nextCursor
            await moreActive()
            guard selected == activeFilter else { return }
            if usesMultiSource {
                if activeLoaded.count == beforeCount && !activeHasMore { return }
                if activeLoaded.count == beforeCount { return }
            } else if store.nextCursor == beforeCursor {
                return
            }
            if searching { searchPages += 1 }
        }
    }

    private func select(_ filter: LarkConversationsModel.Filter, proxy: ScrollViewProxy) {
        let wasScoped = activeScope != .all
        scope = .all
        guard filter != activeFilter || wasScoped else { return }
        searchPages = 0
        endVisible = false
        pins = LarkPinnedInteraction()
        scroll.resetShelf()
        Task {
            if usesMultiSource {
                await multiStore.select(filter)
            } else if usesLegacyLark {
                await store.select(filter)
            }
            let top = !shelf.isEmpty ? "feishu-pins" : "feishu-filters"
            proxy.scrollTo(top, anchor: .top)
        }
    }

    private func selectScope(_ next: LarkFeedScope, proxy: ScrollViewProxy) {
        guard activeScope != next else { return }
        scope = next
        searchPages = 0
        endVisible = false
        pins = LarkPinnedInteraction()
        scroll.resetShelf()
        proxy.scrollTo(!shelf.isEmpty ? "feishu-pins" : "feishu-filters", anchor: .top)
    }

    /// The section header pins below the page bar; the pinned shelf remains ordinary scrolling content above it.
    private func filters(proxy: ScrollViewProxy) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Theme.Space.flush) {
                filter(.all, title: String(localized: "lark.filter.all"), proxy: proxy)
                filter(.unread, title: String(localized: "lark.filter.unread"), proxy: proxy)
                if usesMultiSource, enabledSources.count > 1 || !agents.isEmpty || !codingAgents.isEmpty {
                    ForEach(enabledSources, id: \.id) { source in
                        sourcePill(source, proxy: proxy)
                    }
                }
                if !agents.isEmpty { agentsPill(proxy: proxy) }
                if !codingAgents.isEmpty { codingPill(proxy: proxy) }
            }
            .padding(.horizontal, Theme.Space.xxs)
            .background {
                RoundedRectangle(cornerRadius: Theme.Radius.control)
                    .fill(Theme.Fill.well)
                    .padding(.vertical, Theme.Space.sm)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Theme.Space.page)
        .background(Theme.pageBackground)
    }

    private func filter(_ value: LarkConversationsModel.Filter, title: String, proxy: ScrollViewProxy) -> some View {
        pill(title, selected: activeFilter == value && activeScope == .all, id: value.rawValue) { select(value, proxy: proxy) }
    }

    /// One messaging source alone (shown when more than one stream is enabled).
    private func sourcePill(_ source: ExtensionMessagingSource, proxy: ScrollViewProxy) -> some View {
        pill(source.name, selected: activeScope == .source(source.id), id: "source-" + source.id) {
            selectScope(.source(source.id), proxy: proxy)
        }
    }

    /// "AI Assistants": the personal Agents alone (the Feishu filter underneath stays as it was).
    private func agentsPill(proxy: ScrollViewProxy) -> some View {
        pill(String(localized: "lark.filter.agents", defaultValue: "AI Assistants", comment: "Messages filter: only the personal AI assistants"),
             selected: activeScope == .agents, id: "agents") {
            selectScope(.agents, proxy: proxy)
        }
    }

    /// "Coding Agents": active coding Agents alone (shown only when enabled in Settings and non-empty).
    private func codingPill(proxy: ScrollViewProxy) -> some View {
        pill(String(localized: "lark.filter.coding", defaultValue: "Coding Agents", comment: "Messages filter: only active coding Agents"),
             selected: activeScope == .coding, id: "coding") {
            selectScope(.coding, proxy: proxy)
        }
    }

    private func pill(_ title: String, selected: Bool, id: String, action: @escaping () -> Void) -> some View {
        Button {
            action()
            Haptics.tap()
        } label: {
            Text(title)
                .font(selected ? Theme.Font.captionStrong : Theme.Font.caption)
                // Section headers supply a secondary foreground; explicit semantic colors keep these controls legible.
                .foregroundStyle(selected ? Color.primary : Color.secondary)
                .lineLimit(1)
                .padding(.horizontal, Theme.Space.l)
                .padding(.vertical, Theme.Space.xs)
                .background(selected ? Theme.Fill.pressed : .clear, in: .rect(cornerRadius: Theme.Radius.control))
                .padding(.vertical, Theme.Space.s)
                .tapTargetHeight()
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("feishu-filter-" + id)
    }

    private func open(_ row: LarkFeedRow) {
        switch row {
        case .chat(let c): path.append(c)
        case .agent(let s): path.append(s)
        case .coding(let s): path.append(s.key)
        }
    }

    @ViewBuilder private func feedLink(_ row: LarkFeedRow) -> some View {
        switch row {
        case .chat(let c):
            NavigationLink(value: c) { LarkConversationRow(conversation: c, display: display, showSourceBadge: showSourceBadge) }
                .accessibilityIdentifier("feishu-chat-" + c.id)
        case .agent(let s):
            NavigationLink(value: s) { LarkAgentRow(session: s) }
                .accessibilityIdentifier("feishu-agent-" + s.id)
                .contextMenu {
                    let pinned = PersonalAgentPrefsStore.shared.prefs.isPinned(s.id)
                    Button(pinned ? String(localized: "lark.agent.unpin", defaultValue: "Unpin", comment: "Messages: unpin a personal AI assistant")
                                  : String(localized: "lark.agent.pin", defaultValue: "Pin", comment: "Messages: pin a personal AI assistant to the shelf"),
                           systemImage: pinned ? Theme.Icon.unpin : Theme.Icon.pin) {
                        PersonalAgentPrefsStore.shared.update(model.hub?.api) { $0.togglePin(s.id) }
                    }
                }
        case .coding(let s):
            NavigationLink(value: s.key) { LarkCodingAgentRow(session: s, muted: mutedCodingKeys.contains(s.key)) }
                .accessibilityIdentifier("feishu-coding-" + s.sessionID)
                .contextMenu {
                    let pinned = pinnedCodingKeys.contains(s.key)
                    Button(pinned ? String(localized: "lark.agent.unpin", defaultValue: "Unpin", comment: "Messages: unpin a personal AI assistant")
                                  : String(localized: "lark.agent.pin", defaultValue: "Pin", comment: "Messages: pin a personal AI assistant to the shelf"),
                           systemImage: pinned ? Theme.Icon.unpin : Theme.Icon.pin) {
                        model.togglePin(s.key)
                    }
                }
        }
    }

    private func shelfPassed(_ offset: Double) -> Bool {
        scroll.shelfHeight > 0 && offset >= Double(scroll.shelfHeight) - LarkPinnedInteraction.topTolerance
    }

    private func updatePins(_ offset: Double) {
        let expanded = pins.isExpanded
        pins.update(scrollOffset: offset, shelfPassed: shelfPassed(offset))
        if expanded && !pins.isExpanded { scroll.compensateCollapse = true }
    }

    @ViewBuilder private var empty: some View {
        if !hasAnyEnabledStream {
            notice(String(localized: "messages.empty.noSourcesTitle", defaultValue: "No sources enabled", comment: "Empty state heading in Messages when all messaging sources and agents are off"),
                   detail: String(localized: "messages.empty.noSourcesDetail", defaultValue: "Turn on a messaging source, AI assistants, or coding Agents in Messages Settings.", comment: "Empty state detail in Messages when all messaging sources and agents are off"),
                   action: String(localized: "messages.settings.button", defaultValue: "Messages Settings", comment: "Button opening Settings › Messages")) { openConnectionSettings() }
        } else if activeLoading {
            ProgressView(String(localized: "Loading… [Personal Agent Session View 4927a5]")).frame(maxWidth: .infinity).padding(.vertical, Theme.Space.xxl)
        } else if usesMultiSource {
            if multiStore.failed || multiStore.pageFailed {
                notice(String(localized: "Couldn't load chats"),
                       detail: String(localized: "messages.empty.loadFailedDetail", defaultValue: "Check your messaging sources in Messages Settings and try again.", comment: "Empty state detail when multi-source messaging refresh fails"),
                       action: String(localized: "Retry [Components b8784c]")) { Task { await multiStore.refresh() } }
            } else {
                Text(activeFilter == .unread ? String(localized: "lark.filter.empty") : String(localized: "No chats yet"))
                    .font(Theme.Font.body).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity).padding(.vertical, Theme.Space.xxl)
            }
        } else if usesLegacyLark && store.status?.configured == false {
            notice(String(localized: "Lark isn't connected yet"), detail: String(localized: "Connect a Lark account on the hub and your chats will show up here."), action: String(localized: "Connection Settings")) { openConnectionSettings() }
        } else if usesLegacyLark && store.needsUpgrade {
            notice(String(localized: "Hub update needed"), detail: String(localized: "After updating, pinned chats show up and your current Lark account syncs."), action: String(localized: "Check Again [Lark Chat View c25fb8]")) { Task { await store.refresh() } }
        } else if usesLegacyLark && (store.failed || store.pageFailed) {
            notice(String(localized: "Couldn't load chats"), detail: String(localized: "Check the Lark connection and try again later."), action: String(localized: "Retry [Components b8784c]")) { Task { await store.refresh() } }
        } else {
            Text(activeFilter == .unread ? String(localized: "lark.filter.empty") : String(localized: "No chats yet"))
                .font(Theme.Font.body).foregroundStyle(.secondary)
                .frame(maxWidth: .infinity).padding(.vertical, Theme.Space.xxl)
        }
    }

    private func notice(_ title: String, detail: String, action: String, perform: @escaping () -> Void) -> some View {
        VStack(spacing: Theme.Space.m) {
            Text(title).font(Theme.Font.heading)
            Text(detail).font(Theme.Font.secondary).foregroundStyle(.secondary).multilineTextAlignment(.center)
            Button(action, action: perform).lineLimit(1).themedButton()
        }
        .frame(maxWidth: .infinity).padding(.vertical, Theme.Space.xxl)
    }

    /// Opens the vendor-neutral Settings › Messages page.
    private func openConnectionSettings() {
        close?()
        model.settingsPath = NavigationPath([SettingsPage.messages])
        if shell != nil { model.shellSettings = true }
        else { model.selectedTab = .settings }
    }

    private func topBar(_ shell: ShellState) -> some View {
        @Bindable var model = model
        return HStack(alignment: .top, spacing: Theme.Space.s) {
            ShellPersonaButton(id: "feishu-sidebar") { shell.drawer.open() }
            Spacer(minLength: 0)
            ViewThatFits(in: .horizontal) {
                ShellSwitch(tab: $model.selectedTab) { EmptyView() } workMenu: { EmptyView() }
                ShellSwitch(tab: $model.selectedTab) { EmptyView() } workMenu: { EmptyView() }
                    .dynamicTypeSize(...Theme.Shell.compactSwitchLargestTypeSize)
            }
            Spacer(minLength: 0)
            ShellCircleButton(symbol: Theme.Icon.settings, label: String(localized: "messages.settings.button", defaultValue: "Messages Settings", comment: "Button opening Settings › Messages"), id: "feishu-settings") { openConnectionSettings() }
        }
        .padding(.horizontal, Theme.Space.l).padding(.top, Theme.Space.xxs)
        .shellTopBarScaled().modifier(ShellBarAtRest(page: 2))
    }

    /// The bar as the side rail (iPhone Duo): the tab bar, the face, and under it the system's search (#9837: it lay over
    /// Lark Settings there, which is with the page's buttons at the column's top now).
    private func sideRail(_ shell: ShellState, edge: HorizontalEdge) -> some View {
        @Bindable var model = model
        return ShellSideRail(edge: edge) {
            ShellPersonaButton(id: "feishu-sidebar") { shell.drawer.open() }
            ShellRailSlot()
        } switcher: {
            ShellSwitch(tab: $model.selectedTab, axis: .vertical) { EmptyView() } workMenu: { EmptyView() }
        }
        .shellTopBarScaled()
        .modifier(ShellBarAtRest(page: 2)) // ShellMovingBar stands in while the strip slides
    }
}

/// Vendor-neutral alias for the first-class Messages surface.
typealias MessagesView = LarkConversationsView
