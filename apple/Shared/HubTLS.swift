import CryptoKit
import Foundation
import os
import PersonaWire
import Security

/// A trusted pairing code's SHA-256 of the hub leaf certificate's DER SubjectPublicKeyInfo.
nonisolated final class HubTLSPin: Codable, Hashable, Sendable {
    private let digest: Data
    private let cachedSession = OSAllocatedUnfairLock<URLSession?>(initialState: nil)

    convenience init?(_ fingerprint: String) {
        guard let digest = Self.decode(fingerprint) else { return nil }
        self.init(digest: digest)
    }

    private init(digest: Data) { self.digest = digest }

    private static func decode(_ fingerprint: String) -> Data? {
        let bytes = fingerprint.utf8
        guard bytes.count == 43, bytes.allSatisfy({
            (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95
        }), let digest = Data(base64Encoded: fingerprint.replacingOccurrences(of: "-", with: "+")
            .replacingOccurrences(of: "_", with: "/") + "="), digest.count == 32 else { return nil }
        return digest
    }

    convenience init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let fingerprint = try container.decode(String.self)
        guard let digest = Self.decode(fingerprint) else {
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Invalid hub TLS fingerprint")
        }
        self.init(digest: digest)
    }

    func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(digest.base64EncodedString().replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: ""))
    }

    static func == (lhs: HubTLSPin, rhs: HubTLSPin) -> Bool { lhs.digest == rhs.digest }
    func hash(into hasher: inout Hasher) { hasher.combine(digest) }

    /// Keep pinned TLS connections out of the system-trust connection pool.
    var session: URLSession {
        cachedSession.withLock {
            if let session = $0 { return session }
            let configuration = URLSessionConfiguration.ephemeral
            configuration.urlCache = nil
            let session = URLSession(configuration: configuration, delegate: HubPinTrust(digest), delegateQueue: nil)
            $0 = session
            return session
        }
    }

    deinit { cachedSession.withLock { $0 }?.finishTasksAndInvalidate() }

    /// Read the encoded SPKI directly so the fingerprint has the certificate's algorithm identifier and key bytes.
    static func fingerprint(of certificate: Data) -> Data? {
        var offset = certificate.startIndex
        guard let outer = readDER(certificate, offset: &offset, end: certificate.endIndex), outer.tag == 0x30 else { return nil }
        offset = outer.body.lowerBound
        guard let tbs = readDER(certificate, offset: &offset, end: outer.body.upperBound), tbs.tag == 0x30 else { return nil }
        offset = tbs.body.lowerBound
        let end = tbs.body.upperBound
        if offset < end && certificate[offset] == 0xa0, readDER(certificate, offset: &offset, end: end) == nil { return nil }
        // Serial number, signature algorithm, issuer, validity, subject, then SubjectPublicKeyInfo (RFC 5280).
        for _ in 0..<5 {
            guard readDER(certificate, offset: &offset, end: end) != nil else { return nil }
        }
        let start = offset
        guard let spki = readDER(certificate, offset: &offset, end: end), spki.tag == 0x30 else { return nil }
        return Data(SHA256.hash(data: certificate[start..<offset]))
    }

    private static func readDER(_ data: Data, offset: inout Int, end: Int) -> (tag: UInt8, body: Range<Int>)? {
        guard end - offset >= 2 else { return nil }
        let tag = data[offset]
        let first = Int(data[offset + 1])
        offset += 2
        var size = first
        if first >= 128 {
            let count = first - 128
            guard (1...4).contains(count), count <= end - offset else { return nil }
            size = 0
            for _ in 0..<count {
                size = (size << 8) | Int(data[offset])
                offset += 1
            }
        }
        guard size <= end - offset else { return nil }
        let start = offset
        offset += size
        return (tag, start..<offset)
    }
}

nonisolated class HubOriginRedirects: HubRedirects, @unchecked Sendable {
    static let strict = HubOriginRedirects(sameOriginOnly: true)
    private let sameOriginOnly: Bool

    init(sameOriginOnly: Bool) { self.sameOriginOnly = sameOriginOnly }

    override func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                             newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        guard !sameOriginOnly || CloudflareAccess.sameOrigin(request.url, task.originalRequest?.url) else {
            completionHandler(nil)
            return
        }
        super.urlSession(session, task: task, willPerformHTTPRedirection: response, newRequest: request, completionHandler: completionHandler)
    }
}

private nonisolated final class HubPinTrust: HubOriginRedirects, @unchecked Sendable {
    private let digest: Data

    init(_ digest: Data) {
        self.digest = digest
        super.init(sameOriginOnly: true)
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        guard let trust = challenge.protectionSpace.serverTrust,
              let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first,
              HubTLSPin.fingerprint(of: SecCertificateCopyData(leaf) as Data) == digest else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}
