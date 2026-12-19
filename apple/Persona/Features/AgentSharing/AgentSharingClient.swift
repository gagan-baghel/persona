import CryptoKit
import Foundation
import PersonaWire

/// Authority and manager resolution for Agent conversation sharing.
nonisolated enum AgentSharingScope {
    /// Resolves the explicit `X-Persona-Manager` value for a session.
    /// Fails closed (`nil`) when session and machine disagree or when no manager is stamped and the roster is unconfirmed.
    static func resolveManager(sessionManager: String?, machineManager: String?, rosterDefaultID: String?, rosterConfirmed: Bool) -> String? {
        let session = trimmed(sessionManager)
        let machine = trimmed(machineManager)
        if let session, let machine, session != machine { return nil }
        if let explicit = session ?? machine { return explicit }
        guard rosterConfirmed else { return nil }
        return trimmed(rosterDefaultID)
    }

    /// Resolves the explicit `X-Persona-Manager` value for a Persona assistant conversation.
    /// Follows Web's `SharingDialog` precedence: session manager, item manager, shown assistant pick,
    /// or confirmed roster default.
    static func resolveAssistantManager(
        sessionManager: String?,
        itemManager: String?,
        shownManager: String?,
        rosterDefaultID: String?,
        rosterConfirmed: Bool
    ) -> String? {
        if let explicit = trimmed(sessionManager) ?? trimmed(itemManager) ?? trimmed(shownManager) {
            return explicit
        }
        guard rosterConfirmed else { return nil }
        return trimmed(rosterDefaultID)
    }

    private static func trimmed(_ value: String?) -> String? {
        guard let value = value?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else { return nil }
        return value
    }

    static func tokenHash(_ token: String) -> String {
        SHA256.hash(data: Data(token.utf8)).map { String(format: "%02x", $0) }.joined()
    }
}

/// Immutable authority fingerprint captured when the sharing sheet opens. Never holds raw credentials.
nonisolated struct AgentSharingScopeSnapshot: Equatable, Sendable {
    var targetKind: AgentShareTargetKind = .agent
    var hubURL: URL
    var tokenDigest: String
    var group: String
    var manager: String
    var machineID: String
    var machineUID: String?
    var machineHubID: String?
    var sessionID: String
    var sourceInstanceID: String?

    static func matches(
        snapshot: Self,
        hubURL: URL,
        tokenDigest: String,
        sessionManager: String?,
        machineManager: String?,
        machineUID: String?,
        machineHubID: String?,
        sourceInstanceID: String?,
        rosterDefaultID: String?,
        rosterConfirmed: Bool
    ) -> Bool {
        guard hubURL == snapshot.hubURL, tokenDigest == snapshot.tokenDigest else {
            return false
        }
        if let oldUID = snapshot.machineUID, machineUID != oldUID { return false }
        if let oldHubID = snapshot.machineHubID, machineHubID != oldHubID { return false }
        if let oldSource = snapshot.sourceInstanceID, sourceInstanceID != oldSource { return false }
        guard let resolved = AgentSharingScope.resolveManager(
            sessionManager: sessionManager,
            machineManager: machineManager,
            rosterDefaultID: rosterDefaultID,
            rosterConfirmed: rosterConfirmed
        ), resolved == snapshot.manager else {
            return false
        }
        return true
    }

    static func matchesAssistant(
        snapshot: Self,
        hubURL: URL,
        tokenDigest: String,
        sessionManager: String?,
        itemManager: String?,
        shownManager: String?,
        rosterDefaultID: String?,
        rosterConfirmed: Bool
    ) -> Bool {
        guard hubURL == snapshot.hubURL, tokenDigest == snapshot.tokenDigest else {
            return false
        }
        guard let resolved = AgentSharingScope.resolveAssistantManager(
            sessionManager: sessionManager,
            itemManager: itemManager,
            shownManager: shownManager,
            rosterDefaultID: rosterDefaultID,
            rosterConfirmed: rosterConfirmed
        ), resolved == snapshot.manager else {
            return false
        }
        return true
    }

    @MainActor
    static func capture(session: Session, model: AppModel) -> (api: APIClient, manager: String, snapshot: Self)? {
        guard let api = model.api(session.group), !api.config.isDemo else { return nil }
        let machine = model.machinesNow.first { $0.group == session.group && $0.id == session.machineID }
        let roster = model.managerRosters[session.group]
        let rosterConfirmed = roster != nil && !model.rostersKept.contains(session.group)
        guard let manager = AgentSharingScope.resolveManager(
            sessionManager: session.manager,
            machineManager: machine?.manager,
            rosterDefaultID: roster?.defaultID,
            rosterConfirmed: rosterConfirmed
        ) else {
            return nil
        }
        let snapshot = Self(
            targetKind: .agent,
            hubURL: api.config.url,
            tokenDigest: AgentSharingScope.tokenHash(api.config.token),
            group: session.group,
            manager: manager,
            machineID: session.machineID,
            machineUID: machine?.machineUID,
            machineHubID: machine?.hubID,
            sessionID: session.sessionID,
            sourceInstanceID: session.sourceInstanceID
        )
        return (api, manager, snapshot)
    }

    @MainActor
    static func captureAssistant(
        key: SessionKey,
        session: Session?,
        itemManager: String? = nil,
        model: AppModel
    ) -> (api: APIClient, manager: String, snapshot: Self)? {
        guard let api = model.api(key.group), !api.config.isDemo else { return nil }
        let roster = model.managerRosters[key.group]
        let rosterConfirmed = roster != nil && !model.rostersKept.contains(key.group)
        let shownManager = model.assistantPicks[key.group] ?? (model.hub?.group == key.group ? model.assistantManagerID : nil)
        guard let manager = AgentSharingScope.resolveAssistantManager(
            sessionManager: session?.manager,
            itemManager: itemManager ?? model.assistantItemManagers[key],
            shownManager: shownManager,
            rosterDefaultID: roster?.defaultID,
            rosterConfirmed: rosterConfirmed
        ) else {
            return nil
        }
        let snapshot = Self(
            targetKind: .assistant,
            hubURL: api.config.url,
            tokenDigest: AgentSharingScope.tokenHash(api.config.token),
            group: key.group,
            manager: manager,
            machineID: key.machineID,
            machineUID: nil,
            machineHubID: nil,
            sessionID: key.sessionID,
            sourceInstanceID: nil
        )
        return (api, manager, snapshot)
    }

    @MainActor
    static func isCurrent(_ snapshot: Self, sessionKey: SessionKey, itemManager: String? = nil, model: AppModel) -> Bool {
        guard let api = model.api(snapshot.group), !api.config.isDemo else { return false }
        let liveSession = model.sessionsNow.first { $0.key == sessionKey && (snapshot.manager.isEmpty || $0.manager == nil || $0.manager == snapshot.manager) }
        let roster = model.managerRosters[snapshot.group]
        let rosterConfirmed = roster != nil && !model.rostersKept.contains(snapshot.group)
        if snapshot.targetKind == .assistant {
            let shownManager = model.assistantPicks[snapshot.group] ?? (model.hub?.group == snapshot.group ? model.assistantManagerID : nil)
            return matchesAssistant(
                snapshot: snapshot,
                hubURL: api.config.url,
                tokenDigest: AgentSharingScope.tokenHash(api.config.token),
                sessionManager: liveSession?.manager,
                itemManager: itemManager ?? model.assistantItemManagers[sessionKey],
                shownManager: shownManager,
                rosterDefaultID: roster?.defaultID,
                rosterConfirmed: rosterConfirmed
            )
        }
        let machine = model.machinesNow.first { $0.group == snapshot.group && $0.id == snapshot.machineID }
        return matches(
            snapshot: snapshot,
            hubURL: api.config.url,
            tokenDigest: AgentSharingScope.tokenHash(api.config.token),
            sessionManager: liveSession?.manager,
            machineManager: machine?.manager,
            machineUID: machine?.machineUID,
            machineHubID: machine?.hubID,
            sourceInstanceID: liveSession?.sourceInstanceID,
            rosterDefaultID: roster?.defaultID,
            rosterConfirmed: rosterConfirmed
        )
    }
}

/// Thread-safe authority fence flipped to false on `@MainActor` when hub, credential, roster, or session ownership changes.
nonisolated final class AgentSharingAuthorityGate: @unchecked Sendable {
    private let lock = NSLock()
    private var valid = true

    var isValid: Bool {
        lock.withLock { valid }
    }

    func invalidate() {
        lock.withLock { valid = false }
    }
}

/// Hub-level sharing site transport shared between the Share sheet and Settings › Hub › Sharing links.
nonisolated protocol AgentSharingSiteTransport: Sendable {
    func site() async throws -> AgentSharingSite
    func setSite(origin: String) async throws -> AgentSharingSite
}

/// Transport contract for device-side Agent sharing routes (`devicewire.ShareRoutes`).
nonisolated protocol AgentSharingTransport: AgentSharingSiteTransport, Sendable {
    func isScopeValid() -> Bool
    func catalog(snapshotID: String?, cursor: String?) async throws -> AgentShareCatalog
    func claimConfirm() async throws -> AgentShareOwnershipClaimResult
    func previewCreate(_ policy: AgentShareCreatePolicy) async throws -> AgentSharePreview
    func previewUpdate(_ policy: AgentShareUpdatePolicy, shareID: String) async throws -> AgentSharePreview
    func previewPage(previewID: String, cursor: String) async throws -> AgentSharePreview
    func create(_ policy: AgentShareCreatePolicy, acknowledgement: AgentShareAcknowledgement?, clientRequestID: String) async throws -> AgentShareCreateResponse
    func list() async throws -> AgentShareListResponse
    func get(shareID: String) async throws -> AgentShareDetailResponse
    func messages(shareID: String, cursor: String?) async throws -> AgentShareMessagePage
    func update(shareID: String, policy: AgentShareUpdatePolicy, acknowledgement: AgentShareAcknowledgement?) async throws -> AgentShareUpdateResponse
    func issueLink(shareID: String) async throws -> AgentShareIssueLinkResponse
    func revoke(shareID: String, expectedRevision: Int64) async throws -> AgentShareRevokeResponse
}

/// Hub-scoped sharing site client used by Settings › Hub › Sharing links (`GET`/`PUT /api/v1/sharing/site`).
nonisolated struct HTTPSharingSiteClient: AgentSharingSiteTransport, Sendable {
    let api: APIClient

    private var executor: AgentSharingHTTPExecutor {
        AgentSharingHTTPExecutor(api: api, manager: "", mapMissingRouteToHubOutdated: false, scopeValid: { true })
    }

    func site() async throws -> AgentSharingSite {
        try await executor.site()
    }

    func setSite(origin: String) async throws -> AgentSharingSite {
        try await executor.setSite(origin: origin)
    }
}

/// Strict no-redirect delegate using the completion-handler signature (required for Swift 6.4+ compatibility).
private nonisolated final class AgentSharingNoRedirectDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

/// Shared bounded HTTP executor used by both Agent-session and Assistant-conversation sharing clients.
private nonisolated struct AgentSharingHTTPExecutor: Sendable {
    static let maxRequestBytes = 64 * 1024
    static let maxResponseBytes = 512 * 1024
    static let requestTimeout: TimeInterval = 45
    static let pageLimit = "25"
    private static let sitePath = "/api/v1/sharing/site"

    private static let noRedirectDelegate = AgentSharingNoRedirectDelegate()
    private static let ephemeralSession: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.httpShouldSetCookies = false
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        config.timeoutIntervalForRequest = requestTimeout
        config.timeoutIntervalForResource = requestTimeout
        return URLSession(configuration: config, delegate: noRedirectDelegate, delegateQueue: nil)
    }()

    private static let codeRegex = try! NSRegularExpression(pattern: #"^[a-z][a-z0-9_]{0,63}$"#)
    private static let pathSegmentAllowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-._~"))

    let api: APIClient
    let manager: String
    let mapMissingRouteToHubOutdated: Bool
    let scopeValid: @Sendable () -> Bool

    func isScopeValid(hubRoute: Bool = false) -> Bool {
        (hubRoute || !manager.isEmpty) && scopeValid()
    }

    func encodeSegment(_ raw: String) -> String {
        raw.addingPercentEncoding(withAllowedCharacters: Self.pathSegmentAllowed) ?? raw
    }

    func encodeBody<Body: Encodable>(_ value: Body) throws -> Data {
        let data = try JSON.encoder.encode(value)
        if data.count > Self.maxRequestBytes { throw AgentShareError(code: "request_limit") }
        return data
    }

    private func ensureScope(hubRoute: Bool = false) throws {
        guard isScopeValid(hubRoute: hubRoute) else { throw AgentShareError(code: "scope_changed") }
    }

    func site() async throws -> AgentSharingSite {
        try await perform("GET", path: Self.sitePath, missingRouteCode: "route_not_found", hubRoute: true, as: AgentSharingSite.self)
    }

    func setSite(origin: String) async throws -> AgentSharingSite {
        let body = try encodeBody(AgentSharingSiteUpdate(origin: origin))
        return try await perform("PUT", path: Self.sitePath, body: body, missingRouteCode: "route_not_found", hubRoute: true, as: AgentSharingSite.self)
    }

    private func mapErrorCode(
        extracted: String?,
        status: Int,
        missingRouteCode: String?,
        hasRetryableField: Bool = false,
        hasShareResponseHeader: Bool? = nil
    ) -> String {
        if let missingRouteCode {
            if let extracted {
                if extracted == "hub_outdated" || extracted == "not_implemented"
                    || extracted == "route_not_found" || extracted == "method_not_allowed" {
                    return missingRouteCode
                }
                // Older hubs without newer routes fall through `jsonRouteErrors` -> `apierr.Body(404)`
                // which emits `{"code":"not_found","error":"...","retryable":false}` without `shareHeaders`
                // (`X-Robots-Tag` / `Cross-Origin-Resource-Policy`). Newer hubs always respond through
                // `shareTransportError` with `shareHeaders` and without `retryable`.
                if status == 404 && extracted == "not_found" && (hasRetryableField || hasShareResponseHeader == false) {
                    return missingRouteCode
                }
                return extracted
            }
            if status == 404 || status == 405 || status == 501 {
                return missingRouteCode
            }
            return "request_failed"
        }
        return extracted ?? "request_failed"
    }

    func perform<T: Decodable>(
        _ method: String,
        path: String,
        query: [String: String] = [:],
        body: Data? = nil,
        missingRouteCode: String? = nil,
        hubRoute: Bool = false,
        as type: T.Type
    ) async throws -> T {
        let effectiveMissingRouteCode = missingRouteCode ?? (mapMissingRouteToHubOutdated && !hubRoute ? "hub_outdated" : nil)
        try ensureScope(hubRoute: hubRoute)
        if let body, body.count > Self.maxRequestBytes {
            throw AgentShareError(code: "request_limit")
        }

        var headers: [String: String] = [
            "Cache-Control": "no-store",
            "Accept": "application/json",
            "Accept-Language": LanguageStore.shared.launched,
        ]
        if !hubRoute { headers[APIClient.managerHeader] = manager }

        let rawData: Data
        if let transport = api.transport {
            do {
                let req = LocalRequest(
                    method: method,
                    path: path,
                    query: query.filter { !$0.value.isEmpty },
                    body: body,
                    headers: headers,
                    timeout: Self.requestTimeout
                )
                rawData = try await transport(req)
            } catch let error as APIError {
                try ensureScope(hubRoute: hubRoute)
                let hasRetryable = error.fields["retryable"] != nil || Self.hasRetryableField(in: error.rawBody)
                let code = mapErrorCode(
                    extracted: Self.sanitizedCode(error.code),
                    status: error.status,
                    missingRouteCode: effectiveMissingRouteCode,
                    hasRetryableField: hasRetryable
                )
                throw AgentShareError(code: code, status: error.status)
            } catch let error as AgentShareError {
                throw error
            } catch is CancellationError {
                throw CancellationError()
            } catch {
                throw AgentShareError(code: isScopeValid(hubRoute: hubRoute) ? "request_failed" : "scope_changed")
            }
        } else {
            let url = api.url(path, query: query)
            var request = URLRequest(url: url, timeoutInterval: Self.requestTimeout)
            request.httpMethod = method
            request.cachePolicy = .reloadIgnoringLocalCacheData
            request.httpShouldHandleCookies = false
            api.authorize(&request)
            for (name, value) in headers {
                request.setValue(value, forHTTPHeaderField: name)
            }
            if let body {
                request.httpBody = body
                request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            }
            let data: Data
            let response: URLResponse
            do {
                let session = api.config.session(for: request, otherwise: Self.ephemeralSession)
                (data, response) = try await session.data(for: request, delegate: Self.noRedirectDelegate)
            } catch is CancellationError {
                throw CancellationError()
            } catch {
                throw AgentShareError(code: isScopeValid(hubRoute: hubRoute) ? "request_failed" : "scope_changed")
            }
            try ensureScope(hubRoute: hubRoute)
            guard let http = response as? HTTPURLResponse else {
                throw AgentShareError(code: "invalid_response")
            }
            if (300..<400).contains(http.statusCode) {
                throw AgentShareError(code: "invalid_response", status: http.statusCode)
            }
            let contentType = http.value(forHTTPHeaderField: "Content-Type")?.lowercased() ?? ""
            guard (200..<300).contains(http.statusCode) else {
                if contentType.contains("application/json") {
                    let hasShareHeader = http.value(forHTTPHeaderField: "X-Robots-Tag") != nil
                        || http.value(forHTTPHeaderField: "Cross-Origin-Resource-Policy") != nil
                    let code = mapErrorCode(
                        extracted: Self.extractErrorCode(from: data),
                        status: http.statusCode,
                        missingRouteCode: effectiveMissingRouteCode,
                        hasRetryableField: Self.hasRetryableField(in: data),
                        hasShareResponseHeader: hasShareHeader
                    )
                    throw AgentShareError(code: code, status: http.statusCode)
                }
                if let effectiveMissingRouteCode, (http.statusCode == 404 || http.statusCode == 405 || http.statusCode == 501) {
                    throw AgentShareError(code: effectiveMissingRouteCode, status: http.statusCode)
                }
                throw AgentShareError(code: "invalid_response", status: http.statusCode)
            }
            guard contentType.contains("application/json") else {
                throw AgentShareError(code: "invalid_response", status: http.statusCode)
            }
            rawData = data
        }

        try ensureScope(hubRoute: hubRoute)
        if rawData.count > Self.maxResponseBytes {
            throw AgentShareError(code: "response_limit")
        }
        do {
            let decoded = try JSON.decoder.decode(T.self, from: rawData)
            try ensureScope(hubRoute: hubRoute)
            return decoded
        } catch let error as AgentShareError {
            throw error
        } catch {
            throw AgentShareError(code: "invalid_response")
        }
    }

    private static func extractErrorCode(from data: Data) -> String? {
        guard data.count <= maxRequestBytes,
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let raw = obj["code"] as? String else {
            return nil
        }
        return sanitizedCode(raw)
    }

    private static func hasRetryableField(in data: Data?) -> Bool {
        guard let data, data.count <= maxRequestBytes,
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            return false
        }
        return obj["retryable"] != nil
    }

    private static func sanitizedCode(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let range = NSRange(raw.startIndex..., in: raw)
        return codeRegex.firstMatch(in: raw, range: range) != nil ? raw : nil
    }
}

/// Bounded, ephemeral, authority-fenced HTTP client for Agent-session sharing routes (`devicewire.ShareRoutes`).
/// Never follows redirects, never stores cookies or disk cache, and strips raw upstream error text.
nonisolated struct HTTPAgentSharingClient: AgentSharingTransport, Sendable {
    static let maxRequestBytes = AgentSharingHTTPExecutor.maxRequestBytes
    static let maxResponseBytes = AgentSharingHTTPExecutor.maxResponseBytes
    static let requestTimeout = AgentSharingHTTPExecutor.requestTimeout

    let api: APIClient
    let manager: String
    let machineID: String
    let sessionID: String
    var isAssistant: Bool = false
    let scopeValid: @Sendable () -> Bool

    private var executor: AgentSharingHTTPExecutor {
        AgentSharingHTTPExecutor(api: api, manager: manager, mapMissingRouteToHubOutdated: false, scopeValid: scopeValid)
    }

    func isScopeValid() -> Bool {
        executor.isScopeValid()
    }

    private func encodeSegment(_ raw: String) -> String {
        executor.encodeSegment(raw)
    }

    private var sessionPath: String {
        "/api/v1/sessions/\(encodeSegment(machineID))/\(encodeSegment(sessionID))"
    }

    private func perform<T: Decodable>(
        _ method: String,
        path: String,
        query: [String: String] = [:],
        body: Data? = nil,
        missingRouteCode: String? = nil,
        as type: T.Type
    ) async throws -> T {
        try await executor.perform(method, path: path, query: query, body: body, missingRouteCode: missingRouteCode, as: type)
    }

    private func encodeBody<Body: Encodable>(_ value: Body) throws -> Data {
        try executor.encodeBody(value)
    }

    // MARK: - devicewire.ShareRoutes

    func site() async throws -> AgentSharingSite {
        try await executor.site()
    }

    func setSite(origin: String) async throws -> AgentSharingSite {
        try await executor.setSite(origin: origin)
    }

    func catalog(snapshotID: String?, cursor: String?) async throws -> AgentShareCatalog {
        var query = ["limit": AgentSharingHTTPExecutor.pageLimit]
        if let snapshotID, !snapshotID.isEmpty { query["snapshot_id"] = snapshotID }
        if let cursor, !cursor.isEmpty { query["cursor"] = cursor }
        return try await perform("GET", path: "\(sessionPath)/share-catalog", query: query, as: AgentShareCatalog.self)
    }

    func claimConfirm() async throws -> AgentShareOwnershipClaimResult {
        guard !isAssistant else { throw AgentShareError(code: "source_unsupported") }
        struct Payload: Encodable {
            let confirmed = true
        }
        let body = try encodeBody(Payload())
        return try await perform("POST", path: "\(sessionPath)/ownership-claim", body: body, as: AgentShareOwnershipClaimResult.self)
    }

    func previewCreate(_ policy: AgentShareCreatePolicy) async throws -> AgentSharePreview {
        struct Payload: Encodable {
            let operation = "create"
            let snapshotID: String
            let snapshotVersion: String
            let selection: AgentShareSelection
            let includeFuture: Bool
            let showTools: Bool
            let expiresInDays: AgentShareLifetime

            enum CodingKeys: String, CodingKey {
                case operation
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case expiresInDays = "expires_in_days"
            }
        }
        let body = try encodeBody(Payload(
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            expiresInDays: policy.expiresInDays
        ))
        return try await perform(
            "POST",
            path: "\(sessionPath)/share-preview",
            query: ["limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            body: body,
            as: AgentSharePreview.self
        )
    }

    func previewUpdate(_ policy: AgentShareUpdatePolicy, shareID: String) async throws -> AgentSharePreview {
        struct Payload: Encodable {
            let operation = "update"
            let shareID: String
            let expectedRevision: Int64
            let expectedContentVersion: Int64?
            let snapshotID: String?
            let snapshotVersion: String?
            let selection: AgentShareSelection?
            let includeFuture: Bool?
            let showTools: Bool?
            let expiresAt: String?

            enum CodingKeys: String, CodingKey {
                case operation
                case shareID = "share_id"
                case expectedRevision = "expected_revision"
                case expectedContentVersion = "expected_content_version"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case expiresAt = "expires_at"
            }
        }
        let body = try encodeBody(Payload(
            shareID: shareID,
            expectedRevision: policy.expectedRevision,
            expectedContentVersion: policy.expectedContentVersion,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            expiresAt: policy.expiresAt
        ))
        return try await perform(
            "POST",
            path: "\(sessionPath)/share-preview",
            query: ["limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            body: body,
            as: AgentSharePreview.self
        )
    }

    func previewPage(previewID: String, cursor: String) async throws -> AgentSharePreview {
        try await perform(
            "GET",
            path: "\(sessionPath)/share-preview/\(encodeSegment(previewID))",
            query: ["cursor": cursor, "limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            as: AgentSharePreview.self
        )
    }

    func create(_ policy: AgentShareCreatePolicy, acknowledgement: AgentShareAcknowledgement?, clientRequestID: String) async throws -> AgentShareCreateResponse {
        struct Payload: Encodable {
            let clientRequestID: String
            let machine: String
            let sessionID: String
            let snapshotID: String
            let snapshotVersion: String
            let selection: AgentShareSelection
            let includeFuture: Bool
            let showTools: Bool
            let openAt: AgentShareOpenAt
            let expiresInDays: AgentShareLifetime
            let acknowledgement: AgentShareAcknowledgement?

            enum CodingKeys: String, CodingKey {
                case clientRequestID = "client_request_id"
                case machine
                case sessionID = "session_id"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case openAt = "open_at"
                case expiresInDays = "expires_in_days"
                case acknowledgement
            }
        }
        let body = try encodeBody(Payload(
            clientRequestID: clientRequestID,
            machine: machineID,
            sessionID: sessionID,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            openAt: policy.openAt,
            expiresInDays: policy.expiresInDays,
            acknowledgement: acknowledgement
        ))
        return try await perform("POST", path: "/api/v1/agent-shares", body: body, as: AgentShareCreateResponse.self)
    }

    func list() async throws -> AgentShareListResponse {
        try await perform("GET", path: "/api/v1/agent-shares", query: ["machine": machineID, "session_id": sessionID], as: AgentShareListResponse.self)
    }

    func get(shareID: String) async throws -> AgentShareDetailResponse {
        try await perform("GET", path: "/api/v1/agent-shares/\(encodeSegment(shareID))", as: AgentShareDetailResponse.self)
    }

    func messages(shareID: String, cursor: String?) async throws -> AgentShareMessagePage {
        var query = ["limit": AgentSharingHTTPExecutor.pageLimit]
        if let cursor, !cursor.isEmpty { query["cursor"] = cursor }
        return try await perform("GET", path: "/api/v1/agent-shares/\(encodeSegment(shareID))/messages", query: query, as: AgentShareMessagePage.self)
    }

    func update(shareID: String, policy: AgentShareUpdatePolicy, acknowledgement: AgentShareAcknowledgement?) async throws -> AgentShareUpdateResponse {
        struct Payload: Encodable {
            let expectedRevision: Int64
            let expectedContentVersion: Int64?
            let snapshotID: String?
            let snapshotVersion: String?
            let selection: AgentShareSelection?
            let removeMessageIDs: [String]?
            let includeFuture: Bool?
            let showTools: Bool?
            let openAt: AgentShareOpenAt?
            let expiresAt: String?
            let acknowledgement: AgentShareAcknowledgement?

            enum CodingKeys: String, CodingKey {
                case expectedRevision = "expected_revision"
                case expectedContentVersion = "expected_content_version"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case removeMessageIDs = "remove_message_ids"
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case openAt = "open_at"
                case expiresAt = "expires_at"
                case acknowledgement
            }
        }
        let body = try encodeBody(Payload(
            expectedRevision: policy.expectedRevision,
            expectedContentVersion: policy.expectedContentVersion,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            removeMessageIDs: policy.removeMessageIDs,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            openAt: policy.openAt,
            expiresAt: policy.expiresAt,
            acknowledgement: acknowledgement
        ))
        return try await perform("PATCH", path: "/api/v1/agent-shares/\(encodeSegment(shareID))", body: body, as: AgentShareUpdateResponse.self)
    }

    func issueLink(shareID: String) async throws -> AgentShareIssueLinkResponse {
        try await perform(
            "POST",
            path: "/api/v1/agent-shares/\(encodeSegment(shareID))/link",
            body: Data("{}".utf8),
            missingRouteCode: "route_not_found",
            as: AgentShareIssueLinkResponse.self
        )
    }

    func revoke(shareID: String, expectedRevision: Int64) async throws -> AgentShareRevokeResponse {
        struct Payload: Encodable {
            let expectedRevision: Int64
            enum CodingKeys: String, CodingKey { case expectedRevision = "expected_revision" }
        }
        let body = try encodeBody(Payload(expectedRevision: expectedRevision))
        return try await perform("DELETE", path: "/api/v1/agent-shares/\(encodeSegment(shareID))", body: body, as: AgentShareRevokeResponse.self)
    }
}

/// Bounded, ephemeral, authority-fenced HTTP client for Persona assistant conversation sharing (`/api/v1/assistant-shares/*`).
/// Uses Persona conversation routes and maps missing-route responses from older hubs to `hub_outdated`.
nonisolated struct HTTPAssistantSharingClient: AgentSharingTransport, Sendable {
    let api: APIClient
    let manager: String
    let machineID: String
    let sessionID: String
    let scopeValid: @Sendable () -> Bool

    private var executor: AgentSharingHTTPExecutor {
        AgentSharingHTTPExecutor(api: api, manager: manager, mapMissingRouteToHubOutdated: true, scopeValid: scopeValid)
    }

    func isScopeValid() -> Bool {
        executor.isScopeValid()
    }

    private func encodeSegment(_ raw: String) -> String {
        executor.encodeSegment(raw)
    }

    private var conversationPath: String {
        "/api/v1/assistant-shares/conversations/\(encodeSegment(machineID))/\(encodeSegment(sessionID))"
    }

    private var sharesBase: String {
        "/api/v1/assistant-shares"
    }

    func site() async throws -> AgentSharingSite {
        try await executor.site()
    }

    func setSite(origin: String) async throws -> AgentSharingSite {
        try await executor.setSite(origin: origin)
    }

    func catalog(snapshotID: String?, cursor: String?) async throws -> AgentShareCatalog {
        var query = ["limit": AgentSharingHTTPExecutor.pageLimit]
        if let snapshotID, !snapshotID.isEmpty { query["snapshot_id"] = snapshotID }
        if let cursor, !cursor.isEmpty { query["cursor"] = cursor }
        return try await executor.perform("GET", path: "\(conversationPath)/share-catalog", query: query, as: AgentShareCatalog.self)
    }

    func claimConfirm() async throws -> AgentShareOwnershipClaimResult {
        throw AgentShareError(code: "source_unsupported")
    }

    func previewCreate(_ policy: AgentShareCreatePolicy) async throws -> AgentSharePreview {
        struct Payload: Encodable {
            let operation = "create"
            let snapshotID: String
            let snapshotVersion: String
            let selection: AgentShareSelection
            let includeFuture: Bool
            let showTools: Bool
            let expiresInDays: AgentShareLifetime

            enum CodingKeys: String, CodingKey {
                case operation
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case expiresInDays = "expires_in_days"
            }
        }
        let body = try executor.encodeBody(Payload(
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            expiresInDays: policy.expiresInDays
        ))
        return try await executor.perform(
            "POST",
            path: "\(conversationPath)/share-preview",
            query: ["limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            body: body,
            as: AgentSharePreview.self
        )
    }

    func previewUpdate(_ policy: AgentShareUpdatePolicy, shareID: String) async throws -> AgentSharePreview {
        struct Payload: Encodable {
            let operation = "update"
            let shareID: String
            let expectedRevision: Int64
            let expectedContentVersion: Int64?
            let snapshotID: String?
            let snapshotVersion: String?
            let selection: AgentShareSelection?
            let includeFuture: Bool?
            let showTools: Bool?
            let expiresAt: String?

            enum CodingKeys: String, CodingKey {
                case operation
                case shareID = "share_id"
                case expectedRevision = "expected_revision"
                case expectedContentVersion = "expected_content_version"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case expiresAt = "expires_at"
            }
        }
        let body = try executor.encodeBody(Payload(
            shareID: shareID,
            expectedRevision: policy.expectedRevision,
            expectedContentVersion: policy.expectedContentVersion,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            expiresAt: policy.expiresAt
        ))
        return try await executor.perform(
            "POST",
            path: "\(conversationPath)/share-preview",
            query: ["limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            body: body,
            as: AgentSharePreview.self
        )
    }

    func previewPage(previewID: String, cursor: String) async throws -> AgentSharePreview {
        try await executor.perform(
            "GET",
            path: "\(conversationPath)/share-preview/\(encodeSegment(previewID))",
            query: ["cursor": cursor, "limit": AgentSharingHTTPExecutor.pageLimit, "order": "desc"],
            as: AgentSharePreview.self
        )
    }

    func create(_ policy: AgentShareCreatePolicy, acknowledgement: AgentShareAcknowledgement?, clientRequestID: String) async throws -> AgentShareCreateResponse {
        struct Payload: Encodable {
            let clientRequestID: String
            let machine: String
            let sessionID: String
            let snapshotID: String
            let snapshotVersion: String
            let selection: AgentShareSelection
            let includeFuture: Bool
            let showTools: Bool
            let openAt: AgentShareOpenAt
            let expiresInDays: AgentShareLifetime
            let acknowledgement: AgentShareAcknowledgement?

            enum CodingKeys: String, CodingKey {
                case clientRequestID = "client_request_id"
                case machine
                case sessionID = "session_id"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case openAt = "open_at"
                case expiresInDays = "expires_in_days"
                case acknowledgement
            }
        }
        let body = try executor.encodeBody(Payload(
            clientRequestID: clientRequestID,
            machine: machineID,
            sessionID: sessionID,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            openAt: policy.openAt,
            expiresInDays: policy.expiresInDays,
            acknowledgement: acknowledgement
        ))
        return try await executor.perform("POST", path: sharesBase, body: body, as: AgentShareCreateResponse.self)
    }

    func list() async throws -> AgentShareListResponse {
        try await executor.perform("GET", path: sharesBase, query: ["machine": machineID, "session_id": sessionID], as: AgentShareListResponse.self)
    }

    func get(shareID: String) async throws -> AgentShareDetailResponse {
        try await executor.perform("GET", path: "\(sharesBase)/\(encodeSegment(shareID))", as: AgentShareDetailResponse.self)
    }

    func messages(shareID: String, cursor: String?) async throws -> AgentShareMessagePage {
        var query = ["limit": AgentSharingHTTPExecutor.pageLimit]
        if let cursor, !cursor.isEmpty { query["cursor"] = cursor }
        return try await executor.perform("GET", path: "\(sharesBase)/\(encodeSegment(shareID))/messages", query: query, as: AgentShareMessagePage.self)
    }

    func update(shareID: String, policy: AgentShareUpdatePolicy, acknowledgement: AgentShareAcknowledgement?) async throws -> AgentShareUpdateResponse {
        struct Payload: Encodable {
            let expectedRevision: Int64
            let expectedContentVersion: Int64?
            let snapshotID: String?
            let snapshotVersion: String?
            let selection: AgentShareSelection?
            let removeMessageIDs: [String]?
            let includeFuture: Bool?
            let showTools: Bool?
            let openAt: AgentShareOpenAt?
            let expiresAt: String?
            let acknowledgement: AgentShareAcknowledgement?

            enum CodingKeys: String, CodingKey {
                case expectedRevision = "expected_revision"
                case expectedContentVersion = "expected_content_version"
                case snapshotID = "snapshot_id"
                case snapshotVersion = "snapshot_version"
                case selection
                case removeMessageIDs = "remove_message_ids"
                case includeFuture = "include_future"
                case showTools = "show_tools"
                case openAt = "open_at"
                case expiresAt = "expires_at"
                case acknowledgement
            }
        }
        let body = try executor.encodeBody(Payload(
            expectedRevision: policy.expectedRevision,
            expectedContentVersion: policy.expectedContentVersion,
            snapshotID: policy.snapshotID,
            snapshotVersion: policy.snapshotVersion,
            selection: policy.selection,
            removeMessageIDs: policy.removeMessageIDs,
            includeFuture: policy.includeFuture,
            showTools: policy.showTools,
            openAt: policy.openAt,
            expiresAt: policy.expiresAt,
            acknowledgement: acknowledgement
        ))
        return try await executor.perform("PATCH", path: "\(sharesBase)/\(encodeSegment(shareID))", body: body, as: AgentShareUpdateResponse.self)
    }

    func issueLink(shareID: String) async throws -> AgentShareIssueLinkResponse {
        try await executor.perform(
            "POST",
            path: "\(sharesBase)/\(encodeSegment(shareID))/link",
            body: Data("{}".utf8),
            missingRouteCode: "route_not_found",
            as: AgentShareIssueLinkResponse.self
        )
    }

    func revoke(shareID: String, expectedRevision: Int64) async throws -> AgentShareRevokeResponse {
        struct Payload: Encodable {
            let expectedRevision: Int64
            enum CodingKeys: String, CodingKey { case expectedRevision = "expected_revision" }
        }
        let body = try executor.encodeBody(Payload(expectedRevision: expectedRevision))
        return try await executor.perform("DELETE", path: "\(sharesBase)/\(encodeSegment(shareID))", body: body, as: AgentShareRevokeResponse.self)
    }
}
