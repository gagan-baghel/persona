import SwiftUI
#if canImport(PersonaNavigationSchedules)
import PersonaNavigationSchedules
#endif

/// The pages pinned to the Tab Bar layout's bar (#24480's third batch, docs/apple/ios.md "Tab Bar layout"): More's cards,
/// at most two of them on this phone, between Agents and More. The list itself is navigation's `tabs` (#24479), kept by
/// `SidebarNavigationController`: the hub's where it keeps them, the device's own where it does not. It is one list for
/// every device, so this phone shows from the front the pages it has and skips — never drops — the ones it does not.
@MainActor enum TabPins {
    /// How many pins the iPhone's bar shows.
    static let room = 2

    #if canImport(PersonaNavigationSchedules)
    private static var nav: SidebarNavigationController { .shared }

    /// The cards pinned and shown on this phone, in the list's order: the first `room` that `cards` has.
    static func shown(in cards: [MorePage.Card]) -> [MorePage.Card] {
        let byID = Dictionary(cards.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return nav.tabs.shown(room: room) { byID[$0.rawValue] != nil }.compactMap { byID[$0.rawValue] }
    }

    /// The keys of the pins this phone shows: what the strip makes slots for (`ShellState.setPins`).
    static func shownKeys(model: AppModel) -> [String] { shown(model: model).map(\.id) }

    /// The pinned cards this phone shows, from More's own list.
    static func shown(model: AppModel) -> [MorePage.Card] {
        let cards = MorePage.cards(model: model)
        return shown(in: cards.main + cards.away)
    }

    /// Pins `id` after the others. False when there is no room — both shown places taken, or the list at the hub's most —
    /// and the caller asks which pin it replaces instead.
    @discardableResult static func pin(_ id: String, model: AppModel) -> Bool {
        nav.loadOwnTabs()
        let page = NavigationPageID(rawValue: id)
        guard !nav.tabs.contains(page) else { return true }
        guard shown(model: model).count < room, let next = nav.tabs.pinning(page) else { return false }
        nav.setTabs(next, hubKeepsTabs: model.hubKeepsTabs)
        return true
    }

    static func unpin(_ id: String, model: AppModel) {
        nav.setTabs(nav.tabs.unpinning(NavigationPageID(rawValue: id)), hubKeepsTabs: model.hubKeepsTabs)
    }

    /// `new` where `old` was; every other page, the ones this phone cannot show included, stays where it was.
    static func replace(_ old: String, with new: String, model: AppModel) {
        nav.setTabs(nav.tabs.replacing(NavigationPageID(rawValue: old), with: NavigationPageID(rawValue: new)),
                    hubKeepsTabs: model.hubKeepsTabs)
    }
    #else
    static func shown(in cards: [MorePage.Card]) -> [MorePage.Card] { [] }
    static func shown(model: AppModel) -> [MorePage.Card] { [] }
    static func shownKeys(model: AppModel) -> [String] { [] }
    @discardableResult static func pin(_ id: String, model: AppModel) -> Bool { false }
    static func unpin(_ id: String, model: AppModel) {}
    static func replace(_ old: String, with new: String, model: AppModel) {}
    #endif
}

/// A pinned page on the strip (#24480's third batch): the page a More card opens, drawn as a place's root — ☰ and no
/// Back, as the same page is when More opens it (`ShellPlaceRoot`) — with a stack of its own for what it opens. Drawn
/// over the strip like More (`ShellView.pinOverlay`), never inside it: a page of the stack drew under the UIKit Agents
/// list, whose rows took the taps (#24480).
struct PinnedPlace: View {
    let card: MorePage.Card
    @Environment(\.shell) private var shell
    @State private var path = NavigationPath()
    @StateObject private var accounts = InboxAccountState()

    var body: some View {
        NavigationStack(path: $path) {
            root
                .modifier(ShellPlaceRoot())
                .modifier(ShellDestinations(path: $path, enabled: true))
        }
        .onChange(of: path.count, initial: true) { _, depth in shell?.pinDepth = depth }
        // Choosing the pin again while a page it opened is in front goes back to its root, as More does.
        .onChange(of: shell?.pinBackToRoot ?? 0) { _, _ in path = NavigationPath() }
        .accessibilityIdentifier("pinned-place-" + card.id)
    }

    @ViewBuilder private var root: some View {
        switch card.target {
        case .messages: EmptyView() // Messages is placed through Conversation Layout.
        case .route(let route):
            ShellDestinations.place(route, path: $path, accounts: accounts)
        #if os(iOS) && canImport(PersonaNavigationSchedules)
        case .todos(let page):
            // A side of the split To-dos place (#24893): that side asked for, then the place, as a card opens it.
            ShellDestinations.place(.todos, path: $path, accounts: accounts)
                .onAppear { SidebarNavigationCatalog.openTodosSide(page) {} }
        #endif
        }
    }
}
