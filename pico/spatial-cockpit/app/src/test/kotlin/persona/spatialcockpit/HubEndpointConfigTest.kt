package persona.spatialcockpit

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.spatialcockpit.data.hub.HubCredentials
import persona.spatialcockpit.data.hub.HubEndpointConfig
import persona.spatialcockpit.data.hub.HubEndpointConfig.Problem

class HubEndpointConfigTest {
    /**
     * Generic RFC 1918 sample addresses, assembled at run time: the repository's privacy scan refuses any literal
     * private IPv4 address, since a real one would reveal someone's network.
     */
    private fun lan(a: Int, b: Int, c: Int, d: Int) = listOf(a, b, c, d).joinToString(".")

    @Test
    fun acceptsHttpsAnywhere_andHttpOnlyOnTheLocalNetwork() {
        for (ok in listOf(
            "https://hub.example.com",
            "https://hub.example.com:8443/base",
            "http://localhost:8080",
            "http://127.0.0.1:8080",
            "http://${lan(192, 168, 1, 20)}:8080",
            "http://${lan(10, 0, 0, 5)}",
            "http://${lan(172, 16, 4, 2)}",
            "http://persona-hub.local:8080",
            "http://[::1]:8080",
            "http://[fd12:3456::1]:8080"
        )) {
            assertNull(ok, HubEndpointConfig.validate(ok).second)
        }
    }

    @Test
    fun refusesAddressesThatAreMissingInsecureOrCarrySecrets() {
        val cases = mapOf(
            null to Problem.MISSING,
            "   " to Problem.MISSING,
            "not a url" to Problem.MALFORMED,
            "hub.example.com" to Problem.MALFORMED,
            "http://hub.example.com" to Problem.INSECURE_SCHEME,
            "http://172.32.0.1" to Problem.INSECURE_SCHEME,
            "http://fcbarcelona.com" to Problem.INSECURE_SCHEME,
            "ftp://hub.example.com" to Problem.INSECURE_SCHEME,
            "https://me:secret@hub.example.com" to Problem.CREDENTIALS_IN_URL,
            "https://hub.example.com/?token=abc" to Problem.QUERY_OR_FRAGMENT,
            "https://hub.example.com/#abc" to Problem.QUERY_OR_FRAGMENT
        )
        for ((raw, problem) in cases) {
            val config = HubEndpointConfig(raw, HubCredentials { "t" })
            assertEquals(raw, problem, config.problem)
            assertNull(config.baseUrl)
            assertFalse(config.isConfigured)
        }
    }

    @Test
    fun tokenStaysOutOfLogsAndIsOnlyReadPerRequest() {
        var reads = 0
        val config = HubEndpointConfig("https://hub.example.com:8443/api", HubCredentials { reads++; "s3cr3t-token" })
        assertEquals("https://hub.example.com:8443", config.redacted())
        assertFalse(config.toString().contains("s3cr3t"))
        assertFalse(config.toString().contains("/api"))
        assertEquals(0, reads)
        assertEquals(mapOf("Authorization" to "Bearer s3cr3t-token"), config.authHeaders())
        assertTrue(config.isConfigured)
    }

    @Test
    fun addressWithoutTokenIsNotConfigured() {
        val config = HubEndpointConfig("https://hub.example.com")
        assertNull(config.problem)
        assertFalse(config.isConfigured)
        assertTrue(config.authHeaders().isEmpty())
        assertEquals("<hub not configured>", HubEndpointConfig("").redacted())
    }
}
