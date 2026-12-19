#if canImport(CarPlay) && os(iOS)
import CarPlay
import Observation
import UIKit

/// The voice states' action buttons (`CPVoiceControlState.actionButtons`, iOS 26.4). Set through the Objective-C
/// runtime, not the Swift property: the property is only in the iOS 26.4+ SDKs, no compiler version marks those SDKs
/// (Xcode 26.4–26.6 are Swift 6.3), and the `#if compiler(>=6.4)` guard it replaced dropped the buttons from every
/// Xcode 26 build. This compiles with any SDK; the runtime has the setter wherever the voice template is used (26.4+).
@MainActor enum CarPlayVoiceButtons {
    private static let key = "actionButtons"
    private static let setter = NSSelectorFromString("setActionButtons:")

    /// Whether this iOS can show buttons on a voice state.
    static var supported: Bool {
        CPVoiceControlState.instancesRespond(to: setter)
    }

    /// Sets the buttons; false (and nothing set) where the state has no buttons. CarPlay ignores buttons past its limit.
    @discardableResult static func set(_ buttons: [CPButton], on state: NSObject) -> Bool {
        guard state.responds(to: setter) else { return false }
        state.setValue(buttons, forKey: key)
        return true
    }

    /// The buttons a state carries, read the same way (for tests).
    static func buttons(of state: NSObject) -> [CPButton] {
        guard state.responds(to: NSSelectorFromString(key)) else { return [] }
        return state.value(forKey: key) as? [CPButton] ?? []
    }
}

/// The CarPlay voice screen: launches straight into the voice conversation (Apple's voice-based conversation category).
/// The core's `CarPlaySceneDelegate` (the class Info.plist names) hands its scene to it (`CarVoice.sceneHandler`, #13431).
/// The call itself is `VoiceConversation(surface: .carPlay)` via `VoiceCalls` (#3789 / docs/assistant/voice.md 6.4).
/// On iOS 26.4+ the root is the Overview's tab bar and the voice screen is pushed over it on connect (voice stays the
/// launch modality); its ended state's Overview button goes back to the tab bar (docs/apple/carplay.md, "Overview").
@MainActor
final class CarPlayVoiceScene: NSObject, CarPlaySceneHandler, CPInterfaceControllerDelegate {
    /// The screen of the connected scene (button handlers have no `self`).
    private static weak var active: CarPlayVoiceScene?
    private var controller: CPInterfaceController?
    /// The Overview: the root template on iOS 26.4+.
    private var overview: CarPlayOverviewScreen?
    /// The voice template on iOS 26.4+, kept to switch its states.
    private var voiceTemplate: CPVoiceControlTemplate?
    /// The reason the current voice template's ended state was built with.
    private var builtReason: String?
    /// The current voice template is on screen: CarPlay ignores state changes made before that.
    private var presented = false
    /// Whether the next "became active" starts the conversation (see CarPlayAutoStart).
    private var autoStart = CarPlayAutoStart()
    /// A start that failed before `VoiceCalls` took the call (no hub, no mic…): shown as the ended headline.
    private var startFailure: String?
    /// True while `beginCall` / `resumeCall` is in flight: the template stays on connecting, not Ended.
    private var starting = false
    /// Watches `VoiceCalls` / the car call for phase changes.
    private var watchTask: Task<Void, Never>?
    /// In-flight start or resume (`beginCall` / `resumeCall`), cancelled if CarPlay leaves the screen or disconnects.
    private var startTask: Task<Void, Never>?

    // MARK: CarPlay connection

    func didConnect(_ interfaceController: CPInterfaceController) {
        Self.active = self
        controller = interfaceController
        CarPlayVoicePresence.isConnected = true
        autoStart.arm()
        if #available(iOS 26.4, *) {
            interfaceController.delegate = self
            let overview = makeOverview()
            self.overview = overview
            overview.refresh()
            // The Overview underneath, the voice screen on top: voice is what the app opens on.
            interfaceController.setRootTemplate(overview.tabBar, animated: false) { [weak self] _, _ in
                Task { @MainActor [weak self] in
                    guard let self, self.controller === interfaceController, self.voiceTemplate == nil else { return }
                    self.present(self.makeVoiceTemplate(endedReason: nil, initial: self.currentStateID), reason: nil)
                }
            }
            watchCall()
        } else {
            interfaceController.setRootTemplate(Self.infoTemplate(), animated: false, completion: nil)
        }
    }

    func didDisconnect() {
        if Self.active === self { Self.active = nil }
        startTask?.cancel()
        startTask = nil
        watchTask?.cancel()
        watchTask = nil
        CarPlayVoiceSession.endFromBackground()
        CarPlayVoicePresence.isConnected = false
        CarPlayVoicePresence.isForeground = false
        overview?.cancel()
        overview = nil
        controller = nil
        voiceTemplate = nil
        builtReason = nil
        presented = false
        startFailure = nil
        starting = false
        autoStart = CarPlayAutoStart()
    }

    // MARK: Scene lifecycle

    func sceneWillEnterForeground() {
        CarPlayVoicePresence.isForeground = true
        autoStart.arm()
    }

    func sceneDidBecomeActive() {
        // Voice first: the conversation starts as soon as the screen is there, but only once per connection or return
        // to the foreground (CarPlayAutoStart). Recording in CarPlay is only allowed together with the voice control
        // template, so never before 26.4.
        guard #available(iOS 26.4, *) else { return }
        CarPlayVoicePresence.isForeground = true
        // Back on the Overview the driver chose to look at it: coming back to Persona does not open the microphone there.
        if autoStart.takeOnBecomingActive(), !CarPlayVoiceSession.isRunning, voiceOnScreen || voiceTemplate == nil {
            startTask?.cancel()
            starting = true
            startTask = Task { await self.beginCall() }
        }
    }

    func sceneDidEnterBackground() {
        // Apple: the voice screen must be on screen while voice is active, so the audio session is given up here.
        CarPlayVoicePresence.isForeground = false
        startTask?.cancel()
        startTask = nil
        starting = false
        CarPlayVoiceSession.endFromBackground()
        startFailure = CarPlayVoiceScreen.endedHeadline(for: .left)
        if #available(iOS 26.4, *) { showEndedOrCall() }
    }

    // MARK: Templates

    /// Shown where the voice template is not available (iOS before 26.4). A list is one of the templates this app
    /// category may use; in practice CarPlay only lists the app from 26.4 on, when the category exists.
    private static func infoTemplate() -> CPListTemplate {
        let item = CPListItem(text: "Persona", detailText: String(localized: "Long voice chats with Persona in the car need iOS 26.4 or later"))
        return CPListTemplate(title: "Persona", sections: [CPListSection(items: [item])])
    }

    /// `initial` is the state the template opens on (see `CarPlayVoiceScreen.states`).
    @available(iOS 26.4, *)
    private func makeVoiceTemplate(endedReason: String?, initial: String) -> CPVoiceControlTemplate {
        let buttonsShown = CarPlayVoiceButtons.supported
        let specs = CarPlayVoiceScreen.states(endedReason: endedReason, initial: initial, buttonsShown: buttonsShown)
        let states = specs.map { spec -> CPVoiceControlState in
            let image = Self.symbol(spec.icon, pointSize: Theme.Size.carPlayVoiceImage)
            let state = CPVoiceControlState(identifier: spec.id, titleVariants: spec.titles, image: image, repeats: spec.repeats)
            if buttonsShown {
                CarPlayVoiceButtons.set(spec.buttons.map(Self.button), on: state)
            }
            return state
        }
        return CPVoiceControlTemplate(voiceControlStates: states)
    }

    private static func button(_ b: CarPlayVoiceButton) -> CPButton {
        let button = CPButton(image: symbol(CarPlayVoiceScreen.icon(b), pointSize: Theme.Size.carPlayVoiceImage),
                              handler: { @Sendable _ in
                                  Task { @MainActor in CarPlayVoiceScene.handle(b) }
                              })
        button.title = CarPlayVoiceScreen.title(b)
        return button
    }

    /// Starts the shared engine and mirrors its phase on the template.
    private func beginCall(about: String? = nil) async {
        starting = true
        startFailure = nil
        defer { if !Task.isCancelled { starting = false } }
        if let failure = await CarPlayVoiceSession.start(about: about) {
            guard !Task.isCancelled else { return }
            startFailure = failure
        }
        guard !Task.isCancelled else { return }
        if #available(iOS 26.4, *) { showEndedOrCall() }
    }

    private func resumeCall() async {
        starting = true
        startFailure = nil
        defer { if !Task.isCancelled { starting = false } }
        if let failure = await CarPlayVoiceSession.resume() {
            guard !Task.isCancelled else { return }
            startFailure = failure
        }
        guard !Task.isCancelled else { return }
        if #available(iOS 26.4, *) { showEndedOrCall() }
    }

    /// Makes the template show the call's state; the ended state is rebuilt when its sentence changes.
    @available(iOS 26.4, *)
    private func showEndedOrCall() {
        let reason = endedReasonNow
        let ends = currentStateID == "ended"
        guard controller != nil else { return }
        if ends {
            // Ended while the driver is on the Overview: it stays there.
            guard voiceOnScreen || voiceTemplate == nil else { return }
            if reason != builtReason || voiceTemplate == nil {
                present(makeVoiceTemplate(endedReason: reason, initial: "ended"), reason: reason)
            } else {
                activateCurrentState()
            }
        } else if !voiceOnScreen {
            // Apple: the voice screen is on screen while voice is active (Ask Persona, Talk, Siri from the Overview).
            present(makeVoiceTemplate(endedReason: nil, initial: currentStateID), reason: nil)
        } else {
            activateCurrentState()
        }
    }

    /// The voice template is in the stack (it is always the top one there: nothing is pushed over it).
    private var voiceOnScreen: Bool {
        guard let voiceTemplate, let controller else { return false }
        return controller.templates.contains { $0 === voiceTemplate }
    }

    private var endedReasonNow: String? {
        if let startFailure { return startFailure }
        if let call = CarPlayVoiceSession.call, case .ended(let end) = call.phase {
            return CarPlayVoiceScreen.endedHeadline(for: end)
        }
        return nil
    }

    /// The state to show now: the car call's phase, or connecting while it is about to start by itself.
    private var currentStateID: String {
        let call = CarPlayVoiceSession.call
        let busy = call.map { c in
            guard let state = AppModel.shared.latest(c.key)?.state else { return false }
            return state == .working || state == .needsYou
        } ?? false
        return CarPlayVoiceScreen.openingStateID(
            for: call?.phase,
            startingNow: starting && startFailure == nil,
            tools: call?.tools.count ?? 0,
            asking: call?.askingID != nil,
            targetBusy: busy,
            link: call?.link ?? .live
        )
    }

    private func watchCall() {
        watchTask?.cancel()
        watchTask = Task { @MainActor [weak self] in
            while let self, !Task.isCancelled {
                if #available(iOS 26.4, *) { self.showEndedOrCall() }
                await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                    withObservationTracking {
                        _ = VoiceCalls.shared.current?.phase
                        _ = VoiceCalls.shared.current?.tools.count
                        _ = VoiceCalls.shared.current?.askingID
                        _ = VoiceCalls.shared.current?.link
                        _ = VoiceCalls.shared.current?.surface
                    } onChange: {
                        cont.resume()
                    }
                }
            }
        }
    }

    /// Pushes `template` over the Overview, in place of the voice template there. Until CarPlay says it is on screen,
    /// state changes wait; then the phase at that moment is shown (it may have moved on while it was being presented).
    @available(iOS 26.4, *)
    private func present(_ template: CPVoiceControlTemplate, reason: String?) {
        guard let controller else { return }
        let old = voiceOnScreen ? voiceTemplate : nil
        voiceTemplate = template
        builtReason = reason
        presented = false
        let push = {
            controller.pushTemplate(template, animated: false) { [weak self] _, _ in
                Task { @MainActor [weak self] in
                    guard let self, self.voiceTemplate === template else { return }
                    self.presented = true
                    self.activateCurrentState()
                }
            }
        }
        // The one it replaces goes first; its going away is not the driver leaving (`voiceTemplate` is already the new one).
        guard old != nil else { return push() }
        controller.popTemplate(animated: false) { _, _ in
            Task { @MainActor in push() }
        }
    }

    // MARK: Overview

    @available(iOS 26.4, *)
    private func makeOverview() -> CarPlayOverviewScreen {
        CarPlayOverviewScreen(push: { [weak self] template in
            self?.controller?.pushTemplate(template, animated: true, completion: nil)
        }, ask: { [weak self] row in
            self?.ask(about: row)
        })
    }

    /// Ask Persona on a row (or Talk, `row` nil): a new voice conversation about it, the voice screen pushed over the
    /// row's detail (the third and last level the category allows).
    @available(iOS 26.4, *)
    private func ask(about row: CarPlayOverviewRow?) {
        startTask?.cancel()
        starting = true
        startFailure = nil
        showEndedOrCall()
        startTask = Task { await self.beginCall(about: row?.ask) }
    }

    /// The ended state's Overview button: back to the tab bar.
    private func showOverview() {
        guard let controller else { return }
        overview?.refresh()
        controller.popToRootTemplate(animated: true, completion: nil)
    }

    // MARK: CPInterfaceControllerDelegate

    func templateDidAppear(_ aTemplate: CPTemplate, animated: Bool) {
        // The Overview's numbers are read when it comes into view (at most once a minute).
        if aTemplate is CPListTemplate || aTemplate is CPTabBarTemplate { overview?.refresh() }
    }

    func templateDidDisappear(_ aTemplate: CPTemplate, animated: Bool) {
        // Only the voice template on screen now: one popped to be replaced is no longer `voiceTemplate`.
        guard let voice = aTemplate as? CPVoiceControlTemplate, voice === voiceTemplate else { return }
        presented = false
        // Off the screen by Back: Apple allows voice only while its screen is there.
        if CarPlayVoiceSession.isRunning || starting {
            startTask?.cancel()
            startTask = nil
            starting = false
            CarPlayVoiceSession.endFromUser()
        }
    }

    /// Switches the presented template to the session's phase; nothing while it is not on screen yet.
    @available(iOS 26.4, *)
    private func activateCurrentState() {
        guard presented, let voiceTemplate else { return }
        let id = currentStateID
        if voiceTemplate.activeStateIdentifier != id {
            voiceTemplate.activateVoiceControlState(withIdentifier: id)
        }
    }

    /// A symbol image for the CarPlay voice template; an empty image if the name is not a symbol on this OS.
    private static func symbol(_ name: String, pointSize: CGFloat) -> UIImage {
        UIImage(systemName: name, withConfiguration: UIImage.SymbolConfiguration(pointSize: pointSize)) ?? UIImage()
    }

    // MARK: Buttons

    /// A voice screen button pressed in the car.
    static func handle(_ b: CarPlayVoiceButton) {
        switch b {
        case .end:
            CarPlayVoiceSession.endFromUser()
        case .interrupt:
            CarPlayVoiceSession.interrupt()
        case .resume:
            guard let delegate = Self.active else {
                Task { _ = await CarPlayVoiceSession.resume() }
                return
            }
            delegate.startTask?.cancel()
            delegate.starting = true
            delegate.startTask = Task { await delegate.resumeCall() }
        case .overview:
            Self.active?.showOverview()
        }
    }
}
#endif
