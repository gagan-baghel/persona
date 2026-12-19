import XCTest

/// The Tab Bar layout's bar on an iPhone is the system `TabView`'s (#26806): its tabs carry no identifiers of ours, so
/// tests find them by their place in the bar (Assistant · Agents · Messages when on · the pins · More) and by their
/// titles in any of the app's languages (the tests run in zh-Hans). A pin's title is its More card's (`more-card-<id>`).
extension XCUIApplication {
    static let assistantTabNames = ["Assistant", "助手", "チャット"]
    static let agentsTabNames = ["Agents"]
    static let moreTabNames = ["More", "更多", "その他"]

    /// The system tab bar, whether or not it is on screen.
    var systemTabBar: XCUIElement { tabBars.firstMatch }

    /// The bar is drawn and can be touched: the chats hide it (`.toolbar(.hidden, for: .tabBar)`), the drawer covers it.
    var systemTabBarShown: Bool {
        let bar = systemTabBar
        return bar.exists && bar.isHittable && bar.frame.height > 0 && bar.frame.minY < windows.firstMatch.frame.maxY
    }

    /// Waits for the bar to be drawn (`true`) or gone (`false`).
    func waitSystemTabBar(_ shown: Bool, timeout: TimeInterval = 10) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if systemTabBarShown == shown { return true }
            usleep(200_000)
        }
        return systemTabBarShown == shown
    }

    /// The bar's tabs, leading to trailing.
    var systemTabs: [XCUIElement] {
        systemTabBar.buttons.allElementsBoundByIndex.filter(\.exists).sorted { $0.frame.minX < $1.frame.minX }
    }

    /// The tab titled one of `names`.
    func systemTab(_ names: [String]) -> XCUIElement {
        systemTabBar.buttons.matching(NSPredicate(format: "label IN %@", names)).firstMatch
    }

    /// The tab whose title starts with `title` (a pin's, which a badge may follow in its label).
    func systemTab(titled title: String) -> XCUIElement {
        systemTabBar.buttons.matching(NSPredicate(format: "label == %@ OR label BEGINSWITH %@", title, title + ",")).firstMatch
    }

    /// The titles of the tabs between Agents and More: the pins on the bar, in order.
    var systemPinTitles: [String] {
        let tabs = systemTabs.map(\.label)
        guard let agents = tabs.firstIndex(where: { Self.agentsTabNames.contains($0) || $0.hasPrefix("Agents,") }),
              let more = tabs.lastIndex(where: { Self.moreTabNames.contains($0) }), agents < more else { return [] }
        return tabs[(agents + 1)..<more].map { String($0.split(separator: ",").first ?? "") }
            .filter { !["Messages", "消息", "メッセージ"].contains($0) }
    }
}
