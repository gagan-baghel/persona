package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.OVERVIEW_ENTRIES_MAX
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewNavigationWire
import persona.core.contracts.api.isValidOverviewExtensionId
import persona.core.contracts.api.isValidOverviewSectionId

class OverviewNavigationContractTest {

    @Test fun roundTripsSectionsAndCardsWithMinimalWireFields() {
        val entries = listOf(
            OverviewEntry.Section("needs_you", hidden = false),
            OverviewEntry.Section("unread", hidden = true),
            OverviewEntry.Card("colab-pool", "status", hidden = false, span = OverviewCardSpan.Half),
            OverviewEntry.Card("finance", "cashflow", hidden = true, span = OverviewCardSpan.Full),
        )
        val encoded = OverviewNavigationWire.encodeOverviewUpdate(entries)
        val root = JsonCodec.parseToJsonElement(encoded) as JsonObject
        assertFalse("start" in root)
        assertFalse("pages" in root)
        val array = root["overview"] as JsonArray
        assertEquals(4, array.size)

        // Default flags (hidden=false, span=half) are omitted to match Web entriesOf().
        val firstSection = array[0] as JsonObject
        assertEquals("needs_you", (firstSection["section"] as JsonPrimitive).content)
        assertFalse("hidden" in firstSection)
        assertFalse("span" in firstSection)

        val defaultCard = array[2] as JsonObject
        assertEquals("colab-pool", (defaultCard["extension"] as JsonPrimitive).content)
        assertEquals("status", (defaultCard["id"] as JsonPrimitive).content)
        assertFalse("hidden" in defaultCard)
        assertFalse("span" in defaultCard)

        val fullCard = array[3] as JsonObject
        assertEquals("true", (fullCard["hidden"] as JsonPrimitive).content)
        assertEquals("full", (fullCard["span"] as JsonPrimitive).content)

        assertEquals(entries, OverviewNavigationWire.decodeNavigationResponse(encoded))
    }

    @Test fun retainsOnlySavedDashboardCardIdsFromTheReservedPageOwner() {
        val saved = OverviewEntry.Card("-pages", "g_0123456789abcdef", hidden = true, span = OverviewCardSpan.Full)
        val encoded = OverviewNavigationWire.encodeOverviewUpdate(
            listOf(saved, saved.copy(id = "g_123"), saved.copy(extension = "-other")),
        )
        assertEquals(listOf(saved), OverviewNavigationWire.decodeNavigationResponse(encoded))
    }

    @Test fun distinguishesAbsentOverviewFromExplicitEmptyReset() {
        assertNull(OverviewNavigationWire.decodeNavigationResponse("""{"start":"home"}"""))
        assertNull(OverviewNavigationWire.decodeNavigationResponse("""{"overview":null}"""))
        assertNull(OverviewNavigationWire.decodeNavigationResponse("""{"overview":"broken"}"""))
        assertEquals(emptyList<OverviewEntry>(), OverviewNavigationWire.decodeNavigationResponse("""{"overview":[]}"""))
    }

    @Test fun rejectsInvalidIdsDeduplicatesAndEnforcesMaxBound() {
        assertTrue(isValidOverviewSectionId("needs_you"))
        assertFalse(isValidOverviewSectionId("Needs-You"))
        assertTrue(isValidOverviewExtensionId("colab-pool"))
        assertFalse(isValidOverviewExtensionId("../bad"))

        val raw = """{"overview":[
            {"section":"needs_you"},
            {"section":"needs_you","hidden":true},
            {"section":"BAD!"},
            {"extension":"colab-pool","id":"status","span":"full"},
            {"extension":"colab-pool","id":"status","span":"half"},
            {"extension":"bad/ext","id":"x"},
            {"extension":"valid_ext","id":"card1","span":"weird"}
        ]}"""
        val decoded = OverviewNavigationWire.decodeNavigationResponse(raw)
        assertEquals(
            listOf(
                OverviewEntry.Section("needs_you", hidden = false),
                OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Full),
                OverviewEntry.Card("valid_ext", "card1", span = OverviewCardSpan.Half),
            ),
            decoded,
        )

        val oversized = (1..300).map { OverviewEntry.Card("ext", "c$it") }
        assertEquals(OVERVIEW_ENTRIES_MAX, OverviewNavigationWire.sanitize(oversized).size)
    }

    @Test fun serverEventNavigationDecodesOverviewArray() {
        val ev = ServerEvent.decode(
            """{"type":"navigation","overview":[{"section":"working"},{"extension":"colab-pool","id":"slots","span":"full"}]}""",
        ) as NavigationEvent
        val decoded = OverviewNavigationWire.decodeArrayOrNull(ev.overview)
        assertEquals(
            listOf(
                OverviewEntry.Section("working"),
                OverviewEntry.Card("colab-pool", "slots", span = OverviewCardSpan.Full),
            ),
            decoded,
        )
    }
}
