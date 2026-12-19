import XCTest

extension XCUIApplication {
    /// The iPhone's Settings home: the categorized list (#27981), which replaced the home with ten core rows and an
    /// Advanced page (#13536, #13395).
    @MainActor var settingsHome: XCUIElement { descendants(matching: .any)["settings-v2-list"].firstMatch }

    /// Opens the category `id` of the Settings home (`settings-v2-category-<id>`): scrolls the home until its row can be
    /// tapped and taps it. Models, assistant, agents, integrations, appearance and notifications open their page at
    /// once; automation, general, devices and labs open a list of their pages (`settings-v2-category-list-<id>`).
    /// False when the home or the row is missing.
    @MainActor @discardableResult func openSettingsCategory(_ id: String, timeout: TimeInterval = 30) -> Bool {
        let home = settingsHome
        guard home.waitForExistence(timeout: timeout) else { return false }
        let row = descendants(matching: .any)["settings-v2-category-\(id)"].firstMatch
        for _ in 0..<12 where !(row.exists && row.isHittable) { home.swipeUp() }
        guard row.exists, row.isHittable else { return false }
        row.tap()
        return true
    }

    /// Where the pages Settings › Advanced listed are on the categorized home: their category, and the row that opens
    /// the page there (nil: the category opens the page itself). The assistant category opens the assistant profile:
    /// Knowledge Selection is a row of its Persona pane, where Settings opens it, and its avatar opens the Avatar page.
    private static let formerAdvancedEntries: [String: (category: String, row: String?)] = [
        "settings-appearance": ("appearance", nil),
        "settings-agents": ("agents", nil),
        "settings-phone-data": ("devices", "settings-phone-data"),
        "settings-live-screen": ("general", "settings-live-screen"),
        "settings-meetings": ("general", "settings-meetings"),
        "settings-triage": ("automation", "settings-triage"),
        "settings-knowledge-selection": ("assistant", "settings-knowledge-selection"),
        "settings-persona": ("assistant", "assistant-profile-avatar"), // the profile's avatar opens the Avatar page
    ]

    /// The entry that opens a page Settings › Advanced used to list (`settings-appearance`, `settings-phone-data`, …),
    /// from the Settings home: the category's own row when the category opens the page itself, otherwise the row inside
    /// the opened category, scrolled until it can be tapped. Tap it to open the page; it does not exist when the page
    /// has no entry there.
    @MainActor func settingsEntry(_ id: String) -> XCUIElement {
        guard let place = Self.formerAdvancedEntries[id] else {
            XCTFail("SettingsHome.swift does not know where \(id) is on the Settings home")
            return descendants(matching: .any)[id].firstMatch
        }
        guard let rowID = place.row else {
            let category = descendants(matching: .any)["settings-v2-category-\(place.category)"].firstMatch
            let home = settingsHome
            guard home.waitForExistence(timeout: 30) else { return category }
            for _ in 0..<12 where !(category.exists && category.isHittable) { home.swipeUp() }
            return category
        }
        let row = descendants(matching: .any)[rowID].firstMatch
        guard openSettingsCategory(place.category) else { return row }
        _ = row.waitForExistence(timeout: 10)
        for _ in 0..<12 where !(row.exists && row.isHittable) { swipeUp() }
        return row
    }

    /// Opens Integrations & Extensions from the Settings home and reveals a domain row on a hub using the legacy catalog.
    @MainActor func settingsLegacyIntegrationRow(_ domain: String) throws -> XCUIElement {
        XCTAssertTrue(openSettingsCategory("integrations"), "no Integrations & Extensions on the Settings home:\n\(debugDescription)")

        let list = descendants(matching: .any)["integrations-list"].firstMatch
        let row = list.descendants(matching: .any)["integrations-legacy-open-\(domain)"].firstMatch
        let firstDomain = list.descendants(matching: .any)["integrations-legacy-open-channels"].firstMatch
        if firstDomain.waitForExistence(timeout: 15) {
            for _ in 0..<16 where !row.isHittable { list.swipeUp() }
        }
        return try XCTUnwrap(row.isHittable ? row : nil, debugDescription)
    }
}
