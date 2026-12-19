package persona.spacepro.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HubScreenPageTest {
    @Test
    fun urlCarriesNoTokenAndKeepsOnlyDisplayFragmentKeys() {
        val url = HubScreenPage.url(
            hubBaseUrl = "https://hub.example.com/",
            machineId = "mac-1",
            machineName = "Studio Mac",
        )
        assertEquals("https://hub.example.com/screen/mac-1#name=Studio+Mac&embed=1", url)
        assertFalse(url.contains("token="))
        assertFalse(url.contains("embedded="))
        assertFalse(url.contains("view_only="))
    }

    @Test
    fun reconnectChangesMoreThanTheFragmentWithoutAnyToken() {
        fun url(reload: Int) = HubScreenPage.url("https://hub.example.com", "mac-1", "Studio Mac", reload)
        // The loaded page strips its fragment, leaving path + query in the address bar.
        val afterFirstLoad = url(0).substringBefore('#')
        assertEquals("https://hub.example.com/screen/mac-1", afterFirstLoad)
        val reconnect = url(1)
        assertTrue(reconnect.substringBefore('#') != afterFirstLoad)
        assertEquals("https://hub.example.com/screen/mac-1?reload=1", reconnect.substringBefore('#'))
        assertTrue(url(2).substringBefore('#') != reconnect.substringBefore('#'))
        assertEquals("name=Studio+Mac&embed=1", reconnect.substringAfter('#'))
        assertFalse(reconnect.contains("token="))
    }

    @Test
    fun bootstrapUrlEnforcesAllowedHubOriginAndValidNonce() {
        val boot = HubScreenPage.bootstrapUrl("https://hub.example.com/", "nonce-12345678")
        assertEquals("https://hub.example.com/__persona_webview_auth/nonce-12345678", boot)
        assertTrue(HubScreenPage.isSameHubOrigin(boot, "https://hub.example.com"))
        assertNull(HubScreenPage.bootstrapUrl("http://public.example.com:18660", "nonce-12345678"))
        assertNull(HubScreenPage.bootstrapUrl("https://hub.example.com?x=1", "nonce-12345678"))
        assertNull(HubScreenPage.bootstrapUrl("https://hub.example.com#frag", "nonce-12345678"))
        assertNull(HubScreenPage.bootstrapUrl("https://hub.example.com", "short"))
        assertNull(HubScreenPage.bootstrapUrl("https://hub.example.com", "../escape"))
    }

    @Test
    fun allowsHttpsAndPrivateHttpOnly() {
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        assertTrue(HubScreenPage.isAllowedHubUrl("https://hub.example.com"))
        // Cleartext only to loopback, as pairing allows (#21352); a LAN hub uses its TLS port.
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$lanHost:18660"))
        assertTrue(HubScreenPage.isAllowedHubUrl("http://127.0.0.1:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://public.example.com:18660"))
    }

    @Test
    fun sameOriginComparesSchemeHostAndPort() {
        assertTrue(HubScreenPage.isSameHubOrigin("https://hub.example.com/screen/m1", "https://hub.example.com:443"))
        assertFalse(HubScreenPage.isSameHubOrigin("https://evil.example.com/screen/m1", "https://hub.example.com"))
        assertFalse(HubScreenPage.isSameHubOrigin("http://hub.example.com/screen/m1", "https://hub.example.com"))
    }

    @Test
    fun originKeyFillsDefaultPorts() {
        assertEquals("hub.example.com:443", HubScreenPage.originKey("https://Hub.example.com/x"))
        assertEquals("[::1]:18660", HubScreenPage.originKey("http://[::1]:18660"))
        assertNull(HubScreenPage.originKey("ftp://hub.example.com"))
    }
}
