package persona.module.knowledge

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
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
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.InboxItemRoute
import persona.core.navigation.Navigator
import java.io.File

/**
 * 360dp light and dark Compose UI tests and visual review captures for Knowledge Base deep editing,
 * `?q=` search highlighting, and chat `In Inbox` linkage.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class KnowledgeEditingUiAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/kb-editing-shots").also { it.mkdirs() }

    private fun saveShot(name: String) {
        val bitmap = rule.onNodeWithTag("kb-editing-shot").captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun projectDetailHighlightTreeLessonsConfirmedFactsAndRelationships360dp() {
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        val repo = RichDemoRepository()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeDetailViewModel(
            kind = KnowledgeKind.Projects,
            id = "weather",
            connection = conn,
            sender = EmptyMainSender,
            query = "release",
        )
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("kb-editing-shot").width(360.dp).height(1360.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, RecordingNavigator(), openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()

        // 1. Highlighted title + ?q= search matches + project tree visible at top (Light + Dark + Brief)
        rule.onNodeWithTag("knowledge-detail-highlighted-title").assertExists()
        rule.onNodeWithTag("knowledge-match-0").assertExists()
        rule.onNodeWithTag("knowledge-tree-parent-locked", useUnmergedTree = true).assertExists()
        saveShot("kb-project-highlight-tree-light")
        dark = true
        rule.waitForIdle()
        saveShot("kb-project-highlight-tree-dark")
        dark = false
        style = AppStyle.Brief
        rule.waitForIdle()
        saveShot("kb-project-highlight-brief-light")
        style = AppStyle.Glass
        rule.waitForIdle()

        // 2. Scroll to Lessons + Confirmed facts and open Confirmed facts editor (Light + Dark)
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("project-lessons-header")
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-lesson-l1", useUnmergedTree = true).assertExists()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("confirmed-facts-header")
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-confirmed-facts-edit-button", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-confirmed-facts-input").assertExists()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("project-lessons-header")
        rule.waitForIdle()
        saveShot("kb-lessons-facts-editor-light")
        dark = true
        rule.waitForIdle()
        saveShot("kb-lessons-facts-editor-dark")
        dark = false
        rule.waitForIdle()

        // Save edited confirmed facts
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("confirmed-facts-card")
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("knowledge-confirmed-facts-input")))
            .performTextReplacement("Release freezes every Thursday at 18:00.")
        rule.onNodeWithTag("knowledge-confirmed-facts-save").performClick()
        rule.waitForIdle()
        assertEquals("Release freezes every Thursday at 18:00.", repo.pinned)

        // 3. Scroll to Relationships, verify Locked tag and Removed by you, open removal dialog & toggle lock switch
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("links-header/people")
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-rel-locked-people", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("knowledge-rel-allow-people-sam", useUnmergedTree = true).assertExists()
        saveShot("kb-relationships-light")
        dark = true
        rule.waitForIdle()
        saveShot("kb-relationships-dark")
        dark = false
        rule.waitForIdle()

        rule.onNodeWithTag("knowledge-rel-remove-people-alex", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-rel-lock-switch").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-rel-removal-dialog").assertExists()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    @Test fun chatDetailInInboxViewAndRecentMessageNavigation360dp() {
        var dark by mutableStateOf(false)
        val nav = RecordingNavigator()
        val repo = RichDemoRepository()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeDetailViewModel(
            kind = KnowledgeKind.Chats,
            id = "release-room",
            connection = conn,
            sender = EmptyMainSender,
            owner = "m-work",
            query = "release",
        )
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("kb-editing-shot").width(360.dp).height(1160.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, nav, openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()

        // Expand done Inbox items & recent messages so all linked UI is visible in screenshots
        rule.onNodeWithTag("knowledge-inbox-item-in-open-1", useUnmergedTree = true).assertExists()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("chat-inbox-done-toggle")
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-inbox-done-toggle", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-inbox-item-in-done-1", useUnmergedTree = true).assertExists()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("recent-toggle")
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-recent-toggle", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("chat-inbox-header")
        rule.waitForIdle()

        saveShot("kb-chat-inbox-light")
        dark = true
        rule.waitForIdle()
        saveShot("kb-chat-inbox-dark")

        // Tap open Inbox item -> navigates to InboxItemRoute with pinned manager
        rule.onNodeWithTag("knowledge-inbox-item-in-open-1", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertTrue(nav.opened.contains(InboxItemRoute("in-open-1", manager = "m-work")))
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun moveProjectSheetShowsLoadErrorWithRetryAndRecoversTargets360dp() {
        var dark by mutableStateOf(false)
        val repo = RichDemoRepository().apply { failNextList = java.io.IOException("offline") }
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val model = KnowledgeDetailViewModel(
            kind = KnowledgeKind.Projects,
            id = "weather",
            connection = conn,
            sender = EmptyMainSender,
        )
        rule.setContent {
            val work by model.projectTreeWork.collectAsState()
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                MoveProjectSheet(
                    projectId = "weather",
                    work = work,
                    onPickTarget = { _, _ -> },
                    onRetryLoad = model::loadProjectMoveTargets,
                    onDismiss = {},
                )
            }
        }
        model.loadProjectMoveTargets()
        rule.waitForIdle()

        // The failure shows inside the sheet with a retry; no lone "top level" row pretends to be the whole list.
        rule.onNodeWithTag("knowledge-tree-move-load-error", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("knowledge-tree-move-target-top", useUnmergedTree = true).assertDoesNotExist()
        rule.onNodeWithTag("knowledge-tree-move-target-mobile", useUnmergedTree = true).assertDoesNotExist()
        saveSheetShot("kb-move-sheet-error-light")
        dark = true
        rule.waitForIdle()
        saveSheetShot("kb-move-sheet-error-dark")

        rule.onNodeWithText("Retry", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("knowledge-tree-move-load-error", useUnmergedTree = true).assertDoesNotExist()
        rule.onNodeWithTag("knowledge-tree-move-target-top", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("knowledge-tree-move-target-mobile", useUnmergedTree = true).assertExists()
        assertEquals(3, model.projectTreeWork.value.projects.size)
        saveSheetShot("kb-move-sheet-recovered-dark")
    }

    private fun saveSheetShot(name: String) {
        val bitmap = rule.onNodeWithTag("knowledge-tree-move-sheet", useUnmergedTree = true).captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}

private class RecordingNavigator : Navigator {
    val opened = mutableListOf<NavKey>()
    override fun navigate(key: NavKey) { opened += key }
    override fun back() = Unit
    override fun selectTab(tab: AppTab) = Unit
}

private object EmptyMainSender : MainConversationSender {
    override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
    override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
}

private class RichDemoRepository : KnowledgeRepository {
    override val scope = HubScope("demo", "ui-shots")
    var pinned = "Release candidate cuts every Thursday at 18:00."
    var failNextList: Exception? = null

    override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList {
        failNextList?.let { err -> failNextList = null; throw err }
        return demoProjects()
    }

    private fun demoProjects() = KnowledgeList(
        items = listOf(
            KnowledgeEntry("projects", "mobile", "Mobile Suite", extra = "long · active"),
            KnowledgeEntry("projects", "weather", "Weather Release", extra = "short · active", parent = "mobile"),
            KnowledgeEntry("projects", "widgets", "Home Widgets", extra = "short · active", parent = "weather"),
        ),
    )

    override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = entryWithQuery(kind, id, null).detail

    override suspend fun entry(kind: KnowledgeKind, id: String): KnowledgeDetailResponse = entryWithQuery(kind, id, null)

    override suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?): KnowledgeDetailResponse {
        if (kind == KnowledgeKind.Chats) {
            return KnowledgeDetailResponse(
                detail = KnowledgeDetail(
                    kind = "chats",
                    id = id,
                    path = "~/.persona/data/chats/$id",
                    meta = buildJsonObject {
                        put("id", id)
                        put("name", "Release Coordination")
                        put("one_line", "Weekly release readiness and sign-off channel")
                        put("importance", "P1")
                        put("relevance", 78)
                        put("pinned", "Tag QA lead before cutting final release builds.")
                    },
                    summary = "# Release Coordination\n\n- Coordinates mobile release trains and store rollouts.",
                    recent = "## 2026-12-14\n- 10:15 Alex: Ship the release build once QA signs off\n- 10:22 Sam: Verified dark mode contrast on 360dp",
                ),
                matches = listOf(
                    KnowledgeMatch(
                        path = "chats/$id/messages/2026-12-14.md",
                        n = 2,
                        line = "10:15 Alex: Ship the release build once QA signs off",
                        day = "2026-12-14",
                        after = listOf("10:22 Sam: Verified dark mode contrast on 360dp"),
                    ),
                ),
                inbox = listOf(
                    KnowledgeChatInboxItem(
                        id = "in-open-1",
                        title = "Approve final release checklist",
                        tier = KnowledgeChatInboxTier.Action,
                        status = KnowledgeChatInboxStatus.Action,
                        summary = "Alex asked for final sign-off before store upload",
                        updatedAt = "2026-12-14T10:16:00Z",
                        messages = listOf(
                            KnowledgeChatInboxLine(
                                day = "2026-12-14",
                                line = "- 10:15 Alex: Ship the release build once QA signs off",
                            ),
                        ),
                    ),
                    KnowledgeChatInboxItem(
                        id = "in-open-2",
                        title = "Track beta crash rate",
                        tier = KnowledgeChatInboxTier.Working,
                        status = KnowledgeChatInboxStatus.Working,
                        summary = "Monitoring rollout stability",
                        updatedAt = "2026-12-14T09:30:00Z",
                    ),
                    KnowledgeChatInboxItem(
                        id = "in-done-1",
                        title = "Share QA test devices list",
                        tier = KnowledgeChatInboxTier.Fyi,
                        summary = "Sent to mobile team",
                        updatedAt = "2026-12-12T16:00:00Z",
                        doneAt = "2026-12-12T17:10:00Z",
                    ),
                ),
            )
        }
        return KnowledgeDetailResponse(
            detail = KnowledgeDetail(
                kind = "projects",
                id = id,
                path = "~/.persona/data/projects/$id",
                meta = buildJsonObject {
                    put("id", id)
                    put("name", "Weather Release")
                    put("one_line", "Ship forecast widgets and watch face for the winter release")
                    put("importance", "P0")
                    put("relevance", 92)
                    put("kind", "short")
                    put("status", "active")
                    put("pinned", pinned)
                    put("people", buildJsonArray { add("alex") })
                    put("excluded", buildJsonObject { put("people", buildJsonArray { add("sam") }) })
                    put("locked_fields", buildJsonArray { add("people") })
                },
                summary = "# Weather Release\n\n- Prepares the winter release widgets and watch face.\n- Ensures crisp contrast in light and dark themes.",
                log = listOf("- 2026-12-14 09:30 · Agent · Verify release build on 360dp"),
                links = listOf(KnowledgeEntry("people", "alex", "Alex", "Product Designer", "P1")),
                removed = listOf(KnowledgeEntry("people", "sam", "Sam", "Former reviewer")),
            ),
            matches = listOf(
                KnowledgeMatch("projects/$id/summary.md", 3, "- Prepares the winter release widgets and watch face."),
                KnowledgeMatch("projects/$id/log.md", 1, "- 2026-12-14 09:30 · Agent · Verify release build on 360dp"),
            ),
            tree = KnowledgeProjectTree(
                parent = KnowledgeProjectRef("mobile", "Mobile Suite"),
                ancestors = listOf(KnowledgeProjectRef("mobile", "Mobile Suite")),
                children = listOf(KnowledgeProjectRef("widgets", "Home Widgets")),
                milestones = listOf(
                    KnowledgeMilestone("m1", "Beta release", "2026-12-20", KnowledgeMilestoneState.Open),
                    KnowledgeMilestone("m2", "Design review", "2026-12-10", KnowledgeMilestoneState.Accepted),
                ),
                parentLocked = true,
                depth = 2,
            ),
        )
    }

    override suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): KnowledgeUpdateResponse {
        update.pinned?.let { pinned = it }
        return KnowledgeUpdateResponse(id = id)
    }

    override suspend fun projectLessons(projectId: String): ProjectLessonsList = ProjectLessonsList(
        enabled = true,
        lessons = listOf(
            ProjectLesson(
                id = "l1",
                kind = ProjectLessonKind.RepeatedMistake,
                text = "Always inspect 360dp dark and light captures before release handoff.",
                seen = 3,
                lastSeenAt = "2026-12-14T08:00:00Z",
                edited = true,
                sources = listOf(ProjectLessonSource("t1", "Widget layout pass")),
            ),
            ProjectLesson(
                id = "l2",
                kind = ProjectLessonKind.Improvement,
                text = "Keep search match highlights on semantic marker tokens.",
                seen = 2,
                lastSeenAt = "2026-12-13T11:00:00Z",
            ),
        ),
    )

    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
}
