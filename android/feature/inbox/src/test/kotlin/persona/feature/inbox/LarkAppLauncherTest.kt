package persona.feature.inbox

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.inbox.LarkApps

/** Feishu links open in the installed Feishu / Lark app; with no such app, or when it refuses them, the caller falls back. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class LarkAppLauncherTest {
    private val minutes = "https://example.feishu.cn/minutes/obcn123"

    @Test fun theIntentViewsTheLinkInTheInstalledApp() {
        val intents = larkAppIntents(minutes) { it == LarkApps.FEISHU }
        assertEquals(2, intents.size)
        val first = intents.first()
        assertEquals(Intent.ACTION_VIEW, first.action)
        assertEquals(minutes, first.dataString)
        assertEquals(LarkApps.FEISHU, first.`package`)
        assertTrue(first.hasCategory(Intent.CATEGORY_BROWSABLE))
        assertTrue(first.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        assertTrue(intents[1].dataString!!.startsWith("https://applink.feishu.cn/client/web_url/open?url="))
        assertTrue(intents.all { it.component == null && it.`package` == LarkApps.FEISHU })
    }

    @Test fun onlyInstalledAppsAreTried() {
        assertEquals(listOf(LarkApps.LARK, LarkApps.LARK), larkAppIntents(minutes) { it == LarkApps.LARK }.map { it.`package` })
    }

    @Test fun notInstalledFallsBackWithoutStartingAnything() {
        var started = 0
        assertFalse(launchLarkApp(minutes, installed = { false }) { started++ })
        assertEquals(0, started)
    }

    @Test fun nonFeishuLinksNeverReachTheApp() {
        var started = 0
        assertFalse(launchLarkApp("https://example.com/minutes/obcn123", installed = { true }) { started++ })
        assertFalse(launchLarkApp("javascript:alert(1)", installed = { true }) { started++ })
        assertEquals(0, started)
    }

    @Test fun aRefusedLinkTriesTheAppLinkThenSucceeds() {
        val tried = mutableListOf<String>()
        assertTrue(launchLarkApp(minutes, installed = { it == LarkApps.FEISHU }) { intent ->
            tried += intent.dataString!!
            if (intent.dataString == minutes) throw ActivityNotFoundException()
        })
        assertEquals(2, tried.size)
    }

    @Test fun everyAppRefusingFallsBack() {
        var started = 0
        assertFalse(launchLarkApp(minutes, installed = { true }) { started++; throw ActivityNotFoundException() })
        assertEquals(4, started)
    }

    @Test fun theContextSeesWhatIsInstalled() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        assertFalse(canLaunchLarkApp(context, minutes))
        assertFalse(launchLarkApp(context, minutes))
        shadowOf(context.packageManager).installPackage(PackageInfo().apply { packageName = LarkApps.FEISHU })
        assertTrue(canLaunchLarkApp(context, minutes))
        assertFalse(canLaunchLarkApp(context, "https://example.com/page"))
    }
}
