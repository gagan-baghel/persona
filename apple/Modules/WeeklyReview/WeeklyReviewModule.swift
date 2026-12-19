import PersonaModuleAPI
import SwiftUI

/// The `weekly-review` module (#19125, docs/assistant/weekly-review.md, docs/apple/ios.md "Modules"): Settings › Weekly
/// Review (the weekly switch, the day and time, the sources, Review My Week and the kept reviews), the presenter a
/// review opens in, a page at a time, and the review meeting's call (#19127), which walks the review. The core reaches
/// it only through `Modules.registry`: the settings entry, listed under Advanced so the primary screens stay as they
/// are while it is off, and `ReviewMeetingCall`.
struct WeeklyReviewModule: PersonaModule {
    typealias Host = PersonaHostApp

    let descriptor = ModuleDescriptor(id: "weekly-review", hubGated: true, slots: [.settings, .launchHooks, .deepLinks, .capabilities], keepsHistory: true)

    static var isActive: Bool { Modules.registry.isActive("weekly-review") }

    /// Built into every build that compiles the module (apple/modules.yml).
    var isAvailable: Bool { true }

    func register(into registrar: inout ModuleRegistrar<PersonaHostApp>) {
        registrar.onLaunch { WeeklyReviewSample.launch() }
        registrar.handleURLs { WeeklyReviewLinks.shared.open($0) } // a push's review (#19126)
        #if os(iOS)
        registrar.provide((any ReviewMeetingCall).self, WeeklyReviewCalls.shared) // the meeting's call (#19127)
        #endif
        registrar.settingsEntry(id: WeeklyReviewModule.page,
                                info: SettingsEntry(id: WeeklyReviewModule.page, title: String(localized: "Weekly Review"),
                                                    symbol: Theme.Icon.slides, group: .assistant,
                                                    page: .module(WeeklyReviewModule.page),
                                                    aliases: String(localized: "settings.search.weekly_review"),
                                                    shown: .pairedHub)) {
            WeeklyReviewSettingsView()
        }
    }

    /// The settings entry's id and route (`SettingsPage.module`).
    static let page = "weekly-review"
}
