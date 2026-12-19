package persona.feature.settings

import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricManager.Authenticators.BIOMETRIC_WEAK
import android.hardware.biometrics.BiometricPrompt
import android.os.CancellationSignal
import kotlin.coroutines.resume
import kotlinx.coroutines.suspendCancellableCoroutine

internal enum class BiometricOutcome { Verified, Unavailable, Cancelled, Failed }

internal fun interface WebBundleBiometrics {
    suspend fun verify(action: String): BiometricOutcome
}

internal class AndroidWebBundleBiometrics(private val context: Context, private val title: String) : WebBundleBiometrics {
    override suspend fun verify(action: String): BiometricOutcome {
        val manager = context.getSystemService(BiometricManager::class.java)
        if (manager?.canAuthenticate(BIOMETRIC_WEAK) != BiometricManager.BIOMETRIC_SUCCESS) return BiometricOutcome.Unavailable

        return suspendCancellableCoroutine { request ->
            val signal = CancellationSignal()
            request.invokeOnCancellation { signal.cancel() }
            fun finish(outcome: BiometricOutcome) {
                if (request.isActive) request.resume(outcome)
            }
            val prompt = BiometricPrompt.Builder(context)
                .setAllowedAuthenticators(BIOMETRIC_WEAK)
                .setTitle(context.getString(R.string.settings_bundle_verify))
                .setSubtitle(context.getString(R.string.settings_bundle_action, title, action))
                .setNegativeButton(context.getString(android.R.string.cancel), context.mainExecutor) { _, _ -> finish(BiometricOutcome.Cancelled) }
                .build()
            prompt.authenticate(signal, context.mainExecutor, object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    finish(if (result.authenticationType == BiometricPrompt.AUTHENTICATION_RESULT_TYPE_BIOMETRIC) BiometricOutcome.Verified else BiometricOutcome.Failed)
                }

                override fun onAuthenticationFailed() {
                    finish(BiometricOutcome.Failed)
                    signal.cancel()
                }

                override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                    val cancelled = errorCode == BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED || errorCode == BiometricPrompt.BIOMETRIC_ERROR_CANCELED
                    finish(if (cancelled) BiometricOutcome.Cancelled else BiometricOutcome.Failed)
                }
            })
        }
    }
}
