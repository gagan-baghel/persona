import CryptoKit
import Foundation
import PersonaWire
import Security

/// The hub certificate's pin: SHA-256 of its SubjectPublicKeyInfo DER, base64url without padding (the `fp` of a pairing
/// link). The hub's certificate key is P-256 (server/internal/hub/tlscert.go), whose SPKI is a fixed prefix and the
/// uncompressed point, so no ASN.1 parsing is needed; any other key type does not match.
public struct HubPin: Equatable, Hashable, Codable, Sendable {
    public let digest: Data

    static let p256Prefix = Data([0x30, 0x59, 0x30, 0x13, 0x06, 0x07, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01, 0x06, 0x08,
                                  0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07, 0x03, 0x42, 0x00])

    public init?(base64URL: String) {
        var s = base64URL.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        while s.count % 4 != 0 { s += "=" }
        guard let data = Data(base64Encoded: s), data.count == 32 else { return nil }
        digest = data
    }

    public init(digest: Data) { self.digest = digest }

    public var base64URL: String {
        digest.base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// The pin of an uncompressed P-256 public key (65 bytes starting 0x04); nil for anything else.
    public static func p256(rawPublicKey: Data) -> HubPin? {
        guard rawPublicKey.count == 65, rawPublicKey.first == 0x04 else { return nil }
        return HubPin(digest: Data(SHA256.hash(data: p256Prefix + rawPublicKey)))
    }

    /// The pin of the leaf certificate a server presented.
    public static func leaf(of trust: SecTrust) -> HubPin? {
        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate], let leaf = chain.first,
              let key = SecCertificateCopyKey(leaf), let raw = SecKeyCopyExternalRepresentation(key, nil) as Data? else { return nil }
        return p256(rawPublicKey: raw)
    }

    public func matches(_ trust: SecTrust) -> Bool { HubPin.leaf(of: trust) == self }
}

/// URLSession delegate that accepts a server only when its leaf key matches the pin. The hub's certificate is self-signed,
/// so the pin replaces the system's chain evaluation for that one hub; without a pin the default handling applies.
/// Every request of the sessions it serves (REST and the event socket) carries the device token in `Authorization`, so
/// a redirect is followed only within the origin the request was sent to (`redirect(_:from:)`).
public final class PinnedSessionDelegate: NSObject, URLSessionDelegate, URLSessionTaskDelegate {
    public let pin: HubPin?

    public init(pin: HubPin?) { self.pin = pin }

    public func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                           newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(Self.redirect(request, from: task.originalRequest))
    }

    /// The redirect to follow, nil to stop at the redirect's own answer: only to the same origin (scheme, host and port,
    /// a WebSocket's scheme as http / https), never to Cloudflare Access's login. Another origin would get the device
    /// token with the request. The rule of the iOS app's `HubOriginRedirects.strict`, on PersonaWire's `CloudflareAccess`.
    static func redirect(_ next: URLRequest, from original: URLRequest?) -> URLRequest? {
        guard CloudflareAccess.sameOrigin(next.url, original?.url) else { return nil }
        return CloudflareAccess.follow(next, from: original)
    }

    public func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                           completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        decide(challenge, completionHandler)
    }

    public func urlSession(_ session: URLSession, task: URLSessionTask, didReceive challenge: URLAuthenticationChallenge,
                           completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        decide(challenge, completionHandler)
    }

    private func decide(_ challenge: URLAuthenticationChallenge,
                        _ completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        guard let pin else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        if pin.matches(trust) {
            completionHandler(.useCredential, URLCredential(trust: trust))
        } else {
            completionHandler(.cancelAuthenticationChallenge, nil)
        }
    }
}
