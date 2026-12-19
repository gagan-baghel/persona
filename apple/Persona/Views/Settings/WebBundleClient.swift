import CryptoKit
import Foundation
import PersonaWire

/// The list adds two renderer hints to the ordinary generated UIPlace. They are
/// routing information only. The owner endpoint supplies the actual permissions.
nonisolated struct ExtensionSlotCatalog: Decodable, Sendable {
    struct Page: Decodable, Sendable {
        let place: ExtensionUIPlace
        let bundle: ExtensionWebBundle?
        let fallback: String?

        enum CodingKeys: String, CodingKey { case bundle = "web_bundle", fallback = "fallback_ui" }

        init(from decoder: Decoder) throws {
            place = try ExtensionUIPlace(from: decoder)
            let keys = try decoder.container(keyedBy: CodingKeys.self)
            bundle = try keys.decodeIfPresent(ExtensionWebBundle.self, forKey: .bundle)
            fallback = try keys.decodeIfPresent(String.self, forKey: .fallback)
        }
    }
    let ui: [Page]

    static var supported: Bool {
        #if os(iOS) && !targetEnvironment(macCatalyst)
        AssistantHTMLSafety.executionVerified && !ProcessInfo.processInfo.isiOSAppOnMac
        #else
        false
        #endif
    }
}

nonisolated struct WebBundleRoute: Hashable, Sendable {
    let owner: String
    let page: String
    let fallback: String?
}

nonisolated enum WebBundleError: Error {
    case invalid, denied, tooLarge
}

/// The hub issues the one-use OwnerProof to the selected manager. A client
/// supplies only the exact revision and digest the user saw.
nonisolated struct WebBundleIntent: Encodable, Sendable {
    let digest: String
    let pageRevision: String
    enum CodingKeys: String, CodingKey { case digest, pageRevision = "page_revision" }
}

nonisolated struct WebBundleInstance: Encodable, Sendable {
    let intent: WebBundleIntent
    let activationID: String
    let grantID: String
    let backendArtifactDigest: String?

    enum CodingKeys: String, CodingKey {
        case activationID = "activation_id", grantID = "grant_id", backendArtifactDigest = "backend_artifact_digest"
    }
    func encode(to encoder: Encoder) throws {
        try intent.encode(to: encoder)
        var keys = encoder.container(keyedBy: CodingKeys.self)
        try keys.encode(activationID, forKey: .activationID)
        try keys.encode(grantID, forKey: .grantID)
        try keys.encodeIfPresent(backendArtifactDigest, forKey: .backendArtifactDigest)
    }
}

nonisolated struct WebBundleStatus: Decodable, Sendable {
    enum State: String, Decodable { case pending = "reviewed_pending_owner", enabled }
    enum Provenance: String, Decodable {
        case official = "official_signed", thirdParty = "third_party_signed", unsigned
    }
    struct Identity: Decodable, Sendable { let extensionId, pageId, manager: String }
    struct Grant: Decodable, Sendable { let id, digest, pageRevision, grantedAt: String }
    struct Actions: Decodable, Sendable {
        let allowed, confirm, destructive, biometric, biometricOrConfirm: [String]

        init(from decoder: Decoder) throws {
            let value = try decoder.singleValueContainer()
            if let names = try? value.decode([String].self) {
                allowed = names
                confirm = []
                destructive = []
                biometric = []
                biometricOrConfirm = []
            } else {
                let metadata = try value.decode([String: [String]].self)
                allowed = metadata["allowed_actions"] ?? []
                confirm = metadata["confirm_actions"] ?? []
                destructive = metadata["destructive_actions"] ?? []
                biometric = metadata["biometric_actions"] ?? []
                biometricOrConfirm = metadata["biometric_or_confirm_actions"] ?? []
            }
        }

        func verification(for name: String) -> ExtensionWebBundleVerification? {
            if biometric.contains(name) { return .biometric }
            if biometricOrConfirm.contains(name) { return .biometricOrConfirm }
            return nil
        }
    }

    let identity: Identity
    let publisher: String
    let provenance: Provenance
    let tier: ExtensionWebBundleTier
    let entry, digest, pageRevision, activationId: String
    let backendArtifactDigest: String?
    let state: State
    let revoked: Bool?
    let grant: Grant?
    let allowedQueries: [String]?
    let actionContract: Actions?
    let files: [ExtensionWebBundleFile]

    var intent: WebBundleIntent { .init(digest: digest, pageRevision: pageRevision) }

    var instance: WebBundleInstance? {
        guard state == .enabled, revoked != true, let grant, !grant.id.isEmpty, !grant.grantedAt.isEmpty,
              grant.digest == digest, grant.pageRevision == pageRevision,
              tier == .static || backendArtifactDigest?.isEmpty == false else { return nil }
        return WebBundleInstance(intent: intent, activationID: activationId, grantID: grant.id,
                                 backendArtifactDigest: backendArtifactDigest)
    }

    func action(_ name: String) throws -> ExtensionWebBundleActionMetadata {
        guard tier == .privileged, let actions = actionContract, actions.allowed.contains(name) else {
            throw WebBundleError.denied
        }
        return .init(confirm: actions.confirm.contains(name), destructive: actions.destructive.contains(name),
                     verify: actions.verification(for: name))
    }
}

nonisolated enum WebBundleApproval: Sendable {
    case unconfirmed, confirmed, biometric, ownerConfirm
}

nonisolated struct WebBundleCall: Encodable, Sendable {
    let instance: WebBundleInstance
    let params: ExtensionWebBundleValue?
    /// A query has neither gesture nor confirmation fields.
    let approval: WebBundleApproval?
    var payload: [String: String]?

    enum CodingKeys: String, CodingKey { case params, confirmed, payload, userGesture = "user_gesture", verificationMethod = "verification_method" }
    func encode(to encoder: Encoder) throws {
        try instance.encode(to: encoder)
        var keys = encoder.container(keyedBy: CodingKeys.self)
        try keys.encodeIfPresent(params, forKey: .params)
        if let approval {
            try keys.encode(true, forKey: .userGesture)
            try keys.encode(approval != .unconfirmed, forKey: .confirmed)
            switch approval {
            case .biometric: try keys.encode("biometric", forKey: .verificationMethod)
            case .ownerConfirm: try keys.encode("owner_confirm", forKey: .verificationMethod)
            case .unconfirmed, .confirmed: break
            }
            try keys.encodeIfPresent(payload, forKey: .payload)
        }
    }
}

/// Only the receipt is encodable for the guest. The text stays in the native delivery.
nonisolated struct WebBundleCopyDelivery: Sendable {
    let text: String
    let clearAfterSeconds: Int
    let receipt: String

    init(data: Data, ref: String) throws {
        struct Delivery: Decodable {
            let sensitive: Bool
            let text: String
            let clear_after_seconds: Int
            let label, toast: String?
        }
        struct Receipt: Encodable {
            let copied = true
            let protectedCopyApplied = true
            let label, toast: String?
        }
        let value = try JSON.decoder.decode(Delivery.self, from: data)
        guard value.sensitive, (1...4096).contains(value.text.utf8.count),
              (5...300).contains(value.clear_after_seconds) else { throw WebBundleError.invalid }
        for field in [value.label, value.toast].compactMap({ $0 }) {
            guard field.range(of: value.text) == nil, field.range(of: ref) == nil else { throw WebBundleError.invalid }
        }
        text = value.text
        clearAfterSeconds = value.clear_after_seconds
        receipt = String(decoding: try JSON.encoder.encode(Receipt(label: value.label, toast: value.toast)), as: UTF8.self)
    }
}

nonisolated struct WebBundleClient: Sendable {
    let api: APIClient
    let route: WebBundleRoute

    enum Decision: String, Sendable { case authorize, revoke }

    private var ownerPath: String { api.extensionPath("/\(route.owner)/-/web-bundles/\(route.page)") }
    private var runtimePath: String { api.extensionPath("/\(route.owner)/web-bundles/\(route.page)") }

    private func request(_ path: String, query: [String: String] = [:], body: (any Encodable & Sendable)? = nil,
                         limit: Int, boundedStream: Bool = false) async throws -> Data {
        try Task.checkCancellation()
        var transport = api
        transport.session = APIClient.uncachedSession
        let bytes = try await transport.request(body == nil ? "GET" : "POST", path, query: query, body: body,
                                                extraHeaders: ["Cache-Control": "no-store"], followRedirects: false,
                                                maxResponseBytes: boundedStream ? limit : nil)
        try Task.checkCancellation()
        guard bytes.count <= limit else { throw WebBundleError.tooLarge }
        return bytes
    }

    @concurrent func status(deciding decision: Decision? = nil, on previous: WebBundleStatus? = nil) async throws -> WebBundleStatus {
        let path = ownerPath + (decision.map { "/" + $0.rawValue } ?? "")
        let bytes = try await request(path, body: previous?.intent, limit: WebBundleLimits.payloadBytesMost)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let status = try decoder.decode(WebBundleStatus.self, from: bytes)
        guard status.identity.extensionId == route.owner, status.identity.pageId == route.page,
              api.managerID == nil || api.managerID == status.identity.manager,
              ExtensionWebBundleTier.all.contains(status.tier), !status.digest.isEmpty,
              !status.pageRevision.isEmpty, !status.activationId.isEmpty, !status.entry.isEmpty,
              status.state != .enabled || status.instance != nil else { throw WebBundleError.invalid }
        return status
    }

    @concurrent func files(for status: WebBundleStatus) async throws -> WebBundleFiles {
        guard status.instance != nil else { throw WebBundleError.denied }
        let data = try await request(runtimePath + "/payload", query: ["digest": status.digest],
                                     limit: WebBundleLimits.payloadBytesMost)
        return try WebBundleFiles(data: data, status: status)
    }

    private func send(_ call: WebBundleCall, name: String) async throws -> Data {
        let action = call.approval != nil
        let path = runtimePath + (action ? "/actions/" : "/queries/") + name
        let limit = action ? WebBundleLimits.actionBytesMost : WebBundleLimits.queryRequestBytesMost
        guard try JSON.encoder.encode(call).count <= limit else { throw WebBundleError.tooLarge }
        return try await request(path, body: call,
                                 limit: action ? WebBundleLimits.actionBytesMost : WebBundleLimits.queryResponseBytesMost)
    }

    @concurrent func query(_ name: String, params: ExtensionWebBundleValue?, instance: WebBundleInstance) async throws -> String {
        let data = try await send(.init(instance: instance, params: params, approval: nil), name: name)
        let result = try JSON.decoder.decode(ExtensionUIQueryResult.self, from: data)
        return String(decoding: try JSON.encoder.encode(result.data), as: UTF8.self)
    }

    enum ActionResult: Sendable { case guest(String), copy(WebBundleCopyDelivery) }

    @concurrent func invoke(_ name: String, params: ExtensionWebBundleValue?, payload: [String: String]?,
                            approval: WebBundleApproval, instance: WebBundleInstance) async throws -> ActionResult {
        struct CopyRef: Decodable { let ref: String }
        struct Envelope: Decodable { let protected_copy: CopyRef? }
        let data = try await send(.init(instance: instance, params: params, approval: approval, payload: payload), name: name)
        if let copy = try JSON.decoder.decode(Envelope.self, from: data).protected_copy {
            return .copy(try await consumeCopyRef(copy.ref, instance: instance))
        }
        struct Reply: Codable { let toast, state: String?; let data: ExtensionWebBundleValue? }
        let result = try JSON.decoder.decode(Reply.self, from: data)
        return .guest(String(decoding: try JSON.encoder.encode(result), as: UTF8.self))
    }

    @concurrent func consumeCopyRef(_ ref: String, instance: WebBundleInstance) async throws -> WebBundleCopyDelivery {
        guard !ref.isEmpty, ref != ".", ref != "..",
              let segment = ref.addingPercentEncoding(withAllowedCharacters: .alphanumerics),
              try JSON.encoder.encode(instance).count <= 4096 else { throw WebBundleError.invalid }
        let bytes = try await request(runtimePath + "/copy-refs/" + segment + "/consume", body: instance,
                                      limit: WebBundleLimits.actionBytesMost + 6 * 4096, boundedStream: true)
        return try WebBundleCopyDelivery(data: bytes, ref: ref)
    }
}

/// The manager sends one bounded snapshot. Resolve paths only against this
/// immutable in-memory map, never against the app's files or a remote base URL.
nonisolated struct WebBundleFiles: Sendable {
    struct Asset: Sendable { let data: Data; let mime: String }
    struct Payload: Decodable {
        struct Resources: Decodable { let styles, scripts: [String: String]? }
        let digest, revision, entry, html: String
        let resources: Resources?
        let assets: [String: String]
    }

    let entry: String
    let files: [String: Asset]

    init(data: Data, status: WebBundleStatus) throws {
        let page = try JSON.decoder.decode(Payload.self, from: data)
        guard page.digest == status.digest, page.revision == status.pageRevision, page.entry == status.entry,
              status.files.count <= WebBundleLimits.filesMost else { throw WebBundleError.invalid }
        var result: [String: Asset] = [:]
        var total = 0
        for file in status.files {
            let path = file.path
            guard !path.split(separator: "/", omittingEmptySubsequences: false).contains(where: { $0.isEmpty || $0 == "." || $0 == ".." }),
                  result[path] == nil else { throw WebBundleError.invalid }
            let asset: Asset
            if path == page.entry {
                asset = Asset(data: Data(page.html.utf8), mime: "text/html")
            } else if let script = page.resources?.scripts?[path] {
                asset = Asset(data: Data(script.utf8), mime: "text/javascript")
            } else if let style = page.resources?.styles?[path] {
                asset = Asset(data: Data(style.utf8), mime: "text/css")
            } else if let encoded = page.assets[path], encoded.hasPrefix("data:"),
                      let split = encoded.range(of: ";base64,"),
                      let bytes = Data(base64Encoded: String(encoded[split.upperBound...])) {
                let mime = String(encoded[encoded.index(encoded.startIndex, offsetBy: 5)..<split.lowerBound])
                guard ["image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/svg+xml",
                       "font/woff", "font/woff2", "application/json"].contains(mime) else { throw WebBundleError.invalid }
                asset = Asset(data: bytes, mime: mime)
            } else {
                // The payload deliberately omits non-entry HTML documents.
                guard ["htm", "html"].contains((path as NSString).pathExtension.lowercased()) else {
                    throw WebBundleError.invalid
                }
                continue
            }
            total += asset.data.count
            guard total <= WebBundleLimits.pageBytesMost, asset.data.count == file.bytes,
                  SHA256.hash(data: asset.data).map({ String(format: "%02x", $0) }).joined() == file.sha256 else {
                throw WebBundleError.invalid
            }
            result[path] = asset
        }
        guard result[page.entry] != nil else { throw WebBundleError.invalid }
        entry = page.entry
        files = result
    }
}
