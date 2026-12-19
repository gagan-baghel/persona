package persona.core.inbox

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** Which links count as Feishu's, and how each opens in the Feishu / Lark app. */
class LarkAppLinksTest {
    @Test fun feishuDomainsAndTheirSubdomainsAreLarkLinks() {
        for (url in listOf(
            "https://example.feishu.cn/minutes/obcn123", "https://feishu.cn/approval", " https://applink.feishu.cn/client/chat/open?chatId=1 ",
            "https://example.larksuite.com/calendar", "http://example.larkoffice.com/wiki/abc", "https://EXAMPLE.FEISHU.CN/base/x",
        )) assertTrue(url, isLarkUrl(url))
    }

    @Test fun otherLinksAreNot() {
        for (url in listOf(
            "https://example.com/docx/token", "https://feishu.cn.example.com/docx/token", "https://notfeishu.cn/docx/token",
            "https://user:@example.feishu.cn/docx/token", "lark://applink.feishu.cn/client", "javascript:alert(1)", "", "not a url",
        )) assertFalse(url, isLarkUrl(url))
    }

    @Test fun documentsStayDocuments() {
        assertTrue(isLarkDocumentUrl("https://example.feishu.cn/docx/token"))
        assertTrue(isLarkDocumentUrl("https://example.larkoffice.com/wiki/token"))
        assertFalse(isLarkDocumentUrl("https://example.feishu.cn/minutes/obcn123"))
        assertFalse(isLarkDocumentUrl("https://example.com/docx/token"))
    }

    @Test fun feishuLinksTryFeishuFirstThenLark_eachDirectThenThroughWebUrl() {
        val url = "https://example.feishu.cn/minutes/obcn123?from=chat&t=1"
        val encoded = "https%3A%2F%2Fexample.feishu.cn%2Fminutes%2Fobcn123%3Ffrom%3Dchat%26t%3D1"
        assertEquals(listOf(
            LarkAppLink(LarkApps.FEISHU, url),
            LarkAppLink(LarkApps.FEISHU, "https://applink.feishu.cn/client/web_url/open?url=$encoded"),
            LarkAppLink(LarkApps.LARK, url),
            LarkAppLink(LarkApps.LARK, "https://applink.larksuite.com/client/web_url/open?url=$encoded"),
        ), larkAppLinks(url))
        assertEquals(LarkApps.FEISHU, larkAppLinks("https://example.larkoffice.com/docx/t").first().packageName)
    }

    @Test fun larksuiteLinksTryLarkFirst() {
        assertEquals(listOf(LarkApps.LARK, LarkApps.LARK, LarkApps.FEISHU, LarkApps.FEISHU),
            larkAppLinks("https://example.larksuite.com/docx/t").map { it.packageName })
    }

    @Test fun anAppLinkGoesToItsOwnAppAsItIs() {
        val applink = "https://applink.feishu.cn/client/chat/open?chatId=1"
        val links = larkAppLinks(applink)
        assertEquals(listOf(LarkAppLink(LarkApps.FEISHU, applink)), links.filter { it.packageName == LarkApps.FEISHU })
        assertEquals(applink, links.first { it.packageName == LarkApps.LARK }.uri)
    }

    @Test fun nonFeishuLinksHaveNoAppLinks() {
        assertEquals(emptyList<LarkAppLink>(), larkAppLinks("https://example.com/docx/token"))
        assertEquals(emptyList<LarkAppLink>(), larkAppLinks("mailto:me@example.com"))
    }
}
