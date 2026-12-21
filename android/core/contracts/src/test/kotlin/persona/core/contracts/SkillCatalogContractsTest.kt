package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SkillCatalogApi
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.contracts.api.SkillCatalogResponse

class SkillCatalogContractsTest {
    @Test fun decodesCatalogWirePayloadAndValidatesVersion() {
        val raw = """
            {
              "catalog_version": 1,
              "complete": false,
              "skills": [
                {"id": "opaque-1", "name": "review", "description": "Inspect security boundaries", "source": "project · ."},
                {"id": "opaque-2", "name": "brief", "source": "user"}
              ]
            }
        """.trimIndent()
        val decoded = JsonCodec.decodeFromString(SkillCatalogResponse.serializer(), raw)
        assertTrue(decoded.isSupportedVersion)
        assertFalse(decoded.complete)
        assertEquals(2, decoded.skills.size)
        assertEquals(
            SkillCatalogEntry("opaque-1", "review", "Inspect security boundaries", "project · ."),
            decoded.skills[0],
        )
        assertEquals(SkillCatalogEntry("opaque-2", "brief", null, "user"), decoded.skills[1])

        val unsupported = JsonCodec.decodeFromString(
            SkillCatalogResponse.serializer(),
            """{"catalog_version": 2, "complete": true, "skills": []}""",
        )
        assertFalse(unsupported.isSupportedVersion)
    }

    @Test fun defaultSkillCatalogApiImplementationsReturnNullForFakeCompatibility() = runBlocking {
        val fake = object : SkillCatalogApi {}
        assertNull(fake.sessionSkills("machine-a", "session-1"))
        assertNull(fake.assistantSkills("machine-a", "session-1", "claude", "mgr-work"))
    }
}
