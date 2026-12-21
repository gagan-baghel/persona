package persona.core.domain.tasks

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.junit.runners.Parameterized
import persona.core.contracts.FeedItem
import persona.core.contracts.Interaction
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayEntries
import persona.core.contracts.generated.ConversationTrayEpoch
import persona.core.domain.FixtureReader
import java.time.Instant

/**
 * Replays the shared conversation tray fixtures in `spec/fixtures/entries/cases.json` and
 * `spec/fixtures/entries/tray/cases.json` (aligned with `web/src/lib/assistant-tray-fixture.test.ts`, #25810):
 * verifies that applying the manager's `expected.tray` via [withTrayRunning] reproduces the exact
 * server running count (`n`), row order, root grouping, uncounted markers, and shelved list.
 */
@RunWith(Parameterized::class)
class AssistantTrayFixtureTest(
    private val label: String,
    private val isTrayGroupingFile: Boolean,
    private val fixture: FixtureReader.Case,
) {
    @Test fun replaysServerTrayRunningProjection() {
        val input = fixture.value.getValue("input").jsonObject
        val expected = fixture.value.getValue("expected").jsonObject
        val trayJson = expected["tray"]?.jsonObject ?: return
        val wantEntries = JsonCodec.decodeFromJsonElement(ConversationTrayEntries.serializer(), trayJson)
        val wantRunning = wantEntries.running ?: return

        val todos = input.list<Todo>("todos")
        val own = assistantEntries(
            conversation = input.getValue("conversation").jsonPrimitive.content,
            main = input["main"]?.jsonPrimitive?.content,
            todos = todos,
            sessions = input.list<Session>("sessions"),
            interactions = input.list<Interaction>("interactions"),
            plans = input.getValue("plans").jsonObject.values.map { JsonCodec.decodeFromJsonElement<TaskPlan>(it) },
            feed = input.list<FeedItem>("feed"),
            now = Instant.parse(input.getValue("now").jsonPrimitive.content).toEpochMilli(),
        )

        // Verify fixture invariant: n equals distinct counted groups, and every root exists in rows/shelved.
        val countedGroups = wantRunning.rows.orEmpty()
            .filterNot { it.uncounted == true }
            .map { (it.root ?: it.key).raw }
            .toSet()
        assertEquals(label, wantRunning.n, countedGroups.size)
        val allWantKeys = (wantRunning.rows.orEmpty() + wantRunning.shelved.orEmpty()).map { it.key.raw }.toSet()
        for (row in wantRunning.rows.orEmpty() + wantRunning.shelved.orEmpty()) {
            row.root?.let { root -> assertTrue("$label: root ${root.raw} missing from $allWantKeys", root.raw in allWantKeys) }
        }

        // Apply server tray onto Android's local entries.
        val serverTray = ConversationTray(
            epoch = ConversationTrayEpoch("fixture"),
            rev = 1,
            asOf = 1796000000000L,
            entries = wantEntries,
        )
        val got = withTrayRunning(own, serverTray, todos)

        // Exact server count parity.
        assertEquals(label, wantRunning.n, got.runningCount)
        assertEquals(label, wantRunning.n, got.entries.runningCount)

        val wantRowKeys = wantRunning.rows.orEmpty().map { it.key.raw }
        val wantShelvedKeys = wantRunning.shelved.orEmpty().map { it.key.raw }
        val wantReviewKeys = wantEntries.review?.rows.orEmpty().map { it.key.raw }

        if (isTrayGroupingFile || wantReviewKeys.isEmpty()) {
            // 100% exact match on rows, order, shelved, roots, and uncounted flags.
            assertEquals(label, wantRowKeys, got.entries.running.map { it.key })
            assertEquals(label, wantShelvedKeys, got.entries.shelved.map { it.key })
        } else {
            // Android intentionally keeps supervisor-review rows visible in In progress (no separate Review entry yet):
            // server running rows come first in exact server order, followed only by those supervisor-review rows.
            assertEquals(label, wantRowKeys, got.entries.running.take(wantRowKeys.size).map { it.key })
            val extraKeys = got.entries.running.drop(wantRowKeys.size).map { it.key }.toSet()
            assertEquals(label, wantReviewKeys.toSet(), extraKeys)
            assertEquals(label, wantShelvedKeys, got.entries.shelved.map { it.key })
        }

        // Verify every server row's root assignment is preserved identically.
        for (row in wantRunning.rows.orEmpty() + wantRunning.shelved.orEmpty()) {
            if (!row.key.raw.startsWith("task:")) continue
            val taskId = row.key.raw.removePrefix("task:")
            val expectedRoot = row.root?.raw?.removePrefix("task:") ?: taskId
            assertEquals("$label: root for $taskId", expectedRoot, got.entries.runningRoots[taskId])
        }

        // Verify uncounted markers match the server tray.
        val expectedUncounted = wantRunning.rows.orEmpty().filter { it.uncounted == true }.map { it.key.raw }.toSet()
        assertEquals(label, expectedUncounted, got.uncountedKeys)

        // On the tray grouping cases, verify local trayTaskRoots also agrees with the server roots!
        if (isTrayGroupingFile) {
            val localRoots = own.runningRoots
            for (row in wantRunning.rows.orEmpty() + wantRunning.shelved.orEmpty()) {
                if (!row.key.raw.startsWith("task:")) continue
                val taskId = row.key.raw.removePrefix("task:")
                val expectedRoot = row.root?.raw?.removePrefix("task:") ?: taskId
                assertEquals("$label: local trayTaskRoots for $taskId", expectedRoot, localRoots[taskId])
            }
        }
    }

    private inline fun <reified T> JsonObject.list(name: String): List<T> =
        getValue(name).jsonArray.map { JsonCodec.decodeFromJsonElement<T>(it) }

    companion object {
        @JvmStatic
        @Parameterized.Parameters(name = "{0}")
        fun cases(): List<Array<Any>> {
            val entriesCases = FixtureReader.read("entries").map { c ->
                val name = c.value.getValue("name").jsonPrimitive.content
                arrayOf<Any>("entries/$name", false, c)
            }
            val trayCases = FixtureReader.read("entries/tray")
                .filter { it.file == "cases.json" }
                .map { c ->
                    val name = c.value.getValue("name").jsonPrimitive.content
                    arrayOf<Any>("entries/tray/$name", true, c)
                }
            return entriesCases + trayCases
        }
    }
}
