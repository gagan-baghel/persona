package persona.core.contracts

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayEntries
import persona.core.contracts.generated.ConversationTrayEntry
import persona.core.contracts.generated.ConversationTrayEpoch
import persona.core.contracts.generated.ConversationTrayRow
import persona.core.contracts.generated.ConversationTrayRowKey
import java.io.File

/** Wire contract tests for `FeedResponse.tray` and `assistant_tray` events (#25810), including older hubs and shared view samples. */
class ConversationTrayContractTest {
    @Test fun feedResponseDecodesServerTrayAndOlderHubOmitsIt() {
        val raw = """
            {
              "items": [],
              "tray": {
                "epoch": "b7e1c2a9",
                "rev": 3,
                "as_of": 1796000000000,
                "entries": {
                  "running": {
                    "n": 2,
                    "rows": [
                      {"key": "task:t-hotel", "root": "task:t-trip"},
                      {"key": "task:t-trip"},
                      {"key": "task:t-visa", "root": "task:t-trip", "uncounted": true},
                      {"key": "agent:mac/s-free"}
                    ],
                    "shelved": [{"key": "task:t-old"}]
                  },
                  "verify": {"n": 0},
                  "parked": {"n": 1, "rows": [{"key": "task:t-partner"}]},
                  "review": {"n": 1, "rows": [{"key": "task:t-review"}]},
                  "finished": {"n": 1, "rows": [{"key": "task:t-done", "fresh": true}]}
                }
              }
            }
        """.trimIndent()
        val res = JsonCodec.decodeFromString(FeedResponse.serializer(), raw)
        val tray = res.tray ?: error("expected tray")
        assertEquals(ConversationTrayEpoch("b7e1c2a9"), tray.epoch)
        assertEquals(3, tray.rev)
        assertEquals(1796000000000L, tray.asOf)
        val running = tray.entries.running ?: error("expected running entry")
        assertEquals(2, running.n)
        assertEquals(
            listOf(
                ConversationTrayRow(ConversationTrayRowKey("task:t-hotel"), root = ConversationTrayRowKey("task:t-trip")),
                ConversationTrayRow(ConversationTrayRowKey("task:t-trip")),
                ConversationTrayRow(ConversationTrayRowKey("task:t-visa"), root = ConversationTrayRowKey("task:t-trip"), uncounted = true),
                ConversationTrayRow(ConversationTrayRowKey("agent:mac/s-free")),
            ),
            running.rows,
        )
        assertEquals(listOf(ConversationTrayRow(ConversationTrayRowKey("task:t-old"))), running.shelved)

        // Streaming serializer decodes the exact same response.
        val streamed = JsonCodec.decodeFromString(FeedResponse.streamingSerializer(), raw)
        assertEquals(res, streamed)

        // Older hubs omit tray cleanly.
        val legacy = JsonCodec.decodeFromString(FeedResponse.serializer(), """{"items":[]}""")
        assertNull(legacy.tray)
    }

    @Test fun assistantTrayEventDecodesRoundTripsAndRejectsMalformedPayloads() {
        val raw = """
            {
              "type": "assistant_tray",
              "conversation": "main-chat",
              "tray": {
                "epoch": "e1",
                "rev": 7,
                "as_of": 1796000060000,
                "entries": {
                  "running": {
                    "n": 1,
                    "rows": [{"key": "task:t-a"}, {"key": "task:t-b", "root": "task:t-a"}]
                  }
                }
              }
            }
        """.trimIndent()
        val decoded = ServerEvent.decode(raw) as AssistantTrayEvent
        assertEquals("main-chat", decoded.conversation)
        assertEquals(ConversationTrayEpoch("e1"), decoded.tray?.epoch)
        assertEquals(7, decoded.tray?.rev)
        assertEquals(1796000060000L, decoded.tray?.asOf)
        assertEquals(1, decoded.tray?.entries?.running?.n)

        // Round-trip encode/decode via ServerEvent serializer.
        val encoded = JsonCodec.encodeToString(ServerEvent.serializer(), decoded)
        assertEquals(decoded, ServerEvent.decode(encoded))

        // Reject missing conversation, missing tray, blank epoch, or negative rev.
        assertNull(ServerEvent.decode("""{"type":"assistant_tray","conversation":"","tray":{"epoch":"e1","rev":1,"as_of":0,"entries":{}}}"""))
        assertNull(ServerEvent.decode("""{"type":"assistant_tray","conversation":"main-chat"}"""))
        assertNull(ServerEvent.decode("""{"type":"assistant_tray","conversation":"main-chat","tray":{"epoch":"","rev":1,"as_of":0,"entries":{}}}"""))
        assertNull(ServerEvent.decode("""{"type":"assistant_tray","conversation":"main-chat","tray":{"epoch":"e1","rev":-1,"as_of":0,"entries":{}}}"""))
    }

    @Test fun sharedViewsFixtureDecodesWithoutOverflowOrLoss() {
        val root = generateSequence(File(".").canonicalFile) { it.parentFile }
            .firstOrNull { File(it, ".git").exists() && File(it, "spec").isDirectory }
            ?: error("Cannot locate repository root")
        val file = File(root, "spec/fixtures/entries/tray/views.json")
        assertTrue("Expected shared fixture ${file.path}", file.isFile)
        val cases = JsonCodec.parseToJsonElement(file.readText()).jsonObject.getValue("cases").jsonArray
        assertTrue(cases.isNotEmpty())
        for (element in cases) {
            val viewObj = element.jsonObject.getValue("view") as JsonObject
            val decoded = JsonCodec.decodeFromJsonElement(ConversationTray.serializer(), viewObj)
            assertTrue(decoded.epoch.raw.isNotEmpty())
            assertTrue(decoded.asOf >= 1796000000000L)
        }
        // Explicitly verify zero-entry tray decodes with null entries.running (unknown, never empty).
        val emptyTray = ConversationTray(
            epoch = ConversationTrayEpoch("c4d2"),
            rev = 0,
            asOf = 1796000000000L,
            entries = ConversationTrayEntries(),
        )
        assertNull(emptyTray.entries.running)
        assertEquals(0, ConversationTrayEntry(n = 0).n)
    }
}
