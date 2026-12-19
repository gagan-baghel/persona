package persona.android.di

import android.app.Application
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellManager
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import java.io.File

/**
 * Verifies the production Hilt DI binding for the optional privileged shell layer:
 * [PhoneControlShellModule] provides a singleton [PrivilegedShellManager] backed by
 * [persona.platform.phonetools.control.shell.PrivilegedShellRegistry] (never [PrivilegedShellController.NoOp]),
 * [persona.android.ui.AppServices] injects and forwards it into [persona.platform.phonetools.PhoneToolsRuntime],
 * and the bound production instance starts completely dormant by default.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PhoneControlShellWiringTest {
    private val repoRoot: File = generateSequence(File(".").canonicalFile) { it.parentFile }
        .first { File(it, "android/app/src/main/java/persona/android/di/PhoneControlShellModule.kt").isFile }

    private fun read(relative: String): String = File(repoRoot, relative).readText()

    @Test
    fun hiltModuleDeclaresSingletonProductionBinding() {
        val module = read("android/app/src/main/java/persona/android/di/PhoneControlShellModule.kt")
        assertTrue(module.contains("@Module"))
        assertTrue(module.contains("@InstallIn(SingletonComponent::class)"))
        assertTrue(module.contains("@Provides"))
        assertTrue(module.contains("@Singleton"))
        assertTrue(module.contains("fun privilegedShellController(application: Application): PrivilegedShellController"))
        assertTrue(module.contains("PrivilegedShellRegistry.get(application)"))
    }

    @Test
    fun appServicesInjectsAndForwardsPrivilegedShellToPhoneToolsRuntime() {
        val services = read("android/app/src/main/java/persona/android/ui/AppServices.kt")
        assertTrue(services.contains("private val privilegedShell: PrivilegedShellController"))
        assertTrue(services.contains("privilegedShell = privilegedShell"))
    }

    @Test
    fun productionProviderReturnsDormantSingletonManager() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val first = PhoneControlShellModule.privilegedShellController(app)
        val second = PhoneControlShellModule.privilegedShellController(app)

        assertTrue("production binding must return PrivilegedShellManager", first is PrivilegedShellManager)
        assertSame("Hilt provider and registry must return the same singleton instance", first, second)
        assertFalse("production binding must start dormant", first.isActive)
        assertFalse("production binding must not report ready while dormant", first.isReady)
        assertEquals(PrivilegedShellStatus.NotConfigured, first.state.value.status)
        assertEquals(null, first.activeShell())
        first.releaseAllDisplays()
    }

    @Test
    fun aidlAndShellServicesPreserveTransactionsAndExposeHandoff() {
        val aidl = read("android/platform/phonetools/src/main/aidl/persona/platform/phonetools/control/shell/IPhoneControlShell.aidl")
        assertTrue(aidl.contains("boolean injectText(int displayId, String text) = 13;"))
        assertTrue(aidl.contains("boolean moveTaskToDefaultDisplay(int displayId) = 14;"))

        val shizuku = read("android/platform/phonetools/src/main/kotlin/persona/platform/phonetools/control/shell/ShizukuPhoneControlService.kt")
        assertTrue(shizuku.contains("override fun moveTaskToDefaultDisplay(displayId: Int): Boolean"))
    }
}
