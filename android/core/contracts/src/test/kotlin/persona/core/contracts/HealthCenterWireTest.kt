package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HealthCenterWireTest {
    @Test fun decodesOptionalCenterHubIdOnHealth() {
        val memberHealth = JsonCodec.decodeFromString<Health>(
            """{"ok":true,"hub_id":"member-1","hub_name":"Cloud Member","center":{"hub_id":"center-1"}}""",
        )
        assertTrue(memberHealth.ok)
        assertEquals("member-1", memberHealth.hubId)
        assertEquals("center-1", memberHealth.center?.hubId)

        val standaloneHealth = JsonCodec.decodeFromString<Health>(
            """{"ok":true,"hub_id":"center-1"}""",
        )
        assertTrue(standaloneHealth.ok)
        assertEquals("center-1", standaloneHealth.hubId)
        assertNull(standaloneHealth.center)
    }
}
