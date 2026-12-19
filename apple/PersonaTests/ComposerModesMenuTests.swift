import Foundation
import SwiftUI
import Testing
import UIKit
@testable import Persona
import PersonaWire

/// The composer's model menu is drawn in a view graph of its own and replaced only by one that is not equal to it
/// (`ComposerModesMenu`, #29052): a working agent's pushes, which change its session several times a second, must leave
/// it equal, and every change to what it draws must not.
@MainActor
struct ComposerModesMenuTests {
    private let key = SessionKey(group: "", machineID: "box", sessionID: "s1")

    private func session(_ extra: String = "") throws -> Session {
        try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"box","session_id":"s1","status":"working","state":"working","pane_id":"p1","model":"opus","effort":"high","permission_mode":"acceptEdits"\#(extra)}"#.utf8))
    }

    private func menu(_ s: Session, shown: SessionModesMenu.Shown = .init()) -> SessionModesMenu {
        SessionModesMenu(key: key, session: s, picksModel: true, otherModel: {}, shown: shown)
    }

    @Test func aWorkingAgentsPushLeavesTheMenuEqual() throws {
        let before = try session(#","rev":1,"last_text":"Reading the tests","updated_at":"2026-12-01T08:00:00Z","activity":"Read","context_tokens":1000"#)
        let after = try session(#","rev":2,"last_text":"Running the tests","updated_at":"2026-12-01T08:00:02Z","activity":"Bash","context_tokens":4000,"pending_interactions":1"#)
        #expect(before != after)
        #expect(menu(before) == menu(after))
        #expect(ComposerModesMenu(title: .init(model: "Opus 5.5", effort: "High"), disclosure: false, items: menu(before))
            == ComposerModesMenu(title: .init(model: "Opus 5.5", effort: "High"), disclosure: false, items: menu(after)))
    }

    @Test func whatTheMenuDrawsMakesADifferentMenu() throws {
        let s = try session()
        func changed(_ change: (inout Session) -> Void) -> SessionModesMenu {
            var t = s
            change(&t)
            return menu(t)
        }
        #expect(menu(s) != changed { $0.effort = "max" }, "the effort ticked")
        #expect(menu(s) != changed { $0.model = "sonnet" }, "the model ticked")
        #expect(menu(s) != changed { $0.permissionMode = "plan" }, "the permission mode")
        #expect(menu(s) != changed { $0.pendingEffort = "low" }, "an effort change waiting for the turn")
        #expect(menu(s) != changed { $0.ultracode = true }, "ultracode")
        #expect(menu(s) != changed { $0.state = .idle }, "models can be switched once it stops")
        let models = [AgentModel(id: "opus", name: "Opus 5.5")]
        #expect(menu(s) != menu(s, shown: .init(models: models)), "the launcher's list was read")
        #expect(menu(s) != menu(s, shown: .init(changingSpeed: true)))
        #expect(menu(s) != menu(s, shown: .init(keepsEffort: true)))
        #expect(menu(s) != SessionModesMenu(key: key, session: s, picksModel: true, shown: .init()), "Other Model… comes and goes")
        #expect(menu(s) != menu(s, shown: .init(cancelsSwitch: true)), "Cancel Switch comes")
        let ultracode = UltracodeMenuSection.Shown(sw: Ultracode.switchState(s, ask: nil), note: nil, asked: false, quota: nil)
        #expect(menu(s) != menu(s, shown: .init(ultracode: ultracode)), "the ultracode switch comes")
        var on = s
        on.ultracode = true
        let turnedOn = UltracodeMenuSection.Shown(sw: Ultracode.switchState(on, ask: nil), note: nil, asked: false, quota: nil)
        #expect(menu(s, shown: .init(ultracode: ultracode)) != menu(s, shown: .init(ultracode: turnedOn)), "the switch turned on")
        let reason = UltracodeMenuSection.Shown(sw: ultracode.sw, note: "Update Claude Code", asked: false, quota: nil)
        #expect(menu(s, shown: .init(ultracode: ultracode)) != menu(s, shown: .init(ultracode: reason)), "the node's reason")
    }

    @Test func anotherConversationIsAnotherMenu() throws {
        let s = try session()
        let other = SessionKey(group: "", machineID: "box", sessionID: "s2")
        #expect(menu(s) != SessionModesMenu(key: other, session: s, picksModel: true, otherModel: {}, shown: .init()))
    }

    @Test func whereTheAgentWorksLeavesTheMenuEqual() throws {
        let s = try session()
        var moved = s
        moved.cwd = "/Users/me/code/other"
        moved.branch = "fix/elsewhere"
        moved.worktree = "/Users/me/code/other-wt"
        #expect(menu(s) == menu(moved), "the menu never draws the folder or branch")
    }

    // The quota's age is read against the clock when the menu is drawn, never in `==` (every push would have replaced the
    // open menu while the quota is out of date); a new sample of the same numbers is the same menu.
    @Test func theQuotasAgeIsDrawnNotCompared() throws {
        let s = try session(#","ultracode":false"#)
        let sw = Ultracode.switchState(s, ask: nil)
        let sampled = Date(timeIntervalSince1970: 1_800_000_000)
        let window = Ultracode.Quota.Window(kind: .fiveHours, percent: 40)
        let stale = Ultracode.Quota(name: "Claude", windows: [window], warn: false, stale: true, sampledAt: sampled)
        let shown = UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: stale)
        #expect(shown == UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: stale))
        let soon = try #require(shown.words(now: sampled.addingTimeInterval(120)).header)
        let later = try #require(shown.words(now: sampled.addingTimeInterval(3 * 3600)).header)
        #expect(soon != later, "the age is written when the menu is drawn: \(soon) / \(later)")
        let fresh = Ultracode.Quota(name: "Claude", windows: [window], warn: false, stale: false, sampledAt: sampled)
        var resampled = fresh
        resampled.sampledAt = sampled.addingTimeInterval(300)
        #expect(UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: fresh)
            == UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: resampled), "the same numbers, sampled again")
        var used = fresh
        used.windows = [Ultracode.Quota.Window(kind: .fiveHours, percent: 60)]
        #expect(UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: fresh)
            != UltracodeMenuSection.Shown(sw: sw, note: nil, asked: false, quota: used), "new numbers")
    }

    // A new conversation's menu: its picks as they were when it was made (bindings would say what they are now), the
    // effort levels, the starter's lists and whose lists Retry reads.
    @Test func aNewConversationsMenuComparesItsPicks() {
        var launcher: String? = "claude"
        var launcherModel: String? = nil
        var mode = ""
        var effort = "high"
        let modes = StarterComposer.ShellModes(launcher: Binding(get: { launcher }, set: { launcher = $0 }),
                                               launcherModel: Binding(get: { launcherModel }, set: { launcherModel = $0 }),
                                               mode: Binding(get: { mode }, set: { mode = $0 }),
                                               effort: Binding(get: { effort }, set: { effort = $0 }))
        let starter = AssistantStarterModels()
        func make(_ source: String = "box|claude", starter: AssistantStarterModels? = nil) -> StarterModesMenu {
            StarterModesMenu(modes: modes, starter: starter ?? AssistantStarterModels(), efforts: SessionModes.effortLevels, listsSource: source)
        }
        let open = StarterModesMenu(modes: modes, starter: starter, efforts: SessionModes.effortLevels, listsSource: "box|claude")
        #expect(open == StarterModesMenu(modes: modes, starter: starter, efforts: SessionModes.effortLevels, listsSource: "box|claude"))
        effort = "max"
        let picked = StarterModesMenu(modes: modes, starter: starter, efforts: SessionModes.effortLevels, listsSource: "box|claude")
        #expect(open != picked, "a new effort, though both menus read it through the same binding")
        #expect(picked != StarterModesMenu(modes: modes, starter: starter, efforts: SessionModes.effortLevels, listsSource: "mini|claude"),
                "Retry reads another computer's lists")
        #expect(picked != StarterModesMenu(modes: modes, starter: starter, efforts: Array(SessionModes.effortLevels.prefix(3)),
                                           listsSource: "box|claude"), "other effort levels")
        #expect(picked != make(starter: AssistantStarterModels()), "another starter")
        _ = (launcher, launcherModel, mode)
    }

    // The island holds the traits the page hands down, so what the page sets around it reaches it only through its root:
    // its look (`IslandLook`, a change makes a new root) and the environment the root carries (`IslandEnvironment`).
    @Test func theIslandCarriesWhatThePageSetsAroundIt() {
        let page = EnvironmentValues()
        var disabled = page
        disabled.isEnabled = false
        var bold = page
        bold.legibilityWeight = .bold
        #expect(IslandLook(page).isEnabled && !IslandLook(disabled).isEnabled)
        #expect(IslandLook(page) != IslandLook(disabled), "a composer that cannot send")
        #expect(IslandLook(page) != IslandLook(bold), "Bold Text")

        var around = page
        around.isEnabled = false
        around.legibilityWeight = .bold
        let seen = SeenEnvironment()
        let host = UIHostingController(rootView: SeeEnvironment(seen: seen).modifier(IslandEnvironment(around)))
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 120, height: 80))
        window.rootViewController = host
        window.isHidden = false
        host.view.layoutIfNeeded()
        #expect(seen.isEnabled == false)
        #expect(seen.legibilityWeight == .bold)
        window.isHidden = true
    }

    // The island takes the page's environment with the traits it holds, as they were when it appeared: a page disabled
    // then hands it a disabled environment, and its root must enable it again once the page is (a chat opened while it
    // cannot send, #29052). `.disabled(false)` cannot: it only ever takes away.
    @Test func anIslandThatAppearedDisabledIsEnabledWithThePage() async {
        let page = IslandPage()
        let seen = SeenEnvironment()
        let host = UIHostingController(rootView: PageAroundIsland(page: page, seen: seen))
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map(UIWindow.init(windowScene:)) ?? UIWindow()
        window.frame = CGRect(x: 0, y: 0, width: 200, height: 120)
        window.rootViewController = host
        window.isHidden = false
        await settle(host)
        #expect(seen.isEnabled == false, "the island in a disabled page")
        page.enabled = true
        await settle(host)
        #expect(seen.isEnabled == true, "the island once the page is enabled")
        page.enabled = false
        await settle(host)
        #expect(seen.isEnabled == false, "and disabled with it again")
        window.isHidden = true
    }

    /// Lets SwiftUI and UIKit run the updates a change scheduled.
    private func settle(_ host: UIViewController) async {
        for _ in 0..<5 {
            host.view.setNeedsLayout()
            host.view.layoutIfNeeded()
            try? await Task.sleep(for: .milliseconds(50))
        }
    }

    @Test func theButtonsWordsMakeADifferentMenu() throws {
        let items = menu(try session())
        let opus = ComposerModesMenu(title: .init(model: "Opus 5.5", effort: "High"), disclosure: false, items: items)
        #expect(opus != ComposerModesMenu(title: opus.title, disclosure: false, items: items, compact: true))
        #expect(opus != ComposerModesMenu(title: .init(model: "Opus 5.5", effort: "Max"), disclosure: false, items: items))
        #expect(opus != ComposerModesMenu(title: .init(model: "Opus 5.5", effort: "High"), disclosure: true, items: items))
    }
}

/// What a view in an island's root sees of the environment (`theIslandCarriesWhatThePageSetsAroundIt`).
private final class SeenEnvironment {
    var isEnabled: Bool?
    var legibilityWeight: LegibilityWeight?
}

/// A page with a menu island in it, disabled while `enabled` is false (`anIslandThatAppearedDisabledIsEnabledWithThePage`).
@Observable private final class IslandPage {
    var enabled = false
}

private struct PageAroundIsland: View {
    let page: IslandPage
    let seen: SeenEnvironment

    var body: some View {
        MenuIsland(content: SeeIslandEnvironment(seen: seen)).disabled(!page.enabled)
    }
}

/// What a view inside a `MenuIsland` sees of the environment.
private struct SeeIslandEnvironment: View, Equatable {
    let seen: SeenEnvironment
    @Environment(\.isEnabled) private var isEnabled

    nonisolated static func == (_: Self, _: Self) -> Bool { true }

    var body: some View {
        let _ = { seen.isEnabled = isEnabled }()
        Color.clear.frame(width: 40, height: 20)
    }
}

private struct SeeEnvironment: View {
    let seen: SeenEnvironment
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.legibilityWeight) private var legibilityWeight

    var body: some View {
        let _ = {
            seen.isEnabled = isEnabled
            seen.legibilityWeight = legibilityWeight
        }()
        Color.clear
    }
}
