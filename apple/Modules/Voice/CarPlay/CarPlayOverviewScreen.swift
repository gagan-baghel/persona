#if canImport(CarPlay) && os(iOS)
import CarPlay
import UIKit

/// The CarPlay Overview's templates (docs/apple/carplay.md, "Overview"): a tab bar of three lists (Today, Computers,
/// Usage), each row opening a short information template with Ask Persona. Read-only, templates only: CarPlay draws them.
/// The voice-based conversational category allows list, tab bar, information and voice control templates, three deep
/// (CarPlay Developer Guide, "Templates"): tab bar → detail → voice screen is the deepest path.
@MainActor final class CarPlayOverviewScreen {
    let tabBar: CPTabBarTemplate
    private let todayList: CPListTemplate
    private let computersList: CPListTemplate
    private let usageList: CPListTemplate
    private let loader = CarPlayOverviewLoader()
    /// Pushes a detail screen.
    private let push: (CPTemplate) -> Void
    /// Starts the car's voice conversation, about a row or (nil) about nothing in particular.
    private let ask: (CarPlayOverviewRow?) -> Void
    private var loadTask: Task<Void, Never>?
    private var loadedAt: Date?
    private(set) var overview: CarPlayOverview?

    /// How old the numbers may get before showing the Overview again reads them again.
    static let refreshAfter: TimeInterval = 60

    init(push: @escaping (CPTemplate) -> Void, ask: @escaping (CarPlayOverviewRow?) -> Void) {
        self.push = push
        self.ask = ask
        let loading = [CPListSection(items: [CPListItem(text: String(localized: "Loading…"), detailText: nil)])]
        todayList = Self.list(String(localized: "Overview [CarPlay]"), icon: Theme.Icon.carPlayOverview, sections: loading)
        computersList = Self.list(String(localized: "Computers"), icon: Theme.Icon.machines, sections: loading)
        usageList = Self.list(String(localized: "Usage"), icon: Theme.Icon.carPlayTokens, sections: loading)
        tabBar = CPTabBarTemplate(templates: [todayList, computersList, usageList])
        for list in [todayList, computersList, usageList] {
            list.trailingNavigationBarButtons = [talkButton()]
        }
    }

    /// Reads the Overview again unless it was read within `refreshAfter` (or `force`).
    func refresh(force: Bool = false) {
        if !force, let loadedAt, Date.now.timeIntervalSince(loadedAt) < Self.refreshAfter { return }
        guard loadTask == nil else { return }
        loadTask = Task { [weak self] in
            guard let self else { return }
            let input = await loader.load()
            let overview = CarPlayOverview.build(input)
            self.overview = overview
            loadedAt = .now
            loadTask = nil
            show(overview)
        }
    }

    func cancel() {
        loadTask?.cancel()
        loadTask = nil
    }

    // MARK: Templates

    private static func list(_ title: String, icon: String, sections: [CPListSection]) -> CPListTemplate {
        let list = CPListTemplate(title: title, sections: sections)
        list.tabTitle = title
        list.tabImage = UIImage(systemName: icon)
        return list
    }

    /// Talk: the voice conversation from any tab, about nothing in particular.
    private func talkButton() -> CPBarButton {
        CPBarButton(title: String(localized: "Talk [CarPlay]")) { @Sendable [weak self] _ in
            Task { @MainActor in self?.ask(nil) }
        }
    }

    private func show(_ overview: CarPlayOverview) {
        todayList.updateSections(sections(overview.today))
        computersList.updateSections(sections(overview.computers))
        usageList.updateSections(sections(overview.usage))
    }

    /// CarPlay shows only the first `maximumSectionCount` sections and `maximumItemCount` rows of a list. The Overview is
    /// built within `CarPlayOverview.sectionsShown`, so the section limit here only guards a car that allows fewer.
    private func sections(_ specs: [CarPlayOverviewSection]) -> [CPListSection] {
        var left = Int(CPListTemplate.maximumItemCount)
        let shown = min(CarPlayOverview.sectionsShown, Int(CPListTemplate.maximumSectionCount))
        return specs.prefix(shown).compactMap { spec in
            let rows = spec.rows.prefix(max(0, left))
            left -= rows.count
            guard !rows.isEmpty else { return nil }
            return CPListSection(items: rows.map(item), header: spec.header, sectionIndexTitle: nil)
        }
    }

    private func item(_ row: CarPlayOverviewRow) -> CPListItem {
        let item = CPListItem(text: row.title, detailText: row.detail.isEmpty ? nil : row.detail,
                              image: UIImage(systemName: row.icon))
        guard row.opensDetail else { return item }
        item.accessoryType = .disclosureIndicator
        // CarPlay calls the handler on the main thread.
        item.handler = { [weak self] _, completion in
            MainActor.assumeIsolated {
                self?.push(Self.detail(row, ask: { self?.ask(row) }))
            }
            completion()
        }
        return item
    }

    /// A row's detail: its facts and Ask Persona, which starts the voice conversation about it.
    static func detail(_ row: CarPlayOverviewRow, ask: @escaping @MainActor () -> Void) -> CPInformationTemplate {
        let items = row.facts.prefix(10).map { CPInformationItem(title: $0.label, detail: $0.value) }
        let askButton = CPTextButton(title: String(localized: "Ask Persona"), textStyle: .confirm) { @Sendable _ in
            Task { @MainActor in ask() }
        }
        return CPInformationTemplate(title: row.title, layout: .leading, items: items, actions: [askButton])
    }
}
#endif
