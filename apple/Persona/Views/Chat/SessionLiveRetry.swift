import Foundation
import Observation
import PersonaKit

/// The localized, classified retry state derived once per live event, never parsed or formatted in a view body.
nonisolated struct SessionLiveRetryPresentation: Hashable, Sendable {
    var error: APIErrorInfo
    var attempt: Int
    var maxAttempts: Int?
    var attemptText: String

    static func of(_ live: SessionLive?, working: Bool = true, subscribed: Bool = true, lang: String? = nil) -> Self? {
        let locale = lang.map(Locale.init) ?? interfaceTextLocale
        guard working, subscribed, let live, let attempt = live.retryAttempt, attempt > 0,
              let error = APIErrorInfo.parseRetry(live.retryError, locale: locale) else { return nil }
        let maxAttempts = live.retryMax.flatMap { $0 > 0 ? $0 : nil }
        var resource: LocalizedStringResource
        if let maxAttempts {
            resource = "Retrying model request (\(attempt)/\(maxAttempts))"
        } else {
            resource = "Retrying (#\(max(1, attempt - 1))) · \(error.reason)…"
        }
        resource.locale = locale
        let attemptText = String(localized: resource) // perf-ok: resolved once per changed live event, not in a view body
        return Self(error: error, attempt: attempt, maxAttempts: maxAttempts, attemptText: attemptText)
    }
}

/// The running work line's word while Persona's plugin reports a main-loop compaction. It uses the same `session.live`
/// push as the web, and goes when `live` clears.
nonisolated struct SessionLiveCompactionPresentation: Hashable, Sendable {
    var elapsedS: Int?

    static func of(_ live: SessionLive?, subscribed: Bool = true) -> Self? {
        guard subscribed, let live, let verb = live.verb,
              verb.lowercased().hasPrefix("compact") else { return nil }
        return Self(elapsedS: live.elapsedS)
    }
}

/// One chat's retry presentation, observed without redrawing another chat when its attempt changes.
@Observable final class SessionLiveRetryCell {
    var value: SessionLiveRetryPresentation?
    init(_ value: SessionLiveRetryPresentation? = nil) { self.value = value }
}

/// One chat's compaction presentation, observed independently of its retry and transcript.
@Observable final class SessionLiveCompactionCell {
    var value: SessionLiveCompactionPresentation?
    init(_ value: SessionLiveCompactionPresentation? = nil) { self.value = value }
}

nonisolated extension APIErrorInfo {
    /// A live retry has the final answer's error without its "API Error:" prefix. Normalize that new input shape only,
    /// preserve the observed text as the detail, and leave final-answer parsing unchanged.
    static func parseRetry(_ text: String?, locale: Locale = interfaceTextLocale) -> APIErrorInfo? {
        guard let raw = text?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        let normalized = raw.hasPrefix("API Error:") ? raw : raw == "API Error" ? "API Error:" : "API Error: \(raw)"
        guard var info = parse(normalized) else { return nil }
        if info.status == nil, raw.contains(/(?i)\beof\b|connection reset|broken pipe/),
           !raw.contains(/(?i)time(?:d )?out/) {
            var reason: LocalizedStringResource = "The connection to the model service dropped"
            reason.locale = locale
            info.reason = String(localized: reason)
            info.transient = true
        }
        info.raw = raw
        return info
    }
}
