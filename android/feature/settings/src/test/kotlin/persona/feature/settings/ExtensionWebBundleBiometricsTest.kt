package persona.feature.settings

import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Looper
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadow.api.Shadow
import org.robolectric.shadows.ShadowBiometricManager
import org.robolectric.shadows.ShadowBiometricPrompt

@RunWith(AndroidJUnit4::class)
@Config(sdk = [30, 35])
class ExtensionWebBundleBiometricsTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val biometrics = AndroidWebBundleBiometrics(context, "Notes")

    @Test fun missingHardwareOrEnrollmentNeverOpensAPrompt() = runTest {
        val manager = Shadow.extract<ShadowBiometricManager>(context.getSystemService(BiometricManager::class.java))
        for (reason in listOf(BiometricManager.BIOMETRIC_ERROR_NO_HARDWARE, BiometricManager.BIOMETRIC_ERROR_NONE_ENROLLED)) {
            manager.setAuthenticatorType(reason)
            assertEquals(BiometricOutcome.Unavailable, biometrics.verify("share"))
            assertNull(ShadowBiometricPrompt.getCurrentPrompt())
        }
    }

    @Test fun systemPromptExcludesDeviceCredentialsAndStopsOnMismatchOrCancellation() = runTest {
        val mismatch = async(start = CoroutineStart.UNDISPATCHED) { biometrics.verify("share") }
        val prompt = requireNotNull(ShadowBiometricPrompt.getCurrentPrompt())
        assertEquals(BiometricManager.Authenticators.BIOMETRIC_WEAK, prompt.allowedAuthenticators)
        assertTrue(prompt.subtitle.toString().contains("share"))
        ShadowBiometricPrompt.failCurrentSessionOnce()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(BiometricOutcome.Failed, mismatch.await())
        assertNull(ShadowBiometricPrompt.getCurrentPrompt())

        val cancelled = async(start = CoroutineStart.UNDISPATCHED) { biometrics.verify("share") }
        ShadowBiometricPrompt.authenticateCurrentSessionWithError(BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED, "Cancelled")
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(BiometricOutcome.Cancelled, cancelled.await())

        val stopped = async(start = CoroutineStart.UNDISPATCHED) { biometrics.verify("share") }
        assertNotNull(ShadowBiometricPrompt.getCurrentPrompt())
        stopped.cancelAndJoin()
        shadowOf(Looper.getMainLooper()).idle()
        assertNull(ShadowBiometricPrompt.getCurrentPrompt())
    }
}
