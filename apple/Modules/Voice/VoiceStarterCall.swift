import BeautifulUI
import SwiftUI

// The new-conversation page's call (docs/assistant/voice.md 6.14, #31254): the phone icon where there is no conversation
// yet. On the iPhone it is a system call that opens its conversation (`PersonaCalls.callOpening`: the call screen says
// "Calling…" at once). On the iPad, where the icon is the voice chat in the app, "Calling…" takes the composer's place
// at once (`VoiceDialingBar`), the hub's voice extension, the microphone and what is on (an urgent call, a recording,
// another call) are asked, the page opens the conversation and moves to it, and the voice chat starts there, whose bar
// takes over. Both refuse a call while a call or voice chat is on (`liveCallFirst`) before anything shows.

/// The iPad's call from a new-conversation page, by page (`StarterCall.page`, one per window): what that page shows
/// while it calls, and why its last call did not go ahead.
@MainActor @Observable final class StarterDialer {
    nonisolated enum Phase: Equatable, Sendable {
        /// The hub is asked and the conversation opens.
        case opening
        /// Still opening after `StarterCall.slowAfter` (the conversation's process takes a while to start on its computer).
        case slow
    }

    /// What each page shows: "Calling…" while a call from it is on its way; nil when none is.
    private(set) var dialing: [UUID: Phase] = [:]
    /// Why the last call from a page did not go ahead (that page's alert). Once the page has moved to the conversation,
    /// a refusal is that conversation's, said on its page.
    var notes: [UUID: VoiceUnavailableNote] = [:]
    /// Each page's call on its way: Hang Up, leaving the page, or another call makes an older one's answers stale.
    @ObservationIgnored private var attempts: [UUID: UUID] = [:]
    /// How many of each page's `VoiceStarterSupport` are in sight. The composer is rebuilt when the window's width
    /// crosses compact and regular (Stage Manager, Split View: the split becomes the drawer), and its old support view
    /// leaves as the new one comes, for the same page.
    @ObservationIgnored private var inSight: [UUID: Int] = [:]
    /// A page that went out of sight while it called: given up once `leaveGrace` has passed on `deps.clock`, unless it
    /// is back by then (`pageAppeared` clears it). The token keeps a timer from acting for a later one.
    @ObservationIgnored private var leaving: [UUID: (token: UUID, timer: Task<Void, Never>)] = [:]
    /// How long a page out of sight keeps its call on its way, for the composer rebuilt in a new layout to come back
    /// (a split's column can show its new content a frame or two later). No voice chat starts meanwhile: the call waits
    /// for the answer before it moves the page.
    @ObservationIgnored var leaveGrace: Duration = .seconds(1)

    struct Deps {
        /// The client for a hub (nil: none paired).
        var api: @MainActor (String) -> APIClient?
        /// Asks the group's hub about voice and answers its side: no conversation yet (`VoiceAvailability.evaluate`'s
        /// `opens`).
        var check: @MainActor (_ group: String, _ api: APIClient) async -> VoiceAvailability
        /// The note for an availability that is not available (Open Settings where there is something to set).
        var note: @MainActor (VoiceAvailability, String) -> VoiceUnavailableNote?
        /// Whether a voice chat may use the microphone (asked here the first time).
        var microphone: @MainActor () async -> Bool
        /// What refuses a voice chat now: an urgent call, a recording, a call or voice chat that is on.
        var admission: @MainActor () -> VoiceUnavailableNote?
        /// Starts the voice chat in the conversation `key` on the voice extension the check found: a refusal said at
        /// once, or nil; one after the start's wait goes to `refused`.
        var start: @MainActor (_ key: SessionKey, _ extensionID: String, _ manager: String?,
                               _ refused: @escaping @MainActor (VoiceUnavailableNote) -> Void) -> VoiceUnavailableNote?
        /// Says a refusal on the conversation's own page, once the page has moved there.
        var sayInConversation: @MainActor (SessionKey, VoiceUnavailableNote) -> Void
        var clock: any VoiceClock = SystemVoiceClock()
    }

    @ObservationIgnored let deps: Deps

    init(deps: Deps) {
        self.deps = deps
    }

    /// Calls from the page: "Calling…" at once; the hub's side, the microphone and what is on asked before anything is
    /// opened; then the conversation opened (`starter.open`, within `starter.limit`, retried through a gap only while the
    /// call is still on its way), the page moved to it (`show`) and the voice chat started there, only if the page did
    /// move. Hang Up, or the page left, leaves the page where it is (a conversation the hub opened anyway stays, empty
    /// and listed) and starts nothing; a failure ends "Calling…" with its note.
    func call(_ starter: StarterCall) async {
        let page = starter.page
        guard dialing[page] == nil else { return }
        let attempt = UUID()
        attempts[page] = attempt
        notes[page] = nil
        dialing[page] = .opening
        let current = { [weak self] in self?.attempts[page] == attempt }
        let slow = Task { [weak self, clock = deps.clock] in
            guard (try? await clock.sleep(for: StarterCall.slowAfter)) != nil, let self, current(), self.dialing[page] == .opening else { return }
            self.dialing[page] = .slow
        }
        defer { slow.cancel() }

        guard let api = deps.api(starter.group) else {
            return finish(page, attempt, note: VoiceUnavailableNote.make(.unknown, extensionID: nil))
        }
        let availability = await deps.check(starter.group, api)
        guard current() else { return }
        guard case .available(let extensionID, let manager) = availability else {
            return finish(page, attempt, note: deps.note(availability, starter.group) ?? VoiceUnavailableNote.make(.unknown, extensionID: nil))
        }
        guard await deps.microphone() else { return finish(page, attempt, note: .microphoneNeeded) }
        guard current() else { return }
        if let note = deps.admission() { return finish(page, attempt, note: note) }
        let key: SessionKey
        do {
            key = try await StarterCall.bounded(starter.limit, clock: deps.clock) { try await starter.open(api, current) }
        } catch {
            guard current() else { return }
            return finish(page, attempt, note: StarterCall.note(error))
        }
        guard current() else { return }
        // The page out of sight a moment ago: whether it came back (a new layout's composer) or was left.
        if let leave = leaving[page] {
            await leave.timer.value
            guard current() else { return }
        }
        // Only where the page moved to it: a voice chat started where nobody looks would have no bar and no hang-up.
        guard starter.show(key, api) else { return finish(page, attempt, note: nil) }
        let say = deps.sayInConversation
        let note = deps.start(key, extensionID, manager) { say(key, $0) }
        finish(page, attempt, note: nil)
        if let note { say(key, note) }
    }

    /// Hang Up on "Calling…", or the page left: the page stays where it is, and nothing is called.
    func cancel(page: UUID) {
        attempts[page] = nil
        dialing[page] = nil
    }

    /// One of the page's support views came into sight (`VoiceStarterSupport`): a page back within its grace keeps its
    /// call, and the grace's timer goes.
    func pageAppeared(_ page: UUID) {
        inSight[page, default: 0] += 1
        leaving.removeValue(forKey: page)?.timer.cancel()
    }

    /// How many of the page's support views are in sight now (what the tests read).
    func timesInSight(_ page: UUID) -> Int {
        inSight[page] ?? 0
    }

    /// One of the page's support views went out of sight (another tab picked, the Sidebar layout's root swapped, a page
    /// pushed over it, or its composer rebuilt for a new width). With none left in sight, the call on its way is given
    /// up after `leaveGrace`, unless the page is back by then: the composer rebuilt for a new width keeps its call.
    func pageDisappeared(_ page: UUID) {
        let left = (inSight[page] ?? 1) - 1
        inSight[page] = left > 0 ? left : nil
        guard left <= 0, dialing[page] != nil, leaving[page] == nil else { return }
        let token = UUID()
        let timer = Task { [weak self, clock = deps.clock, grace = leaveGrace] in
            guard (try? await clock.sleep(for: grace)) != nil, let self, self.leaving[page]?.token == token else { return }
            self.leaving[page] = nil
            if self.inSight[page] == nil { self.cancel(page: page) }
        }
        leaving[page] = (token, timer)
    }

    /// Whether a page's call on its way is given up at once when its scene goes to `phase`: in the background (the app
    /// left, the window closing on the iPad), not when only inactive (the first call's microphone prompt does that).
    nonisolated static func givesUp(at phase: ScenePhase) -> Bool {
        phase == .background
    }

    private func finish(_ page: UUID, _ attempt: UUID, note: VoiceUnavailableNote?) {
        guard attempts[page] == attempt else { return }
        attempts[page] = nil
        dialing[page] = nil
        if let note { notes[page] = note }
    }
}

extension StarterDialer {
    /// The app's: the paired hubs, the shared voice probe, the system's microphone permission, what is on, and the voice
    /// chat in the app (`VoiceCalls.shared`, with the live voice's dependencies), whose refusals the conversation's page
    /// says (`ConversationVoiceState.notes`).
    static let shared = StarterDialer(deps: .live(calls: .shared, model: .shared) { group in
        var deps = VoiceDeps.live(group: group)
        #if DEBUG
        if SilentVoiceAudio.isRequested { deps.audio = { SilentVoiceAudio() } }
        #endif
        return deps
    })
}

extension StarterDialer.Deps {
    /// The real checks and start, on `calls` with the voice's dependencies `voiceDeps` makes for a hub (tests pass a
    /// `VoiceCalls` and fakes of the socket and the audio); `microphone` and `admission` default to the system's and the
    /// app's.
    static func live(calls: VoiceCalls, model: AppModel, microphone: @escaping @MainActor () async -> Bool = { await VoiceEntry.microphoneAllowed() },
                     admission: @escaping @MainActor () -> VoiceUnavailableNote? = { StarterDialer.whatIsOn() },
                     clock: any VoiceClock = SystemVoiceClock(),
                     voiceDeps: @escaping @MainActor (String) -> VoiceDeps) -> Self {
        Self(api: { model.api($0) },
             check: { group, api in
                 await VoiceSupport.shared.refresh(group: group, api: api)
                 return VoiceSupport.shared.availability(for: nil, group: group, opens: true)
             },
             note: { VoiceSupport.shared.unavailableNote($0, group: $1) },
             microphone: microphone,
             admission: admission,
             start: { key, extensionID, manager, refused in
                 // The conversation was just opened: the hub's side was checked before it was, and it takes messages.
                 let recent = VoiceLine.recent(model.chat(key).items)
                 let deps = voiceDeps(key.group)
                 Task { if let why = await calls.start(key, extensionID: extensionID, manager: manager, surface: .phone, recent: recent, deps: deps) { refused(why) } }
                 return nil
             },
             sayInConversation: { key, note in ConversationVoiceState.shared.notes[key] = note },
             clock: clock)
    }
}

extension StarterDialer {
    /// What refuses a call from the new-conversation page before anything is opened: Persona's urgent call, a recording
    /// or dictation on the microphone, or a call or voice chat that is on (ended from its own page, not replaced from
    /// here).
    static func whatIsOn() -> VoiceUnavailableNote? {
        #if os(iOS)
        let calls = PersonaCalls.shared
        if let note = calls.admission() { return note }
        if let name = calls.liveOwnerCallName { return .liveCallFirst(name) }
        #endif
        if let chat = VoiceCalls.shared.current, !chat.phase.isEnded {
            return .liveCallFirst(VoiceEntry.callTitle(chat.key, model: AppModel.shared))
        }
        return nil
    }
}

extension VoiceUnavailableNote {
    /// The microphone is not allowed: the same words as a call to Persona's (`PersonaCalls.microphoneNote`).
    static var microphoneNeeded: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Microphone access is needed"),
                             message: String(localized: "Allow Persona to use the microphone in Settings, then call again."), settings: .system)
    }
}

/// "Calling…" in the composer's place on the iPad's new-conversation page while the conversation opens for the call
/// (docs/assistant/voice.md 6.14): shaped like the call's bar (`ComposerSurface`, the orb lapping as a call connects, the red
/// hang-up), which takes its place once the conversation is open.
struct VoiceDialingBar: View {
    let phase: StarterDialer.Phase
    /// Who is called: the assistant's name as its top bar says it.
    let name: String
    let hangUp: () -> Void

    @Environment(\.buiTheme) private var theme

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            VoiceOrb(phase: .connecting)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text("Calling \(name)…")
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(ComposerInk.icon(theme))
                    .lineLimit(2)
                Text(phase == .slow ? String(localized: "Still opening the conversation…") : String(localized: "Opening the conversation…"))
                    .font(Theme.Font.caption)
                    .foregroundStyle(ComposerInk.muted(theme))
                    .lineLimit(2)
                    .accessibilityIdentifier("voice-dialing-line")
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button {
                Haptics.tap()
                hangUp()
            } label: {
                ThemedIcon(Theme.Icon.voiceEnd)
                    .font(Theme.Font.bodyHeavy)
                    .foregroundStyle(Theme.onSolid)
                    .scaledFrame(width: Theme.Size.wellL, height: Theme.Size.wellL)
                    .background(Theme.danger, in: .circle)
                    .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Hang Up")
            .accessibilityIdentifier("voice-dialing-hang-up")
        }
        .padding(.horizontal, Theme.Space.xs)
        .padding(.vertical, Theme.Space.xs)
        .modifier(ComposerSurface(glass: true))
        .shellScaled()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice-dialing")
    }
}

/// The new-conversation page's side of voice: asks the group's hub about voice while the app is in front (as a
/// conversation's composer does, `ComposerVoice`), and says why a call from this page could not go ahead: the iPad's
/// dialer's, or a refusal at the tap on either device.
struct VoiceStarterSupport: View {
    let group: String
    let page: UUID
    let active: Bool
    /// The app's dialer (tests pass their own).
    var dialer: StarterDialer = .shared
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase

    var body: some View {
        let dialer = dialer
        let page = page
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            // The page out of sight (another tab picked, the Sidebar layout's root swapped, a page pushed over it): a
            // voice chat on its way from it is given up, so none starts where nobody looks; the composer rebuilt for a
            // new width comes back at once and keeps its call (`StarterDialer.pageDisappeared`).
            .onTabVisibility(appear: { dialer.pageAppeared(page) }, disappear: { dialer.pageDisappeared(page) })
            // The window in the background (the app left; on the iPad a closing window passes through it): given up at
            // once. Not while only inactive (`StarterDialer.givesUp`).
            .onChange(of: phase) { _, phase in
                if StarterDialer.givesUp(at: phase) { dialer.cancel(page: page) }
            }
            .tabActiveTask(id: VoiceProbeID(group: group, active: active)) {
                guard active, VoicePlatform.current == .phone, let api = model.api(group) else { return }
                await VoiceSupport.shared.refresh(group: group, api: api)
            }
            .voiceUnavailableAlert(Binding(get: { dialer.notes[page] }, set: { dialer.notes[page] = $0 }), model: model)
    }
}

extension ConversationVoiceState {
    func offersStarterCall(group: String) -> Bool {
        #if os(iOS)
        VoiceSupport.shared.availability(for: nil, group: group, opens: true).isAvailable
        #else
        false // Apple Vision Pro's new conversation has the input line, with no phone icon
        #endif
    }

    func starterIconLabel(group: String) -> String {
        #if os(iOS)
        if PersonaCalls.shared.ownerCall?.phase.isLive == true { return String(localized: "Show Call") }
        if VoiceEntry.placesSystemCall { return String(localized: "Call \(AppModel.shared.assistantShownName)") }
        #endif
        return String(localized: "Start Voice Chat")
    }

    func startFromStarter(_ call: StarterCall) {
        #if os(iOS)
        let calls = PersonaCalls.shared
        let dialer = StarterDialer.shared
        // A call to Persona that is on: its screen, as for a call to Persona from anywhere. A voice chat in the app that
        // is on: refused before anything shows or opens, on either device (`liveCallFirst`).
        if calls.ownerCall?.phase.isLive != true, let chat = VoiceCalls.shared.current, !chat.phase.isEnded {
            dialer.notes[call.page] = .liveCallFirst(VoiceEntry.callTitle(chat.key, model: AppModel.shared))
            return
        }
        Haptics.tap()
        if VoiceEntry.placesSystemCall {
            // The iPhone: a system call that opens its conversation; its screen says "Calling…" at once and refuses there
            // (an urgent call, a recording, the hub's side, the microphone, a start that failed or took too long).
            Task { await calls.callOpening(call) }
        } else {
            Task { await dialer.call(call) }
        }
        #endif
    }

    func starterDialing(page: UUID) -> AnyView? {
        #if os(iOS)
        guard let phase = StarterDialer.shared.dialing[page] else { return nil }
        return AnyView(VoiceDialingBar(phase: phase, name: AppModel.shared.assistantShownName) { StarterDialer.shared.cancel(page: page) })
        #else
        return nil
        #endif
    }

    func leaveStarter(page: UUID) {
        StarterDialer.shared.cancel(page: page)
    }

    func starterSupport(_ call: StarterCall, active: Bool) -> AnyView {
        AnyView(VoiceStarterSupport(group: call.group, page: call.page, active: active))
    }
}
