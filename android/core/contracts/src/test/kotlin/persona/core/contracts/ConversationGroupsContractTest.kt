package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupColors
import persona.core.contracts.api.ConversationGroupsSetting

class ConversationGroupsContractTest {
    @Test fun groupColorsMatchServerOrder() {
        assertEquals(
            listOf("gray", "blue", "green", "amber", "orange", "pink", "purple", "teal"),
            ConversationGroupColors,
        )
    }

    @Test fun assistantConfigDistinguishesAbsentNullEmptyAndOrderedGroups() {
        val older = JsonCodec.decodeFromString<AssistantConfig>("""{"machine_id":"hub"}""")
        assertEquals(ConversationGroupsSetting.Unsupported, older.conversationGroups)
        assertFalse(older.conversationGroups.supported)
        assertFalse(older.supportsConversationGroupEdits)

        val unset = JsonCodec.decodeFromString<AssistantConfig>(
            """{"conversation_groups":null,"conversation_groups_conditional":true}""",
        )
        assertTrue(unset.conversationGroups.supported)
        assertNull(unset.conversationGroups.entries)
        assertFalse(unset.conversationGroups.customized)
        assertTrue(unset.supportsConversationGroupEdits)

        val cleared = JsonCodec.decodeFromString<AssistantConfig>(
            """{"conversation_groups":[],"conversation_groups_conditional":true}""",
        )
        assertTrue(cleared.conversationGroups.supported)
        assertEquals(emptyList<ConversationGroup>(), cleared.conversationGroups.entries)
        assertTrue(cleared.conversationGroups.customized)

        val configured = JsonCodec.decodeFromString<AssistantConfig>(
            """{"conversation_groups":[{"tag":"Work","color":"blue"},{"tag":"Home","color":"teal"}],"conversation_groups_conditional":false}""",
        )
        assertTrue(configured.conversationGroups.supported)
        assertEquals(
            listOf(ConversationGroup("Work", "blue"), ConversationGroup("Home", "teal")),
            configured.conversationGroups.entries,
        )
        assertFalse(configured.supportsConversationGroupEdits)
    }

    @Test fun assistantConfigUpdateEncodesOmittedNullEmptyAndOrderedGroups() {
        assertEquals("{}", JsonCodec.encodeToString(AssistantConfigUpdate()))
        assertEquals(
            """{"conversation_groups":null}""",
            JsonCodec.encodeToString(AssistantConfigUpdate(conversationGroups = ConversationGroupsSetting(null))),
        )
        assertEquals(
            """{"conversation_groups":[]}""",
            JsonCodec.encodeToString(AssistantConfigUpdate(conversationGroups = ConversationGroupsSetting(emptyList()))),
        )
        assertEquals(
            """{"conversation_groups":[{"tag":"Planning","color":"purple"},{"tag":"Trips","color":"amber"}]}""",
            JsonCodec.encodeToString(
                AssistantConfigUpdate(
                    conversationGroups = ConversationGroupsSetting(
                        listOf(
                            ConversationGroup("Planning", "purple"),
                            ConversationGroup("Trips", "amber"),
                        ),
                    ),
                ),
            ),
        )
    }
}
