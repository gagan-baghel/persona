package persona.feature.inbox

import android.content.ActivityNotFoundException
import android.content.Intent
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.inbox.LarkApps

/** Links a web page hands to other apps: the intent's safety, what starts, and where the page goes when nothing does. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class WebAppHandoffTest {
    private val own = "com.example.persona"
    private val larkLogin = "lark://applink.feishu.cn/client/passport/login?code=1"
    private val fallback = "https://example.com/download"
    private val larkIntent = "intent://client/passport/login#Intent;scheme=lark;package=com.ss.android.lark;" +
        "S.browser_fallback_url=https%3A%2F%2Fexample.com%2Fdownload;end"

    @Test fun anIntentLinkIsMadeSafe() {
        val link = "intent://client/passport/login#Intent;scheme=lark;package=com.ss.android.lark;" +
            "component=com.ss.android.lark/.Internal;launchFlags=0x43;SEL;action=android.intent.action.MAIN;end"
        val intent = requireNotNull(webAppIntent(link, own))
        assertNull(intent.component)
        assertNull(intent.selector)
        assertNull(intent.clipData)
        assertTrue(intent.hasCategory(Intent.CATEGORY_BROWSABLE))
        assertEquals(0, intent.flags and (Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION))
        assertEquals("lark", intent.data?.scheme)
        assertEquals(LarkApps.FEISHU, intent.`package`)
    }

    @Test fun anAppSchemeIsAViewIntent() {
        val intent = requireNotNull(webAppIntent(larkLogin, own))
        assertEquals(Intent.ACTION_VIEW, intent.action)
        assertEquals(larkLogin, intent.dataString)
        assertNull(intent.component)
        assertTrue(intent.hasCategory(Intent.CATEGORY_BROWSABLE))
    }

    @Test fun unsafeIntentsAreDropped() {
        for (link in listOf(
            "intent://x#Intent;scheme=javascript;end", "intent://x#Intent;scheme=file;end", "intent://x#Intent;scheme=content;end",
            "intent://x#Intent;scheme=persona;end", "intent://x#Intent;scheme=lark;package=$own;end",
            "javascript:alert(1)", "file:///sdcard/x", "content://x", "persona://tab/inbox", "https://example.com",
        )) assertNull(link, webAppIntent(link, own))
    }

    @Test fun browserFallbackIsOnlyAnHttpPage() {
        assertEquals(fallback, webBrowserFallback(larkIntent))
        assertNull(webBrowserFallback("intent://x#Intent;scheme=lark;S.browser_fallback_url=javascript%3Aalert(1);end"))
        assertNull(webBrowserFallback("intent://x#Intent;scheme=lark;S.browser_fallback_url=file%3A%2F%2F%2Fx;end"))
        assertNull(webBrowserFallback("intent://x#Intent;scheme=lark;end"))
        assertNull(webBrowserFallback(larkLogin))
    }

    @Test fun pagesLoadAndRefusedLinksStayWithoutStartingAnything() {
        val started = mutableListOf<Intent>()
        assertEquals(WebHandoff.Load, handOffWebNavigation("https://example.com/login", own, { true }) { started += it })
        for (link in listOf("javascript:alert(1)", "file:///x", "content://x", "data:text/html,x", "persona://tab/inbox"))
            assertEquals(link, WebHandoff.Stay, handOffWebNavigation(link, own, { true }) { started += it })
        assertTrue(started.isEmpty())
    }

    @Test fun anAppLinkGoesToTheSystem() {
        val started = mutableListOf<Intent>()
        assertEquals(WebHandoff.Started, handOffWebNavigation(larkLogin, own, { false }) { started += it })
        assertEquals(larkLogin, started.single().dataString)
    }

    @Test fun withNoAppAnIntentFallsBackToItsPageElseStays() {
        val none: (Intent) -> Unit = { throw ActivityNotFoundException() }
        assertEquals(WebHandoff.Fallback(fallback), handOffWebNavigation(larkIntent, own, { false }, none))
        assertEquals(WebHandoff.Stay, handOffWebNavigation(larkLogin, own, { false }, none))
        assertEquals(WebHandoff.Stay, handOffWebNavigation("intent://x#Intent;scheme=lark;end", own, { false }, none))
    }

    @Test fun aFeishuAppLinkOpensTheInstalledAppElseLoadsAsAPage() {
        val applink = "https://applink.feishu.cn/client/passport/login?x=1"
        val started = mutableListOf<Intent>()
        assertEquals(WebHandoff.Load, handOffWebNavigation(applink, own, { false }) { started += it })
        assertTrue(started.isEmpty())
        assertEquals(WebHandoff.Started, handOffWebNavigation(applink, own, { it == LarkApps.FEISHU }) { started += it })
        assertEquals(LarkApps.FEISHU, started.single().`package`)
        assertFalse(started.single().dataString.isNullOrEmpty())
    }
}
