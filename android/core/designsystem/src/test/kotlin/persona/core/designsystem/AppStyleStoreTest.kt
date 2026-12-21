package persona.core.designsystem

import android.content.Context
import android.os.Build
import android.os.PowerManager
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.util.ReflectionHelpers

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AppStyleStoreTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val preferences get() = context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)

    @Before fun clearPreferences() {
        preferences.edit().clear().commit()
    }

    @After fun resetThrottle() {
        preferences.edit().clear().commit()
        reopen()
    }

    @Test fun nativeTerminalDefaultsOffAndPersistsBothChoices() {
        val store = reopen()
        assertEquals(false, store.terminalNativeVt.value)

        store.setTerminalNativeVt(true)
        assertEquals(true, store.terminalNativeVt.value)
        val restored = reopen()
        assertEquals(true, restored.terminalNativeVt.value)

        restored.setTerminalNativeVt(false)
        assertEquals(false, restored.terminalNativeVt.value)
        assertEquals(false, reopen().terminalNativeVt.value)
    }

    @Test fun nativeTerminalAndNativeInboxAreIndependent() {
        val store = reopen()
        store.setNativeInboxChats(false)
        store.setTerminalNativeVt(true)

        assertEquals(false, store.nativeInboxChats.value)
        assertEquals(true, store.terminalNativeVt.value)
        assertEquals(false, reopen().nativeInboxChats.value)
        assertEquals(true, reopen().terminalNativeVt.value)
    }

    @Test fun learnedCeilingSurvivesReopeningAndLowersOneStepAtATime() {
        reopen()
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)

        GlassThrottle.lower(GlassLevel.Liquid)
        reopen()
        assertEquals(GlassLevel.Frosted, GlassThrottle.ceiling.value)

        GlassThrottle.lower(GlassLevel.Liquid)
        reopen()
        assertEquals(GlassLevel.Solid, GlassThrottle.ceiling.value)
    }

    @Test fun explicitGlassPreferenceChangesDiscardTheLearnedCeiling() {
        val store = reopen()
        GlassThrottle.lower(GlassLevel.Liquid)

        store.setGlass(GlassPreference.Reduced)
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
        assertEquals(GlassLevel.Solid, store.deviceLevel(store.glass.value))

        val restored = reopen()
        assertEquals(GlassPreference.Reduced, restored.glass.value)
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
        restored.setGlass(GlassPreference.Auto)

        assertEquals(GlassPreference.Auto, reopen().glass.value)
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
    }

    @Test fun explicitlyChoosingAutoAgainLetsTheDeviceReevaluate() {
        val store = reopen()
        GlassThrottle.lower(GlassLevel.Liquid)
        store.setGlass(GlassPreference.Auto)

        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
        reopen()
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
    }

    @Test fun appUpgradeDiscardsTheLearnedCeiling() {
        reopen()
        GlassThrottle.lower(GlassLevel.Liquid)
        val info = shadowOf(context.packageManager).getInternalMutablePackageInfo(context.packageName)
        val previous = info.longVersionCode
        try {
            info.setLongVersionCode(previous + 1)
            reopen()
            assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
        } finally {
            info.setLongVersionCode(previous)
        }

        reopen()
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
    }

    @Test fun androidSdkUpgradeDiscardsTheLearnedCeiling() {
        val previous = Build.VERSION.SDK_INT
        try {
            ReflectionHelpers.setStaticField(Build.VERSION::class.java, "SDK_INT", previous - 1)
            reopen()
            GlassThrottle.lower(GlassLevel.Liquid)

            ReflectionHelpers.setStaticField(Build.VERSION::class.java, "SDK_INT", previous)
            reopen()
            assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
        } finally {
            ReflectionHelpers.setStaticField(Build.VERSION::class.java, "SDK_INT", previous)
        }
    }

    @Test fun reducedAndPowerSaveStaySolidWithoutLearningADowngrade() {
        val store = reopen()
        val power = shadowOf(requireNotNull(context.getSystemService(PowerManager::class.java)))
        val reduced = store.deviceLevel(GlassPreference.Reduced)
        assertEquals(GlassLevel.Solid, reduced)
        GlassThrottle.lower(reduced)

        try {
            power.setIsPowerSaveMode(true)
            val powerSave = store.deviceLevel(GlassPreference.Auto)
            assertEquals(GlassLevel.Solid, powerSave)
            GlassThrottle.lower(powerSave)
        } finally {
            power.setIsPowerSaveMode(false)
        }

        reopen()
        assertEquals(GlassLevel.Liquid, GlassThrottle.ceiling.value)
    }

    @Test fun downgradeStartsFromTheDeviceLevelOnBlurOnlyHardware() {
        reopen()
        GlassThrottle.lower(GlassLevel.Frosted)

        reopen()
        assertEquals(GlassLevel.Solid, GlassThrottle.ceiling.value)
    }

    @Test fun putInTerminalDefaultsOnAndPersistsAcrossRestarts() {
        val first = reopen()
        assertEquals(true, first.putInTerminalEnabled.value)

        first.setPutInTerminalEnabled(false)
        assertEquals(false, first.putInTerminalEnabled.value)

        val second = reopen()
        assertEquals(false, second.putInTerminalEnabled.value)

        second.setPutInTerminalEnabled(true)
        assertEquals(true, second.putInTerminalEnabled.value)

        val third = reopen()
        assertEquals(true, third.putInTerminalEnabled.value)
    }

    @Test fun screenshotBannerDefaultsOff() {
        assertEquals(false, reopen().screenshotBannerEnabled.value)
    }

    @Test fun screenshotBannerIgnoresNonBooleanPreference() {
        preferences.edit().putString("screenshot_banner", "true").commit()
        assertEquals(false, reopen().screenshotBannerEnabled.value)
    }

    @Test fun screenshotBannerPersistsBothChoicesAcrossRestarts() {
        val store = reopen()
        store.setScreenshotBannerEnabled(true)
        assertEquals(true, store.screenshotBannerEnabled.value)
        assertEquals(true, preferences.all["screenshot_banner"])

        val restored = reopen()
        assertEquals(true, restored.screenshotBannerEnabled.value)
        restored.setScreenshotBannerEnabled(false)
        assertEquals(false, restored.screenshotBannerEnabled.value)
        assertEquals(false, preferences.all["screenshot_banner"])
        assertEquals(false, reopen().screenshotBannerEnabled.value)
    }

    @Test fun screenshotBannerSupportRequiresApi34() {
        assertEquals(false, isScreenshotBannerSupported(Build.VERSION_CODES.TIRAMISU))
        assertEquals(true, isScreenshotBannerSupported(Build.VERSION_CODES.UPSIDE_DOWN_CAKE))
        assertEquals(true, isScreenshotBannerSupported(Build.VERSION_CODES.VANILLA_ICE_CREAM))
    }

    private fun reopen() = AppStyleStore(context).apply { restoreGlassThrottle() }
}
