#if os(iOS)
import Foundation
import os
import SwiftUI
import Testing
@testable import Persona
import PersonaWire

/// The follow-ups #22550 left for a voice extension on another manager than the default (Refs #21994): Open Settings from
/// a voice note opens that manager's copy of the extension, the voice, Only Send What I Just Said and the jitter
/// buffer's lead are this device's preferences for that manager's copy (the default manager's keep the keys they always
/// had, so nothing saved is lost), and a speech contribution (`/speech/<cid>/…`) is asked of its own manager
/// (`X-Persona-Manager`). With only the default manager, everything is as before. Made-up values.
@MainActor
@Suite(.serialized, .timeLimit(.minutes(1)))
struct VoiceManagerFollowUpTests {
    private static let header = APIClient.managerHeader
    private static let assistantJSON = #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#
    /// The default (`assistant`) and `m-2`, which runs the voice extension.
    private static let roster = ManagerRoster(managers: [
        HubManager(id: "assistant", name: "Assistant", online: true, isDefault: true, builtin: true),
        HubManager(id: "m-2", name: "Work", online: true),
    ], defaultID: "assistant")

    /// `json`'s extensions, as the merged list has them.
    private static func extensions(_ json: String) throws -> [HubExtension] {
        try JSON.decoder.decode([HubExtension].self, from: Data(json.utf8))
    }

    /// The voice extension, stamped `manager` (nil: unstamped, a hub from before managers).
    private static func voiceList(manager: String?) throws -> [HubExtension] {
        let stamp = manager.map { #","manager":"\#($0)""# } ?? ""
        return try extensions(#"[{"id":"voice","name":"Voice","kind":"voice","status":"running"\#(stamp)}]"#)
    }

    /// An extension with a speech contribution `volc`, stamped `manager`.
    private static func speechList(manager: String?) throws -> [HubExtension] {
        let stamp = manager.map { #","manager":"\#($0)""# } ?? ""
        return try extensions(#"[{"id":"volc","name":"Speech","kind":"ui","status":"running","contributes":{"speech":["volc"]}\#(stamp)}]"#)
    }

    private func makeModel(_ hubs: [PairedHub]) -> AppModel {
        let model = AppModel(
            stateFolder: FileManager.default.temporaryDirectory.appending(path: "voice-follow-up-" + UUID().uuidString),
            readHubRegistry: { .registry(HubRegistry()) },
            hubSelectionDefaults: UserDefaults(suiteName: "PersonaTests.VoiceFollowUp." + UUID().uuidString)!
        )
        model.registry = HubRegistry(hubs: hubs)
        model.buildLinks()
        return model
    }

    private func waitUntil(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !condition(), ContinuousClock.now < deadline { await Task.yield() }
        try #require(condition())
    }

    // MARK: (1) Open Settings from a voice note

    /// A call to Persona refused because the voice extension still needs its key: the note's Open Settings opens the
    /// extension's page on the manager it runs on (`m-2`), not the default's. The default's extension opens the default's
    /// page, as before (no manager in the route while the default is current).
    @Test(arguments: [("m-2", "m-2"), ("assistant", nil)] as [(String, String?)])
    func aRefusedCallOpensTheSettingsOfTheVoiceExtensionsManager(_ stamp: String, _ route: String?) async throws {
        let group = "g-note-" + UUID().uuidString
        let config = ServerConfig(url: URL(string: "https://note-manager.invalid")!, token: "t-note")
        let model = makeModel([PairedHub(id: "note-manager-" + UUID().uuidString, config: config, group: group)])
        model.managerRosters[group] = Self.roster
        try #require(model.hub?.group == group)
        try #require(model.settingsRoute("m-2") == "m-2", "the roster has m-2, and the default is current")
        let link = try #require(model.link(group))
        link.received(HubHello(features: ["extensions"]))
        defer { VoiceSupport.shared.forget(group: group) }
        let fake = FakeHub(url: config.url.absoluteString)
        fake.on("GET", "/api/v1/assistant", json: Self.assistantJSON)
        for prefix in ["/api/v1/extensions", "/api/v1/plugins"] {
            fake.on("GET", prefix, json: #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running","manager":"\#(stamp)"}]}"#)
            // The extension runs but has no key yet: its own manager says so.
            fake.on("GET", prefix + "/voice/info") { req in
                guard req.headers[Self.header] == (stamp == "assistant" ? nil : stamp) else {
                    throw APIError(status: 404, message: "extension not found")
                }
                return Data(#"{"protocol":2,"features":["target","runs","asks","speak"],"setup":["Add the API key"]}"#.utf8)
            }
        }
        link.transportForTests = fake.client.transport

        let rig = CallRig()
        let liveCalls = PersonaCalls(
            system: { rig.system },
            clock: rig.voice.clock,
            voiceCalls: rig.voiceCalls,
            ownerAudio: { rig.voice.audio },
            ownerDeps: { g, audio, events in VoiceDeps.systemCall(group: g, model: model, audio: audio, events: events) },
            callCategory: {},
            assistant: { CallRig.persona(named: "Persona") },
            assistantName: { "Persona" },
            assistantOwner: { CallAssistant.Owner(group: group, manager: nil) },
            prepareSystem: {},
            handleKind: { .generic }
        )
        await liveCalls.call(nil, group: nil, origin: .siri, model: model, routeTimeout: .seconds(5), micPermission: { true })
        let note = try #require(liveCalls.refusal, "the extension needs its key: the call is refused with a note")
        let place = try #require(note.settings)
        VoiceEntry.open(place, model: model)
        #expect(model.settingsPath == NavigationPath([SettingsPage.plugins, SettingsPage.plugin("voice", manager: route)]))
    }

    // MARK: (2) This device's voice preferences, per manager

    /// Only Send What I Just Said, turned off for the default manager's voice extension, stays on for `m-2`'s: a call to
    /// `m-2`'s says `speech_gate: true`. A call to the default's still reads the preference it always had.
    @Test(arguments: [("m-2", true), (nil, false)] as [(String?, Bool)])
    func aCallReadsTheSpeechGateOfItsOwnManager(_ manager: String?, _ gate: Bool) async throws {
        let rig = VoiceRig()
        VoiceSpeechGate.set(false, group: rig.key.group, extensionID: "voice")
        defer { UserDefaults.standard.removeObject(forKey: "voice.speechGate." + rig.key.group + ".voice") }
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: manager, surface: .phone, deps: rig.deps)
        await call.begin()
        let socket = try #require(rig.socket)
        #expect(try #require(socket.start)["speech_gate"] as? Bool == gate)
        call.end(.user)
    }

    /// The voice picked for the default manager's extension is not `m-2`'s: a call to `m-2`'s starts with its model's
    /// default voice. A call to the default's starts with the voice picked for it, as before.
    @Test(arguments: [("m-2", nil), (nil, "cedar")] as [(String?, String?)])
    func aCallStartsWithTheVoicePickedForItsOwnManager(_ manager: String?, _ voice: String?) async throws {
        let rig = VoiceRig()
        let model = makeModel([])
        VoiceTimbre.choose("cedar", group: rig.key.group, extensionID: "voice")
        defer { UserDefaults.standard.removeObject(forKey: "voice.timbre." + rig.key.group + ".voice") }
        var deps = rig.deps
        deps.voice = VoiceDeps.live(group: rig.key.group, model: model).voice
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: manager, surface: .phone, deps: deps)
        await call.begin()
        let socket = try #require(rig.socket)
        #expect(try #require(socket.start)["voice"] as? String == voice)
        #expect(call.voice == voice)
        call.end(.user)
    }

    /// How far the default manager's voice grew its jitter buffer is not where `m-2`'s starts.
    @Test(arguments: [("m-2", 0), (nil, 3)] as [(String?, Int)])
    func aCallStartsWithTheLeadOfItsOwnManager(_ manager: String?, _ level: Int) async throws {
        let rig = VoiceRig()
        rig.leads.remember(VoiceLead(level: 3, slow: true), group: rig.key.group, extensionID: "voice", voice: "marin", now: rig.clock.now)
        defer { rig.leads.defaults.removeObject(forKey: "voice.lead." + rig.key.group + ".voice.marin") }
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: manager, surface: .phone, deps: rig.deps)
        await call.begin()
        #expect(rig.audio.startedLeads == [level])
        call.end(.user)
    }

    /// A spoken answer in a meeting (or a reply read aloud) by `m-2`'s voice extension speaks with the voice picked for
    /// `m-2`'s, not the default's.
    @Test(arguments: [("m-2", nil), ("assistant", "cedar"), (nil, "cedar")] as [(String?, String?)])
    func aSpokenAnswerUsesTheVoicePickedForItsManager(_ stamp: String?, _ voice: String?) async throws {
        let group = "g-spoken-" + UUID().uuidString
        VoiceTimbre.choose("cedar", group: group, extensionID: "voice")
        defer { UserDefaults.standard.removeObject(forKey: "voice.timbre." + group + ".voice") }
        let hub = FakeHub()
        hub.on("GET", "/api/v1/model-config/purposes/plugin.voice", json: #"{"purpose":{"id":"plugin.voice","name":"Voice","group":"Voice","kind":"plugin","override":{},"effective":{"model":"custom/live"},"revision":0},"providers":[]}"#)
        hub.on("GET", "/api/v1/extensions/voice/models", json: #"{"models":[{"id":"custom/live"}],"default":"custom/live"}"#)
        var api = hub.client
        api.extensionsAPI = true
        let probe = VoiceSupport.Probe(extensions: try Self.voiceList(manager: stamp),
                                       info: .info(VoiceInfo(protocolVersion: 2, features: [VoiceInfo.speakFeature])))
        let route = try #require(await MeetingVoiceRoutes().realtimeRoute(api: api, group: group, probe: probe))
        #expect(route.voice == voice)
    }

    /// Guard: what this device saved for the default manager's voice extension before preferences were per manager, under
    /// the keys they always had, is still what its calls read (no migration, nothing lost).
    @Test func theDefaultManagersSavedPreferencesAreStillRead() async throws {
        let group = "g-saved-" + UUID().uuidString
        let defaults = UserDefaults.standard
        defaults.set("cedar", forKey: "voice.timbre." + group + ".voice")
        defaults.set(false, forKey: "voice.speechGate." + group + ".voice")
        defer {
            defaults.removeObject(forKey: "voice.timbre." + group + ".voice")
            defaults.removeObject(forKey: "voice.speechGate." + group + ".voice")
        }
        #expect(VoiceTimbre.chosen(group: group, extensionID: "voice") == "cedar")
        #expect(!VoiceSpeechGate.isOn(group: group, extensionID: "voice"))
        let rig = VoiceRig()
        rig.leads.defaults.set(["level": 2, "at": rig.clock.now.timeIntervalSince1970] as [String: Any],
                               forKey: "voice.lead." + rig.key.group + ".voice.marin")
        defer { rig.leads.defaults.removeObject(forKey: "voice.lead." + rig.key.group + ".voice.marin") }
        #expect(rig.leads.level(group: rig.key.group, extensionID: "voice", voice: "marin", now: rig.clock.now) == 2)
        let call = rig.call()
        await call.begin()
        #expect(rig.audio.startedLeads == [2], "a default-manager call (no manager named) starts at its saved lead")
        call.end(.user)
    }

    // MARK: (3) Speech contributions (`/speech/<cid>/…`)

    /// The speech contribution's `/info` is asked of the manager its extension runs on; the default's, and an unstamped
    /// one, name none.
    @Test(arguments: [("m-2", "m-2"), ("assistant", nil), (nil, nil)] as [(String?, String?)])
    func aSpeechContributionIsAskedOfItsManager(_ stamp: String?, _ named: String?) async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/volc/speech/volc/info") { req in
            guard req.headers[Self.header] == named else { throw APIError(status: 404, message: "extension not found") }
            return Data(#"{"protocol":1,"rate":24000}"#.utf8)
        }
        var api = hub.client
        api.extensionsAPI = true
        let route = await MeetingVoiceRoutes().speechRoute(api: api, group: "g-" + UUID().uuidString,
                                                           extensions: try Self.speechList(manager: stamp))
        #expect(hub.sent("GET", "/api/v1/extensions/volc/speech/volc/info").map { $0.headers[Self.header] } == [named])
        #expect(route?.speech == "volc", "its own manager answers: it reads the answer")
    }

    /// A reply read aloud (`replyRoute`) picks the contribution from the probe: asked of its manager too.
    @Test(arguments: [("m-2", "m-2"), ("assistant", nil)] as [(String?, String?)])
    func aReplyReadAloudAsksTheContributionsManager(_ stamp: String?, _ named: String?) async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/volc/speech/volc/info") { req in
            guard req.headers[Self.header] == named else { throw APIError(status: 404, message: "extension not found") }
            return Data(#"{"protocol":1,"rate":24000}"#.utf8)
        }
        var api = hub.client
        api.extensionsAPI = true
        let probe = VoiceSupport.Probe(extensions: try Self.speechList(manager: stamp), info: nil)
        let route = await MeetingVoiceRoutes().replyRoute("extension:volc", api: api, group: "g-" + UUID().uuidString, probe: probe)
        #expect(route?.speech == "volc")
        #expect(hub.sent("GET", "/api/v1/extensions/volc/speech/volc/info").map { $0.headers[Self.header] } == [named])
    }

    /// The answer itself (`POST /speech/<cid>/speak`, streamed; also what Persona's urgent call says through
    /// `route.api`) goes to the contribution's manager, as its `/info` did.
    @Test(arguments: [("m-2", "m-2"), ("assistant", nil), (nil, nil)] as [(String?, String?)])
    func theSpeechContributionsReadAloudNamesItsManager(_ stamp: String?, _ named: String?) async throws {
        let host = "speech-" + UUID().uuidString.lowercased() + ".invalid"
        let session = SpeechManagerProtocol.session()
        defer { session.invalidateAndCancel() }
        var api = APIClient(config: ServerConfig(url: URL(string: "https://" + host)!, token: "t"))
        api.session = session
        api.extensionsAPI = true
        let route = try #require(await MeetingVoiceRoutes().speechRoute(api: api, group: "g-" + host,
                                                                        extensions: try Self.speechList(manager: stamp)))
        let speech = try await route.synthesize("Hello", lang: "en")
        for try await _ in speech.audio {}
        let asked = SpeechManagerProtocol.requests(host: host)
        #expect(asked.map(\.path) == ["/api/v1/extensions/volc/speech/volc/info", "/api/v1/extensions/volc/speech/volc/speak"])
        for request in asked {
            #expect(request.manager == named, "\(request.method) \(request.path)")
        }
    }
}

/// The parameters the follow-ups added (#21994): the manager a note's Open Settings, a preference key and the voice
/// model's sheet carry, and the naming rule for a manager id the app already holds. Made-up values.
@MainActor
@Suite(.serialized, .timeLimit(.minutes(1)))
struct VoiceManagerFollowUpParameterTests {
    private static let header = APIClient.managerHeader
    /// The default (`assistant`) and `m-2`.
    private static let roster = ManagerRoster(managers: [
        HubManager(id: "assistant", name: "Assistant", online: true, isDefault: true, builtin: true),
        HubManager(id: "m-2", name: "Work", online: true),
    ], defaultID: "assistant")

    /// A model on one made-up hub with `roster`: no socket.
    private func model() throws -> AppModel {
        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "voice-follow-up-" + UUID().uuidString))
        model.linkHooksForTests = (transport: try #require(FakeHub().client.transport), socket: { SyncSocket() })
        model.connectOnly(.demo)
        model.managerRosters[""] = Self.roster
        return model
    }

    @Test func theManagerOfAnIDTheAppHolds() {
        #expect(VoiceAvailability.manager(named: "m-2", defaultID: nil) == "m-2")
        #expect(VoiceAvailability.manager(named: "m-2", defaultID: "assistant") == "m-2")
        #expect(VoiceAvailability.manager(named: "assistant", defaultID: nil) == nil)
        #expect(VoiceAvailability.manager(named: nil, defaultID: nil) == nil)
        #expect(VoiceAvailability.manager(named: "", defaultID: "m-1") == "assistant", "none is the hub's own assistant")
        #expect(VoiceAvailability.manager(named: "m-1", defaultID: "m-1") == nil, "the roster's default")
        #expect(VoiceAvailability.manager(named: "assistant", defaultID: "m-1") == "assistant")
    }

    // MARK: Open Settings

    /// Open Settings on another manager's voice extension opens that manager's copy, whichever assistant is current; the
    /// default's opens the default's, as before (`SettingsOwnerLinksTests.theVoiceEntryOpensTheDefaultsVoiceExtension`).
    @Test func openSettingsOpensTheCopyOfTheManagerItRunsOn() throws {
        let model = try model()
        VoiceEntry.open(.voiceExtension("voice", manager: "m-2"), model: model)
        #expect(model.settingsPath == NavigationPath([SettingsPage.plugins, SettingsPage.plugin("voice", manager: "m-2")]))
        VoiceEntry.open(.voiceExtension("voice"), model: model)
        #expect(model.settingsPath == NavigationPath([SettingsPage.plugins, SettingsPage.plugin("voice")]))
        model.selectAssistantManager("m-2")
        VoiceEntry.open(.voiceExtension("voice", manager: "m-2"), model: model)
        #expect(model.settingsPath == NavigationPath([SettingsPage.plugins, SettingsPage.plugin("voice")]), "the current one's names none")
        VoiceEntry.open(.voiceExtension("voice"), model: model)
        #expect(model.settingsPath == NavigationPath([SettingsPage.plugins, SettingsPage.plugin("voice", manager: "assistant")]))
    }

    /// The notes say whose extension Open Settings opens: a call's ending by its manager, the "+" menu's by the manager
    /// the probed extension runs on.
    @Test func aVoiceNoteCarriesTheManager() async throws {
        let forbidden = VoiceEndNote.make(.failed(code: .upstreamForbidden, message: "403"), extensionID: "voice", manager: "m-2")
        #expect(forbidden?.settings == .voiceExtension("voice", manager: "m-2"))
        let noUpstream = VoiceEndNote.make(.failed(code: .noUpstream, message: ""), extensionID: "voice", manager: "m-2")
        #expect(noUpstream?.settings == .voiceExtension("voice", manager: "m-2"))
        #expect(VoiceEndNote.make(.failed(code: .noUpstream, message: ""), extensionID: "voice")?.settings == .voiceExtension("voice"))
        #expect(VoiceUnavailableNote.make(.needsSetup(["key"]), extensionID: "voice", manager: "m-2")?.settings
                == .voiceExtension("voice", manager: "m-2"))
        #expect(VoiceUnavailableNote.make(.needsSetup(["key"]), extensionID: "voice")?.settings == .voiceExtension("voice"))
        #expect(VoiceUnavailableNote.make(.outdated, extensionID: "voice", manager: "m-2")?.settings == .extensions)

        // Not running yet (still needs its key) on m-2: the "+" menu's note opens m-2's copy.
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions",
               json: #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"needs_setup","manager":"m-2"}]}"#)
        var api = hub.client
        api.extensionsAPI = true
        let support = VoiceSupport()
        await support.refresh(group: "", api: api, platform: .phone)
        let availability = support.extensionAvailability(group: "")
        #expect(availability == .needsSetup([]))
        #expect(support.unavailableNote(availability, group: "")?.settings == .voiceExtension("voice", manager: "m-2"))
    }

    /// The voice model's sheet (⋯ › Model, and Open Settings when the model can't be used) edits the use of the manager
    /// the call's extension runs on, which its calls read (#22550); the default's for the default's, as before.
    @Test func theVoiceModelSheetIsTheExtensionsManagers() {
        #expect(ModelSettingsOwner.voice(nil) == .defaultAssistant)
        #expect(ModelSettingsOwner.voice("") == .defaultAssistant)
        #expect(ModelSettingsOwner.voice("m-2") == .manager("m-2"))
        let api = FakeHub().client.showing("m-3")
        #expect(ModelSettingsOwner.voice("m-2").client(api).routing("/api/v1/model-config/purposes/plugin.voice", [:])
                == [Self.header: "m-2"])
        #expect(ModelSettingsOwner.voice(nil).client(api).routing("/api/v1/model-config/purposes/plugin.voice", [:]).isEmpty)
    }

    // MARK: Preference keys

    /// The default manager's keys are the ones they always were; another manager's add `@<manager>` to the extension id.
    @Test func preferenceKeysAreTheDefaultsAsBeforeAndPerManagerOtherwise() {
        let group = "g-keys"
        #expect(VoiceTimbre.key(group: group, extensionID: "voice", manager: nil) == "voice.timbre.g-keys.voice")
        #expect(VoiceTimbre.key(group: group, extensionID: "voice", manager: "") == "voice.timbre.g-keys.voice")
        #expect(VoiceTimbre.key(group: group, extensionID: "voice", manager: "m-2") == "voice.timbre.g-keys.voice@m-2")
        #expect(VoiceSpeechGate.key(group: "", extensionID: "voice", manager: nil) == "voice.speechGate.-.voice")
        #expect(VoiceSpeechGate.key(group: group, extensionID: "voice", manager: "m-2") == "voice.speechGate.g-keys.voice@m-2")
        #expect(VoiceLeadMemory.key(group: group, extensionID: "voice", voice: "marin") == "voice.lead.g-keys.voice.marin")
        #expect(VoiceLeadMemory.key(group: group, extensionID: "voice", manager: "m-2", voice: nil) == "voice.lead.g-keys.voice@m-2.-")
    }

    /// Two managers' copies of the same extension keep their own voice and gate: setting one leaves the other as it was.
    @Test func twoManagersDoNotShareTheirPreferences() {
        let group = "g-share-" + UUID().uuidString
        defer {
            for manager in [nil, "m-2"] as [String?] {
                UserDefaults.standard.removeObject(forKey: VoiceTimbre.key(group: group, extensionID: "voice", manager: manager))
                UserDefaults.standard.removeObject(forKey: VoiceSpeechGate.key(group: group, extensionID: "voice", manager: manager))
            }
        }
        VoiceTimbre.choose("cedar", group: group, extensionID: "voice")
        VoiceTimbre.choose("marin", group: group, extensionID: "voice", manager: "m-2")
        #expect(VoiceTimbre.chosen(group: group, extensionID: "voice") == "cedar")
        #expect(VoiceTimbre.chosen(group: group, extensionID: "voice", manager: "m-2") == "marin")
        VoiceTimbre.choose(nil, group: group, extensionID: "voice", manager: "m-2")
        #expect(VoiceTimbre.chosen(group: group, extensionID: "voice") == "cedar", "clearing m-2's leaves the default's")
        VoiceSpeechGate.set(false, group: group, extensionID: "voice", manager: "m-2")
        #expect(VoiceSpeechGate.isOn(group: group, extensionID: "voice"))
        #expect(!VoiceSpeechGate.isOn(group: group, extensionID: "voice", manager: "m-2"))
    }

    /// The call's ⋯ › Voice keeps the pick for the call's manager, and a call says which copy it talks to (what a setting
    /// changed on a copy's page reaches).
    @Test func aPickInTheCallIsKeptForItsManager() async throws {
        let rig = VoiceRig()
        defer {
            for manager in [nil, "m-2"] as [String?] {
                UserDefaults.standard.removeObject(forKey: VoiceTimbre.key(group: rig.key.group, extensionID: "voice", manager: manager))
            }
        }
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: "m-2", surface: .phone, deps: rig.deps)
        await call.begin()
        try #require(rig.socket).ready(rig.key)
        call.pick(voice: "cedar")
        #expect(call.voice == "cedar")
        #expect(VoiceTimbre.chosen(group: rig.key.group, extensionID: "voice", manager: "m-2") == "cedar")
        #expect(VoiceTimbre.chosen(group: rig.key.group, extensionID: "voice") == nil, "the default manager's is untouched")
        #expect(call.talks(to: "voice", manager: "m-2", group: rig.key.group))
        #expect(!call.talks(to: "voice", manager: nil, group: rig.key.group))
        #expect(!call.talks(to: "voice", manager: "m-2", group: "other"))
        call.end(.user)
    }

    /// What a call to `m-2`'s copy learned of its voice's pace is kept for `m-2`'s copy only.
    @Test func aCallRemembersTheLeadForItsManager() async throws {
        let rig = VoiceRig()
        defer {
            rig.leads.defaults.removeObject(forKey: VoiceLeadMemory.key(group: rig.key.group, extensionID: "voice", manager: "m-2", voice: "marin"))
        }
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: "m-2", surface: .phone, deps: rig.deps)
        await call.begin()
        rig.audio.lead = VoiceLead(level: 4, slow: true)
        call.end(.user)
        #expect(rig.leads.level(group: rig.key.group, extensionID: "voice", manager: "m-2", voice: "marin", now: rig.clock.now) == 4)
        #expect(rig.leads.level(group: rig.key.group, extensionID: "voice", voice: "marin", now: rig.clock.now) == 0)
    }

    /// A speech contribution named by its extension and manager (`replyRoute`'s way in) is asked of that manager.
    @Test func aSpeechRouteNamesTheManagerItIsGiven() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/volc/speech/volc/info", json: #"{"protocol":1,"rate":24000}"#)
        var api = hub.client
        api.extensionsAPI = true
        let routes = MeetingVoiceRoutes()
        let group = "g-" + UUID().uuidString
        let route = try #require(await routes.speechRoute(api: api, group: group, extensionID: "volc", contribution: "volc", manager: "m-2"))
        #expect(route.api?.routing("/api/v1/extensions/volc/speech/volc/speak", [:]) == [Self.header: "m-2"])
        _ = await routes.speechRoute(api: api, group: group, extensionID: "volc", contribution: "volc")
        #expect(hub.sent("GET", "/api/v1/extensions/volc/speech/volc/info").map { $0.headers[Self.header] } == ["m-2", nil],
                "each manager's copy is asked (and kept) on its own")
    }
}

/// Answers a speech contribution's `/info` and its streamed `/speak` over a real `URLSession` (`FakeHub` cannot stream),
/// and keeps what each request named, per host.
private final class SpeechManagerProtocol: URLProtocol, @unchecked Sendable {
    struct Seen: Sendable {
        var host: String
        var method: String
        var path: String
        var manager: String?
    }

    private static let seen = OSAllocatedUnfairLock(initialState: [Seen]())

    static func requests(host: String) -> [Seen] { seen.withLock { $0.filter { $0.host == host } } }

    static func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [SpeechManagerProtocol.self]
        return URLSession(configuration: config)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let path = url.path()
        Self.seen.withLock {
            $0.append(Seen(host: url.host() ?? "", method: request.httpMethod ?? "GET", path: path,
                           manager: request.value(forHTTPHeaderField: APIClient.managerHeader)))
        }
        let headers: [String: String]
        let body: Data
        if path.hasSuffix("/speak") {
            headers = ["Content-Type": "application/octet-stream", VoiceSpeech.rateHeader: "24000"]
            body = Data(count: VoiceSpeech.pieceBytes)
        } else {
            headers = ["Content-Type": "application/json"]
            body = Data(#"{"protocol":1,"rate":24000}"#.utf8)
        }
        let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: headers)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: body)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
#endif
