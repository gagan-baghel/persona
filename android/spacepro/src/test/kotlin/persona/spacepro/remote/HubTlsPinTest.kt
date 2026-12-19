package persona.spacepro.remote

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.security.MessageDigest
import java.util.Base64

class HubTlsPinTest {
    @Test
    fun matchesSpkiComparesTheSha256Pin() {
        val fakeSpki = "spki-public-key-bytes-for-test".toByteArray()
        val expectedPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest(fakeSpki))
        assertTrue(HubTlsPin.matchesSpki(fakeSpki, expectedPin))
        assertFalse(HubTlsPin.matchesSpki("other-key".toByteArray(), expectedPin))
        assertFalse(HubTlsPin.matchesSpki(fakeSpki, null))
        assertFalse(HubTlsPin.matchesSpki(fakeSpki, "not-a-valid-pin"))
    }

    @Test
    fun verifyRefusesNonHttpsWithoutConnecting() {
        assertFalse(HubTlsPin.verifyPinnedHubTls("http://hub.example.com", "pin"))
        assertFalse(HubTlsPin.verifyPinnedHubTls("not a url", "pin"))
    }
}
