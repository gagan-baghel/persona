package persona.core.inbox

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ProtocolCompatibility

/** Where a link an in-app web page navigates to goes: the page, the Feishu app, another app, or nowhere. */
class WebLinksTest {
    @Test fun ordinaryPagesLoadInThePage() {
        for (url in listOf("https://example.com/a", "http://example.com", "HTTPS://EXAMPLE.COM/x",
            "https://example.larkoffice.com/accounts/page/login", "https://example.feishu.cn/docx/token"))
            assertEquals(url, WebLinkKind.Page, webLinkKind(url))
    }

    @Test fun feishuAppLinksGoToTheFeishuApp() {
        for (url in listOf("https://applink.feishu.cn/client/web_url/open?url=x", "https://APPLINK.LARKSUITE.COM/client/chat/open"))
            assertEquals(url, WebLinkKind.LarkAppLink, webLinkKind(url))
    }

    @Test fun otherAppsLinksGoToTheSystem() {
        for (url in listOf("lark://applink.feishu.cn/client/passport/login?x=1", "feishu://client/auth", "LARK://x",
            "intent://auth#Intent;scheme=lark;package=com.ss.android.lark;end", "mailto:me@example.com", "tel:+1555", "market://details?id=x"))
            assertEquals(url, WebLinkKind.App, webLinkKind(url))
    }

    @Test fun dangerousAndOwnLinksNeverOpenFromAPage() {
        val refusedUrls = listOf("javascript:alert(1)", "JavaScript:alert(1)", "file:///sdcard/x", "content://x/y", "data:text/html,x",
            "about:blank", "blob:https://example.com/1", "vbscript:x", "persona://session/a/b",
            "", "nothing", "a b:c", "https://user:@example.com/", "https:///no-host") +
            ProtocolCompatibility.appSchemes.map { "$it://tab/inbox" }
        for (url in refusedUrls)
            assertEquals(url, WebLinkKind.Refused, webLinkKind(url))
    }

    @Test fun intentsMayNotCarryRefusedDataOrTargetThisApp() {
        assertTrue(webIntentAllowed("lark", "com.ss.android.lark", "com.example.persona"))
        assertTrue(webIntentAllowed("https", null, "com.example.persona"))
        assertTrue(webIntentAllowed(null, "com.example.mail", "com.example.persona"))
        val refusedSchemes = listOf("javascript", "FILE", "content", "data", "intent") + ProtocolCompatibility.appSchemes
        for (scheme in refusedSchemes)
            assertFalse(scheme, webIntentAllowed(scheme, null, "com.example.persona"))
        assertFalse(webIntentAllowed("https", "com.example.persona", "com.example.persona"))
    }
}
