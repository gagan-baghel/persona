package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate

class ParkWatchAutoApproveContractTest {
    @Test fun readsPresenceAndWritesOnlyTheWatchSetting() {
        assertNull(JsonCodec.decodeFromString<AssistantConfig>("{}").parkWatchAutoApprove)
        val config = JsonCodec.decodeFromString<AssistantConfig>("""{"park_watch_auto_approve":true}""")
        assertEquals(true, config.parkWatchAutoApprove)

        val encoded = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(parkWatchAutoApprove = true)).jsonObject
        assertEquals(setOf("park_watch_auto_approve"), encoded.keys)
        assertEquals(true, encoded.getValue("park_watch_auto_approve").jsonPrimitive.boolean)
        assertEquals("""{"park_watch_auto_approve":true}""", JsonCodec.encodeToString(AssistantConfigUpdate(parkWatchAutoApprove = true)))
    }
}
