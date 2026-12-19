#if os(iOS)
import LocalAuthentication

nonisolated enum WebBundleBiometricResult: Sendable { case verified, unavailable }

nonisolated enum WebBundleBiometricError: Error {
    case unavailable, cancelled, failed

    var message: String {
        switch self {
        case .unavailable: String(localized: "This action requires Face ID or Touch ID. Check your device settings.")
        case .cancelled: String(localized: "Verification cancelled. The action was stopped.")
        case .failed: String(localized: "Face ID or Touch ID couldn’t verify you. Try the action again.")
        }
    }
}

typealias WebBundleBiometricCheck = @MainActor (String) async throws -> WebBundleBiometricResult

actor WebBundleBiometrics {
    static func verify(_ reason: String) async throws -> WebBundleBiometricResult {
        let attempt = WebBundleBiometrics()
        return try await withTaskCancellationHandler {
            try await attempt.evaluate(reason)
        } onCancel: {
            Task { await attempt.invalidate() }
        }
    }

    private let context = LAContext()

    private func invalidate() { context.invalidate() }

    private func evaluate(_ reason: String) async throws -> WebBundleBiometricResult {
        try Task.checkCancellation()
        context.localizedFallbackTitle = ""
        let policy = LAPolicy.deviceOwnerAuthenticationWithBiometrics
        var error: NSError?
        guard context.canEvaluatePolicy(policy, error: &error) else {
            switch (error as? LAError)?.code {
            case .biometryNotAvailable, .biometryNotEnrolled, .passcodeNotSet: return .unavailable
            default: throw WebBundleBiometricError.failed
            }
        }
        return try await withCheckedThrowingContinuation { result in
            context.evaluatePolicy(policy, localizedReason: reason) { @Sendable success, error in
                if success { result.resume(returning: .verified) }
                else if (error as? LAError)?.code == .userCancel {
                    result.resume(throwing: WebBundleBiometricError.cancelled)
                } else {
                    result.resume(throwing: WebBundleBiometricError.failed)
                }
            }
        }
    }
}
#endif
