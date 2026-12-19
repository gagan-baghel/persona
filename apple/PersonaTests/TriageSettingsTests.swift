import Foundation
import SwiftUI
import Testing
@testable import Persona
import PersonaWire

/// Settings › Session Triage (`TriageSettingsModel`, `TriageSwitches`) without the page.
@MainActor struct TriageSettingsTests {
    private struct Boom: Error {}

    @Test func switchesTheHubLeavesOutAreOff() throws {
        let s = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"enabled":true,"auto_continue":true}"#.utf8))
        #expect(s == TriageSwitches(enabled: true, autoContinue: true))
        let back = try JSONSerialization.jsonObject(with: JSONEncoder().encode(s)) as? [String: Bool]
        #expect(back == ["enabled": true, "auto_continue": true, "wake": false, "decide": false, "reply_reminder": true])
    }

    /// Remind If Seen but Unanswered (#5096): on when the hub leaves it out, kept with its minutes on the way back.
    @Test func theReplyReminderIsOnUnlessTheHubSaysOff() throws {
        #expect(try JSON.decoder.decode(TriageSwitches.self, from: Data("{}".utf8)).replyReminder)
        let off = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"reply_reminder":false,"reply_reminder_minutes":60}"#.utf8))
        #expect(!off.replyReminder && off.replyReminderMinutes == 60)
        let back = try JSONSerialization.jsonObject(with: JSONEncoder().encode(off)) as? [String: Any]
        #expect(back?["reply_reminder"] as? Bool == false && back?["reply_reminder_minutes"] as? Int == 60)
    }

    /// The hint says the hub's wait: its minutes, 30 when it names none or 0 (as the hub and the web do).
    @Test func theReplyReminderWaitsTheHubsMinutes() throws {
        #expect(TriageSwitches().replyReminderAfter == 30)
        #expect(TriageSwitches(replyReminderMinutes: 0).replyReminderAfter == 30)
        #expect(TriageSwitches(replyReminderMinutes: 90).replyReminderAfter == 90)
        #expect(try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"reply_reminder_minutes":45}"#.utf8)).replyReminderAfter == 45)
    }

    @Test func theReplyReminderDoesNotWaitForTheTriage() async {
        var saved: [TriageSwitches] = []
        let m = TriageSettingsModel(deps: .init(load: { TriageSwitches() }, save: { saved.append($0); return $0 }))
        await m.load()
        #expect(m.canChange(\.replyReminder) && !m.canChange(\.decide))
        await m.set(\.replyReminder, false)
        #expect(saved == [TriageSwitches(replyReminder: false)] && m.switches?.replyReminder == false)
    }

    @Test func loadsAndSavesTheWholeSet() async {
        var saved: [TriageSwitches] = []
        let m = TriageSettingsModel(deps: .init(load: { TriageSwitches() }, save: { saved.append($0); return $0 }))
        #expect(m.switches == nil && !m.canChange(\.enabled))
        await m.load()
        #expect(m.switches == TriageSwitches())
        await m.set(\.enabled, true)
        await m.set(\.wake, true)
        #expect(saved == [TriageSwitches(enabled: true), TriageSwitches(enabled: true, wake: true)])
        #expect(m.switches == TriageSwitches(enabled: true, wake: true) && m.error == nil && !m.saving)
    }

    @Test func whatItMayDoWaitsForTheTriage() async {
        var saves = 0
        let m = TriageSettingsModel(deps: .init(load: { TriageSwitches() }, save: { saves += 1; return $0 }))
        await m.load()
        #expect(m.canChange(\.enabled))
        #expect(!m.canChange(\.decide) && !m.canChange(\.autoContinue) && !m.canChange(\.wake))
        await m.set(\.decide, true)
        #expect(saves == 0 && m.switches?.decide == false)
    }

    @Test func aFailedSavePutsTheOldValuesBack() async {
        let m = TriageSettingsModel(deps: .init(load: { TriageSwitches(enabled: true) }, save: { _ in throw APIError(status: 503, message: "助手没有连上") }))
        await m.load()
        await m.set(\.autoContinue, true)
        #expect(m.switches == TriageSwitches(enabled: true))
        #expect(m.error == "没改成：助手没有连上")
    }

    @Test func anOlderHubSaysItHasNoTriage() async {
        let m = TriageSettingsModel(deps: .init(load: { throw APIError(status: 404, message: "not found") }, save: { $0 }))
        await m.load()
        #expect(m.unsupported && m.switches == nil && m.error == nil)
    }

    @Test func aReadThatFailsSaysSo() async {
        let m = TriageSettingsModel(deps: .init(load: { throw APIError(status: 503, message: "助手没有连上") }, save: { $0 }))
        await m.load()
        #expect(!m.unsupported && m.switches == nil)
        #expect(m.error == "没读到：助手没有连上")
    }

    /// A timeout says so instead of spinning for good; reading again clears it (#3485).
    @Test func aTimeoutSaysSoAndAReadAgainClearsIt() async {
        var fail = true
        let m = TriageSettingsModel(deps: .init(load: {
            if fail { throw URLError(.timedOut) }
            return TriageSwitches()
        }, save: { $0 }))
        await m.load()
        #expect(m.switches == nil && m.error == "没读到：连不上 Persona 服务器")
        fail = false
        await m.load()
        #expect(m.switches == TriageSwitches() && m.error == nil)
    }

    /// A read cancelled because the page went away says nothing.
    @Test func aCancelledReadSaysNothing() async {
        let m = TriageSettingsModel(deps: .init(load: { throw CancellationError() }, save: { $0 }))
        await m.load()
        #expect(m.switches == nil && m.error == nil && !m.unsupported)
    }

    /// Ask for a Closeout (#3612): a hub that does not know the switch names none, so there is no row and a PUT leaves
    /// it out (the hub keeps its value); one that names it gets it back with the rest. `closeout_ask` follows that rule too.
    @Test func theCloseoutSwitchFollowsTheHub() async throws {
        let older = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"enabled":true}"#.utf8))
        #expect(older.closeout == nil && !older.asksCloseout)
        #expect(older.closeoutAsk == nil && !older.asksForStatusAfterwards)
        let kept = try JSONSerialization.jsonObject(with: JSONEncoder().encode(older)) as? [String: Any]
        #expect(kept?["closeout"] == nil && kept?["enabled"] as? Bool == true)
        #expect(kept?["closeout_ask"] == nil)
        let known = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"enabled":true,"closeout":false,"closeout_ask":true}"#.utf8))
        #expect(known.closeout == false && !known.asksCloseout)
        #expect(known.closeoutAsk == true && known.asksForStatusAfterwards)
        var saved: [TriageSwitches] = []
        let m = TriageSettingsModel(deps: .init(load: { known }, save: { saved.append($0); return $0 }))
        await m.load()
        #expect(m.canChange(\.asksCloseout))
        await m.set(\.asksCloseout, true)
        #expect(saved == [TriageSwitches(enabled: true, closeout: true, closeoutAsk: true)] && m.switches?.closeout == true && m.error == nil)
        let sent = try JSONSerialization.jsonObject(with: JSONEncoder().encode(try #require(saved.first))) as? [String: Any]
        #expect(sent?["closeout"] as? Bool == true && sent?["closeout_ask"] as? Bool == true)
    }

    /// Ask for the Status Afterwards (#3616): decode explicit false and true, preserve every other switch on a save,
    /// and never add the field to an older hub's payload on the way back.
    @Test func theStatusAfterwardsSwitchDecodesSavesAndRoundTrips() async throws {
        let older = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"enabled":true,"closeout":true}"#.utf8))
        #expect(older.closeoutAsk == nil && !older.asksForStatusAfterwards)
        let oldModel = TriageSettingsModel(deps: .init(load: { older }, save: { $0 }))
        await oldModel.load()
        #expect(!oldModel.showsCloseoutAsk)
        let oldBack = try JSONSerialization.jsonObject(with: JSONEncoder().encode(older)) as? [String: Any]
        #expect(oldBack?["closeout_ask"] == nil && oldBack?["closeout"] as? Bool == true)

        let initial = try JSON.decoder.decode(TriageSwitches.self, from: Data(#"{"enabled":true,"decide":true,"auto_continue":false,"wake":true,"reply_reminder":false,"reply_reminder_minutes":45,"closeout":false,"closeout_ask":false}"#.utf8))
        #expect(initial.closeoutAsk == false && !initial.asksForStatusAfterwards)
        var saved: [TriageSwitches] = []
        let m = TriageSettingsModel(deps: .init(load: { initial }, save: { saved.append($0); return $0 }))
        #expect(!m.showsCloseoutAsk)
        await m.load()
        #expect(m.showsCloseoutAsk)
        #expect(m.canChange(\.asksForStatusAfterwards)) // Ask for a Closeout is off: it is not a dependency.
        await m.set(\.asksForStatusAfterwards, true)
        var expected = initial
        expected.closeoutAsk = true
        #expect(saved == [expected] && m.switches == expected && m.error == nil)
        let sent = try JSONSerialization.jsonObject(with: JSONEncoder().encode(try #require(saved.first))) as? [String: Any]
        #expect(sent?["closeout_ask"] as? Bool == true)
        #expect(sent?["enabled"] as? Bool == true && sent?["decide"] as? Bool == true && sent?["auto_continue"] as? Bool == false)
        #expect(sent?["wake"] as? Bool == true && sent?["closeout"] as? Bool == false)
        #expect(sent?["reply_reminder"] as? Bool == false && sent?["reply_reminder_minutes"] as? Int == 45)
    }

    /// The row exists for an explicit false, is disabled with the triage, and never depends on Ask for a Closeout.
    @Test func theStatusAfterwardsSwitchWaitsOnlyForTheTriage() async {
        var saves = 0
        let off = TriageSettingsModel(deps: .init(load: { TriageSwitches(closeout: true, closeoutAsk: false) }, save: { saves += 1; return $0 }))
        await off.load()
        #expect(off.showsCloseoutAsk && !off.canChange(\.asksForStatusAfterwards))
        await off.set(\.asksForStatusAfterwards, true)
        #expect(saves == 0 && off.switches?.closeoutAsk == false)

        let independent = TriageSettingsModel(deps: .init(load: { TriageSwitches(enabled: true, closeout: false, closeoutAsk: false) }, save: { $0 }))
        await independent.load()
        #expect(independent.showsCloseoutAsk && independent.canChange(\.asksForStatusAfterwards))
    }

    /// Like what the triage may do: only while the triage is on, and a failed save puts the old value back and says why.
    @Test func theCloseoutSwitchWaitsForTheTriageAndRevertsOnFailure() async {
        let off = TriageSettingsModel(deps: .init(load: { TriageSwitches(closeout: false) }, save: { $0 }))
        await off.load()
        #expect(!off.canChange(\.asksCloseout))
        await off.set(\.asksCloseout, true)
        #expect(off.switches?.closeout == false)
        let failing = TriageSettingsModel(deps: .init(load: { TriageSwitches(enabled: true, closeout: false) }, save: { _ in throw APIError(status: 503, message: "助手没有连上") }))
        await failing.load()
        await failing.set(\.asksCloseout, true)
        #expect(failing.switches == TriageSwitches(enabled: true, closeout: false))
        #expect(failing.error == "没改成：助手没有连上")
    }

    @Test func theStatusAfterwardsExampleShowsOneQuestionAndAnswer() {
        let steps = TriageExample.closeoutAskSteps
        #expect(steps.count == 3)
        #expect(steps.map(\.symbol) == [Theme.Icon.closeout, Theme.Icon.send, Theme.Icon.reported])
    }

    /// Each switch's example (#1413): with the triage off a stopped agent is Unread; on, it says what it waits for;
    /// its decision is a question card; the reminder is worded as the hub's push.
    @Test func theExamplesShowWhatEachSwitchChanges() throws {
        let off = try #require(TriageExample.unread("x", title: "修登录测试"))
        #expect(off.state == .unread && off.workLine() == nil && off.stateLabel(muted: false) == "完成未看")
        let on = try #require(TriageExample.triaged())
        #expect(on.workLine() == "在等 CI")
        let card = TriageExample.decision()
        #expect(card.kind == .question && card.questions?.first?.options.map(\.label) == ["推送", "先不"])
        #expect(TriageExample.reminderTitle == "清理旧分支 还在等你回复")
        #expect(TriageExample.continueSteps.count == 3 && TriageExample.wakeSteps.count == 3)
    }

    /// The example's type stays two steps under the reader's size, and never under the smallest.
    @Test func examplesAreTwoTextSizesSmaller() {
        #expect(ExampleFrame<EmptyView>.smaller(.large) == .small)
        #expect(ExampleFrame<EmptyView>.smaller(.xSmall) == .xSmall)
        #expect(ExampleFrame<EmptyView>.smaller(.accessibility1) == .xxLarge)
    }
}
