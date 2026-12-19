package persona.module.knowledge

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.KnowledgeMapRoute
import persona.core.navigation.Navigator
import java.io.IOException

@OptIn(ExperimentalTestApi::class)
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h1100dp-xhdpi")
class KnowledgeTopicsScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class FakeTopicsRepo : KnowledgeRepository {
        override val scope = HubScope("demo", "topics-screen")
        var curationEnabled = true
        var failUpdate = false
        val savedUpdates = mutableListOf<KnowledgeUpdate>()

        override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList =
            if (kind == KnowledgeKind.Topics) {
                KnowledgeList(
                    items = listOf(
                        KnowledgeEntry("topics", "gradle", "Gradle Builds", "CI build rules", tags = listOf("ci"), extra = "2"),
                    ),
                    tags = listOf("ci"),
                )
            } else {
                KnowledgeList(emptyList())
            }

        override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = KnowledgeDetail(
            kind = KnowledgeKind.Topics.wire,
            id = id,
            path = "data/topics/$id",
            meta = buildJsonObject {
                put("name", "Gradle Builds")
                put("note", "CI build rules")
                put("aliases", JsonArray(listOf(JsonPrimitive("Gradle"), JsonPrimitive("CI"))))
                put("dirty", true)
            },
            summary = "RAW_SUMMARY_DUPLICATE_SHOULD_NOT_SHOW",
            points = listOf(
                TopicPoint("p1", null, "concept", "Use lockfile for Gradle runs"),
                TopicPoint("p2", listOf("Memory"), "pitfall", "Avoid high worker counts", why = "Triggers OOM on 12GB slots"),
            ),
        )

        override suspend fun entry(kind: KnowledgeKind, id: String) = KnowledgeDetailResponse(detail(kind, id))
        override suspend fun search(query: String) = emptyList<KnowledgeHit>()
        override suspend fun topicsCurationEnabled(): Boolean = curationEnabled
        override suspend fun setTopicsCurationEnabled(enabled: Boolean): Boolean {
            curationEnabled = enabled
            return enabled
        }
        override suspend fun update(kind: KnowledgeKind, id: String, update: KnowledgeUpdate) {
            if (failUpdate) throw IOException("save error")
            savedUpdates += update
        }
    }

    private class RecordingNav : Navigator {
        val opened = mutableListOf<NavKey>()
        override fun navigate(key: NavKey) { opened += key }
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private object NoSender : MainConversationSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
    }

    @Test fun topicsTabShowsCurationSwitchOpenMapAndTopicList() {
        val repo = FakeTopicsRepo()
        val nav = RecordingNav()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeViewModel(connection, initialKind = KnowledgeKind.Topics)

        rule.setContent { PersonaTheme { KnowledgeScreen(vm, nav) } }
        rule.waitUntilExactlyOneExists(hasTestTag("knowledge-topics-curation-switch"), 5_000)

        rule.onNodeWithTag("knowledge-topics-curation-switch").assertIsDisplayed().assertIsOn()
        rule.onNodeWithText("Gradle Builds").assertIsDisplayed()

        // Toggle off curation switch
        rule.onNodeWithTag("knowledge-topics-curation-switch").performClick()
        rule.waitUntil(5_000) { !repo.curationEnabled }
        rule.onNodeWithTag("knowledge-topics-curation-switch").assertIsOff()

        // Tap "Open the knowledge map"
        rule.onNodeWithTag("knowledge-topics-open-map").performClick()
        assertTrue(nav.opened.any { it is KnowledgeMapRoute })
    }

    @Test fun topicDetailRendersSubtopicsAliasesHidesDuplicateSummaryAndEditsTopic() {
        val repo = FakeTopicsRepo()
        val nav = RecordingNav()
        val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val detailVm = KnowledgeDetailViewModel(KnowledgeKind.Topics, "gradle", connection, NoSender)

        rule.setContent { PersonaTheme { KnowledgeDetailScreen(detailVm, nav, openLinkInApp = {}) } }
        rule.waitUntilExactlyOneExists(hasText("Use lockfile for Gradle runs"), 5_000)

        // Subtopic grouping, aliases, and pending curation notice render; raw summary.md is NOT duplicated
        rule.onNodeWithText("Memory").assertIsDisplayed()
        rule.onNodeWithText("Avoid high worker counts").assertIsDisplayed()
        rule.onNodeWithTag("knowledge-topic-pending").assertIsDisplayed()
        rule.onNodeWithTag("knowledge-topic-aliases").assertIsDisplayed()
        assertEquals(0, rule.onAllNodes(hasText("RAW_SUMMARY_DUPLICATE_SHOULD_NOT_SHOW")).fetchSemanticsNodes().size)

        // Open Topic Curation Editor and edit name + aliases
        rule.onNodeWithContentDescription("Tag").performClick()
        rule.waitUntilExactlyOneExists(hasTestTag("knowledge-topic-editor-name"), 5_000)

        val nameField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("knowledge-topic-editor-name")))
        nameField.performTextClearance()
        nameField.performTextInput("Gradle & CI")
        val aliasesField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("knowledge-topic-editor-aliases")))
        aliasesField.performTextClearance()
        aliasesField.performTextInput("Gradle, Build")
        rule.onNodeWithTag("knowledge-topic-editor-save").performScrollTo().performClick()

        rule.waitUntil(5_000) { repo.savedUpdates.size == 1 }
        val saved = repo.savedUpdates.single()
        assertEquals("Gradle & CI", saved.name)
        assertEquals(listOf("Build"), saved.aliases)
        assertEquals(listOf("CI"), saved.removeAliases)

        // Error state when save fails keeps editor open and shows error notice
        repo.failUpdate = true
        rule.onNodeWithContentDescription("Tag").performClick()
        rule.waitUntilExactlyOneExists(hasTestTag("knowledge-topic-editor-save"), 5_000)
        rule.onNodeWithTag("knowledge-topic-editor-save").performScrollTo().performClick()
        rule.waitUntilExactlyOneExists(hasTestTag("knowledge-topic-editor-error"), 5_000)
        rule.onNodeWithTag("knowledge-topic-editor-error").assertIsDisplayed()
    }
}
