import SwiftUI

/// Persona asks for notifications in its own words first (HIG-069, #18008): never over the first screen at launch or
/// right after pairing, but when they start to matter. That is the checklist after pairing (its readiness step), or the
/// first time something waits on the user or runs for them in the background (a Needs you card, an agent at work).
/// One sentence says what they are for, and Turn On shows the system's prompt (`PushRegistrar.requestPermission`).
/// Installs that already answered the system never see it: allowed ones register silently at launch, denied ones get
/// the Open Settings notice (`PushHealthNotice`).
nonisolated enum PushPermissionAsk {
    /// The ✕ on the ask: not shown again on this device. While notifications are still never asked, Settings ›
    /// Notifications offers the same Turn On (`NotificationSettingsView.permissionCard`).
    static let dismissedKey = "pushAsk.dismissed"

    /// Whether the ask shows: a hub that pushes here, notifications never asked (`PushHealth.notificationsAllowed` nil),
    /// not closed before, and the moment has come.
    static func shows(paired: Bool, allowed: Bool?, dismissed: Bool, moment: Bool) -> Bool {
        paired && allowed == nil && !dismissed && moment
    }

    /// The moment: on the checklist after pairing, or once a card waits on the user or an agent works for them.
    static func moment(onChecklist: Bool, needsYou: Int, going: Int) -> Bool {
        onChecklist || needsYou > 0 || going > 0
    }
}

/// The ask itself: one sentence and Turn On Notifications, with a ✕ for Not now.
struct PushPermissionAskNotice: View {
    @Environment(AppModel.self) private var model
    /// Shown on the checklist after pairing, where it is the moment by itself.
    var onChecklist = false
    var store: PushHealthStore = .shared
    /// Read once, written only by the ✕ (SwiftUI's AppStorage wrapper would redraw this view on every UserDefaults
    /// write; performance.md P2).
    @State private var dismissed = UserDefaults.standard.bool(forKey: PushPermissionAsk.dismissedKey)

    var body: some View {
        if shows {
            NoticeBanner(text: String(localized: "Turn on notifications so Persona can tell you when something needs you, even while the app is closed."),
                         tone: .neutral, symbol: Theme.Icon.notifications, lineLimit: nil,
                         dismiss: {
                             UserDefaults.standard.set(true, forKey: PushPermissionAsk.dismissedKey)
                             withAnimation(Theme.Motion.standard) { dismissed = true }
                         }) {
                Button {
                    Haptics.tap()
                    PushRegistrar.shared.requestPermission()
                } label: {
                    Text(String(localized: "Turn On Notifications"))
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                        .tapTargetHeight()
                        .contentShape(.rect)
                }
                .accessibilityIdentifier("pushAsk.turnOn")
            }
            .accessibilityIdentifier("pushAsk.notice")
        }
    }

    /// Cheap checks first: once the permission was answered (every install from before #18008) or the ask closed, the
    /// model's cards and agents are not read at all, so their pushes never redraw this view (performance.md P4 / P5).
    private var shows: Bool {
        #if DEBUG
        // `-showPushAsk YES`: the ask whatever this device answered, for screenshots and UI tests; Settings ›
        // Notifications then shows its Turn On card too, and Background Push as never asked.
        if UserDefaults.standard.bool(forKey: "showPushAsk") { return true }
        #endif
        guard store.health.notificationsAllowed == nil, !dismissed, PushRegistrar.System.live.paired() else { return false }
        return onChecklist || PushPermissionAsk.moment(onChecklist: false, needsYou: model.interactions.isEmpty ? 0 : 1,
                                                       going: model.goingAgents.count)
    }
}
