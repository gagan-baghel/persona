import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Settings › Notifications › Low-Distraction Mode (`LowDistractionModel`) without the page: the hub's push grading
/// switch, which the hub turns on unless the owner saved off (#22449). The page never makes a value up: nothing until
/// the hub answers, then the hub's answer. Tests run in zh-Hans.
@MainActor struct LowDistractionSettingsTests {
    private struct Refused: Error {}

    private func localized(_ resource: LocalizedStringResource, language: String) -> String {
        var copy = resource
        copy.locale = Locale(identifier: language)
        return String(localized: copy)
    }

    /// While the hub has not answered, the page shows no switch at all, never an off one.
    @Test func noSwitchIsShownWhileTheHubHasNotAnswered() async {
        let (answers, answer) = AsyncStream<Bool>.makeStream()
        let m = LowDistractionModel(deps: .init(read: {
            var next = answers.makeAsyncIterator()
            return LnModeResponse(enabled: await next.next() ?? false)
        }))
        #expect(m.enabled == nil)
        let reading = Task { await m.load() }
        await Task.yield()
        #expect(m.enabled == nil)
        answer.yield(true)
        answer.finish()
        await reading.value
        #expect(m.enabled == true)
    }

    /// A hub that does not answer (a failed read, an older hub without the route, an answer without the switch) shows
    /// no switch rather than an off one.
    @Test func aHubWithoutAnAnswerShowsNoSwitchRatherThanOff() async throws {
        let failures: [Error] = [
            APIError(status: 503, message: "busy"),
            APIError(status: 404, message: "not found"),
            DecodingError.keyNotFound(LnModeKey.enabled, .init(codingPath: [], debugDescription: "no enabled")),
        ]
        for failure in failures {
            let m = LowDistractionModel(deps: .init(read: { throw failure }))
            await m.load()
            #expect(m.enabled == nil)
        }
        // The hub's answer without the switch, decoded as the app decodes it.
        #expect(throws: DecodingError.self) { try JSON.decoder.decode(LnModeResponse.self, from: Data("{}".utf8)) }
    }

    private enum LnModeKey: CodingKey { case enabled }

    /// Once read, the hub's value stands: on (also its default) or the owner's explicit off.
    @Test(arguments: [true, false])
    func theHubsAnswerIsWhatTheSwitchShows(_ on: Bool) async {
        let m = LowDistractionModel(deps: .init(read: { LnModeResponse(enabled: on) }))
        await m.load()
        #expect(m.enabled == on)
    }

    /// Read again (back on the page) while the hub is unreachable: the hub's last answer stays rather than vanishing.
    @Test func aFailedReadAgainKeepsTheLastAnswer() async {
        var fail = false
        let m = LowDistractionModel(deps: .init(read: {
            if fail { throw URLError(.timedOut) }
            return LnModeResponse(enabled: false)
        }))
        await m.load()
        fail = true
        await m.load()
        #expect(m.enabled == false)
    }

    /// A change shows at once; the hub's answer then stands and is passed on.
    @Test func aChangeShowsAtOnceAndTheHubsAnswerStands() async {
        var saved: [Bool] = []
        let m = LowDistractionModel(deps: .init(read: { LnModeResponse(enabled: true) },
                                                 write: { LnModeResponse(enabled: $0) },
                                                 saved: { saved.append($0) }))
        await m.load()
        let saving = m.set(false)
        #expect(m.enabled == false)
        await saving?.value
        #expect(m.enabled == false && saved == [false])
    }

    /// A change the hub refuses puts the switch back and says why.
    @Test func aRefusedChangePutsTheSwitchBack() async {
        var failed = 0
        let m = LowDistractionModel(deps: .init(read: { LnModeResponse(enabled: true) },
                                                 write: { _ in throw Refused() },
                                                 failed: { _ in failed += 1 }))
        await m.load()
        await m.set(false)?.value
        #expect(m.enabled == true && failed == 1)
    }

    /// Nothing can be changed before the hub answered: there is no switch to change.
    @Test func nothingIsSavedBeforeTheHubAnswers() {
        let m = LowDistractionModel(deps: .init(read: { throw URLError(.timedOut) },
                                                 write: { _ in Issue.record("wrote before reading"); return LnModeResponse(enabled: false) }))
        #expect(m.set(false) == nil && m.enabled == nil)
    }

    /// An older read answering after a change does not undo it.
    @Test func aReadThatAnswersAfterAChangeDoesNotUndoIt() async {
        let (answers, answer) = AsyncStream<Bool>.makeStream()
        var reads = 0
        let m = LowDistractionModel(deps: .init(read: {
            reads += 1
            if reads == 1 { return LnModeResponse(enabled: true) }
            var next = answers.makeAsyncIterator()
            return LnModeResponse(enabled: await next.next() ?? true)
        }, write: { LnModeResponse(enabled: $0) }))
        await m.load()
        let reading = Task { await m.load() }
        await Task.yield()
        await m.set(false)?.value
        answer.yield(true)
        answer.finish()
        await reading.value
        #expect(m.enabled == false)
    }

    /// The footer says the switch is on by default and no longer that the main conversation's notices always notify
    /// (#22529), in every language, as the web's does.
    @Test func theFooterSaysPushGradingIsOnByDefault() {
        let footer = NotificationSettingsView.lowDistractionFooter
        let en = localized(footer, language: "en")
        let zh = localized(footer, language: "zh-Hans")
        let ja = localized(footer, language: "ja")
        #expect(en.contains("on by default"))
        #expect(zh.contains("默认开启"))
        #expect(ja.contains("既定でオン"))
        #expect(!en.contains("main conversation"))
        #expect(!zh.contains("主对话"))
        #expect(!ja.contains("メイン会話"))
    }
}
