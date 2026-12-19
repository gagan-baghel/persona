import Foundation
import Testing
@testable import Persona
import PersonaWire

struct APIErrorTests {
    @Test func knowledgeRefusalsKeepTheirMeaningAndDiagnostics() {
        for (status, code, text) in [
            (503, "kb_disabled", String(localized: "This assistant has turned off the knowledge base. Enable it in the assistant's configuration to use it.")),
            (503, "kb_unavailable", String(localized: "The knowledge base isn't ready yet. Try again shortly.")),
            (403, "kb_read_only", String(localized: "The knowledge base is read-only. Change the assistant's configuration before editing or syncing recordings.")),
            (503, "assistant_offline", String(localized: "The assistant is offline or restarting. Try again shortly.")),
            (503, "node_reconnecting", String(localized: "The connection to this computer just dropped and is reconnecting, so this request wasn't sent. Wait a few seconds and try again."))
        ] {
            let error = APIError(status: status, message: "Request failed: timeout", fields: ["code": code, "detail": "private diagnostic"], requestID: "request-1")
            #expect(error.errorDescription?.hasPrefix(text) == true)
            #expect(error.shown != nil, "a business refusal must not disappear as an incidental timeout")
            #expect(error.message == "Request failed: timeout")
            #expect(error.requestID == "request-1")
            #expect(error.errorDescription?.contains("private diagnostic") == false)
        }
    }

    @Test func legacyKnowledgeRefusalIsScopedToTheRequest() async throws {
        let body = Data(#"{"code":"internal","detail":"the knowledge base is off","error":"Request failed"}"#.utf8)
        let fields = APIError.fields(in: body)
        for path in ["/api/v1/kb/projects", "/api/v1/kb/chats", "/api/v1/kb-search", "/api/v1/recordings/example"] {
            let api = APIClient(config: .demo, transport: { _ in throw APIError(status: 503, message: "Request failed", fields: fields) })
            do { _ = try await api.request("GET", path); Issue.record("expected a refusal") }
            catch let error as APIError { #expect(error.code == "kb_disabled") }
        }
        for path in ["/api/v1/models", "/api/v1/kb-other/projects"] {
            let error = APIError(status: 503, message: "Request failed", fields: fields, requestPath: path)
            #expect(error.code == "internal")
        }
        for (status, code, detail) in [(502, "internal", "the knowledge base is off"), (503, "unknown", "the knowledge base is off"),
                                     (503, "internal", "wrapped: the knowledge base is off")] {
            let error = APIError(status: status, message: "Request failed", fields: ["code": code, "detail": detail], requestPath: "/api/v1/kb/projects")
            #expect(error.code != "kb_disabled")
        }
    }

    @Test func pairingAcceptsOnlyPersonaSchemeIgnoringCase() throws {
        for scheme in ["persona", "PERSONA"] {
            let config = try #require(ServerConfig(pairURL: "\(scheme)://pair?url=https%3A%2F%2Fhub.example.com&token=fixture"))
            #expect(config.url.absoluteString == "https://hub.example.com")
            #expect(config.token == "fixture")
        }
        for other in ["other-product", "personas", "personad"] {
            let link = "\(other)://pair?url=https%3A%2F%2Fhub.example.com&token=fixture"
            #expect(ServerConfig(pairURL: link) == nil)
            #expect(!ServerConfig.isPairLink(link))
            #expect(!ServerConfig.isComputerLink(URL(string: "\(other)://link?token=fixture")!))
        }
        #expect(ServerConfig(pairURL: "https://pair?url=https%3A%2F%2Fhub.example.com&token=fixture") == nil)
        #expect(ServerConfig(pairURL: "persona://pair?url=https%3A%2F%2Fhub.example.com&token=") == nil)
        // A computer's link (「添加电脑」, Add computer) is for Persona Link on that computer: this device never pairs with it (#4198).
        for scheme in ["persona", "PERSONA"] {
            let link = "\(scheme)://link?url=https%3A%2F%2Fhub.example.com&token=fixture&machine=macbook"
            #expect(ServerConfig(pairURL: link) == nil)
            #expect(ServerConfig.isComputerLink(URL(string: link)!))
        }
        #expect(!ServerConfig.isComputerLink(URL(string: "persona://pair?url=https%3A%2F%2Fhub.example.com&token=t")!))
    }
    /// A pairing link cut short is still told apart from other links, so opening it says so instead of nothing (#4273).
    @Test func anIncompletePairingLinkIsStillAPairingLink() {
        for link in ["persona://pair?url=https%3A%2F%2Fhub.example.com", "PERSONA://PAIR?token=fixture", "persona://pair", " persona://pair?url= \n"] {
            #expect(ServerConfig(pairURL: link) == nil)
            #expect(ServerConfig.isPairLink(link), "\(link)")
        }
        for other in ["persona://open?machine=m&session=s", "persona://extension/x?group=g", "https://pair?url=x&token=t", "pair", ""] {
            #expect(!ServerConfig.isPairLink(other), "\(other)")
        }
        #expect(ServerConfig.isPairLink("persona://pair?url=https%3A%2F%2Fhub.example.com&token=fixture"))
    }
    /// An id the caller escaped (a Knowledge project slug with Chinese in it) reaches the hub once escaped, not twice (404).
    @MainActor @Test func escapedIdsAreNotEscapedAgain() throws {
        let cfg = try #require(ServerConfig(pairURL: "persona://pair?url=http%3A%2F%2Fhub.example.com%3A18660&token=t"))
        let api = APIClient(config: cfg)
        let id = "gsb-打分平台".addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(["/"]))!
        #expect(api.url("/api/v1/kb/projects/\(id)").absoluteString
                == "http://hub.example.com:18660/api/v1/kb/projects/gsb-%E6%89%93%E5%88%86%E5%B9%B3%E5%8F%B0")
        #expect(api.url("/api/v1/kb/projects/a%2Fb").path(percentEncoded: true) == "/api/v1/kb/projects/a%2Fb")
        // Raw paths are still escaped, and queries still work.
        #expect(api.url("/api/v1/files/a b", query: ["q": "x y"]).absoluteString
                == "http://hub.example.com:18660/api/v1/files/a%20b?q=x%20y")
    }

    @Test func serverErrorsNameTheRequest() {
        let e = APIError(status: 502, message: "node exited", requestID: "1a2b3c4d")
        #expect(e.errorDescription == "node exited（请求 1a2b3c4d）")
        let blankReq = APIError(status: 502, message: "node exited", requestID: "   ")
        #expect(blankReq.errorDescription == "node exited")
    }

    @Test func unknownInternalFailuresDoNotExposeExceptions() {
        let error = APIError(status: 503, message: "private internal exception", fields: ["code": "internal", "detail": "private diagnostic"],
                             requestID: "request-1")
        #expect(error.errorDescription?.contains("HTTP 503") == true)
        #expect(error.errorDescription?.contains("request-1") == true)
        #expect(error.errorDescription?.contains("private") == false)
        #expect(error.message == "private internal exception")
    }

    @Test(arguments: ["worktree/prepare", "worktree/create", "panes/agent", "panes/split", "tabs/close"])
    func nodeMenuInternalFailuresKeepTheNodesReason(route: String) async throws {
        let reason = "already used by worktree"
        let api = APIClient(config: .demo, transport: { _ in
            throw APIError(status: 502, message: reason, fields: ["code": "internal"], requestID: "request-1")
        })
        do {
            _ = try await api.nodeAction(machine: "m", route, ["pane": "p"])
            Issue.record("expected the node to refuse")
        } catch let error as APIError {
            #expect(error.requestPath == "/api/v1/machines/m/\(route)")
            #expect(error.errorDescription?.contains(reason) == true, "the node-menu action must not replace the actionable reason with HTTP 502")
        }
    }

    @Test func nodeMenuHubInternalFailuresStayGeneric() async throws {
        let api = APIClient(config: .demo, transport: { _ in
            throw APIError(status: 503, message: "private hub exception", fields: ["code": "internal"])
        })
        do {
            _ = try await api.nodeAction(machine: "m", "worktree/create", ["branch": "x"])
            Issue.record("expected the hub to refuse before calling the node")
        } catch let error as APIError {
            #expect(error.errorDescription?.contains("HTTP 503") == true)
            #expect(error.errorDescription?.contains("private") == false)
        }
    }

    @Test func anOrdinaryPostStillHidesInternalExceptions() async throws {
        let api = APIClient(config: .demo, transport: { _ in
            throw APIError(status: 502, message: "private internal exception", fields: ["code": "internal"])
        })
        do {
            _ = try await api.post("/api/v1/other", body: ["x": "y"])
            Issue.record("expected a refusal")
        } catch let error as APIError {
            #expect(error.errorDescription?.contains("HTTP 502") == true)
            #expect(error.errorDescription?.contains("private") == false)
        }
    }

    @Test func answersAreShownAsTheyAre() {
        // A refusal or a missing item is the hub's answer, not a failure to look up.
        let e = APIError(status: 409, message: "电脑上的输入框里有字", fields: ["code": "input_draft"], requestID: "1a2b3c4d")
        #expect(e.errorDescription == "电脑上的输入框里有字")
        #expect(e.code == "input_draft")
    }

    @Test func readsStringFields() {
        let data = Data(#"{"error":"x","code":"input_draft","delivered":"none","n":3}"#.utf8)
        let f = APIError.fields(in: data)
        #expect(f["code"] == "input_draft" && f["delivered"] == "none" && f["error"] == "x")
        #expect(f["user_message"] == nil && f["machine_name"] == nil)
    }

    @Test func parsesAndTrimsOptionalUserMessageAndMachineName() {
        let body = Data(#"{"error":"Request failed","code":"internal","detail":"private","retryable":true,"delivered":"none","machine_name":"  Studio  ","user_message":"\n  Studio couldn't complete this request.  \t"}"#.utf8)
        let f = APIError.fields(in: body)
        #expect(f["code"] == "internal")
        #expect(f["detail"] == "private")
        #expect(f["delivered"] == "none")
        #expect(f["machine_name"] == "Studio")
        #expect(f["user_message"] == "Studio couldn't complete this request.")

        let err = APIError(status: 502, message: APIError.message(in: body) ?? "", fields: f, requestID: "84907326")
        #expect(err.userMessage == "Studio couldn't complete this request.")
        #expect(err.machineName == "Studio")

        // Whitespace-only, non-string, or HTML bodies do not produce user_message or machine_name.
        for raw in [
            #"{"error":"Request failed","code":"internal","machine_name":"   ","user_message":" \n\t "}"#,
            #"{"error":"Request failed","code":"internal","machine_name":123,"user_message":false}"#,
            #"{"error":"Request failed","code":"internal","machine_name":null,"user_message":{"nested":"x"}}"#,
            "<html><body>502 Bad Gateway</body></html>",
        ] {
            let parsed = APIError.fields(in: Data(raw.utf8))
            #expect(parsed["user_message"] == nil, "\(raw)")
            #expect(parsed["machine_name"] == nil, "\(raw)")
            let e = APIError(status: 502, message: "bad gateway", fields: parsed)
            #expect(e.userMessage == nil && e.machineName == nil, "\(raw)")
        }
    }

    @Test func errorDescriptionPrefersUserMessageOn5xxWithSecondaryStatusAndRequestID() {
        let msg = "Studio 未能完成这次操作。请检查 Studio 上的 Agent 或终端状态，再重试。"
        let withReq = APIError(
            status: 502,
            message: "Request failed",
            fields: ["code": "internal", "detail": "private diagnostic", "machine_name": "Studio", "user_message": "  \(msg)  "],
            requestID: "84907326"
        )
        #expect(withReq.errorDescription == "\(msg)（HTTP 502，请求 84907326）")
        #expect(withReq.errorDescription?.contains("服务未能完成此次请求") == false)
        #expect(withReq.errorDescription?.contains("private diagnostic") == false)
        #expect(withReq.shown == withReq.errorDescription)

        // Without X-Request-Id (or blank request ID), keep only HTTP status in parentheses.
        let offline = "Studio 当前不在线，Persona 无法向它发送请求。"
        let noReq = APIError(
            status: 503,
            message: "offline",
            fields: ["code": "node_unreachable", "delivered": "none", "machine_name": "Studio", "user_message": offline],
            requestID: nil
        )
        #expect(noReq.errorDescription == "\(offline)（HTTP 503）")
        let blankReq = APIError(
            status: 503,
            message: "offline",
            fields: ["code": "node_unreachable", "user_message": offline],
            requestID: "   "
        )
        #expect(blankReq.errorDescription == "\(offline)（HTTP 503）")

        // A 502 internal refusal with user_message is not swallowed as a timeout even if raw message mentions timeout.
        let nonTimeout = APIError(
            status: 502,
            message: "Request failed: timeout",
            fields: ["code": "internal", "user_message": msg],
            requestID: "req-9"
        )
        #expect(!nonTimeout.isTimeout)
        #expect(nonTimeout.shown == "\(msg)（HTTP 502，请求 req-9）")
    }

    @Test func errorDescriptionPrefersUserMessageOn4xxRefusalsWithoutStatusSuffix() {
        let msg = "Studio 上这个 Agent 已退出，请先恢复后再切换。"
        let mode409 = APIError(
            status: 409,
            message: "This agent isn't running.",
            fields: ["code": "modes_not_running", "machine_name": "Studio", "user_message": msg],
            requestID: "req-2"
        )
        #expect(mode409.errorDescription == msg)
        #expect(mode409.shown == msg)
        #expect(mode409.errorDescription?.contains("HTTP 409") == false)
        #expect(mode409.errorDescription?.contains("req-2") == false)
    }

    @Test func legacyHubAndProxyHTML502KeepFallbackWording() {
        // Older hub 502 internal without user_message keeps the generic fallback + request ID.
        let legacy502 = APIError(
            status: 502,
            message: "private internal error",
            fields: ["code": "internal", "detail": "private detail"],
            requestID: "req-old"
        )
        #expect(legacy502.errorDescription == "服务未能完成此次请求，请稍后重试。（HTTP 502）（请求 req-old）")

        // Whitespace-only user_message also falls back cleanly.
        let blankUM = APIError(
            status: 502,
            message: "private internal error",
            fields: ["code": "internal", "user_message": "   "],
            requestID: "req-blank"
        )
        #expect(blankUM.errorDescription == "服务未能完成此次请求，请稍后重试。（HTTP 502）（请求 req-blank）")

        // Reverse-proxy HTML 502 page keeps HTTPURLResponse status text + request ID.
        let html = Data("<html><body>502 Bad Gateway</body></html>".utf8)
        let proxy502 = APIError(
            status: 502,
            message: APIError.message(in: html) ?? HTTPURLResponse.localizedString(forStatusCode: 502),
            fields: APIError.fields(in: html),
            requestID: "req-html"
        )
        #expect(proxy502.fields.isEmpty)
        #expect(proxy502.errorDescription == "\(HTTPURLResponse.localizedString(forStatusCode: 502))（请求 req-html）")
    }

    @MainActor @Test func setModesAndDirectFormattersPreferUserMessage() async throws {
        let um502 = "Studio 未能完成这次操作。请检查 Studio 上的 Agent 或终端状态，再重试。"
        let umTimeout = "Studio 响应超时，可能正忙或网络不稳定。请先确认刚才的操作是否生效，稍后再试。"
        let um409 = "Studio 上这个 Agent 已退出，请先恢复后再切换。"

        // AppModel.setModes surfaces 502 internal, 502 timeout, and 409 modes_not_running user_message in toast.
        let ref = MachineRef(group: "", id: "m1")
        let key = SessionKey(machineID: "m1", sessionID: "s1")
        let session = try JSON.decoder.decode(
            Session.self,
            from: Data(#"{"machine_id":"m1","session_id":"s1","status":"idle","state":"idle","agent":"claude","launcher":"claude","title":"Fix bug"}"#.utf8)
        )
        for (error, expected) in [
            (APIError(status: 502, message: "Request failed", fields: ["code": "internal", "machine_name": "Studio", "user_message": um502], requestID: "84907326"),
             "\(um502)（HTTP 502，请求 84907326）"),
            (APIError(status: 502, message: "context deadline exceeded", fields: ["code": "timeout", "machine_name": "Studio", "user_message": umTimeout], requestID: "84907327"),
             "\(umTimeout)（HTTP 502，请求 84907327）"),
            (APIError(status: 409, message: "not running", fields: ["code": "modes_not_running", "machine_name": "Studio", "user_message": um409], requestID: "req-409"),
             um409),
        ] {
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m1/s1/modes") { _ in throw error }
            let model = AppModel()
            model.apiForTests = hub.client
            model.applySessions([ref: [session]])
            #expect(await !model.setModes(key, permissionMode: "bypassPermissions"))
            #expect(model.toast?.style == .error)
            #expect(model.toast?.message == expected)
        }

        // AppModel.setServiceTier prefers computer-named timeout user_message over generic hub-timeout text.
        let speedHub = FakeHub()
        speedHub.on("POST", "/api/v1/sessions/m1/s1/modes") { _ in
            throw APIError(status: 504, message: "context deadline exceeded",
                           fields: ["code": "timeout", "machine_name": "Studio", "user_message": umTimeout],
                           requestID: "req-speed")
        }
        let speedModel = AppModel()
        speedModel.apiForTests = speedHub.client
        speedModel.applySessions([ref: [session]])
        #expect(await !speedModel.setServiceTier(key, tier: "default"))
        #expect(speedModel.toast?.message.contains("\(umTimeout)（HTTP 504，请求 req-speed）") == true)

        // Direct formatters prefer user_message instead of generic / raw wording.
        let err502 = APIError(status: 502, message: "Request failed", fields: ["code": "internal", "machine_name": "Studio", "user_message": um502], requestID: "r-1")
        #expect(FolderEdits.message(err502) == "\(um502)（HTTP 502，请求 r-1）")
        #expect(Delegated.reanswerError(err502) == "\(um502)（HTTP 502，请求 r-1）")
        #expect(ShareTargets.sentence(err502) == "\(um502)（HTTP 502，请求 r-1）")
        #expect(IntentFailure.sentence(for: err502) == um502)
        #expect(CodedFailure(APIError(status: 503, message: "offline", fields: ["code": "node_unreachable", "machine_name": "Studio", "user_message": um502]))?.error == um502)

        // TodoStore.reportWriteFailure prefers computer-named timeout user_message.
        let errTimeout = APIError(status: 504, message: "gateway timeout", fields: ["code": "timeout", "machine_name": "Studio", "user_message": umTimeout], requestID: "r-2")
        var toasts: [Toast] = []
        TodoStore.reportWriteFailure(errTimeout, show: { _ in }, toast: { toasts.append($0) })
        #expect(toasts.first?.message == "\(umTimeout)（HTTP 504，请求 r-2）")
    }

    /// The hub's error body in every shape: the text beside other fields (some add non-string ones such as `retryable`),
    /// the plain and object shapes, and nil without JSON or an error text.
    @Test(arguments: [
        (body: #"{"error":"todo not found","code":"not_found","retryable":false}"#, expected: "todo not found" as String?),
        (body: #"{"error":"x","code":"input_draft","delivered":"none","n":3}"#, expected: "x"),
        (body: #"{"error":"plain"}"#, expected: "plain"),
        (body: #"{"error":{"code":"99991663","message":"token invalid"}}"#, expected: "token invalid（99991663）"),
        (body: "404 page not found\n", expected: nil),
        (body: #"{"code":"not_found","retryable":false}"#, expected: nil),
        (body: #"{"error":true}"#, expected: nil),
    ])
    func messageReadsEveryErrorBodyShape(body: String, expected: String?) {
        #expect(APIError.message(in: Data(body.utf8)) == expected, "\(body)")
    }
}
