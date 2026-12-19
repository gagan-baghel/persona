package persona.feature.assistant

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupAnswer
import persona.core.contracts.api.ConversationGroupConflictException
import persona.core.contracts.api.ConversationGroupNotFoundException
import persona.core.contracts.api.ConversationGroupUnconfirmedException
import persona.core.contracts.api.ConversationGroupsSetting
import persona.core.contracts.api.ConversationTagFilters
import persona.core.contracts.api.LeaderCounts
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.JToastHost
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.LocalHomeDrawer
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.rememberToastState
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class SidebarConversationGroupsUiTest {
    @get:Rule val rule = createComposeRule()

    private val context get() = ApplicationProvider.getApplicationContext<Context>()
    private val words = ConversationWords(untitled = "New chat", handoff = "Handoff", handoffNamed = "Handoff: %s", background = "Background supervisor")

    @Before
    @After
    fun clearPreferences() {
        context.getSharedPreferences(SidebarFoldStore.PREFS_NAME, Context.MODE_PRIVATE).edit().clear().commit()
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun sampleSnapshot(
        zh: Boolean = false,
        editable: Boolean = true,
        groupsSetting: ConversationGroupsSetting? = null,
        tagFilters: ConversationTagFilters = ConversationTagFilters.Unsupported,
    ): AssistantSnapshot {
        val now = Instant.now()
        val mainKey = SessionKey("hub", "main")
        val groupPlanning = if (zh) "出行规划" else "Planning"
        val groupReading = if (zh) "书单笔记" else "Reading"
        val groupIdeas = if (zh) "灵感草稿" else "Ideas"
        val defaultGroups = listOf(
            ConversationGroup(groupPlanning, "blue"),
            ConversationGroup(groupReading, "teal"),
            ConversationGroup(groupIdeas, "purple"),
        )
        val conversations = listOf(
            Session("hub", "main", title = if (zh) "主对话" else "Main chat", status = "idle", updatedAt = now.minusSeconds(30).toString()),
            Session("hub", "dir-1", title = if (zh) "周末露营" else "Weekend Camp", status = "working", state = "working", updatedAt = now.minusSeconds(60).toString()),
            Session(
                "hub",
                "c1",
                title = if (zh) "京都行程表" else "Kyoto itinerary",
                status = "idle",
                state = "unread",
                tags = listOf(groupReading, groupPlanning), // belongs to Planning (first in order)
                updatedAt = now.minusSeconds(120).toString(),
            ),
            Session(
                "hub",
                "c2",
                title = if (zh) "机票比价" else "Flight options",
                status = "working",
                state = "working",
                tags = listOf(groupPlanning, if (zh) "预算" else "budget"),
                updatedAt = now.minusSeconds(180).toString(),
            ),
            Session(
                "hub",
                "c3",
                title = if (zh) "季度书评" else "Quarterly reading notes",
                status = "blocked",
                state = "needs_you",
                tags = listOf(groupReading),
                updatedAt = now.minusSeconds(240).toString(),
            ),
            Session(
                "hub",
                "c4",
                title = if (zh) "晚餐菜谱" else "Dinner ideas",
                status = "idle",
                tags = listOf("cooking"),
                updatedAt = now.minusSeconds(300).toString(),
            ),
            Session(
                "hub",
                "c5",
                title = if (zh) "周日清单" else "Sunday checklist",
                status = "idle",
                tags = listOf("cooking"),
                updatedAt = now.minusSeconds(360).toString(),
            ),
        )
        return AssistantSnapshot(
            mainSession = mainKey,
            conversations = conversations,
            leaders = listOf("dir-1"),
            directionNames = mapOf("dir-1" to if (zh) "周末露营" else "Weekend Camp"),
            conversationGroups = groupsSetting ?: ConversationGroupsSetting(defaultGroups, supported = true),
            conversationGroupsConditional = editable,
            conversationTagFilters = tagFilters,
        )
    }

    @Test fun firstMatchingGroupWinsAndOlderHubTagFiltersRenderReadOnly() {
        val snap = sampleSnapshot()
        val projected = conversationGroups(snap, "", words)
        assertTrue(projected.conversationGroupsEditable)
        assertEquals(listOf("Planning", "Reading", "Ideas"), projected.sidebarGroups.map { it.group.tag })
        assertEquals(listOf("c1", "c2"), projected.sidebarGroups[0].items.map { it.sessionId })
        assertEquals(listOf("c3"), projected.sidebarGroups[1].items.map { it.sessionId })
        assertEquals(emptyList<String>(), projected.sidebarGroups[2].items.map { it.sessionId })
        assertEquals(listOf("c4", "c5"), projected.recent.map { it.sessionId })

        val legacySnap = sampleSnapshot(
            editable = false,
            groupsSetting = ConversationGroupsSetting.Unsupported,
            tagFilters = ConversationTagFilters(listOf("Planning", "cooking")),
        )
        val legacyProjected = conversationGroups(legacySnap, "", words)
        assertFalse(legacyProjected.conversationGroupsEditable)
        assertEquals(listOf("Planning", "cooking"), legacyProjected.sidebarGroups.map { it.group.tag })
        assertEquals(listOf("blue", "green"), legacyProjected.sidebarGroups.map { it.group.color })
    }

    @Test fun foldPersistsAcrossStoreAndNeverHidesActiveConversation() {
        val store = SidebarFoldStore(context)
        store.setTagGroupFolded("Planning", true)
        assertTrue(store.isTagGroupFolded("Planning"))

        val snap = sampleSnapshot()
        val projected = conversationGroups(snap, "", words)
        var active by mutableStateOf<SessionKey?>(SessionKey("hub", "main"))

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides AppStyleStore(context), LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = projected,
                            active = active,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        // Folded Planning hides its rows and shows folded state tally + count.
        rule.onAllNodesWithText("Kyoto itinerary").assertCountEquals(0)
        rule.onNodeWithTag("sidebar-group-folded-tally-Planning").assertIsDisplayed()
        // Empty Ideas group displays "Drag chats here".
        rule.onNodeWithTag("sidebar-group-empty-Ideas").assertIsDisplayed()
        rule.onNodeWithText("Drag chats here").assertIsDisplayed()

        // Selecting a chat inside the folded group reveals it without overwriting persisted preference.
        rule.runOnIdle { active = SessionKey("hub", "c1") }
        rule.waitForIdle()
        rule.onNodeWithText("Kyoto itinerary").assertIsDisplayed()
        assertTrue(store.isTagGroupFolded("Planning"))

        // Tapping the capsule while holding the active chat explicitly collapses it.
        rule.onNodeWithTag("sidebar-group-capsule-Planning").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Kyoto itinerary").assertCountEquals(0)

        // Renaming fold preference carries the saved choice cleanly.
        store.renameTagGroupFold("Planning", "Trips")
        assertFalse(store.isTagGroupFolded("Planning"))
        assertTrue(store.isTagGroupFolded("Trips"))
    }

    @Test fun movingCurrentlySelectedChatIntoFoldedGroupRevealsItWithoutOverwritingPreference() {
        val store = SidebarFoldStore(context)
        store.setTagGroupFolded("Planning", true)

        var snap by mutableStateOf(sampleSnapshot())
        val active = SessionKey("hub", "c4") // currently ungrouped "Dinner ideas"

        rule.setContent {
            val projected = conversationGroups(snap, "", words)
            CompositionLocalProvider(LocalAppStyleStore provides AppStyleStore(context), LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = projected,
                            active = active,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        // Planning starts folded while active c4 is ungrouped.
        rule.onAllNodesWithText("Kyoto itinerary").assertCountEquals(0)
        rule.onNodeWithText("Dinner ideas").assertIsDisplayed()

        // Move the already-selected c4 into folded Planning without changing active SessionKey.
        rule.runOnIdle {
            snap = snap.copy(
                conversations = snap.conversations.map {
                    if (it.sessionId == "c4") it.copy(tags = listOf("cooking", "Planning")) else it
                },
            )
        }
        rule.waitForIdle()
        // Planning auto-reveals immediately so active c4 stays visible, while persisted fold remains true.
        rule.onNodeWithText("Dinner ideas").assertIsDisplayed()
        rule.onNodeWithText("Kyoto itinerary").assertIsDisplayed()
        assertTrue(store.isTagGroupFolded("Planning"))
    }

    @Test fun chatMenuGroupMenuAndEditorSupportCreateMoveRemoveReorderEditAndUngroup() {
        val snap = sampleSnapshot()
        val projected = conversationGroups(snap, "", words)
        val moves = mutableListOf<Triple<String, String, String?>>()
        val renames = mutableListOf<Pair<String, String>>()
        val recolors = mutableListOf<Pair<String, String>>()
        val reorders = mutableListOf<Pair<String, Int>>()
        val ungrouped = mutableListOf<String>()
        val actions = SidebarGroupActions(
            onMoveChat = { chat, dest, color -> moves += Triple(chat.sessionId, dest, color) },
            onRename = { from, to -> renames += from to to },
            onRecolor = { tag, color -> recolors += tag to color },
            onMove = { tag, index -> reorders += tag to index },
            onUngroup = { tag -> ungrouped += tag },
        )

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides AppStyleStore(context), LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = projected,
                            active = SessionKey("hub", "main"),
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                            groupActions = actions,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // 1. Long-press a grouped chat -> shows New group…, Move to group, Remove from group.
        rule.onNodeWithText("Kyoto itinerary").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("New group…").assertIsDisplayed()
        rule.onNodeWithText("Move to group").assertIsDisplayed()
        rule.onNodeWithText("Remove from group").performClick()
        rule.waitForIdle()
        assertEquals(listOf(Triple("c1", "", null)), moves)

        // 2. Long-press an ungrouped chat -> Move to group sheet -> move to Reading.
        rule.onNodeWithText("Dinner ideas").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onAllNodesWithText("Remove from group").assertCountEquals(0)
        rule.onNodeWithText("Move to group").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("move-to-group-option-Reading").performClick()
        rule.waitForIdle()
        assertEquals(Triple("c4", "Reading", null), moves.last())

        // 3. Long-press an ungrouped chat -> New group… -> tap ungrouped tag suggestion "cooking" (1 other chat joins) -> Create.
        rule.onNodeWithText("Dinner ideas").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("New group…").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-group-suggestion-cooking").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-group-joining-hint").assertIsDisplayed()
        rule.onNodeWithTag("conversation-group-swatch-orange").performClick()
        rule.onNodeWithTag("conversation-group-editor-submit").performClick()
        rule.waitForIdle()
        assertEquals(Triple("c4", "cooking", "orange"), moves.last())

        // 4. Long-press group capsule -> Move down, then Edit group (recolor immediately + rename + duplicate validation).
        rule.onNodeWithTag("sidebar-group-capsule-Planning").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("Move down").performClick()
        rule.waitForIdle()
        assertEquals(listOf("Planning" to 1), reorders)

        rule.onNodeWithTag("sidebar-group-edit-Planning").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-group-swatch-green").performClick()
        rule.waitForIdle()
        assertEquals(listOf("Planning" to "green"), recolors)

        // Duplicate name blocks submit.
        rule.onNode(hasSetTextAction()).performTextReplacement("Reading")
        rule.waitForIdle()
        rule.onNodeWithText("There is already a group with that name.").assertIsDisplayed()
        rule.onNodeWithTag("conversation-group-editor-submit").assertIsNotEnabled()

        // Valid rename submits.
        rule.onNode(hasSetTextAction()).performTextReplacement("Travel")
        rule.onNodeWithTag("conversation-group-editor-submit").performClick()
        rule.waitForIdle()
        assertEquals(listOf("Planning" to "Travel"), renames)

        // 5. Group menu -> Ungroup.
        rule.onNodeWithTag("sidebar-group-capsule-Reading").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("Ungroup").performClick()
        rule.waitForIdle()
        assertEquals(listOf("Reading"), ungrouped)
    }

    @Test fun controllerHandlesOptimisticUngroupWithUndoAndRollsBackOn409OrMoveFailure() {
        val initial = sampleSnapshot()
        val repo = FakeGroupRepository(initial)
        var failNextMove: Exception? = null
        var failNextRename: Exception? = null
        var failNextSave: Exception? = null
        var failNextRefresh = false
        val savedCalls = mutableListOf<Pair<List<ConversationGroup>, List<ConversationGroup>>>()
        val migratedFolds = mutableListOf<Pair<String, String>>()
        val api = object : FakeGroupManagement() {
            override suspend fun saveConversationGroups(
                groups: List<ConversationGroup>,
                expected: List<ConversationGroup>,
            ): ConversationGroupAnswer {
                failNextSave?.let {
                    failNextSave = null
                    throw it
                }
                savedCalls += groups to expected
                repo.stageRemoteGroups(groups)
                return ConversationGroupAnswer(ok = true, changed = true)
            }

            override suspend fun setConversationGroup(
                session: SessionKey,
                group: String,
                color: String?,
                expected: List<ConversationGroup>?,
            ): ConversationGroupAnswer {
                failNextMove?.let {
                    failNextMove = null
                    throw it
                }
                val live = repo.assistant.value
                val nextTags = persona.core.domain.movedConversationGroupTags(
                    live.conversations.first { it.key == session }.tags,
                    expected.orEmpty(),
                    group,
                ).orEmpty()
                val nextGroups = if (group.isNotBlank() && expected.orEmpty().none { it.tag == group }) {
                    expected.orEmpty() + ConversationGroup(group, color ?: "blue")
                } else {
                    expected.orEmpty()
                }
                repo.stageRemoteSnapshot(
                    live.copy(
                        conversationGroups = ConversationGroupsSetting(nextGroups, supported = true),
                        conversations = live.conversations.map { if (it.key == session) it.copy(tags = nextTags) else it },
                    ),
                )
                return ConversationGroupAnswer(ok = true, changed = true)
            }

            override suspend fun renameConversationGroup(
                from: String,
                to: String,
                expected: List<ConversationGroup>?,
            ): ConversationGroupAnswer {
                failNextRename?.let {
                    failNextRename = null
                    throw it
                }
                val live = repo.assistant.value
                repo.stageRemoteSnapshot(
                    live.copy(
                        conversationGroups = ConversationGroupsSetting(
                            expected.orEmpty().map { if (it.tag == from) it.copy(tag = to) else it },
                            supported = true,
                        ),
                        conversations = live.conversations.map { c ->
                            persona.core.domain.renamedConversationGroupTags(c.tags, from, to)?.let { c.copy(tags = it) } ?: c
                        },
                    ),
                )
                return ConversationGroupAnswer(ok = true, changed = true)
            }
        }
        repo.onRefresh = {
            if (failNextRefresh) {
                failNextRefresh = false
                throw IllegalStateException("HTTP 503 committing")
            }
        }
        lateinit var controller: SidebarConversationGroupController
        val failures = mutableListOf<String>()

        rule.setContent {
            val scope = rememberCoroutineScope()
            val toast = rememberToastState()
            val resources = LocalResources.current
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                controller = rememberSidebarConversationGroupController(
                    management = api,
                    repository = repo,
                    scope = scope,
                    resources = resources,
                    haptics = {},
                    feedback = null,
                    toast = toast,
                    onRenameFold = { from, to -> migratedFolds += from to to },
                    onFailure = { failures += it },
                )
                Box(Modifier.width(360.dp).height(200.dp)) {
                    JToastHost(toast)
                }
            }
        }
        rule.waitForIdle()

        // 1. Ungroup never mutates repository pre-write, confirms via refresh, keeps chat tags, and supports Undo.
        rule.runOnIdle { controller.ungroup("Planning") }
        rule.waitForIdle()
        assertEquals(0, repo.directUpdateCalls)
        assertEquals(listOf("Reading", "Ideas"), repo.assistant.value.conversationGroups.entries?.map { it.tag })
        assertTrue(repo.assistant.value.conversations.first { it.sessionId == "c2" }.tags.orEmpty().contains("Planning"))
        rule.onNodeWithText("Ungrouped Planning").assertIsDisplayed()
        rule.onNodeWithText("Undo").performClick()
        rule.waitForIdle()
        assertEquals(listOf("Planning", "Reading", "Ideas"), repo.assistant.value.conversationGroups.entries?.map { it.tag })
        assertEquals(2, savedCalls.size)

        // 2. Sequential edits under lock re-read fresh expected (recolor then move uses updated color in expected).
        savedCalls.clear()
        rule.runOnIdle {
            controller.recolorGroup("Planning", "green")
            controller.moveGroup("Planning", 1)
        }
        rule.waitForIdle()
        assertEquals(2, savedCalls.size)
        assertEquals("green", savedCalls[1].second.first { it.tag == "Planning" }.color)
        assertEquals(listOf("Reading", "Planning", "Ideas"), repo.assistant.value.conversationGroups.entries?.map { it.tag })

        // 3. Refresh 503 after 502 unconfirmed does NOT overwrite repository and does NOT offer Undo.
        val beforeUnconfirmed = repo.assistant.value.conversationGroups
        failNextSave = ConversationGroupUnconfirmedException("in doubt")
        failNextRefresh = true
        rule.runOnIdle { controller.ungroup("Ideas") }
        rule.waitForIdle()
        assertEquals(0, repo.directUpdateCalls)
        assertEquals(beforeUnconfirmed, repo.assistant.value.conversationGroups)
        assertTrue(failures.last().contains("Couldn't confirm"))
        rule.onAllNodesWithText("Undo").assertCountEquals(0)

        // 4. Move failure rolls back preview and reports error; over-limit (>10 tags) surfaces error instead of silent no-op.
        failNextMove = IllegalStateException("offline")
        rule.runOnIdle { controller.moveChatToGroup(repo.assistant.value.conversations.first { it.sessionId == "c4" }, "Planning") }
        rule.waitForIdle()
        assertTrue(controller.previewTags.isEmpty())
        assertTrue(failures.last().contains("Couldn't move"))

        val tenTagsChat = Session("hub", "ten-tags", title = "Full", tags = (1..10).map { "t$it" })
        rule.runOnIdle { controller.moveChatToGroup(tenTagsChat, "Planning") }
        rule.waitForIdle()
        assertTrue(failures.last().contains("10"))

        // 5. Rename 409/404 does NOT migrate fold keys; confirmed rename DOES migrate fold keys.
        failNextRename = ConversationGroupConflictException("There is already a group with that name.")
        rule.runOnIdle { controller.renameGroup("Planning", "Reading") }
        rule.waitForIdle()
        assertNull(controller.previewGroups)
        assertTrue(migratedFolds.isEmpty())
        assertTrue(failures.last().contains("already a group"))

        failNextRename = ConversationGroupNotFoundException("That group no longer exists.")
        rule.runOnIdle { controller.renameGroup("Planning", "Missing") }
        rule.waitForIdle()
        assertTrue(migratedFolds.isEmpty())
        assertTrue(failures.last().contains("no longer exists"))

        rule.runOnIdle { controller.renameGroup("Planning", "Travel") }
        rule.waitForIdle()
        assertEquals(listOf("Planning" to "Travel"), migratedFolds)

        // 6. Manager-scoped preview never leaks onto another manager's snapshot.
        val otherManagerSnap = initial.copy(manager = "work", managerId = "work")
        assertEquals(otherManagerSnap, controller.applyPreview(otherManagerSnap))
    }

    @Test fun dragDropTargetAndIntraGroupDragWorkWithInterleavedFlatOrder() {
        val spans = listOf(
            ConversationRowSpan("arrange-group-head:Planning", top = 0, size = 48),
            ConversationRowSpan("arrange:c1", top = 48, size = 56),
            ConversationRowSpan("arrange-group-head:Ideas", top = 104, size = 48),
            ConversationRowSpan("arrange-group-empty:Ideas", top = 152, size = 40),
            ConversationRowSpan("arrange-ungrouped-head", top = 192, size = 44),
            ConversationRowSpan("arrange:c4", top = 236, size = 56),
        )
        val targets = mapOf(
            "arrange-group-head:Planning" to "Planning",
            "arrange:c1" to "Planning",
            "arrange-group-head:Ideas" to "Ideas",
            "arrange-group-empty:Ideas" to "Ideas",
            "arrange-ungrouped-head" to "",
            "arrange:c4" to "",
        )
        // Dragging ungrouped c4 over empty group Ideas resolves to "Ideas".
        assertEquals("Ideas", conversationGroupDropTarget(spans, targets, "arrange:c4", draggedCenterY = 170f, currentGroup = ""))
        // Dragging grouped c1 over ungrouped header resolves to "" (remove from group).
        assertEquals("", conversationGroupDropTarget(spans, targets, "arrange:c1", draggedCenterY = 210f, currentGroup = "Planning"))
        // Dragging grouped c1 over its own group returns null (allows normal intra-group ordering).
        assertNull(conversationGroupDropTarget(spans, targets, "arrange:c1", draggedCenterY = 20f, currentGroup = "Planning"))

        // Intra-group drag when flat order interleaves ungrouped c4 between grouped c1 and c2:
        val flatOrder = listOf("c1", "c4", "c2", "c5")
        val groupedSpans = listOf(
            ConversationRowSpan("c1", top = 0, size = 60),
            ConversationRowSpan("c2", top = 60, size = 60),
            ConversationRowSpan("c4", top = 160, size = 60),
            ConversationRowSpan("c5", top = 220, size = 60),
        )
        val groupMap = mapOf("c1" to "Planning", "c2" to "Planning", "c4" to "", "c5" to "")
        // Plain conversationDragMove fails because grouped display order differs from flatOrder;
        assertNull(conversationDragMove(flatOrder, groupedSpans, "c1", top = 70f))
        // Intra-group drag move restricts to Planning's rows and moves c1 to c2's index (2) in flatOrder.
        assertEquals(2, conversationIntraGroupDragMove(flatOrder, groupedSpans, { groupMap[it].orEmpty() }, "c1", top = 70f))
        // Moving ungrouped c4 down past c5 moves c4 to c5's index (3) in flatOrder.
        assertEquals(3, conversationIntraGroupDragMove(flatOrder, groupedSpans, { groupMap[it].orEmpty() }, "c4", top = 230f))

        // ConversationArranger.moveToNeighbor swaps c1 directly to c2's position across interleaved c4.
        val writtenOrders = mutableListOf<List<String>>()
        val arranger = ConversationArranger(
            prepare = { { } },
            write = { order -> writtenOrders += order; order },
        )
        kotlinx.coroutines.runBlocking {
            arranger.start(flatOrder)
            arranger.moveToNeighbor("c1", "c2", flatOrder)
        }
        assertEquals(listOf(listOf("c4", "c2", "c1", "c5")), writtenOrders)
    }

    @Test fun capture360dpConversationGroupsGallery() {
        val dirPath = System.getenv("PERSONA_CAPTURE_GROUP_SHOTS")?.takeIf(String::isNotBlank) ?: return
        val dir = File(dirPath).apply { mkdirs() }

        data class ShotSpec(
            val fileName: String,
            val style: AppStyle,
            val dark: Boolean,
            val foldFirst: Boolean = false,
            val openEditor: Boolean = false,
            val openNewEditor: Boolean = false,
        )
        val specs = listOf(
            ShotSpec("01-glass-light-en.png", AppStyle.Glass, dark = false),
            ShotSpec("02-glass-dark-en-folded.png", AppStyle.Glass, dark = true, foldFirst = true),
            ShotSpec("03-brief-light-en.png", AppStyle.Brief, dark = false),
            ShotSpec("04-board-dark-en.png", AppStyle.Board, dark = true),
            ShotSpec("05-glass-light-edit-sheet.png", AppStyle.Glass, dark = false, openEditor = true),
            ShotSpec("06-board-dark-new-sheet.png", AppStyle.Board, dark = true, openNewEditor = true),
        )
        var currentIndex by mutableStateOf(0)
        val snap = sampleSnapshot(zh = false, editable = true)
        val projected = conversationGroups(snap, "", words)
        val actions = SidebarGroupActions()
        val store = AppStyleStore(context)

        rule.setContent {
            val spec = specs[currentIndex]
            androidx.compose.runtime.key(currentIndex) {
                val layers = androidx.compose.runtime.remember { InWindowLayers() }
                CompositionLocalProvider(
                    LocalAppStyleStore provides store,
                    LocalHomeDrawer provides true,
                    LocalInWindowLayers provides layers,
                ) {
                    PersonaTheme(style = spec.style, darkTheme = spec.dark, reduceMotion = true) {
                        Box(
                            Modifier
                                .width(360.dp)
                                .height(800.dp)
                                .background(PersonaTheme.palette.background)
                                .testTag("shot-root"),
                        ) {
                            AssistantDrawer(
                                query = "",
                                onQuery = {},
                                groups = projected,
                                active = SessionKey("hub", "main"),
                                hasMain = true,
                                onEnd = null,
                                onMain = {},
                                onOpen = {},
                                onInfo = {},
                                onNew = {},
                                onSettings = {},
                                groupActions = actions,
                            )
                            InWindowLayerHost(layers)
                        }
                    }
                }
            }
        }

        specs.forEachIndexed { idx, spec ->
            rule.runOnIdle {
                clearPreferences()
                if (spec.foldFirst) SidebarFoldStore(context).setTagGroupFolded("Planning", true)
                currentIndex = idx
            }
            rule.waitForIdle()
            if (spec.openEditor) {
                rule.onNodeWithTag("sidebar-group-edit-Planning").performClick()
                rule.waitForIdle()
            } else if (spec.openNewEditor) {
                rule.onNodeWithText("Dinner ideas").performTouchInput { longClick() }
                rule.waitForIdle()
                rule.onNodeWithText("New group…").performClick()
                rule.waitForIdle()
            }
            val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
            File(dir, spec.fileName).outputStream().use { out ->
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h900dp-xhdpi")
    fun capture360dpConversationGroupsZhGallery() {
        val dirPath = System.getenv("PERSONA_CAPTURE_GROUP_SHOTS")?.takeIf(String::isNotBlank) ?: return
        val dir = File(dirPath).apply { mkdirs() }
        val zhWords = ConversationWords(untitled = "新对话", handoff = "交接", handoffNamed = "交接：%s", background = "后台督办")
        data class ZhSpec(val fileName: String, val style: AppStyle, val dark: Boolean, val openEditor: Boolean = false)
        val specs = listOf(
            ZhSpec("07-glass-light-zh.png", AppStyle.Glass, dark = false),
            ZhSpec("08-brief-dark-zh-edit-sheet.png", AppStyle.Brief, dark = true, openEditor = true),
        )
        var currentIndex by mutableStateOf(0)
        val snap = sampleSnapshot(zh = true, editable = true)
        val projected = conversationGroups(snap, "", zhWords)
        val store = AppStyleStore(context)

        rule.setContent {
            val spec = specs[currentIndex]
            androidx.compose.runtime.key(currentIndex) {
                val layers = androidx.compose.runtime.remember { InWindowLayers() }
                CompositionLocalProvider(
                    LocalAppStyleStore provides store,
                    LocalHomeDrawer provides true,
                    LocalInWindowLayers provides layers,
                ) {
                    PersonaTheme(style = spec.style, darkTheme = spec.dark, reduceMotion = true) {
                        Box(
                            Modifier
                                .width(360.dp)
                                .height(800.dp)
                                .background(PersonaTheme.palette.background)
                                .testTag("shot-root-zh"),
                        ) {
                            AssistantDrawer(
                                query = "",
                                onQuery = {},
                                groups = projected,
                                active = SessionKey("hub", "main"),
                                hasMain = true,
                                onEnd = null,
                                onMain = {},
                                onOpen = {},
                                onInfo = {},
                                onNew = {},
                                onSettings = {},
                                groupActions = SidebarGroupActions(),
                            )
                            InWindowLayerHost(layers)
                        }
                    }
                }
            }
        }

        specs.forEachIndexed { idx, spec ->
            rule.runOnIdle {
                clearPreferences()
                currentIndex = idx
            }
            rule.waitForIdle()
            if (spec.openEditor) {
                rule.onNodeWithTag("sidebar-group-edit-出行规划").performClick()
                rule.waitForIdle()
            }
            val bitmap = rule.onNodeWithTag("shot-root-zh").captureToImage().asAndroidBitmap()
            File(dir, spec.fileName).outputStream().use { out ->
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
        }
    }

    private class FakeGroupRepository(initial: AssistantSnapshot) : AssistantRepository {
        private val state = MutableStateFlow(initial)
        private var remote: AssistantSnapshot = initial
        var directUpdateCalls: Int = 0
            private set
        var onRefresh: () -> Unit = {}

        override val assistant: StateFlow<AssistantSnapshot> = state.asStateFlow()
        override suspend fun refresh() {
            onRefresh()
            state.value = remote
        }
        override suspend fun updateConversationGroups(value: ConversationGroupsSetting) {
            directUpdateCalls++
            state.value = state.value.copy(conversationGroups = value)
        }
        fun stageRemoteGroups(groups: List<ConversationGroup>) {
            remote = remote.copy(conversationGroups = ConversationGroupsSetting(groups, supported = true))
        }
        fun stageRemoteSnapshot(next: AssistantSnapshot) {
            remote = next
        }
    }

    private open class FakeGroupManagement : AssistantManagement {
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = SessionKey("hub", "run")
        override suspend fun freshTask(id: String): ScheduledTask = error("unused")
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes() = error("unused")
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory() = emptyList<persona.core.contracts.api.MemoryFile>()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }
}
