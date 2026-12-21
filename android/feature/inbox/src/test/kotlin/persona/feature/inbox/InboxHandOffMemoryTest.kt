package persona.feature.inbox

import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.runTest
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Test
import java.io.File
import persona.core.inbox.*

/** Hand to AI remembers, per source, where an item was last handed (#2121): spec/fixtures/inbox/handoff_memory.json. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class InboxHandOffMemoryTest {
    private val fixture: JsonObject by lazy {
        val root = System.getProperty("persona.repo.root")?.let(::File) ?: generateSequence(File(".").canonicalFile) { it.parentFile }
            .first { File(it, ".git").exists() && File(it, "android").isDirectory }
        Json.parseToJsonElement(File(root, "spec/fixtures/inbox/handoff_memory.json").readText()).jsonObject
    }

    private fun JsonObject.text(name: String): String? = this[name]?.takeIf { it !is JsonNull }?.jsonPrimitive?.content

    @Test fun sourceKeysFollowTheSharedCases() {
        assertEquals(1, fixture["schema_version"]!!.jsonPrimitive.int)
        assertEquals(InboxHandOffMemory.LIMIT, fixture["limit"]!!.jsonPrimitive.int)
        for (case in fixture["keys"]!!.jsonArray.map { it.jsonObject }) {
            val mutes = (case["mutes"] as? JsonArray)?.map { m ->
                val o = m.jsonObject
                InboxMuteOption(o.text("tag")!!, o.text("value")!!, o.text("name")!!)
            }
            assertEquals(case.text("name"), case.text("key"), InboxHandOffMemory.key(case.text("source")!!, mutes))
        }
    }

    @Test fun sharedTargetsRestoreOrRequireExplicitSelection() = runTest {
        val resources = androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>().resources
        for (case in fixture["resolve"]!!.jsonArray.map { it.jsonObject }) {
            val repository = HandOffBarTestRepository()
            val paths = case["listed"]!!.jsonArray.map { it.jsonPrimitive.content }
            repository.snapshot.value = repository.snapshot.value.copy(sessions = paths.map {
                persona.core.domain.sort.AgentSession(persona.core.contracts.Session(
                    it.substringBefore('/'), it.substringAfter('/'), status = "idle"))
            })
            val stored = case.text("remembered")
            val key = checkNotNull(InboxHandOffMemory.key(repository.record))
            val model = InboxHandOffBarModel(repository.record.item.id, repository, backgroundScope, resources)
            model.preselect(entries = stored?.let { listOf(HandOffMemoryEntry(key, it)) }.orEmpty())
            val state = model.state.value
            val name = case.text("name")
            assertEquals(name, case["last_time"]!!.jsonPrimitive.boolean, state.lastTime)
            // A missing or malformed remembered target must never silently route to Main.
            if (case["gone"]!!.jsonPrimitive.boolean || stored != null && case.text("target") == null) {
                assertEquals(name, true, state.lastGone)
                model.queue("Check", false)
                assertEquals(name, HandOffBarPhase.Idle, model.state.value.phase)
            } else {
                assertEquals(name, false, state.lastGone)
                assertEquals(name, case.text("target"), state.target?.stored ?: stored)
            }
        }
    }

    @Test fun targetMemoryIsScopedToTheManager() {
        val record = handOffBarRecord()
        assertEquals("mail|sender:sender@example.com", InboxHandOffMemory.key(record))
        assertEquals("manager:work|mail|sender:sender@example.com", InboxHandOffMemory.key(record.copy(manager = "work")))
    }

    @Test fun oneEntryPerSourceLatestFirst() {
        val recency = fixture["recency"]!!.jsonObject
        var entries = emptyList<HandOffMemoryEntry>()
        for (pair in recency["remember"]!!.jsonArray.map { it.jsonArray }) {
            entries = InboxHandOffMemory.remember(entries, pair[0].jsonPrimitive.content, pair[1].jsonPrimitive.content)
        }
        assertEquals(recency["order"]!!.jsonArray.map { it.jsonPrimitive.content }, entries.map { it.source })
        for ((key, target) in recency["recall"]!!.jsonObject) {
            assertEquals(key, target.takeIf { it !is JsonNull }?.jsonPrimitive?.content, InboxHandOffMemory.recall(entries, key))
        }
    }

    @Test fun keepsTheMostRecentSources() {
        var entries = emptyList<HandOffMemoryEntry>()
        repeat(InboxHandOffMemory.LIMIT + 5) { entries = InboxHandOffMemory.remember(entries, "github|repo:a/$it", "main") }
        assertEquals(InboxHandOffMemory.LIMIT, entries.size)
        assertEquals(null, InboxHandOffMemory.recall(entries, "github|repo:a/0"))
        assertEquals("main", InboxHandOffMemory.recall(entries, "github|repo:a/${InboxHandOffMemory.LIMIT + 4}"))
    }
}
