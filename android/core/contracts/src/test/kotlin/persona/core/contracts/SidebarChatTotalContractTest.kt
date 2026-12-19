package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SidebarChatTotalContractTest {
    @Test fun decodesAndRoundTripsPositiveExplicitZeroAndPlainSettingsEvents() {
        val positive = ServerEvent.decode(
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":14}}""",
        ) as AssistantSettingsChangedEvent
        assertEquals("work", positive.manager)
        assertEquals(14, positive.sidebarUnarchivedChatCount)
        assertTrue(positive.isSidebarUpdate)
        assertEquals(
            positive,
            ServerEvent.decode(JsonCodec.encodeToString(ServerEvent.serializer(), positive)),
        )

        val zero = ServerEvent.decode(
            """{"type":"assistant_settings","manager":"assistant","sidebar":{"unarchived_chat_count":0}}""",
        ) as AssistantSettingsChangedEvent
        assertEquals("assistant", zero.manager)
        assertEquals(0, zero.sidebarUnarchivedChatCount)
        assertTrue(zero.isSidebarUpdate)
        assertEquals(
            zero,
            ServerEvent.decode(JsonCodec.encodeToString(ServerEvent.serializer(), zero)),
        )

        val plain = ServerEvent.decode(
            """{"type":"assistant_settings","manager":"work"}""",
        ) as AssistantSettingsChangedEvent
        assertEquals("work", plain.manager)
        assertNull(plain.sidebarUnarchivedChatCount)
        assertFalse(plain.isSidebarUpdate)
        assertEquals(
            plain,
            ServerEvent.decode(JsonCodec.encodeToString(ServerEvent.serializer(), plain)),
        )

        val defaultManager = ServerEvent.decode(
            """{"type":"assistant_settings","sidebar":{"unarchived_chat_count":3}}""",
        ) as AssistantSettingsChangedEvent
        assertNull(defaultManager.manager)
        assertEquals(3, defaultManager.sidebarUnarchivedChatCount)
        assertTrue(defaultManager.isSidebarUpdate)
    }

    @Test fun rejectsMalformedOrNegativeSidebarCountsSafely() {
        val malformedPayloads = listOf(
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":-1}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":"5"}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":2.5}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":true}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":null}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{"unarchived_chat_count":999999999999}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":{}}""",
            """{"type":"assistant_settings","manager":"work","sidebar":null}""",
            """{"type":"assistant_settings","manager":"work","sidebar":"bad"}""",
        )
        malformedPayloads.forEach { raw ->
            val decoded = ServerEvent.decode(raw) as AssistantSettingsChangedEvent
            assertEquals("work", decoded.manager)
            assertNull("Expected null for $raw", decoded.sidebarUnarchivedChatCount)
            assertTrue("Expected sidebar flag for $raw", decoded.isSidebarUpdate)
        }
    }

    @Test fun parseSidebarUnarchivedChatCountPreservesZeroAndOmitsAbsentOrInvalidValues() {
        assertEquals(
            0,
            parseSidebarUnarchivedChatCount(
                buildJsonObject { put("sidebar", buildJsonObject { put("unarchived_chat_count", 0) }) },
            ),
        )
        assertEquals(
            42,
            parseSidebarUnarchivedChatCount(
                buildJsonObject { put("sidebar", buildJsonObject { put("unarchived_chat_count", 42) }) },
            ),
        )
        assertNull(parseSidebarUnarchivedChatCount(buildJsonObject { }))
        assertNull(parseSidebarUnarchivedChatCount(buildJsonObject { put("sidebar", JsonNull) }))
        assertNull(parseSidebarUnarchivedChatCount(buildJsonObject { put("sidebar", JsonArray(emptyList())) }))
        assertNull(
            parseSidebarUnarchivedChatCount(
                buildJsonObject { put("sidebar", buildJsonObject { put("unarchived_chat_count", -3) }) },
            ),
        )
        assertNull(
            parseSidebarUnarchivedChatCount(
                buildJsonObject { put("sidebar", buildJsonObject { put("unarchived_chat_count", JsonPrimitive("0")) }) },
            ),
        )
    }
}
