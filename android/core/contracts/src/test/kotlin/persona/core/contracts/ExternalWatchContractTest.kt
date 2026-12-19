package persona.core.contracts

import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ExternalWatchContractTest {
    @Test fun decodesWatchListAndCountsTolerantly() {
        val raw = """
            {
              "watches": [
                {
                  "id": "w_mail",
                  "title": "Mail from Alice about invoices",
                  "source": "mail",
                  "source_label": "Mail · Inbox",
                  "source_detail": "Inbox",
                  "senders": [" Alice ", ""],
                  "keywords": ["invoice"],
                  "mentions": ["@me"],
                  "match_summary": "Mail · Inbox · From Alice · Keywords: invoice",
                  "on_match": "notify",
                  "on_match_label": "Notify me directly",
                  "instruction": "  ",
                  "one_shot": false,
                  "lifecycle_label": "Always on until turned off",
                  "status": "active",
                  "status_label": "Watching",
                  "trigger_count": 3,
                  "last_triggered_at": "2026-12-10T08:15:00Z",
                  "created_at": "2026-12-01T00:00:00Z",
                  "updated_at": "2026-12-10T08:15:00Z",
                  "space": "finance",
                  "space_label": "Finance"
                },
                {
                  "title": "Missing id must be dropped",
                  "source": "mail"
                },
                "not-an-object",
                {
                  "id": "w_future",
                  "title": "Future status watch",
                  "on_match": "delegate",
                  "status": "archived",
                  "one_shot": true,
                  "trigger_count": -2,
                  "last_triggered_at": "0001-01-01T00:00:00Z"
                }
              ],
              "counts": {
                "active": 1,
                "paused": 0,
                "completed": 0,
                "total": 2
              }
            }
        """.trimIndent()

        val list = decodeExternalWatchList(JsonCodec.parseToJsonElement(raw))
        assertEquals(2, list.watches.size)
        assertEquals(ExternalWatchCounts(active = 1, paused = 0, completed = 0, total = 2), list.counts)

        val first = list.watches[0]
        assertEquals("w_mail", first.id)
        assertEquals("Mail from Alice about invoices", first.title)
        assertEquals("Mail · Inbox", first.sourceLabel)
        assertEquals(listOf("Alice"), first.senders)
        assertEquals(listOf("invoice"), first.keywords)
        assertEquals(listOf("@me"), first.mentions)
        assertEquals(ExternalWatchAction.Notify, first.onMatch)
        assertNull(first.instruction)
        assertFalse(first.oneShot)
        assertEquals(ExternalWatchStatus.Active, first.status)
        assertTrue(first.isActive)
        assertEquals(3, first.triggerCount)
        assertEquals("2026-12-10T08:15:00Z", first.lastTriggeredAt)
        assertEquals("Finance", first.spaceLabel)

        val second = list.watches[1]
        assertEquals("w_future", second.id)
        assertEquals(ExternalWatchAction.Other("delegate"), second.onMatch)
        assertEquals(ExternalWatchStatus.Other("archived"), second.status)
        assertFalse(second.isActive)
        assertTrue(second.oneShot)
        assertEquals(0, second.triggerCount)
        assertNull(second.lastTriggeredAt)
    }

    @Test fun decodesWatchEnvelopeAndHandlesMissingFields() {
        val ok = JsonCodec.parseToJsonElement("""{"watch":{"id":"w_1","status":"paused","on_match":"wake"}}""")
        val watch = decodeExternalWatchEnvelope(ok)
        assertNotNull(watch)
        assertEquals("w_1", watch!!.id)
        assertEquals(ExternalWatchStatus.Paused, watch.status)
        assertEquals(ExternalWatchAction.Wake, watch.onMatch)
        assertEquals("", watch.title)

        val missing = JsonCodec.parseToJsonElement("""{"watch":{"title":"no id"}}""")
        assertNull(decodeExternalWatchEnvelope(missing))
        assertNull(decodeExternalWatchEnvelope(JsonCodec.parseToJsonElement("""{}""")))
    }

    @Test fun countsOfSummarizesEveryStatus() {
        val counts = ExternalWatchCounts.of(
            listOf(
                ExternalWatch(id = "a1", status = ExternalWatchStatus.Active),
                ExternalWatch(id = "a2", status = ExternalWatchStatus.Active),
                ExternalWatch(id = "p1", status = ExternalWatchStatus.Paused),
                ExternalWatch(id = "c1", status = ExternalWatchStatus.Completed),
            ),
        )
        assertEquals(ExternalWatchCounts(active = 2, paused = 1, completed = 1, total = 4), counts)
    }

    @Test fun assistantWatchesEventDecodesAndSerializesWithOptionalManager() {
        assertEquals(
            AssistantWatchesEvent(manager = null),
            ServerEvent.decode("""{"type":"assistant_watches"}"""),
        )
        assertEquals(
            AssistantWatchesEvent(manager = null),
            ServerEvent.decode("""{"type":"assistant_watches","manager":"   "}"""),
        )
        assertEquals(
            AssistantWatchesEvent(manager = "work"),
            ServerEvent.decode("""{"type":"assistant_watches","manager":"work"}"""),
        )

        val encodedDefault = JsonCodec.parseToJsonElement(
            JsonCodec.encodeToString(ServerEvent.serializer(), AssistantWatchesEvent(null)),
        ).jsonObject
        assertEquals("assistant_watches", encodedDefault["type"]?.jsonPrimitive?.content)
        assertNull(encodedDefault["manager"])

        val encodedWork = JsonCodec.parseToJsonElement(
            JsonCodec.encodeToString(ServerEvent.serializer(), AssistantWatchesEvent("work")),
        ).jsonObject
        assertEquals("assistant_watches", encodedWork["type"]?.jsonPrimitive?.content)
        assertEquals("work", encodedWork["manager"]?.jsonPrimitive?.content)
    }
}
