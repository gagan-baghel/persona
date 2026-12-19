package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.generated.TodoCardLinkKind

class TodoCardLinksTest {
    private val list = """[{"label":"Search","url":"https://example.com/search"},{"label":"API","url":"https://example.com/api"}]"""

    @Test fun asksKeepBothLabeledLinksAndTheLegacyUrlAcrossRoundTrip() {
        val ask = JsonCodec.decodeFromString<TodoAsk>("""{"verdict":"Ready","asked_at":"2026-12-04T08:00:00Z","link":"https://example.com/legacy","links":$list}""")
        assertEquals(listOf("Search", "API"), ask.links!!.map { it.label })
        assertEquals("https://example.com/legacy", ask.link)
        assertEquals(ask, JsonCodec.decodeFromString<TodoAsk>(JsonCodec.encodeToString(ask)))
    }

    @Test fun escalatedInteractionsRetainEveryDelegateLink() {
        val interaction = JsonCodec.decodeFromString<Interaction>("""{"id":"review","kind":"permission","delegate":{"reason":"Owner choice","links":$list}}""")
        assertEquals(2, interaction.delegate!!.links!!.size)
        assertEquals(interaction, JsonCodec.decodeFromString<Interaction>(JsonCodec.encodeToString(interaction)))
    }

    @Test fun storedBriefsReadTheCanonicalWireLinks() {
        val item = JsonCodec.decodeFromString<FeedItem>("""{"id":"brief-review","kind":"brief","body":{"accept":[{"id":"task","links":$list,"evidence_link":"https://example.com/legacy"}]}}""")
        val row = item.brief!!.accept.single()
        assertEquals(listOf("Search", "API"), row.links!!.map { it.label })
        assertEquals("https://example.com/legacy", row.evidenceLink)
    }

    @Test fun storedBriefsParseKnownAndUnknownLinkKindsWithoutLosingTheRawValue() {
        val item = JsonCodec.decodeFromString<FeedItem>("""{"id":"brief-review","kind":"brief","body":{"accept":[{"id":"task","links":[{"label":"Report","url":"https://example.com/report","kind":"report"},{"label":"Pull request","url":"https://example.com/pr","kind":"pr"}]}]}}""")
        val links = item.brief!!.accept.single().links!!
        assertEquals(TodoCardLinkKind.Report, links[0].kind)
        assertEquals(TodoCardLinkKind.Unknown("pr"), links[1].kind)
    }

    @Test fun oldHubsKeepTheirSingleUrlAndOptionalListAbsent() {
        val old = JsonCodec.decodeFromString<TodoAsk>("""{"verdict":"Ready","link":"https://example.com/legacy"}""")
        assertEquals("https://example.com/legacy", old.link)
        assertNull(old.links)
        assertNull(JsonCodec.decodeFromString<Delegate>("""{"reason":"Choose"}""").links)
    }
}
