package persona.module.knowledge

import android.content.ClipboardManager
import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeDetailResponse
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.TopicPoint
import persona.core.contracts.api.TopicSource
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.time.LocalDate
import java.util.Locale

@OptIn(ExperimentalTestApi::class)
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class KnowledgeMapExportScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class CountingRepo(
        private val topics: List<KnowledgeEntry>,
        private val details: Map<String, KnowledgeDetail>,
        private val projects: List<KnowledgeEntry> = emptyList(),
    ) : KnowledgeRepository {
        override val scope = HubScope("demo", "map-export")
        var listCalls = 0
        var detailCalls = 0

        override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList {
            listCalls++
            return KnowledgeList(if (kind == KnowledgeKind.Topics) topics else projects)
        }

        override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail {
            detailCalls++
            return details[id] ?: KnowledgeDetail(kind.wire, id, "data/${kind.wire}/$id")
        }

        override suspend fun entry(kind: KnowledgeKind, id: String) = KnowledgeDetailResponse(detail(kind, id))
        override suspend fun search(query: String) = emptyList<KnowledgeHit>()
    }

    private object NoNav : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun sampleRepo(): CountingRepo {
        val loose = (1..4).map { i -> TopicPoint("l$i", null, "fact", "Loose fact $i") }
        val points = loose + listOf(
            TopicPoint(
                id = "p5",
                path = listOf("Sowing"),
                kind = "practice",
                text = "Sow after the last frost",
                why = "Seedlings rot in cold soil",
                sources = listOf(TopicSource("chats", "c1")),
                confirmed = "2026-11-20",
            ),
        )
        return CountingRepo(
            topics = listOf(KnowledgeEntry("topics", "garden", "Gardening", "Balcony vegetables", extra = "5")),
            details = mapOf(
                "garden" to KnowledgeDetail(
                    kind = "topics",
                    id = "garden",
                    path = "data/topics/garden",
                    meta = buildJsonObject { put("name", "Gardening") },
                    points = points,
                    links = listOf(KnowledgeEntry("chats", "c1", "Seed swap chat")),
                ),
            ),
            projects = listOf(KnowledgeEntry("projects", "p1", "Weather App", extra = "short · active")),
        )
    }

    @Test
    fun copyMarkdownWritesInMemoryTreeToClipboardWithoutExtraHubRequests() {
        val repo = sampleRepo()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeMapViewModel(connection)

        rule.setContent { PersonaTheme { KnowledgeMapScreen(model, NoNav, "assistant") } }
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }

        val listBefore = repo.listCalls
        val detailBefore = repo.detailCalls

        rule.onNodeWithTag("knowledge-map-export-download").assertIsDisplayed()
        rule.onNodeWithTag("knowledge-map-export-copy").assertIsDisplayed().performClick()

        rule.waitUntilExactlyOneExists(hasText("Copied the topic tree as Markdown"), 5_000)

        val clipboard = rule.activity.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        val copied = clipboard.primaryClip?.getItemAt(0)?.text?.toString().orEmpty()
        assertTrue(copied.startsWith("# Knowledge\n\n## Gardening\n\nBalcony vegetables\n\n"))
        assertTrue(copied.contains("- **Fact**: Loose fact 1"))
        assertTrue(copied.contains("- **Fact**: Loose fact 4"))
        assertFalse(copied.contains("Other"))
        assertTrue(copied.contains("### Sowing\n\n- **How to**: Sow after the last frost (reason: Seedlings rot in cold soil; from Seed swap chat; confirmed "))
        assertEquals(listBefore, repo.listCalls)
        assertEquals(detailBefore, repo.detailCalls)
    }

    @Test
    fun downloadMarkdownInvokesSaverAndHandlesSavedCancelledFailedAndNoPicker() {
        val repo = sampleRepo()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeMapViewModel(connection)
        val savedCalls = mutableListOf<Pair<String, String>>()
        var nextResult: MapExportSaveResult = MapExportSaveResult.Saved("knowledge-topics-2026-12-14.md")
        val saver = TopicTreeMarkdownSaver { fileName, markdown, onResult ->
            savedCalls += fileName to markdown
            onResult(nextResult)
        }

        rule.setContent {
            CompositionLocalProvider(LocalTopicTreeMarkdownSaver provides saver) {
                PersonaTheme { KnowledgeMapScreen(model, NoNav, "assistant") }
            }
        }
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }

        // Saved
        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        rule.waitUntilExactlyOneExists(hasText("Saved knowledge-topics-2026-12-14.md"), 5_000)
        assertEquals(1, savedCalls.size)
        assertTrue(savedCalls[0].first.matches(Regex("""knowledge-topics-\d{4}-\d{2}-\d{2}\.md""")))
        assertTrue(savedCalls[0].second.contains("## Gardening"))

        // Dismiss feedback, then cancel -> stays silent with no error
        rule.onNodeWithText("Close").performClick()
        nextResult = MapExportSaveResult.Cancelled
        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-map-export-feedback").assertDoesNotExist()

        // No picker
        nextResult = MapExportSaveResult.NoPicker
        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        rule.waitUntilExactlyOneExists(hasText("No file picker is available on this device."), 5_000)

        // Write failure
        nextResult = MapExportSaveResult.Failed
        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        rule.waitUntilExactlyOneExists(hasText("Couldn’t save Markdown. Try again."), 5_000)
    }

    @Test
    fun hidesExportActionsWhenTopicTreeIsEmptyOrOnProjectsSide() {
        val emptyRepo = CountingRepo(
            topics = emptyList(),
            details = emptyMap(),
            projects = listOf(KnowledgeEntry("projects", "p1", "Weather App", extra = "short · active")),
        )
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(emptyRepo) }
        val model = KnowledgeMapViewModel(connection)

        rule.setContent { PersonaTheme { KnowledgeMapScreen(model, NoNav, "assistant") } }
        rule.waitUntilExactlyOneExists(hasText("No topics yet"), 10_000)
        rule.onNodeWithTag("knowledge-map-export-actions").assertDoesNotExist()

        // Switch to Projects side -> still hidden even though Projects has items
        rule.onNodeWithText("Projects").performClick()
        rule.waitUntilExactlyOneExists(hasText("Weather App"), 10_000)
        rule.onNodeWithTag("knowledge-map-export-actions").assertDoesNotExist()
    }

    @Test
    fun safCreateDocumentLauncherWritesUtf8MarkdownToChosenUri() {
        val repo = sampleRepo()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeMapViewModel(connection)
        val outFile = java.io.File.createTempFile("kb-map-export-test-", ".md").apply { deleteOnExit() }
        var launchedName: String? = null
        val registry = object : androidx.activity.result.ActivityResultRegistry() {
            override fun <I, O> onLaunch(
                requestCode: Int,
                contract: androidx.activity.result.contract.ActivityResultContract<I, O>,
                input: I,
                options: androidx.core.app.ActivityOptionsCompat?,
            ) {
                launchedName = input as? String
                dispatchResult(requestCode, android.net.Uri.fromFile(outFile))
            }
        }
        val owner = object : androidx.activity.result.ActivityResultRegistryOwner {
            override val activityResultRegistry = registry
        }

        rule.setContent {
            CompositionLocalProvider(androidx.activity.compose.LocalActivityResultRegistryOwner provides owner) {
                PersonaTheme { KnowledgeMapScreen(model, NoNav, "assistant") }
            }
        }
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }

        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        val expectedName = topicTreeExportFileName()
        rule.waitUntilExactlyOneExists(hasText("Saved $expectedName"), 10_000)
        assertEquals(expectedName, launchedName)
        val written = outFile.readText(Charsets.UTF_8)
        assertTrue(written.startsWith("# Knowledge\n\n## Gardening\n\nBalcony vegetables\n\n"))
        assertTrue(written.contains("### Sowing\n\n- **How to**: Sow after the last frost"))
    }

    @Test
    fun safCreateDocumentSurvivesStateRestorationWithoutLeavingEmptyFile() {
        val repo = sampleRepo()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeMapViewModel(connection)
        val outFile = java.io.File.createTempFile("kb-map-export-recreate-", ".md").apply { deleteOnExit() }
        assertEquals(0L, outFile.length())
        var pendingRequestCode: Int? = null
        var launchedName: String? = null
        val registry = object : androidx.activity.result.ActivityResultRegistry() {
            override fun <I, O> onLaunch(
                requestCode: Int,
                contract: androidx.activity.result.contract.ActivityResultContract<I, O>,
                input: I,
                options: androidx.core.app.ActivityOptionsCompat?,
            ) {
                pendingRequestCode = requestCode
                launchedName = input as? String
            }
        }
        val owner = object : androidx.activity.result.ActivityResultRegistryOwner {
            override val activityResultRegistry = registry
        }
        val restorationTester = androidx.compose.ui.test.junit4.StateRestorationTester(rule)

        restorationTester.setContent {
            CompositionLocalProvider(androidx.activity.compose.LocalActivityResultRegistryOwner provides owner) {
                PersonaTheme { KnowledgeMapScreen(model, NoNav, "assistant") }
            }
        }
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }

        // Open SAF picker; result has not returned yet.
        rule.onNodeWithTag("knowledge-map-export-download").performClick()
        rule.waitForIdle()
        val requestCode = requireNotNull(pendingRequestCode)
        val expectedName = requireNotNull(launchedName)

        // Emulate Activity recreation while SAF picker is open: wipes all in-memory remember state
        // (including PendingMarkdownExport) while retaining rememberSaveable and the ActivityResultRegistry.
        restorationTester.emulateSavedInstanceStateRestore()
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }

        // User confirms Save in the SAF picker -> non-null URI arrives after recreation.
        rule.runOnUiThread {
            registry.dispatchResult(requestCode, android.net.Uri.fromFile(outFile))
        }

        rule.waitUntilExactlyOneExists(hasText("Saved $expectedName"), 10_000)
        val written = outFile.readText(Charsets.UTF_8)
        assertTrue("Expected non-empty Markdown after Activity recreation", written.isNotEmpty())
        assertTrue(written.startsWith("# Knowledge\n\n## Gardening\n\nBalcony vegetables\n\n"))
        assertTrue(written.contains("### Sowing\n\n- **How to**: Sow after the last frost"))
    }

    @Test
    fun formatsExportPointDaysByYearAndLocale() {
        val today = LocalDate.of(2026, 12, 14)
        val sameYearEn = formatExportPointDay("2026-11-20", Locale.US, today)
        val otherYearEn = formatExportPointDay("2025-11-20", Locale.US, today)
        assertTrue(sameYearEn.contains("Nov") && sameYearEn.contains("20") && !sameYearEn.contains("2026"))
        assertTrue(otherYearEn.contains("2025") && otherYearEn.contains("20"))
        assertEquals("yesterday", formatExportPointDay("yesterday", Locale.US, today))
    }
}
