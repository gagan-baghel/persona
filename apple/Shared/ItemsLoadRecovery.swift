import Foundation

// Pure classification and bounded retry scheduling policy for `GET /items` load errors (#22336).
// Mirrors `web/src/views/chat/useTranscript.ts` (`classifyItemsError`, `ITEMS_AUTO_RETRY_DELAYS_MS`) and
// `web/src/views/chat/ItemsLoadErrorNotice.tsx`.

/// Semantic category for a transcript `/items` load failure shown in the pinned error banner.
nonisolated enum ItemsLoadErrorKind: String, Equatable, Sendable {
    case timeout
    case failed
    case unavailable
}

/// Pure classification result for an `/items` request error.
nonisolated struct ItemsLoadFailure: Equatable, Sendable {
    var kind: ItemsLoadErrorKind
    var retryable: Bool
    /// Detail message displayed beneath the headline when distinct (e.g. a server sentence); nil when the headline alone
    /// already explains a timeout or network error.
    var detail: String?
    /// Localized summary suitable for `ChatStore.error` (preserving server sentences for tests and accessibility).
    var summary: String
}

/// Bounded retry delays for retryable `/items` errors (`2s -> 5s -> 10s`, max 3 automatic retries).
nonisolated enum ItemsAutoRetryPolicy {
    static let delaysSeconds: [TimeInterval] = [2, 5, 10]
    static var maxAttempts: Int { delaysSeconds.count }

    /// Returns the delay before the next automatic retry for zero-based `attempt`, or nil once exhausted.
    static func delay(forAttempt attempt: Int) -> TimeInterval? {
        guard attempt >= 0, attempt < delaysSeconds.count else { return nil }
        return delaysSeconds[attempt]
    }
}

nonisolated enum ItemsLoadErrorClassifier {
    private static let nonRetryableCodes: Set<String> = [
        "not_found",
        "not_loaded",
        "conversation_deleted",
        "assistant_offline",
        "agent_stopped",
        "forbidden",
        "unauthorized",
    ]

    /// Classifies an `/items` fetch error. Returns nil for cancellations, which must never surface as load failures.
    static func classify(_ error: Error) -> ItemsLoadFailure? {
        if error.isCancellation { return nil }
        if let api = error as? APIError {
            return classifyAPIError(status: api.status, code: api.code, message: api.localizedDescription, rawMessage: api.message)
        }
        if error.isTimeout {
            let headline = Self.headline(for: .timeout)
            return ItemsLoadFailure(kind: .timeout, retryable: true, detail: nil, summary: headline)
        }
        if error.isOffline {
            let headline = Self.headline(for: .failed)
            return ItemsLoadFailure(kind: .failed, retryable: true, detail: nil, summary: headline)
        }
        let message = error.localizedDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        let headline = Self.headline(for: .failed)
        return ItemsLoadFailure(
            kind: .failed,
            retryable: true,
            detail: message.isEmpty || message == headline ? nil : message,
            summary: message.isEmpty ? headline : message
        )
    }

    static func classifyAPIError(status: Int, code: String?, message: String, rawMessage: String? = nil) -> ItemsLoadFailure {
        let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawLower = (rawMessage ?? message).lowercased()
        let normalizedCode = code?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()

        if status == 408 || status == 504 || normalizedCode == "timeout" || APIError.isTimeoutText(rawLower) {
            let headline = Self.headline(for: .timeout)
            return ItemsLoadFailure(kind: .timeout, retryable: true, detail: nil, summary: headline)
        }
        if let normalizedCode, nonRetryableCodes.contains(normalizedCode) {
            let headline = Self.headline(for: .unavailable)
            return ItemsLoadFailure(
                kind: .unavailable,
                retryable: false,
                detail: trimmed.isEmpty || trimmed == headline ? nil : trimmed,
                summary: trimmed.isEmpty ? headline : trimmed
            )
        }
        if status == 401 || status == 403 || status == 404 || status == 409 || status == 410 || (400..<500).contains(status) && status != 429 {
            let headline = Self.headline(for: .unavailable)
            return ItemsLoadFailure(
                kind: .unavailable,
                retryable: false,
                detail: trimmed.isEmpty || trimmed == headline ? nil : trimmed,
                summary: trimmed.isEmpty ? headline : trimmed
            )
        }
        // Network-less status 0, 429 rate-limit, and 5xx server failures are retryable.
        let headline = Self.headline(for: .failed)
        return ItemsLoadFailure(
            kind: .failed,
            retryable: true,
            detail: trimmed.isEmpty || trimmed == headline ? nil : trimmed,
            summary: trimmed.isEmpty ? headline : trimmed
        )
    }

    static func headline(for kind: ItemsLoadErrorKind) -> String {
        switch kind {
        case .timeout:
            String(localized: "Chat history timed out. Your messages weren't lost.")
        case .failed:
            String(localized: "Couldn't load chat history.")
        case .unavailable:
            String(localized: "Chat history is unavailable right now.")
        }
    }
}
