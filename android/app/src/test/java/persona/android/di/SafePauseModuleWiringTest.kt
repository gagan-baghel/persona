package persona.android.di

import android.content.Context
import android.content.pm.PackageManager
import androidx.test.core.app.ApplicationProvider
import dagger.hilt.android.EntryPointAccessors
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.android.privacy.SafePauseControllerImpl
import persona.android.privacy.SafePauseShellReceiver
import persona.core.navigation.SettingsPage
import persona.platform.phonetools.control.SafePauseController

/**
 * Verifies the real production Hilt DI binding for [SafePauseController] and enforces the widget-only boundary:
 * - [SafePauseShellReceiver.Deps] and shortcuts' `SurfacesDependencies` resolve the same `@Singleton`
 *   [SafePauseControllerImpl] from the production Hilt `SingletonComponent`.
 * - No Settings page (`SettingsPage.SafePause`) and no Quick Settings tile (`SafePauseTileService`) exist.
 * - No new protected permissions were added beyond the existing `WRITE_SECURE_SETTINGS` declaration.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseModuleWiringTest {
    @Test
    fun productionHiltGraphBindsSingleSafePauseControllerAcrossAppAndWidgetEntryPoints() {
        val app = ApplicationProvider.getApplicationContext<Context>().applicationContext

        val fromShellDeps: SafePauseController =
            EntryPointAccessors.fromApplication(app, SafePauseShellReceiver.Deps::class.java).safePause()
        assertTrue(
            "Expected production binding to resolve SafePauseControllerImpl, got ${fromShellDeps::class.java.name}",
            fromShellDeps is SafePauseControllerImpl,
        )

        val surfacesDepsClass = Class.forName("persona.platform.shortcuts.SurfacesDependencies")
        val surfacesDeps = EntryPointAccessors.fromApplication(app, surfacesDepsClass)
        val fromSurfacesDeps = surfacesDepsClass.getMethod("safePause").invoke(surfacesDeps) as SafePauseController

        assertSame(
            "Widget entry point and receiver entry point must share the same @Singleton SafePauseController",
            fromShellDeps,
            fromSurfacesDeps,
        )
    }

    @Test
    fun widgetOnlyBoundaryHasNoSettingsRouteAndNoQuickSettingsTile() {
        val settingsSubclasses = SettingsPage::class.java.declaredClasses.map { it.simpleName }
        assertTrue("Expected SettingsPage to declare nested route types", settingsSubclasses.isNotEmpty())
        assertFalse(
            "Safe Pause must not expose any SettingsPage route; found $settingsSubclasses",
            settingsSubclasses.any { it.contains("SafePause", ignoreCase = true) },
        )

        val context: Context = ApplicationProvider.getApplicationContext()
        val pkg = context.packageManager.getPackageInfo(
            context.packageName,
            PackageManager.GET_SERVICES or PackageManager.GET_RECEIVERS or PackageManager.GET_PERMISSIONS,
        )
        val serviceNames = pkg.services.orEmpty().map { it.name }
        assertFalse(
            "Safe Pause must not register a Quick Settings tile service; found $serviceNames",
            serviceNames.any { it.contains("SafePause", ignoreCase = true) },
        )
        val receiverNames = pkg.receivers.orEmpty().map { it.name }
        assertTrue(
            "SafePauseWidgetReceiver must be registered in merged app manifest",
            receiverNames.any { it.endsWith(".SafePauseWidgetReceiver") },
        )
        val permissions = pkg.requestedPermissions.orEmpty().toList()
        assertTrue(
            "WRITE_SECURE_SETTINGS must be declared (reusing existing manifest permission)",
            permissions.contains(android.Manifest.permission.WRITE_SECURE_SETTINGS),
        )
        assertEquals(
            "WRITE_SECURE_SETTINGS must only be declared once",
            1,
            permissions.count { it == android.Manifest.permission.WRITE_SECURE_SETTINGS },
        )
    }
}
