#if os(iOS)
import PersonaWire
import SwiftUI

// The hub's speech setup on the Meetings page (#23457, docs/extensions/volcengine-speech.md "Recommending it"): while
// the hub can't transcribe meetings and recommends a speech service, the transcription line under Record ends in a link
// that opens its steps (SpeechSetupSheet); the steps' button asks for the key right there and sends it, and the hub turns the service on,
// checks and saves the key and uses it for meetings in that one call. Whether there is an offer, its words, its steps
// and what the button does all come from the hub (GET /api/v1/extensions/-/speech-setup); a hub without it offers none.

/// What the hub offers meetings now, read as the Meetings page opens.
@MainActor @Observable
final class MeetingSpeechSetup {
    static let shared = MeetingSpeechSetup()

    /// The offer while the hub can't transcribe meetings; nil when it can, when it has nothing to offer, and on a hub
    /// older than the offer.
    private(set) var offer: SpeechSetupOffer?
    /// Counts setups done here: the page reads the hub's transcription settings again after one.
    private(set) var setups = 0

    func refresh(api: APIClient) async {
        do {
            let answer: SpeechSetup = try await api.get("/api/v1/extensions/-/speech-setup")
            take(answer)
        } catch {
            if !Task.isCancelled { offer = nil }
        }
    }

    /// The offer's button: the key when it asks for one. Throws the hub's words (a refused key) as an `APIError`.
    func setUp(api: APIClient, key: String?) async throws {
        let answer: SpeechSetup = try await api.post("/api/v1/extensions/-/speech-setup/meetings", body: SetUp(key: key))
        take(answer)
        setups += 1
    }

    private func take(_ answer: SpeechSetup) {
        offer = answer.meetings.ready ? nil : answer.meetings.offer
    }

    private nonisolated struct SetUp: Encodable {
        var key: String?
    }
}

#endif
