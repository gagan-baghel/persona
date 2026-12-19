import Foundation
import PersonaWire
import Testing
@testable import Persona

/// A call to Persona placed as a system call (Siri, Recents) on a hub without a voice service (#23926): while the hub
/// offers one for calls (`calls.offer` of GET /api/v1/extensions/-/speech-setup), the refusal opens the hub's steps,
/// the same `SpeechSetupSheet` as the composer's phone icon (#23457); without an offer the alert stays as it was.
@MainActor struct SystemCallSpeechSetupTests {
    private static let main = #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#
    nonisolated private static let noVoice = #"{"extensions":[]}"#
    nonisolated private static let voiceWaiting = #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"needs_setup","needs_setup":["The realtime service's address and key"]}]}"#
    private static let voiceRunning = #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"}]}"#
    private static let offerJSON = #"{"extension":"volcengine-speech","name":"Volcengine Speech","title":"Call Persona with Volcengine","summary":"Calls need a realtime speech service.","steps":[{"title":"Open the console","url":"https://console.example.com/speech","link_label":"Speech console"},{"title":"Copy the API key"}],"action":"Add API Key","asks_key":true,"key_title":"Volcengine API Key","note":"Call audio goes to Volcengine."}"#
    private static let offered = #"{"meetings":{"ready":true},"calls":{"ready":false,"offer":"# + offerJSON + "}}"
    private static let ready = #"{"meetings":{"ready":true},"calls":{"ready":true}}"#
    private static let offer = try! JSON.decoder.decode(SpeechSetupOffer.self, from: Data(offerJSON.utf8))

    /// The hub's answers: its main conversation, its extensions, and its speech setup (nil: a hub older than #23457,
    /// which answers 404).
    private func hub(extensions: String, setup: String?) -> FakeHub {
        let fake = FakeHub()
        fake.on("GET", "/api/v1/assistant", json: Self.main)
        fake.on("GET", "/api/v1/extensions", json: extensions)
        if let setup { fake.on("GET", "/api/v1/extensions/-/speech-setup", json: setup) }
        return fake
    }

    private func client(_ fake: FakeHub, group: String) -> APIClient {
        var api = fake.client
        api.extensionsAPI = true
        api.group = group
        return api
    }

    /// Places a call to Persona from `origin` on `fake`, the microphone allowed. The group is named: with none, the call
    /// takes the selected hub's (`model.hub`), which in the test host is whatever the simulator was last paired with.
    private func place(_ fake: FakeHub, origin: CallOrigin) async -> (rig: CallRig, group: String) {
        let group = "g-system-setup-" + UUID().uuidString
        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "system-setup-" + UUID().uuidString))
        model.forgetRestoredForTests()
        model.apiForTests = client(fake, group: group)
        let rig = CallRig()
        await rig.calls.call(nil, group: group, origin: origin, model: model, routeTimeout: .seconds(5), micPermission: { true })
        return (rig, group)
    }

    /// No voice extension, or one not set up, while the hub offers a service: the steps open with the hub's offer in
    /// the alert's place, the call ends before the system was asked to start it, and its page goes.
    @Test(arguments: [CallOrigin.recents, .siri], [SystemCallSpeechSetupTests.noVoice, SystemCallSpeechSetupTests.voiceWaiting])
    func aRefusedSystemCallOpensTheHubsSteps(origin: CallOrigin, extensions: String) async throws {
        let fake = hub(extensions: extensions, setup: Self.offered)
        let (rig, group) = await place(fake, origin: origin)
        defer { VoiceSupport.shared.forget(group: group) }

        let setup = try #require(rig.calls.speechSetup)
        #expect(setup.offer == Self.offer && setup.group == group)
        #expect(rig.calls.refusal == nil, "the steps, not the alert")
        #expect(rig.calls.ownerCall?.phase == .ended(.failed))
        #expect(rig.calls.ownerCall?.note == VoiceSupport.shared.unavailableNote(VoiceSupport.shared.extensionAvailability(group: group), group: group)?.title,
                "the call keeps why it was refused")
        #expect(!rig.calls.presented && rig.system.starts.isEmpty)
        #expect(CallWindowMode.make(presented: rig.calls.presented, owner: rig.calls.ownerCall,
                                    refusal: rig.calls.refusal != nil || rig.calls.speechSetup != nil, urgentUp: false) == .refusal)
    }

    /// An older hub (404 on the speech setup route), and one that offers nothing: today's alert, no steps.
    @Test(arguments: [String?.none, #"{"meetings":{"ready":true},"calls":{"ready":false}}"#])
    func withoutAnOfferTheAlertStays(setup: String?) async throws {
        let fake = hub(extensions: Self.noVoice, setup: setup)
        let (rig, group) = await place(fake, origin: .recents)
        defer { VoiceSupport.shared.forget(group: group) }

        #expect(rig.calls.speechSetup == nil)
        let note = try #require(rig.calls.refusal)
        #expect(note == VoiceSupport.shared.unavailableNote(.noExtension, group: group))
        #expect(rig.calls.ownerCall?.phase == .ended(.failed) && rig.system.starts.isEmpty)
    }

    /// The offer opens the steps only where the hub's side is all that is missing: no voice extension, or one not set
    /// up. Any other refusal keeps its own alert, offer or not.
    @Test func onlyAMissingVoiceServiceOpensTheSteps() async {
        let group = "g-offer-" + UUID().uuidString
        let support = VoiceSupport()
        await support.refresh(group: group, api: client(hub(extensions: Self.noVoice, setup: Self.offered), group: group), platform: .phone)
        #expect(support.callsSetupOffer(.noExtension, group: group) == Self.offer)
        #expect(support.callsSetupOffer(.needsSetup(["key"]), group: group) == Self.offer)
        for other: VoiceAvailability in [.available(extensionID: "voice"), .outdated, .limitedDevice, .readOnly, .meetingRoom, .unknown] {
            #expect(support.callsSetupOffer(other, group: group) == nil, "\(other)")
        }
        #expect(support.callsSetupOffer(.noExtension, group: "another") == nil, "another hub's offer is its own")
    }

    /// The steps' Save (the composer's and the system call's): the key goes to the hub's calls setup route, and the hub
    /// is asked again, so the next call goes through and no steps are offered any more.
    @Test func savingTheKeyTurnsCallsOn() async throws {
        let group = "g-save-" + UUID().uuidString
        let fake = hub(extensions: Self.noVoice, setup: Self.offered)
        fake.on("POST", "/api/v1/extensions/-/speech-setup/calls") { _ in
            fake.on("GET", "/api/v1/extensions", json: Self.voiceRunning)
            fake.on("GET", "/api/v1/extensions/voice/info", json: #"{"protocol":2,"features":["target","runs"]}"#)
            fake.on("GET", "/api/v1/extensions/-/speech-setup", json: Self.ready)
            return Data(Self.ready.utf8)
        }
        let api = client(fake, group: group)
        let support = VoiceSupport()
        await support.refresh(group: group, api: api, platform: .phone)
        #expect(support.callsSetupOffer(support.extensionAvailability(group: group), group: group) == Self.offer)

        try await support.setUpCalls(key: "volc-key", api: api)

        let posted = try #require(fake.sent("POST", "/api/v1/extensions/-/speech-setup/calls").first?.body)
        #expect(try JSONSerialization.jsonObject(with: posted) as? [String: String] == ["key": "volc-key"])
        #expect(support.extensionAvailability(group: group) == .available(extensionID: "voice"))
        #expect(support.callsOffer(group: group) == nil)
    }

    /// A key the hub refuses: its words come back to the sheet, and nothing is asked again.
    @Test func aRefusedKeyThrowsTheHubsWords() async {
        let group = "g-refused-" + UUID().uuidString
        let fake = hub(extensions: Self.noVoice, setup: Self.offered)
        fake.on("POST", "/api/v1/extensions/-/speech-setup/calls") { _ in
            throw APIError(status: 400, message: "Volcengine did not accept this key")
        }
        let api = client(fake, group: group)
        let support = VoiceSupport()
        await support.refresh(group: group, api: api, platform: .phone)
        let error = await #expect(throws: APIError.self) { try await support.setUpCalls(key: "wrong", api: api) }
        #expect(error?.message == "Volcengine did not accept this key")
        #expect(fake.sent("GET", "/api/v1/extensions").count == 1)
        #expect(support.callsOffer(group: group) == Self.offer)
    }
}
