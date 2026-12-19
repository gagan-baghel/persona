@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)

package persona.module.knowledge

import androidx.lifecycle.ViewModelStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import java.io.IOException

class KnowledgeTopicsTest {
    @Test fun parseTopicAliasesSplitsTrimsAndDeduplicates() {
        assertEquals(
            listOf("CI", "Gradle", "Build System", "构建"),
            parseTopicAliases(" CI, Gradle，Build System; CI\n 构建 ; "),
        )
        assertEquals(emptyList<String>(), parseTopicAliases(" , ; \n "))
    }

    @Test fun topicCurationFormComputesMinimalUpdateDiff() {
        val entry = KnowledgeEntry("topics", "build", "Build", "Old note", importance = "P2", relevance = 40, tags = listOf("ci"))
        val detail = KnowledgeDetail(
            kind = "topics",
            id = "build",
            path = "data/topics/build",
            meta = buildJsonObject {
                put("name", "Build")
                put("note", "Old note")
                put("aliases", JsonArray(listOf(JsonPrimitive("Gradle"), JsonPrimitive("OldAlias"))))
                put("dirty", true)
            },
        )
        assertEquals(TopicMeta(aliases = listOf("Gradle", "OldAlias"), dirty = true, note = "Old note"), detail.topicMeta)

        val initial = TopicCurationForm.of(entry, detail)
        assertTrue(initial.canSave)

        // Unchanged metadata omits name, note, aliases, removeAliases
        val unchanged = initial.toUpdate(initial)
        assertNull(unchanged.name)
        assertNull(unchanged.note)
        assertNull(unchanged.aliases)
        assertNull(unchanged.removeAliases)
        assertEquals("P2", unchanged.importance)
        assertEquals(40, unchanged.relevance)
        assertEquals(listOf("ci"), unchanged.tags)

        // Edited metadata emits exact diff
        val edited = initial.copy(
            name = "  Build Pipeline  ",
            note = "  Updated note  ",
            aliases = "Gradle, Bazel, CI",
            importance = "P1",
            relevance = 75,
            tags = "ci android",
        )
        val diff = edited.toUpdate(initial)
        assertEquals("Build Pipeline", diff.name)
        assertEquals("Updated note", diff.note)
        assertEquals(listOf("Bazel", "CI"), diff.aliases)
        assertEquals(listOf("OldAlias"), diff.removeAliases)
        assertEquals("P1", diff.importance)
        assertEquals(75, diff.relevance)
        assertEquals(listOf("ci", "android"), diff.tags)

        assertFalse(initial.copy(name = "   ").canSave)
    }

    @Test fun viewModelLoadsTogglesAndRollsBackTopicsCurationState() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val store = ViewModelStore()
        try {
            val repo = TopicsFakeRepo(curationEnabled = true)
            val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
            val vm = KnowledgeViewModel(connection, StandardTestDispatcher(testScheduler), initialKind = KnowledgeKind.Topics)
            store.put("vm", vm)
            backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { vm.page.collect() }
            runCurrent()

            assertTrue(vm.topicsCuration.value.supported)
            assertTrue(vm.topicsCuration.value.loaded)
            assertEquals(true, vm.topicsCuration.value.enabled)
            assertNull(vm.topicsCuration.value.loadError)
            assertEquals(listOf("build", "testing"), vm.page.value.entries.map { it.id })

            // Tag filter on Topics
            vm.tag("android")
            runCurrent()
            assertEquals(listOf("build"), vm.page.value.entries.map { it.id })

            // Toggle off succeeds
            vm.setTopicsCuration(false)
            runCurrent()
            assertEquals(false, vm.topicsCuration.value.enabled)
            assertFalse(vm.topicsCuration.value.busy)
            assertNull(vm.topicsCuration.value.saveError)
            assertEquals(listOf(false), repo.toggles)

            // Toggle on fails -> rolls back to false with saveError
            repo.failToggle = true
            vm.setTopicsCuration(true)
            runCurrent()
            assertEquals(false, vm.topicsCuration.value.enabled)
            assertFalse(vm.topicsCuration.value.busy)
            assertNotNull(vm.topicsCuration.value.saveError)
        } finally {
            backgroundScope.cancel()
            store.clear()
            runCurrent()
            Dispatchers.resetMain()
        }
    }

    @Test fun viewModelHandlesUnsupportedCurationEndpointGracefully() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val store = ViewModelStore()
        try {
            val repo = object : KnowledgeRepository {
                override val scope = HubScope("demo", "legacy")
                override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList(emptyList())
                override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(kind.wire, id, "data/$id")
                override suspend fun search(query: String) = emptyList<KnowledgeHit>()
            }
            val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
            val vm = KnowledgeViewModel(connection, StandardTestDispatcher(testScheduler), initialKind = KnowledgeKind.Topics)
            store.put("vm", vm)
            backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { vm.page.collect() }
            runCurrent()

            assertFalse(vm.topicsCuration.value.supported)
            assertTrue(vm.topicsCuration.value.loaded)
            assertNull(vm.topicsCuration.value.loadError)
        } finally {
            backgroundScope.cancel()
            store.clear()
            runCurrent()
            Dispatchers.resetMain()
        }
    }

    @Test fun detailViewModelSavesTopicCurationUpdateAndSurfacesErrors() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val store = ViewModelStore()
        try {
            val repo = TopicsFakeRepo(curationEnabled = true)
            val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
            val sender = object : MainConversationSender {
                override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
                override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
            }
            val detailVm = KnowledgeDetailViewModel(KnowledgeKind.Topics, "build", connection, sender)
            store.put("detail", detailVm)
            backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { detailVm.page.collect() }
            runCurrent()

            val update = KnowledgeUpdate(
                importance = "P0",
                relevance = 95,
                tags = listOf("android"),
                name = "Build Pipeline",
                note = "Fast builds",
                aliases = listOf("CI"),
                removeAliases = listOf("OldAlias"),
            )
            detailVm.saveTags(update)
            runCurrent()
            assertEquals(1, detailVm.tagging.value.saved)
            assertNull(detailVm.tagging.value.error)
            assertEquals(listOf(update), repo.updates)

            repo.failUpdate = true
            detailVm.saveTags(update.copy(name = "Broken"))
            runCurrent()
            assertEquals(1, detailVm.tagging.value.saved)
            assertNotNull(detailVm.tagging.value.error)
        } finally {
            backgroundScope.cancel()
            store.clear()
            runCurrent()
            Dispatchers.resetMain()
        }
    }

    private class TopicsFakeRepo(var curationEnabled: Boolean) : KnowledgeRepository {
        override val scope = HubScope("demo", "topics-test")
        val toggles = mutableListOf<Boolean>()
        val updates = mutableListOf<KnowledgeUpdate>()
        var failToggle = false
        var failUpdate = false

        override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList {
            val all = listOf(
                KnowledgeEntry("topics", "build", "Build", "Gradle builds", tags = listOf("android"), extra = "3"),
                KnowledgeEntry("topics", "testing", "Testing", "Unit tests", tags = listOf("qa"), extra = "2"),
            )
            val filtered = if (tag == null) all else all.filter { tag in it.tags.orEmpty() }
            return KnowledgeList(filtered, listOf("android", "qa"))
        }

        override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(
            kind = kind.wire,
            id = id,
            path = "data/${kind.wire}/$id",
            meta = buildJsonObject {
                put("name", "Build")
                put("note", "Gradle builds")
                put("aliases", JsonArray(listOf(JsonPrimitive("OldAlias"))))
            },
            points = listOf(TopicPoint("p1", listOf("Gradle"), "decision", "Use --no-daemon on CI", why = "Avoids OOM")),
        )

        override suspend fun search(query: String) = emptyList<KnowledgeHit>()

        override suspend fun update(kind: KnowledgeKind, id: String, update: KnowledgeUpdate) {
            if (failUpdate) throw IOException("save failed")
            updates += update
        }

        override suspend fun topicsCurationEnabled(): Boolean = curationEnabled

        override suspend fun setTopicsCurationEnabled(enabled: Boolean): Boolean {
            if (failToggle) throw IOException("network error")
            toggles += enabled
            curationEnabled = enabled
            return enabled
        }
    }
}
