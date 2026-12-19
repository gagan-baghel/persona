package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.NavigationWire
import persona.core.contracts.api.SIDEBAR_GROUP_TITLE_MAX
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs
import persona.core.contracts.api.canonicalSidebarPageKey

class NavigationEventContractTest {
    @Test fun editingPagesPreservesIndependentOmissionsAndFutureFields() {
        val raw = """{
            "start":"inbox", "future":{"version":2,"data":[null,true]},
            "sidebar_omitted":["settings","inbox","extension:example/notes","p:example/notes","knowledge","schedules","kb","future-page"],
            "pages":{"shown":["inbox"],"hidden":["kb"],"more":false,"future_order":[3,1],
                "groups":[{"id":"u:daily","title":"Daily","icon":{"name":"sun"}}]}
        }"""
        val record = NavigationWire.decode(raw)
        val pages = requireNotNull(record.pages)
        assertEquals(listOf("inbox", "p:example/notes", "kb", "routines", "future-page"), record.sidebarOmitted)
        val edited = pages.copy(order = listOf("kb", "inbox"), groups = listOf(pages.groups.single().copy(title = "Work")))
        val updated = record.copy(pages = edited)
        val encoded = NavigationWire.encode(updated)
        assertEquals(updated, NavigationWire.decode(encoded))
        val root = JsonCodec.parseToJsonElement(encoded) as JsonObject
        assertEquals(JsonCodec.parseToJsonElement("""{"version":2,"data":[null,true]}"""), root["future"])
        assertEquals(JsonCodec.parseToJsonElement("""["inbox","p:example/notes","kb","routines","future-page"]"""), root["sidebar_omitted"])
        val body = JsonCodec.parseToJsonElement(NavigationWire.encodePagesUpdate(edited)) as JsonObject
        assertEquals(setOf("pages"), body.keys)
        assertEquals(root["pages"], body["pages"])
        val stored = body["pages"] as JsonObject
        assertFalse("sidebar_omitted" in stored)
        assertEquals(JsonPrimitive(false), stored["more"])
        assertEquals(JsonCodec.parseToJsonElement("[3,1]"), stored["future_order"])
        assertEquals(JsonCodec.parseToJsonElement("""[{"id":"u:daily","title":"Work","icon":{"name":"sun"}}]"""), stored["groups"])
    }

    @Test fun preservesMissingVersusClearedMaskAndMaskOnlyEvents() {
        val legacy = NavigationWire.decode("""{"pages":{"hidden":["kb"]}}""")
        assertNull(legacy.sidebarOmitted)
        assertFalse("sidebar_omitted" in NavigationWire.encode(legacy))
        val cleared = NavigationWire.decode("""{"sidebar_omitted":[]}""")
        assertNull(cleared.pages)
        assertEquals(emptyList<String>(), NavigationWire.decode(NavigationWire.encode(cleared)).sidebarOmitted)
        val event = ServerEvent.decode("""{"type":"navigation","sidebar_omitted":["inbox","settings"],"future":42}""") as NavigationEvent
        assertNull(event.pages)
        assertEquals(listOf("inbox"), event.record.sidebarOmitted)
        val encoded = JsonCodec.encodeToString(ServerEventSerializer, event)
        assertEquals(JsonCodec.parseToJsonElement("""{"type":"navigation","sidebar_omitted":["inbox"],"future":42}"""), JsonCodec.parseToJsonElement(encoded))
    }

    @Test fun decodesAndRoundTripsTypedNavigationEvent() {
        val raw = """{"type":"navigation","start":"inbox","pages":{"order":["inbox","todos"],"shown":[],"hidden":["routines"]}}"""
        val decoded = ServerEvent.decode(raw) as? NavigationEvent
        assertNotNull(decoded)
        assertEquals("inbox", decoded!!.start)
        assertEquals(
            SidebarPrefs(order = listOf("inbox", "todos"), hidden = listOf("routines")),
            decoded.pages,
        )

        val reencoded = JsonCodec.encodeToString(ServerEventSerializer, decoded)
        val roundTripped = ServerEvent.decode(reencoded) as NavigationEvent
        assertEquals(decoded, roundTripped)
    }

    @Test fun decodesPartialAndMalformedNavigationEventPagesSafely() {
        val absent = ServerEvent.decode("""{"type":"navigation","start":""}""") as NavigationEvent
        assertEquals("", absent.start)
        assertNull(absent.pages)
        assertNull(absent.overview)

        // Non-object pages payload is ignored (null) instead of wiping local prefs or dropping the event.
        val malformed = ServerEvent.decode("""{"type":"navigation","start":"todos","pages":"corrupt"}""") as NavigationEvent
        assertEquals("todos", malformed.start)
        assertNull(malformed.pages)

        // Malformed inner fields and legacy `more` decode tolerantly into validated SidebarPrefs.
        val tolerant = ServerEvent.decode(
            """{"type":"navigation","pages":{"order":["inbox",123,"INVALID KEY","todos"],"more":false,"groups":[null,{"id":"u:abc","title":"Life"}]}}""",
        ) as NavigationEvent
        assertEquals(
            SidebarPrefs(
                order = listOf("inbox", "todos"),
                groups = listOf(SidebarPageGroup("u:abc", "Life")),
                extraFields = mapOf("more" to JsonPrimitive(false)),
            ),
            tolerant.pages,
        )
    }

    @Test fun sidebarPrefsEnforcesContractConstraintsOnConstructionCopyAndWire() {
        assertEquals(SidebarPrefs.Empty, SidebarPrefs.parse(null))
        assertEquals(SidebarPrefs.Empty, SidebarPrefs.parse(""))
        assertEquals(SidebarPrefs.Empty, SidebarPrefs.parse("{not-json"))
        assertEquals(SidebarPrefs.Empty, SidebarPrefs.parse("[]"))
        assertEquals(SidebarPrefs.Empty, SidebarPrefs.parse("\"string\""))

        val parsed = SidebarPrefs.parse(
            """
            {
              "order": ["inbox", "", 123, "todos"],
              "shown": [true, "p:ext/a"],
              "hidden": ["routines", null],
              "more": false,
              "unknown_field": {"nested": true},
              "groups": [null, {"id": 42}, {"id": ""}, {"id": "u:abc", "title": "Life"}, {"id": "work", "title": ""}],
              "assign": {"health": "u:abc", "bad": 99, "kb": ""},
              "removed": ["finance", "", 7]
            }
            """.trimIndent(),
        )
        assertEquals(listOf("inbox", "todos"), parsed.order)
        assertEquals(listOf("p:ext/a"), parsed.shown)
        assertEquals(listOf("routines"), parsed.hidden)
        assertEquals(
            listOf(SidebarPageGroup("", null), SidebarPageGroup("u:abc", "Life"), SidebarPageGroup("work", null)),
            parsed.groups,
        )
        assertEquals(mapOf("health" to "u:abc", "kb" to ""), parsed.assign)
        assertEquals(listOf("finance"), parsed.removed)

        // Direct construction and copy() hold every server bound in the value type itself.
        val emojiTitle = "🔥".repeat(45)
        val constructed = SidebarPrefs(
            order = listOf("inbox", "INVALID KEY", "p:-pages/index", "inbox"),
            shown = listOf("p:ext/one"),
            hidden = listOf("routines"),
            groups = listOf(
                SidebarPageGroup("", null),
                SidebarPageGroup("u:life1", emojiTitle),
                SidebarPageGroup("u:blank", "   "),
                SidebarPageGroup("u:life1", "Duplicate"),
                SidebarPageGroup("finance", "  Money  "),
            ),
            assign = mapOf("health" to "u:life1", "bad key" to "", "kb" to "INVALID_GROUP"),
            removed = listOf("", "u:life1", "legacy-group", "legacy-group"),
        )
        assertEquals(listOf("inbox", "p:-pages/index"), constructed.order)
        assertEquals(listOf("p:ext/one"), constructed.shown)
        assertEquals(listOf("routines"), constructed.hidden)
        assertEquals(3, constructed.groups.size)
        assertEquals(SidebarPageGroup("", null), constructed.groups[0])
        assertEquals("u:life1", constructed.groups[1].id)
        assertEquals(SIDEBAR_GROUP_TITLE_MAX, constructed.groups[1].title!!.codePointCount(0, constructed.groups[1].title!!.length))
        assertEquals(SidebarPageGroup("finance", "Money"), constructed.groups[2])
        assertEquals(mapOf("health" to "u:life1"), constructed.assign)
        assertEquals(listOf("legacy-group"), constructed.removed)

        val copied = constructed.copy(order = listOf("todos", "BAD KEY", "todos"))
        assertEquals(listOf("todos"), copied.order)

        // Wire round-trip emits required order/shown/hidden arrays and omits empty optional fields.
        val emptyUpdate = JsonCodec.parseToJsonElement(NavigationWire.encodePagesUpdate(SidebarPrefs.Empty)) as JsonObject
        assertEquals(setOf("pages"), emptyUpdate.keys)
        val emptyPages = emptyUpdate["pages"] as JsonObject
        assertEquals(setOf("order", "shown", "hidden"), emptyPages.keys)
        assertTrue((emptyPages["order"] as JsonArray).isEmpty())
        assertTrue((emptyPages["shown"] as JsonArray).isEmpty())
        assertTrue((emptyPages["hidden"] as JsonArray).isEmpty())

        assertNull(NavigationWire.decode("{}").pages)
        assertNull(NavigationWire.decode("""{"pages":null}""").pages)
        assertNull(NavigationWire.decode("""{"pages":"bad"}""").pages)
        assertEquals(SidebarPrefs.Empty, NavigationWire.decode("""{"pages":{}}""").pages)
        assertEquals(constructed, SidebarPrefs.parse(SidebarPrefs.encode(constructed)))
        assertTrue(constructed.isChosen)
        assertFalse(SidebarPrefs.Empty.isChosen)

        assertEquals("p:example/usage", canonicalSidebarPageKey("extension:example/usage"))
        assertEquals("p:example/usage", canonicalSidebarPageKey("p:example/usage"))
        assertEquals("inbox", canonicalSidebarPageKey("inbox"))
    }

    @Test fun decodesExtensionUiPlaceWithOptionalNavGroup() {
        val withGroup = JsonCodec.decodeFromString<ExtensionUiPlace>(
            """{"extension":"finance-ext","id":"budget","title":"Budget","placement":"nav_page","icon":"money","group":{"id":"finance","title":"Money"}}""",
        )
        assertNotNull(withGroup.group)
        assertEquals("finance", withGroup.group!!.id)
        assertEquals("Money", withGroup.group!!.title)

        val withoutGroup = JsonCodec.decodeFromString<ExtensionUiPlace>(
            """{"extension":"example-usage","id":"usage","title":"Usage","placement":"nav_page"}""",
        )
        assertNull(withoutGroup.group)
        assertTrue(withoutGroup.placement == "nav_page")
    }
}
