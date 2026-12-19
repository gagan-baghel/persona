import Foundation
import XCTest
@testable import PersonaMacKit

final class HubCompatibilityTests: XCTestCase {
    private func jsonObject(_ text: String) throws -> [String: Any] {
        try XCTUnwrap(JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any])
    }

    private func queryMap(_ url: URL?) throws -> [String: String] {
        let unwrapped = try XCTUnwrap(url)
        let items = URLComponents(url: unwrapped, resolvingAgainstBaseURL: false)?.queryItems ?? []
        return Dictionary(uniqueKeysWithValues: items.compactMap { item in
            item.value.map { (item.name, $0) }
        })
    }

    // MARK: - Identity, Headers, WS Query Params & client_hello

    func testDefaultProtocolContractKeepsMinHubProtocolAtOneForNMinusOneHubs() {
        XCTAssertEqual(HubClientIdentity.defaultPlatform, "macos-app")
        XCTAssertEqual(HubClientIdentity.defaultClientProtocol, 2)
        XCTAssertEqual(HubClientIdentity.defaultMinHubProtocol, 1)
        XCTAssertNil(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 2, minClientProtocol: 2),
            identity: .current
        ))
    }

    func testIdentitySanitizesVersionAndParsesNumericBuild() {
        let release = HubClientIdentity(shortVersion: "1.4.0", build: "52", osVersion: "15.4")
        XCTAssertEqual(release.clientHeaderValue, "macos-app/1.4.0+52")
        XCTAssertEqual(release.headerVersion, "1.4.0+52")
        XCTAssertEqual(release.appBuild, 52)
        XCTAssertEqual(release.displayVersion, "1.4.0 (52)")

        let nonNumeric = HubClientIdentity(shortVersion: "1.4.0", build: "1.4.0", osVersion: "15.4")
        XCTAssertEqual(nonNumeric.clientHeaderValue, "macos-app/1.4.0+1.4.0")
        XCTAssertEqual(nonNumeric.appBuild, 0)
        XCTAssertEqual(nonNumeric.displayVersion, "1.4.0")

        let dirty = HubClientIdentity(shortVersion: "1.4 /beta", build: " 77 ", osVersion: "15.4")
        XCTAssertEqual(dirty.clientHeaderValue, "macos-app/1.4--beta+77")
        XCTAssertEqual(dirty.appBuild, 77)
    }

    func testHTTPAndWebSocketRequestsCarryCompletePlatformVersionBuildAndProtocolHeaders() throws {
        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "88", osVersion: "15.4")
        let client = HubClient(base: URL(string: "https://hub.example.com:18663")!, token: "jd_secret",
                               transport: MockTransport([]), language: "zh-Hans-CN", identity: identity)

        let httpReq = try client.request(.get, "/api/v1/sessions")
        XCTAssertEqual(httpReq.value(forHTTPHeaderField: "X-Persona-Client"), "macos-app/1.5.0+88")
        XCTAssertEqual(httpReq.value(forHTTPHeaderField: "X-Persona-Client-Protocol"), "2")
        XCTAssertEqual(httpReq.value(forHTTPHeaderField: "X-Persona-Min-Hub-Protocol"), "1")
        XCTAssertEqual(httpReq.value(forHTTPHeaderField: "X-Persona-App-Build"), "88")

        let wsReq = try XCTUnwrap(client.socketRequest(features: ["counts_view", "managers"]))
        XCTAssertEqual(wsReq.value(forHTTPHeaderField: "X-Persona-Client"), "macos-app/1.5.0+88")
        XCTAssertEqual(wsReq.value(forHTTPHeaderField: "X-Persona-Client-Protocol"), "2")
        XCTAssertEqual(wsReq.value(forHTTPHeaderField: "X-Persona-Min-Hub-Protocol"), "1")
        XCTAssertEqual(wsReq.value(forHTTPHeaderField: "X-Persona-App-Build"), "88")
        XCTAssertEqual(wsReq.value(forHTTPHeaderField: "Authorization"), "Bearer jd_secret")
        XCTAssertFalse(wsReq.url?.absoluteString.contains("jd_secret") ?? true)

        let params = try queryMap(wsReq.url)
        XCTAssertEqual(params["features"], "counts_view,managers")
        XCTAssertEqual(params["client_protocol"], "2")
        XCTAssertEqual(params["min_hub_protocol"], "1")
        XCTAssertEqual(params["app_build"], "88")
    }

    func testClientHelloFrameCarriesMacOSPlatformVersionProtocolLocaleOSAndFeatures() throws {
        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "88", osVersion: "15.4.1")
        let frame = try XCTUnwrap(identity.clientHelloFrame(language: "zh-Hans-CN", features: MacClientFeatures.socket))
        let object = try jsonObject(frame)
        XCTAssertEqual(object["type"] as? String, "client_hello")
        XCTAssertEqual(object["platform"] as? String, "macos-app")
        XCTAssertEqual(object["version"] as? String, "1.5.0+88")
        XCTAssertNil(object["build"], "Apple apps carry build after '+' in version so REST X-Persona-Client matches client_hello")
        XCTAssertEqual(object["client_protocol"] as? Int, 2)
        XCTAssertEqual(object["min_hub_protocol"] as? Int, 1)
        XCTAssertEqual(object["locale"] as? String, "zh-Hans")
        let os = try XCTUnwrap(object["os"] as? [String: String])
        XCTAssertEqual(os["name"], "macOS")
        XCTAssertEqual(os["version"], "15.4.1")
        XCTAssertEqual(object["features"] as? [String], MacClientFeatures.socket)

        XCTAssertEqual(HubClientIdentity.canonicalLocale(for: "ja-JP"), "ja")
        XCTAssertEqual(HubClientIdentity.canonicalLocale(for: "en-US"), "en")
        XCTAssertEqual(HubClientIdentity.canonicalLocale(for: "fr-FR"), "en")
    }

    // MARK: - Tolerant Hello Decoding & Compatibility Evaluation

    func testHelloContractTolerantlyDecodesNMinusOneAndPreProtocolHubs() throws {
        // N-1 Hub: sends protocol=1 and server_version, omits min_client_protocol and min_app_build
        let nMinusOne = try XCTUnwrap(HubHelloContract.decode(from: Data(#"{"type":"hello","server_version":"1.4.0","build":42,"protocol":1}"#.utf8)))
        XCTAssertEqual(nMinusOne.serverVersion, "1.4.0")
        XCTAssertEqual(nMinusOne.build, 42)
        XCTAssertEqual(nMinusOne.protocolVersion, 1)
        XCTAssertNil(nMinusOne.minClientProtocol)
        XCTAssertNil(nMinusOne.minAppBuild)

        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "88")
        XCTAssertNil(HubCompatibility.evaluate(hello: nMinusOne, identity: identity),
                     "N-1 Hub omitting min_client_protocol must stay compatible")

        // Pre-protocol Hub: omits protocol altogether
        let preProtocol = try XCTUnwrap(HubHelloContract.decode(from: Data(#"{"type":"hello","server_version":"0.9.0"}"#.utf8)))
        XCTAssertNil(preProtocol.protocolVersion)
        XCTAssertEqual(HubCompatibility.evaluate(hello: preProtocol, identity: identity)?.reason, .hubTooOld)
    }

    func testCompatibilityEvaluationMirrorsServerCheckClientRules() {
        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "50", clientProtocol: 1, minHubProtocol: 1)

        XCTAssertNil(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 0, minAppBuild: 0),
            identity: identity
        ))
        XCTAssertNil(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 1, minAppBuild: 50),
            identity: identity
        ))
        XCTAssertEqual(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 2, minClientProtocol: 2, minAppBuild: 0),
            identity: identity
        )?.reason, .appTooOld)
        XCTAssertEqual(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 1, minAppBuild: 51),
            identity: identity
        )?.reason, .appTooOld)
        XCTAssertEqual(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 0, minAppBuild: 10),
            identity: HubClientIdentity(shortVersion: "1.5.0", build: "", clientProtocol: 1, minHubProtocol: 1)
        )?.reason, .appTooOld, "a positive min_app_build requires a numeric build")
        XCTAssertEqual(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 0, minAppBuild: 0),
            identity: HubClientIdentity(shortVersion: "2.0.0", build: "99", clientProtocol: 2, minHubProtocol: 2)
        )?.reason, .hubTooOld)
        XCTAssertEqual(HubCompatibility.evaluate(
            hello: HubHelloContract(protocolVersion: 1, minClientProtocol: 3, minAppBuild: 0),
            identity: HubClientIdentity(shortVersion: "2.0.0", build: "99", clientProtocol: 2, minHubProtocol: 2)
        )?.reason, .appTooOld, "app_too_old takes precedence when both floors fail")
    }

    // MARK: - HTTP 409 Admission Rejection

    func testHTTP409IncompatibilityNotifiesCallbackAndMapsHubError() async {
        let transport = MockTransport([
            (409, #"{"code":"app_too_old","error":"Update the Persona app to connect to this server."}"#),
            (409, #"{"code":"hub_too_old","error":"Update the Persona server to connect with this app."}"#),
            (409, #"{"code":"revision_conflict","error":"stale"}"#),
        ])
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t", transport: transport)
        var reported: [HubIncompatibility] = []
        client.onIncompatibility = { reported.append($0) }

        do {
            _ = try await client.get("/api/v1/sessions")
            XCTFail("expected 409 app_too_old")
        } catch let error as HubError {
            XCTAssertEqual(error.code, "app_too_old")
            XCTAssertEqual(error.incompatibility?.reason, .appTooOld)
            XCTAssertEqual(error.incompatibility?.message, "Update the Persona app to connect to this server.")
        } catch {
            XCTFail("unexpected error: \(error)")
        }

        do {
            _ = try await client.get("/api/v1/sessions")
            XCTFail("expected 409 hub_too_old")
        } catch let error as HubError {
            XCTAssertEqual(error.code, "hub_too_old")
            XCTAssertEqual(error.incompatibility?.reason, .hubTooOld)
        } catch {
            XCTFail("unexpected error: \(error)")
        }

        do {
            _ = try await client.get("/api/v1/sessions")
            XCTFail("expected 409 revision_conflict")
        } catch let error as HubError {
            XCTAssertNil(error.incompatibility)
        } catch {
            XCTFail("unexpected error: \(error)")
        }

        XCTAssertEqual(reported.map(\.reason), [.appTooOld, .hubTooOld])
    }

    // MARK: - HubSocket Admission Before Subscribe & Reconnect Stop

    func testSocketAdmitsHelloBeforeSendingClientHelloAndSubscribing() throws {
        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "88", osVersion: "15.4")
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t",
                               transport: MockTransport([]), language: "en", identity: identity)
        let socket = HubSocket(client: client, pin: nil)
        var sent: [String] = []
        var links: [HubLink] = []
        var events: [String] = []
        socket.sendFrame = { sent.append($0) }
        socket.onLink = { links.append($0) }
        socket.onEvent = { events.append($0.type) }

        socket.watch(machineID: "laptop", sessionID: "s-1")
        XCTAssertEqual(sent, [], "nothing sent before hello admission")

        // A stray non-hello frame before hello must never trigger subscribe or delivery.
        socket.handleIncomingText(#"{"type":"sessions"}"#)
        XCTAssertEqual(sent, [])
        XCTAssertEqual(links, [])
        XCTAssertEqual(events, [])

        // Compatible N-1 Hub hello (omits min_client_protocol)
        socket.handleIncomingText(#"{"type":"hello","server_version":"1.4.0","build":42,"protocol":1}"#)
        XCTAssertEqual(sent.count, 2, "sends client_hello first, then subscribe")
        let first = try jsonObject(sent[0])
        XCTAssertEqual(first["type"] as? String, "client_hello")
        XCTAssertEqual(first["platform"] as? String, "macos-app")
        XCTAssertEqual(first["version"] as? String, "1.5.0+88")
        XCTAssertEqual(first["client_protocol"] as? Int, 2)
        XCTAssertEqual(first["min_hub_protocol"] as? Int, 1)

        let second = try jsonObject(sent[1])
        XCTAssertEqual(second["type"] as? String, "subscribe")
        XCTAssertEqual(second["machine_id"] as? String, "laptop")
        XCTAssertEqual(second["session_id"] as? String, "s-1")

        XCTAssertEqual(links, [.live])
        XCTAssertEqual(events, ["hello"])
    }

    func testSocketStopsSubscriptionAndAutoReconnectOnSixFieldRejectionHelloErrorAndClose1008() {
        let identity = HubClientIdentity(shortVersion: "1.5.0", build: "88", clientProtocol: 1, minHubProtocol: 1)
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t", transport: MockTransport([]), identity: identity)
        let socket = HubSocket(client: client, pin: nil)
        var sent: [String] = []
        var links: [HubLink] = []
        var events: [String] = []
        var retryScheduled = 0
        socket.sendFrame = { sent.append($0) }
        socket.onLink = { links.append($0) }
        socket.onEvent = { events.append($0.type) }
        socket.scheduleRetry = { _, action in
            retryScheduled += 1
            return DispatchWorkItem(block: action)
        }

        socket.watch(machineID: "laptop", sessionID: "s-1")

        // Server PR #30525 rejection sequence:
        // 1. Six-field diagnostic hello
        socket.handleIncomingText(#"{"build":200,"min_app_build":0,"min_client_protocol":2,"protocol":2,"server_version":"2.0.0","type":"hello"}"#)
        // 2. Localized error frame
        socket.handleIncomingText(#"{"code":"app_too_old","error":"Update the Persona app to connect to this server.","type":"error"}"#)
        // 3. Close 1008 policy violation
        socket.handleFailure(closeCode: .policyViolation, closeReason: Data("app_too_old".utf8))

        XCTAssertEqual(sent, [], "incompatible socket must never send client_hello or subscribe")
        XCTAssertEqual(events, [], "diagnostic rejection hello must not reach business event handlers")
        XCTAssertEqual(retryScheduled, 0, "auto-reconnect must stop immediately on app_too_old")
        XCTAssertFalse(links.contains(.live))
        XCTAssertEqual(socket.incompatibility?.reason, .appTooOld)
        XCTAssertEqual(socket.incompatibility?.message, "Update the Persona app to connect to this server.")
        XCTAssertEqual(socket.incompatibility?.hello?.serverVersion, "2.0.0")
        XCTAssertEqual(socket.incompatibility?.hello?.minClientProtocol, 2)
        XCTAssertEqual(links.last, .incompatible(socket.incompatibility!))
        XCTAssertEqual(links.last?.name, "app_too_old")
    }

    func testSocketStopsReconnectOnHubTooOldAndDropsSubsequentFrames() {
        let identity = HubClientIdentity(shortVersion: "2.0.0", build: "99", clientProtocol: 2, minHubProtocol: 2)
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t", transport: MockTransport([]), identity: identity)
        let socket = HubSocket(client: client, pin: nil)
        var sent: [String] = []
        var links: [HubLink] = []
        var events: [String] = []
        var retryScheduled = 0
        socket.sendFrame = { sent.append($0) }
        socket.onLink = { links.append($0) }
        socket.onEvent = { events.append($0.type) }
        socket.scheduleRetry = { _, action in
            retryScheduled += 1
            return DispatchWorkItem(block: action)
        }

        socket.watch(machineID: "laptop", sessionID: "s-1")
        // Older hub with protocol 1 when client requires minHubProtocol 2
        socket.handleIncomingText(#"{"type":"hello","server_version":"1.2.0","protocol":1}"#)
        // Older hub would keep sending business events because it didn't reject us
        socket.handleIncomingText(#"{"type":"sessions","sessions":[]}"#)
        socket.handleFailure(closeCode: .goingAway, closeReason: nil)

        XCTAssertEqual(sent, [], "must never subscribe to an incompatible hub")
        XCTAssertEqual(events, [], "must drop subsequent business frames from an incompatible hub")
        XCTAssertEqual(retryScheduled, 0, "must not auto-reconnect to an incompatible hub")
        XCTAssertEqual(socket.incompatibility?.reason, .hubTooOld)
        XCTAssertEqual(socket.incompatibility?.hello?.serverVersion, "1.2.0")
        XCTAssertEqual(links.last?.name, "hub_too_old")
    }

    func testSocketClose1008AloneBlocksReconnectAndMarkIncompatibleCancelsPendingRetry() {
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t", transport: MockTransport([]))
        let socket = HubSocket(client: client, pin: nil)
        var scheduledItems: [DispatchWorkItem] = []
        var links: [HubLink] = []
        socket.onLink = { links.append($0) }
        socket.scheduleRetry = { _, action in
            let item = DispatchWorkItem(block: action)
            scheduledItems.append(item)
            return item
        }

        // First trigger a normal failure so a retry timer is scheduled
        socket.handleFailure(closeCode: .abnormalClosure, closeReason: nil)
        XCTAssertEqual(scheduledItems.count, 1)
        XCTAssertFalse(scheduledItems[0].isCancelled)

        // HTTP 409 arrives and calls markIncompatible: must cancel the pending retry timer!
        socket.markIncompatible(HubIncompatibility(reason: .appTooOld, message: "Update app"))
        XCTAssertTrue(scheduledItems[0].isCancelled)
        XCTAssertEqual(socket.incompatibility?.reason, .appTooOld)
        XCTAssertEqual(links.last?.name, "app_too_old")

        // Another failure must not schedule any retry
        socket.handleFailure(closeCode: .abnormalClosure, closeReason: nil)
        XCTAssertEqual(scheduledItems.count, 1)

        // Fresh socket closing with 1008 hub_too_old directly (without prior hello/error)
        let socket2 = HubSocket(client: client, pin: nil)
        var retries2 = 0
        socket2.scheduleRetry = { _, action in
            retries2 += 1
            return DispatchWorkItem(block: action)
        }
        socket2.handleFailure(closeCode: .policyViolation, closeReason: Data("hub_too_old".utf8))
        XCTAssertEqual(retries2, 0)
        XCTAssertEqual(socket2.incompatibility?.reason, .hubTooOld)
    }

    // MARK: - Upgrade Guide Presentation Model

    func testCompatibilityGuideDistinguishesAppTooOldFromHubTooOld() {
        let identity = HubClientIdentity(shortVersion: "1.4.0", build: "52")
        let hello = HubHelloContract(serverVersion: "2.0.0", build: 200, protocolVersion: 2, minClientProtocol: 2, minAppBuild: 0)

        let appGuide = HubCompatibilityGuide(
            incompatibility: HubIncompatibility(reason: .appTooOld, message: "Server text", hello: hello),
            identity: identity
        )
        XCTAssertEqual(appGuide.reason, .appTooOld)
        XCTAssertEqual(appGuide.titleKey, "Compat.AppTooOld.Title")
        XCTAssertEqual(appGuide.bodyKey, "Compat.AppTooOld.Body")
        XCTAssertEqual(appGuide.primaryActionKey, "Compat.AppTooOld.OpenWeb")
        XCTAssertEqual(appGuide.primaryWebPath, "/")
        XCTAssertEqual(appGuide.sidebarStatusKey, "Link.AppTooOld")
        XCTAssertEqual(appGuide.menuHeaderKey, "Compat.Menu.AppTooOld")
        XCTAssertEqual(appGuide.appVersion, "1.4.0 (52)")
        XCTAssertEqual(appGuide.hubVersion, "2.0.0")
        XCTAssertEqual(appGuide.serverMessage, "Server text")

        let hubGuide = HubCompatibilityGuide(
            incompatibility: HubIncompatibility(reason: .hubTooOld, hello: HubHelloContract(serverVersion: "1.0.0", protocolVersion: 1)),
            identity: identity
        )
        XCTAssertEqual(hubGuide.reason, .hubTooOld)
        XCTAssertEqual(hubGuide.titleKey, "Compat.HubTooOld.Title")
        XCTAssertEqual(hubGuide.bodyKey, "Compat.HubTooOld.Body")
        XCTAssertEqual(hubGuide.primaryActionKey, "Compat.HubTooOld.OpenSettings")
        XCTAssertEqual(hubGuide.primaryWebPath, "/settings")
        XCTAssertEqual(hubGuide.sidebarStatusKey, "Link.HubTooOld")
        XCTAssertEqual(hubGuide.menuHeaderKey, "Compat.Menu.HubTooOld")
        XCTAssertEqual(hubGuide.hubVersion, "1.0.0")
        XCTAssertNil(hubGuide.serverMessage)
    }
}
