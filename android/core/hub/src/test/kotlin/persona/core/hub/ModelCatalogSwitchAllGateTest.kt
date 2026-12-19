package persona.core.hub

import java.io.IOException
import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Switch all models is offered from the inheritance catalog's `switch_all` and `overrides_revision`
 * (docs/assistant/model-config.md "Switch all models"): the plain catalog never carries them, so a gate read from it
 * kept the row hidden on every real hub (#30205).
 */
class ModelCatalogSwitchAllGateTest {
    private val plain = """{"purposes":[{"id":"assistant","name":"Main chat"}],"providers":[]}"""
    private val inheritance = "/api/v1/model-config?view=inheritance"

    private fun api(answers: Map<String, Pair<Int, String>>, seen: MutableList<String> = mutableListOf()) =
        HttpModelConfiguration { path, method, _, _ ->
            seen += "$method $path"
            val (code, body) = answers[path] ?: (404 to """{"error":"not found"}""")
            if (code == 0) throw IOException("connection reset")
            Response.Builder().request(Request.Builder().url("https://example.com$path").build()).protocol(Protocol.HTTP_1_1)
                .code(code).message("x").body(body.toResponseBody("application/json".toMediaType())).build()
        }

    @Test fun readsTheGateFromTheInheritanceCatalog() = runBlocking {
        val seen = mutableListOf<String>()
        val catalog = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            inheritance to (200 to """{"layout_version":2,"overrides_revision":"r7","switch_all":true,"purposes":[{"id":"x","unknown":1}]}"""),
        ), seen).catalog()
        assertTrue(catalog.switchAll)
        assertEquals("r7", catalog.overridesRevision)
        assertEquals(listOf("assistant"), catalog.purposes.map { it.id })
        assertEquals(listOf("GET /api/v1/model-config", "GET $inheritance"), seen)
    }

    @Test fun aPlainCatalogThatAlreadyCarriesTheGateIsNotReadTwice() = runBlocking {
        val seen = mutableListOf<String>()
        val catalog = api(mapOf(
            "/api/v1/model-config" to (200 to """{"purposes":[],"providers":[],"overrides_revision":"r3","switch_all":true}"""),
        ), seen).catalog()
        assertTrue(catalog.switchAll)
        assertEquals(listOf("GET /api/v1/model-config"), seen)
    }

    @Test fun staysHiddenWhenTheHubDoesNotOfferIt() = runBlocking {
        for (gate in listOf("""{"overrides_revision":"r7"}""", """{"overrides_revision":"r7","switch_all":false}""",
            """{"switch_all":true}""", """{"overrides_revision":"","switch_all":true}""", """{"overrides_revision":"r7","switch_all":"true"}""")) {
            val catalog = api(mapOf("/api/v1/model-config" to (200 to plain), inheritance to (200 to gate))).catalog()
            assertFalse(gate, catalog.switchAll)
        }
    }

    @Test fun aFailedGateReadStillLoadsTheCatalog() = runBlocking {
        for (answer in listOf(500 to """{"error":"boom"}""", 404 to "404 page not found", 200 to "not json", 200 to "[]", 0 to "")) {
            val catalog = api(mapOf("/api/v1/model-config" to (200 to plain), inheritance to answer)).catalog()
            assertFalse("$answer", catalog.switchAll)
            assertNull("$answer", catalog.overridesRevision)
            assertEquals("$answer", listOf("assistant"), catalog.purposes.map { it.id })
        }
    }
}
