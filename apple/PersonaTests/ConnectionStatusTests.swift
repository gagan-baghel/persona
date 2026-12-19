import Foundation
import Testing
@testable import Persona
import PersonaWire

@MainActor struct ConnectionStatusTests {
    typealias Phase = ConnectionStatus.Phase

    @Test func phases() {
        let p = ConnectionStatus.phase(network:link:stalled:catchingUp:)
        #expect(p(true, .idle, false, false) == .online) // not paired or in the background: nothing to say
        #expect(p(false, .idle, false, false) == .online)
        #expect(p(false, .connected, false, false) == .waitingForNetwork) // no network wins over a socket that has not noticed
        #expect(p(false, .failed("x"), false, false) == .waitingForNetwork)
        #expect(p(true, .connecting, false, false) == .connecting)
        #expect(p(true, .failed("x"), false, true) == .connecting)
        #expect(p(true, .connected, true, false) == .connecting) // stalled: a weak network
        #expect(p(true, .connected, false, true) == .updating)
        #expect(p(true, .connected, false, false) == .online)
    }

    @Test func titles() {
        #expect([Phase.waitingForNetwork, .connecting, .updating].map(\.title) == ["等待网络", "连接中…", "更新中…"])
        #expect(Phase.appTooOld.title == String(localized: "App Update Required"))
        #expect(Phase.hubTooOld.title == String(localized: "Hub Update Required"))
    }

    @Test func refinedIncompatibilityTakesPrecedenceOverConnectingAndRejected() {
        #expect(ConnectionStatus.refined(.connecting, rejected: [true], incompatible: [.appTooOld]) == .appTooOld)
        #expect(ConnectionStatus.refined(.connecting, rejected: [false], incompatible: [.hubTooOld]) == .hubTooOld)
        #expect(ConnectionStatus.refined(.connecting, rejected: [false, false], incompatible: [.hubTooOld, .appTooOld]) == .appTooOld)
        #expect(ConnectionStatus.refined(.connecting, rejected: [false, false], incompatible: [.ok, .appTooOld]) == .connecting)
        #expect(ConnectionStatus.refined(.connecting, rejected: [true], incompatible: [.ok]) == .rejected)
        #expect(ConnectionLabel.text(.appTooOld, hubRestarting: true) == String(localized: "App Update Required"))
        #expect(ConnectionLabel.text(.hubTooOld, hubRestarting: true) == String(localized: "Hub Update Required"))
        #expect(ConnectionDetails.explanation(.appTooOld, stalled: false, incompatibleMessage: "Server reason") == "Server reason")
        #expect(ConnectionDetails.explanation(.hubTooOld, stalled: false) == HubCompat.hubTooOld.defaultFailureMessage)
    }

    @Test func compatRecoveryProvidesClearActionsForHubTooOldAndAppTooOld() throws {
        let base = try #require(URL(string: "https://hub.example.com/persona/"))
        let expectedWeb = try #require(URL(string: "https://hub.example.com/persona/settings"))
        #expect(ConnectionDetails.hubWebSettingsURL(from: base) == expectedWeb)
        #expect(ConnectionDetails.hubWebSettingsURL(from: URL(string: "https://hub.example.com"))?.absoluteString == "https://hub.example.com/settings")
        #expect(ConnectionDetails.hubWebSettingsURL(from: URL(string: "https://hub.example.com/settings?tab=1#top"))?.absoluteString == "https://hub.example.com/settings")
        #expect(ConnectionDetails.hubWebSettingsURL(from: URL(string: "ws://hub.example.com")) == nil)
        #expect(ConnectionDetails.hubWebSettingsURL(from: URL(string: "file:///tmp/hub")) == nil)
        #expect(ConnectionDetails.hubWebSettingsURL(from: nil) == nil)

        let hubTooOldWithURL = try #require(ConnectionDetails.compatRecovery(for: .hubTooOld, hubURL: base))
        #expect(hubTooOldWithURL.primaryDestination == .hubUpdateSettings)
        #expect(hubTooOldWithURL.primaryTitle == String(localized: "Open Server Update"))
        #expect(hubTooOldWithURL.secondaryDestination == .hubWebSettings(expectedWeb))
        #expect(hubTooOldWithURL.secondaryTitle == String(localized: "Open Server in Browser"))
        #expect(!hubTooOldWithURL.guidance.isEmpty)

        let hubTooOldNoURL = try #require(ConnectionDetails.compatRecovery(for: .hubTooOld, hubURL: nil))
        #expect(hubTooOldNoURL.primaryDestination == .hubUpdateSettings)
        #expect(hubTooOldNoURL.secondaryDestination == nil && hubTooOldNoURL.secondaryTitle == nil)

        let appTooOld = try #require(ConnectionDetails.compatRecovery(for: .appTooOld, hubURL: base))
        #expect(appTooOld.primaryDestination == .hubConnectionSettings)
        #expect(appTooOld.primaryTitle == String(localized: "Manage or Switch Server"))
        #expect(appTooOld.secondaryDestination == nil && appTooOld.secondaryTitle == nil)
        #expect(!appTooOld.guidance.isEmpty)

        for other in [Phase.online, .waitingForNetwork, .connecting, .updating, .rejected] {
            #expect(ConnectionDetails.compatRecovery(for: other, hubURL: base) == nil)
        }
    }

    /// What the title shows is also what VoiceOver reads (#3441): Connecting… becomes Hub updating… only while the hub restarts.
    @Test func labelTextWhileTheHubRestarts() {
        #expect(ConnectionLabel.text(.connecting, hubRestarting: true) == "Persona 服务器正在更新…")
        #expect(ConnectionLabel.text(.connecting, hubRestarting: false) == "连接中…")
        #expect(ConnectionLabel.text(.waitingForNetwork, hubRestarting: true) == "等待网络")
        #expect(ConnectionLabel.text(.rejected, hubRestarting: true) == "配对已失效")
    }

    @Test func detailFacts() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        let facts = ConnectionDetails.facts(phase: .connecting, link: .failed("Could not connect to the server."),
                                            nextTry: now.addingTimeInterval(3.4), lastOnline: now.addingTimeInterval(-75),
                                            rtt: nil, outbox: 2, now: now)
        #expect(facts == ["上次失败：Could not connect to the server.", "4 秒后重试", "上次连上：1 分钟前", "2 条消息连上后自动发送"])
        #expect(ConnectionDetails.facts(phase: .online, link: .connected, nextTry: nil, lastOnline: now, rtt: 0.0423,
                                        outbox: 0, now: now) == ["延迟 42 毫秒"])
        #expect(ConnectionDetails.ago(now.addingTimeInterval(-12), now: now) == "12 秒前")
    }

    @Test func pendingMessagesSurviveAsJSON() throws {
        var msg = PendingMessage(text: "断网时写的", images: [])
        msg.state = .waiting
        let back = try JSON.decoder.decode(PendingMessage.self, from: JSON.encoder.encode(msg))
        #expect(back == msg)
    }

    @Test func offlineErrorsAreQuiet() {
        for code in [URLError.notConnectedToInternet, .networkConnectionLost, .cannotConnectToHost, .cannotFindHost] {
            #expect(URLError(code).isOffline)
            #expect(URLError(code).shown == nil)
        }
        #expect(!APIError(status: 502, message: "machine offline").isOffline)
        #expect(SendOutcome.waiting.state == .waiting)
    }
}
