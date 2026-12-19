import SwiftUI

/// The first time a phone shows the Tab Bar layout (#24480), one notice over the composer says where the navigation
/// went and switches back in a tap: most people never picked a layout, so the places moved under them without being
/// asked (docs/design/PRINCIPLES.md, principle 3). Its ✕, and switching back, put it away on this device for good.
///
/// Someone who picked a layout before (Merged, or Separate when that was the compact default) keeps it and never sees
/// this: the notice is for the change, not for the feature.
struct TabBarNotice: View {
    @Environment(\.shell) private var shell
    @Environment(AppModel.self) private var model
    @StoredValue(NavigationLayout.key) private var navigation = ""
    @StoredValue(TabBarNotice.seenKey) private var seen = false

    /// Shown once on this device, as the push-health notice is (`PushHealthStore.dismiss`): UserDefaults, not the hub,
    /// since the layout itself is this device's. `-shell.tabs.noticeSeen NO` at launch brings it back (UI tests).
    static let seenKey = "shell.tabs.noticeSeen"

    var body: some View {
        if shows {
            NoticeBanner(text: String(localized: "shell.tabs.notice", defaultValue: "The navigation moved to the bottom.",
                                      comment: "The one notice when a phone first shows the Tab Bar layout"),
                         tone: .neutral, symbol: Theme.Icon.info, dismiss: { put(away: true) }) {
                Button {
                    Haptics.tap()
                    switchBack()
                } label: {
                    Text("shell.tabs.notice.back", comment: "The notice's action: back to the top Assistant | Agents switch")
                        .tapTargetHeight()
                        .contentShape(.rect)
                }
                .accessibilityIdentifier("tabs-notice-back")
            }
            .accessibilityIdentifier("tabs-notice")
        }
    }

    /// Only where the layout is in effect because nothing was picked, and only on a tab's own root, where the bar is.
    private var shows: Bool { Self.waiting(shell: shell) }

    /// Whether the notice has something to say, for the composer's one advisory slot to arbitrate
    /// (`ComposerBannerCoordinator`): nothing picked, the bar in front, and this device not told yet.
    @MainActor static func waiting(shell: ShellState?) -> Bool {
        guard shell?.tabBar == true, shell?.atRoot == true else { return false }
        let d = UserDefaults.standard
        return !d.bool(forKey: seenKey) && (d.string(forKey: NavigationLayout.key) ?? "").isEmpty
    }

    private func put(away: Bool) {
        withAnimation(Theme.Motion.standard) { seen = away }
    }

    /// Back to the layout this phone had: the switch at the top (`Separate`), with one Undo (`Toast`), and the notice
    /// gone for good. The choice is this device's (`NavigationLayout.key`), so no other device changes.
    private func switchBack() {
        navigation = NavigationLayout.separate.rawValue
        seen = true
        model.toast = Toast(String(localized: "shell.tabs.switchedBack", defaultValue: "Back to the old navigation",
                                   comment: "Toast after the notice's Switch Back"),
                            style: .success,
                            action: Toast.Action(title: String(localized: "Undo")) {
                                navigation = ""
                            })
    }
}
