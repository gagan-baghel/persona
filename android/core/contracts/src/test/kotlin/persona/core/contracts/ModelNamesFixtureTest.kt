package persona.core.contracts

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/**
 * Replays every case in `spec/fixtures/model-names/names.json` against [ModelNames] (#26575 / #26534 / #27373),
 * and verifies wire compatibility for `Session.requested_model` and `Item.model_switch`.
 */
class ModelNamesFixtureTest {
    private val fixtureFile: File
        get() = File(System.getProperty("persona.repo.root"), "spec/fixtures/model-names/names.json")

    @Test fun everyFixtureDisplayAndContextCaseMatchesExactly() {
        val root = Json.parseToJsonElement(fixtureFile.readText()).jsonObject
        val displayCases = root.getValue("display").jsonArray
        assertTrue("expected non-empty display fixture list", displayCases.isNotEmpty())
        for (entry in displayCases) {
            val arr = entry.jsonArray
            val id = arr[0].jsonPrimitive.content
            val expectedName = arr[1].jsonPrimitive.content
            val expectedContext = arr.getOrNull(2)?.jsonPrimitive?.content.orEmpty()
            assertEquals("display($id)", expectedName, ModelNames.display(id))
            assertEquals("contextSize($id)", expectedContext, ModelNames.contextSize(id))
        }
    }

    @Test fun everyFixtureSameCaseMatchesExactly() {
        val root = Json.parseToJsonElement(fixtureFile.readText()).jsonObject
        val sameCases = root.getValue("same").jsonArray
        assertTrue("expected non-empty same fixture list", sameCases.isNotEmpty())
        for (entry in sameCases) {
            val arr = entry.jsonArray
            val picked = arr[0].jsonPrimitive.content
            val answered = arr[1].jsonPrimitive.content
            val expected = arr[2].jsonPrimitive.boolean
            assertEquals("same($picked, $answered)", expected, ModelNames.same(picked, answered))
        }
    }

    @Test fun cleansMarkdownAnsiQuotesAndClaudeCodeSavedDefaultSuffix() {
        assertEquals("Opus 5.5", ModelNames.clean("`Opus 5.5` and saved as your default for new sessions"))
        assertEquals("seed Lite", ModelNames.clean("\u001B[1m\"**seed Lite**\"\u001B[0m"))
        assertEquals("Seed Lite", ModelNames.display("`seed Lite` and saved as your default for new sessions"))
        assertTrue(ModelNames.same("`seed Lite` and saved as your default for new sessions", "vendor/seed-lite-20261124-1"))
        assertFalse(ModelNames.same("opus", "seed-ultrafast"))
        assertFalse(ModelNames.same("custom-model", "claude-opus-5-5"))
    }

    @Test fun stripsContextQualifiersWhileKeepingNonContextQualifiers() {
        assertEquals("Opus 5.5" to "1M", ModelNames.withoutContextQualifier("Opus 5.5 (1M context)"))
        assertEquals("Opus" to "1M", ModelNames.withoutContextQualifier("Opus [1m]"))
        assertEquals("Default (recommended)" to "", ModelNames.withoutContextQualifier("Default (recommended)"))
    }

    @Test fun wireDecodesRequestedModelDistinctlyFromAbsentAndModelSwitchNotices() {
        val absent = JsonCodec.decodeFromString<Session>("""{"session_id":"s1","model":"gateway/seed-echo"}""")
        assertNull(absent.requestedModel)
        assertEquals("gateway/seed-echo", absent.model)

        val defaultRequested = JsonCodec.decodeFromString<Session>(
            """{"session_id":"s2","model":"gateway/seed-echo","requested_model":""}""",
        )
        assertEquals("", defaultRequested.requestedModel)

        val explicitRequested = JsonCodec.decodeFromString<Session>(
            """{"session_id":"s3","model":"gateway/seed-echo","requested_model":"seed-ultrafast[1m]"}""",
        )
        assertEquals("seed-ultrafast[1m]", explicitRequested.requestedModel)

        val legacyNotice = JsonCodec.decodeFromString<Item>(
            """{"id":"n1","seq":1,"role":"system","kind":"notice","text":"Set model to sonnet"}""",
        )
        assertNull(legacyNotice.modelSwitch)

        val silentSwitch = JsonCodec.decodeFromString<Item>(
            """{"id":"n2","seq":2,"role":"system","kind":"notice","text":"Switched model","model_switch":"claude-sonnet-4-5"}""",
        )
        assertEquals("claude-sonnet-4-5", silentSwitch.modelSwitch)

        val defaultSwitch = JsonCodec.decodeFromString<Item>(
            """{"id":"n3","seq":3,"role":"system","kind":"notice","text":"Switched model","model_switch":""}""",
        )
        assertEquals("", defaultSwitch.modelSwitch)
    }
}
