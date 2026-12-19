package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeUpdate
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class KnowledgeTopicsHttpTest {
    @Test fun assistantConfigDecodesKbTopicsAndDefaultsToTrueWhenOmitted() {
        val omitted = JsonCodec.decodeFromString(AssistantConfig.serializer(), """{}""")
        assertNull(omitted.kbTopics)
        assertTrue(omitted.topicsCurationEnabled)

        val disabled = JsonCodec.decodeFromString(AssistantConfig.serializer(), """{"kb_topics":false}""")
        assertEquals(false, disabled.kbTopics)
        assertFalse(disabled.topicsCurationEnabled)

        val enabled = JsonCodec.decodeFromString(AssistantConfig.serializer(), """{"kb_topics":true}""")
        assertEquals(true, enabled.kbTopics)
        assertTrue(enabled.topicsCurationEnabled)

        val updateOff = JsonCodec.encodeToString(AssistantConfigUpdate.serializer(), AssistantConfigUpdate(kbTopics = false))
        assertEquals("""{"kb_topics":false}""", updateOff)

        val updateUnset = JsonCodec.encodeToString(AssistantConfigUpdate.serializer(), AssistantConfigUpdate())
        assertEquals("{}", updateUnset)
    }

    @Test fun knowledgeUpdateSerializesTopicCurationFieldsAndOmitsNulls() {
        val payload = JsonCodec.encodeToString(
            KnowledgeUpdate.serializer(),
            KnowledgeUpdate(
                importance = "P1",
                relevance = 85,
                tags = listOf("infra", "android"),
                name = "Build Pipeline",
                note = "Gradle and CI practices",
                aliases = listOf("CI", "Gradle"),
                removeAliases = listOf("OldName"),
            ),
        )
        val obj = JsonCodec.decodeFromString(JsonObject.serializer(), payload)
        assertEquals("P1", obj["importance"]?.jsonPrimitive?.content)
        assertEquals("85", obj["relevance"]?.jsonPrimitive?.content)
        assertEquals(listOf("infra", "android"), obj["tags"]?.jsonArray?.map { it.jsonPrimitive.content })
        assertEquals("Build Pipeline", obj["name"]?.jsonPrimitive?.content)
        assertEquals("Gradle and CI practices", obj["note"]?.jsonPrimitive?.content)
        assertEquals(listOf("CI", "Gradle"), obj["aliases"]?.jsonArray?.map { it.jsonPrimitive.content })
        assertEquals(listOf("OldName"), obj["remove_aliases"]?.jsonArray?.map { it.jsonPrimitive.content })
        assertFalse(obj.containsKey("status"))
        assertFalse(obj.containsKey("project_kind"))
    }

    @Test fun httpKnowledgeRepositoryReadsAndUpdatesTopicsCurationAndTopicFields() = runBlocking {
        MockWebServer().use { server ->
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "topics"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { true },
            )
            // 1. GET /api/v1/assistant with kb_topics omitted -> defaults to true
            server.enqueue(MockResponse().setBody("""{"machine_id":"m1"}"""))
            assertTrue(repository.topicsCurationEnabled())
            val firstReq = server.takeRequest()
            assertEquals("GET", firstReq.method)
            assertEquals("/api/v1/assistant", firstReq.path)

            // 2. PUT /api/v1/assistant with {"kb_topics":false}
            server.enqueue(MockResponse().setBody("""{"kb_topics":false}"""))
            assertFalse(repository.setTopicsCurationEnabled(false))
            val secondReq = server.takeRequest()
            assertEquals("PUT", secondReq.method)
            assertEquals("/api/v1/assistant", secondReq.path)
            val sentToggle = JsonCodec.decodeFromString(JsonObject.serializer(), secondReq.body.readUtf8())
            assertFalse(sentToggle["kb_topics"]!!.jsonPrimitive.boolean)

            // 3. PUT /api/v1/kb/topics/build-pipeline with topic curation fields
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            repository.update(
                KnowledgeKind.Topics,
                "build-pipeline",
                KnowledgeUpdate(
                    importance = "P0",
                    relevance = 90,
                    tags = listOf("ci"),
                    name = "Build Pipeline",
                    note = "Shared build rules",
                    aliases = listOf("Gradle"),
                    removeAliases = listOf("Legacy"),
                ),
            )
            val thirdReq = server.takeRequest()
            assertEquals("PUT", thirdReq.method)
            assertEquals("/api/v1/kb/topics/build-pipeline", thirdReq.path)
            val sentTopic = JsonCodec.decodeFromString(JsonObject.serializer(), thirdReq.body.readUtf8())
            assertEquals("Build Pipeline", sentTopic["name"]?.jsonPrimitive?.content)
            assertEquals("Shared build rules", sentTopic["note"]?.jsonPrimitive?.content)
            assertEquals(listOf("Gradle"), sentTopic["aliases"]?.jsonArray?.map { it.jsonPrimitive.content })
            assertEquals(listOf("Legacy"), sentTopic["remove_aliases"]?.jsonArray?.map { it.jsonPrimitive.content })
        }
    }
}
