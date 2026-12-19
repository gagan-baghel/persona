package persona.feature.inbox

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.InboxEventFields
import persona.core.contracts.InboxExternalEntity
import persona.core.contracts.InboxLinkedPersonalTodo
import persona.core.contracts.InboxLinkedTask
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.InboxCreatedTask
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.InboxPersonalTodoCreated
import persona.core.contracts.api.InboxTaskCandidate
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PersonalTodosModule
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.core.domain.inbox.CAPABILITY_TASKS_INBOX
import persona.core.domain.inbox.InboxItem
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import persona.core.navigation.PersonalTodoDetailRoute
import java.io.File
import java.time.Instant
import java.time.ZoneOffset

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class InboxTaskWorkflowTest {
    @get:Rule val rule = createComposeRule()

    private val clock = Instant.parse("2026-12-13T10:00:00Z")
    private val zone = ZoneOffset.UTC
    private val opened = mutableListOf<NavKey>()
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) { opened += key }
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private val sampleEntity = InboxExternalEntity(
        ref = ExternalRef(
            provider = "mail",
            channel = "acc-1",
            container = ExternalNode("mailbox", "INBOX"),
            item = ExternalNode("thread", "sub:q4-launch"),
        ),
        kind = "thread",
        label = "Mail thread",
        name = "Q4 launch checklist",
        detail = "me@example.com · INBOX",
        defaultBind = true,
        deliveryRoute = "supervisor_first",
    )

    private val sampleTasks = listOf(
        InboxTaskCandidate("task-1", "Prepare Q4 release notes", "working"),
        InboxTaskCandidate("task-2", "Verify Android signing pipeline", "needs_you"),
        InboxTaskCandidate("task-3", "Follow up with vendor", "waiting"),
    )

    private fun sampleRecord(
        doneAt: String? = null,
        linkedTasks: List<InboxLinkedTask> = listOf(
            InboxLinkedTask(
                id = "task-1",
                title = "Prepare Q4 release notes",
                phase = "active",
                via = "link",
                linkState = "confirmed",
                progressState = "working",
                statusLine = "Drafting release summary",
            ),
            InboxLinkedTask(
                id = "task-2",
                title = "Verify Android signing pipeline",
                phase = "active",
                via = "link",
                linkState = "suggested",
            ),
            InboxLinkedTask(
                id = "task-ent",
                title = "Track Q4 thread updates",
                phase = "active",
                via = "entity",
                bindingId = "bind-1",
                following = true,
                linkState = "confirmed",
            ),
        ),
        linkedPersonalTodos: List<InboxLinkedPersonalTodo> = listOf(
            InboxLinkedPersonalTodo(id = "pt-1", title = "Send launch recap", done = false),
        ),
        entities: List<InboxExternalEntity> = listOf(sampleEntity),
    ): InboxRecord = InboxRecord(
        item = InboxItem(
            id = "mail:acc-1:42",
            title = "Q4 launch checklist",
            sender = "Alex",
            preview = "Please confirm release checklist items before Friday.",
            summary = "Alex asked to confirm Q4 release checklist items.",
            status = "action",
            where = "INBOX",
            doneAt = doneAt,
            version = "v4",
        ),
        source = "mail",
        sourceLabel = "me@example.com",
        event = InboxEventFields(
            status = "action",
            where = "INBOX",
            now = if (doneAt != null) "done_user" else "needs_you",
            recap = "Awaiting sign-off on the Q4 checklist.",
            linkedTasks = linkedTasks,
            linkedPersonalTodos = linkedPersonalTodos,
            externalEntities = entities,
        ),
    )

    private fun roster(personalTodosOn: Boolean, tasksInboxOn: Boolean = true) = ManagerRoster(
        managers = listOf(
            HubManager(
                id = "assistant",
                online = true,
                isDefault = true,
                tasksContractsV1 = true,
                tasksWriteRoutesV1 = true,
                tasksInboxV1 = tasksInboxOn,
                moduleFeatures = if (personalTodosOn) setOf(PersonalTodosModule.FEATURE) else emptySet(),
            ),
        ),
        defaultId = "assistant",
    )

    private class WorkflowRepo(
        initial: InboxRecord,
        role: String? = "full",
    ) : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot(records = listOf(initial)))
        override val viewerRole = MutableStateFlow(role)
        var activeTasks: List<InboxTaskCandidate> = emptyList()
        var sections: List<String> = listOf("Errands", "Work")
        var linkError: Throwable? = null
        var rebindError: Throwable? = null
        var createTaskError: Throwable? = null
        var createTodoError: Throwable? = null

        val linkCalls = mutableListOf<LinkCall>()
        val rebindCalls = mutableListOf<Triple<String, String, String>>()
        val createTaskCalls = mutableListOf<CreateTaskCall>()
        val createTodoCalls = mutableListOf<CreateTodoCall>()

        data class LinkCall(
            val itemId: String,
            val taskId: String,
            val markDone: Boolean,
            val forwardOnce: Boolean,
            val entity: InboxExternalEntity?,
        )

        data class CreateTaskCall(
            val itemId: String,
            val title: String,
            val notes: String?,
            val markDone: Boolean,
            val bindEntity: ExternalRef?,
        )

        data class CreateTodoCall(
            val itemId: String,
            val title: String?,
            val dueAt: String?,
            val dueDate: String?,
            val section: String?,
        )

        override suspend fun listActiveTasks(itemId: String): List<InboxTaskCandidate> = activeTasks

        override suspend fun linkTaskToItem(
            itemId: String,
            taskId: String,
            markDone: Boolean,
            forwardOnce: Boolean,
            entity: InboxExternalEntity?,
        ) {
            linkError?.let { throw it }
            linkCalls += LinkCall(itemId, taskId, markDone, forwardOnce, entity)
        }

        override suspend fun rebindTaskLink(itemId: String, task: InboxLinkedTask, toTaskId: String) {
            rebindError?.let { throw it }
            rebindCalls += Triple(itemId, task.id, toTaskId)
        }

        override suspend fun createTaskFromItem(
            itemId: String,
            title: String,
            notes: String?,
            directionId: String?,
            partOf: String?,
            markDone: Boolean,
            bindEntity: ExternalRef?,
        ): InboxCreatedTask {
            createTaskError?.let { throw it }
            createTaskCalls += CreateTaskCall(itemId, title, notes, markDone, bindEntity)
            return InboxCreatedTask("todo_created", title)
        }

        override suspend fun createPersonalTodoFromItem(
            itemId: String,
            title: String?,
            dueAt: String?,
            dueDate: String?,
            section: String?,
        ): InboxPersonalTodoCreated {
            createTodoError?.let { throw it }
            createTodoCalls += CreateTodoCall(itemId, title, dueAt, dueDate, section)
            return InboxPersonalTodoCreated("pt_created", title.orEmpty())
        }

        override suspend fun listPersonalTodoSections(itemId: String): List<String> = sections

        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = ""
    }

    @Test fun linkExistingTaskFlowSearchesSelectsAndHandlesErrors() {
        val record = sampleRecord(linkedTasks = emptyList(), linkedPersonalTodos = emptyList())
        val repo = WorkflowRepo(record).apply { activeTasks = sampleTasks }

        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(CAPABILITY_TASKS_INBOX, PersonalTodosModule.FEATURE),
                LocalManagerRoster provides roster(personalTodosOn = true),
                LocalInboxClock provides { clock },
                LocalInboxZone provides zone,
            ) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    InboxEventScreen(repo, InboxEventRoute(record.item.id), navigator)
                }
            }
        }

        // Open Link task sheet and search for a specific active task.
        rule.onNodeWithText("Link task").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-link-task-sheet").assertExists()
        rule.onNodeWithTag("inbox-link-task-submit").assertIsNotEnabled()

        rule.onNode(hasSetTextAction() and hasAnyAncestor(isDialog())).performTextInput("signing")
        rule.waitForIdle()
        rule.onNodeWithText("Verify Android signing pipeline").assertExists()
        rule.onAllNodesWithText("Follow up with vendor").fetchSemanticsNodes().let { assertTrue(it.isEmpty()) }

        // Select task; default_bind == true selects Entity follow-up mode by default.
        rule.onNodeWithText("Verify Android signing pipeline").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-link-task-submit").assertIsEnabled()

        // First submission fails -> displays clear error notice and keeps sheet open.
        repo.linkError = HubFailure(HubError.Server, message = "Task was archived", status = 409, code = "inbox_item_changed")
        rule.onNodeWithTag("inbox-link-task-submit").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Task was archived").assertExists()

        // Switch to static snapshot mode, clear error, submit succeeds.
        repo.linkError = null
        rule.onNodeWithText("This message only").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-link-task-submit").performClick()
        rule.waitForIdle()

        assertEquals(1, repo.linkCalls.size)
        assertEquals("task-2", repo.linkCalls.single().taskId)
        assertTrue(repo.linkCalls.single().markDone)
        assertEquals(null, repo.linkCalls.single().entity)
    }

    @Test fun rebindTaskLinkDisablesCurrentTaskAndRebindsToSelectedTarget() {
        val record = sampleRecord()
        val repo = WorkflowRepo(record).apply { activeTasks = sampleTasks }

        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(CAPABILITY_TASKS_INBOX),
                LocalManagerRoster provides roster(personalTodosOn = false),
            ) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    InboxEventScreen(repo, InboxEventRoute(record.item.id), navigator)
                }
            }
        }

        // Personal to-dos module is OFF -> Add to to-dos is hidden; linked personal to-do stays visible read-only.
        assertEquals(0, rule.onAllNodesWithText("Add to to-dos").fetchSemanticsNodes().size)
        rule.onNodeWithText("Send launch recap").assertExists()

        // Entity link has Stop following only (2 non-entity tasks show Rebind).
        val rebindButtons = rule.onAllNodes(hasText("Rebind") and hasClickAction())
        assertEquals(2, rebindButtons.fetchSemanticsNodes().size)
        rebindButtons[0].performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-rebind-task-sheet").assertExists()
        rule.onNodeWithText("Current").assertExists()
        rule.onNodeWithTag("inbox-link-task-submit").assertIsNotEnabled()

        // Select another active task and submit rebind.
        rule.onNodeWithText("Follow up with vendor").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-link-task-submit").assertIsEnabled()
        rule.onNodeWithTag("inbox-link-task-submit").performClick()
        rule.waitForIdle()

        assertEquals(listOf(Triple(record.item.id, "task-1", "task-3")), repo.rebindCalls)
    }

    @Test fun createTaskAndPersonalTodoFlowsRespectModuleGatingAndValidation() {
        val record = sampleRecord(linkedTasks = emptyList(), linkedPersonalTodos = emptyList())
        val repo = WorkflowRepo(record).apply { activeTasks = sampleTasks }

        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(CAPABILITY_TASKS_INBOX, PersonalTodosModule.FEATURE),
                LocalManagerRoster provides roster(personalTodosOn = true),
                LocalInboxClock provides { clock },
                LocalInboxZone provides zone,
            ) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    InboxEventScreen(repo, InboxEventRoute(record.item.id), navigator)
                }
            }
        }

        // 1. Create Task sheet prefills title & notes and binds default entity when enabled.
        rule.onNodeWithText("New task").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-create-task-sheet").assertExists()
        rule.onNodeWithTag("inbox-create-task-submit").performClick()
        rule.waitForIdle()

        assertEquals(1, repo.createTaskCalls.size)
        assertEquals("Q4 launch checklist", repo.createTaskCalls.single().title)
        assertEquals("Alex asked to confirm Q4 release checklist items.", repo.createTaskCalls.single().notes)
        assertEquals(sampleEntity.ref, repo.createTaskCalls.single().bindEntity)
        assertTrue(repo.createTaskCalls.single().markDone)

        // 2. Add to Personal To-dos sheet validates >64-char section, picks due & section, and submits.
        rule.onNodeWithText("Add to to-dos").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-add-todo-sheet").assertExists()
        rule.onNodeWithText("1 hour later").performClick()
        rule.onNodeWithText("Errands").performClick()
        rule.waitForIdle()

        // Enter too-long section name -> submit disabled + validation text shown.
        val sectionInput = rule.onAllNodes(hasSetTextAction() and hasAnyAncestor(isDialog()))[1]
        sectionInput.performTextReplacement("x".repeat(65))
        rule.waitForIdle()
        rule.onNodeWithText("Section name must be 64 characters or fewer").assertExists()
        rule.onNodeWithTag("inbox-add-todo-submit").assertIsNotEnabled()

        // Pick valid custom section and submit.
        rule.onNodeWithText("Work").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-add-todo-submit").assertIsEnabled()
        rule.onNodeWithTag("inbox-add-todo-submit").performClick()
        rule.waitForIdle()

        assertEquals(1, repo.createTodoCalls.size)
        assertEquals("2026-12-13T11:00:00Z", repo.createTodoCalls.single().dueAt)
        assertEquals(null, repo.createTodoCalls.single().dueDate)
        assertEquals("Work", repo.createTodoCalls.single().section)
    }

    @Test fun linkedPersonalTodoOpensDetailWhenModuleEnabledAndHidesActionsWhenReadOnlyOrDone() {
        val doneRecord = sampleRecord(doneAt = "2026-12-13T09:00:00Z")
        val repo = WorkflowRepo(doneRecord, role = "full")

        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(CAPABILITY_TASKS_INBOX, PersonalTodosModule.FEATURE),
                LocalManagerRoster provides roster(personalTodosOn = true),
            ) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    InboxEventScreen(repo, InboxEventRoute(doneRecord.item.id), navigator)
                }
            }
        }

        // Done item hides Add to to-dos, but tapping existing linked personal to-do navigates to PersonalTodoDetailRoute.
        assertEquals(0, rule.onAllNodesWithText("Add to to-dos").fetchSemanticsNodes().size)
        rule.onNodeWithText("Send launch recap").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(PersonalTodoDetailRoute("assistant", "pt-1"), opened.last())

        // Read-only viewer hides all governance write buttons cleanly.
        repo.viewerRole.value = "readonly"
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Link task").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("New task").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Rebind").fetchSemanticsNodes().size)
    }

    @Test fun captures360dpLightAndDarkWorkflowScreenshots() {
        val outDir = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf { it.isNotBlank() }?.let(::File)
            ?: File("build/inbox-task-workflow-shots")
        outDir.mkdirs()

        fun save(name: String, bitmap: Bitmap) {
            val bg = bitmap.getPixel(1, 1)
            var nonBg = 0
            for (y in 0 until bitmap.height step 7) {
                for (x in 0 until bitmap.width step 7) {
                    if (bitmap.getPixel(x, y) != bg) nonBg++
                }
            }
            assertTrue("$name drew nothing", nonBg > 100)
            File(outDir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        val record = sampleRecord()
        val repo = WorkflowRepo(record).apply { activeTasks = sampleTasks }
        var dark by mutableStateOf(false)
        var run by mutableIntStateOf(0)

        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(CAPABILITY_TASKS_INBOX, PersonalTodosModule.FEATURE),
                LocalManagerRoster provides roster(personalTodosOn = true),
                LocalInboxClock provides { clock },
                LocalInboxZone provides zone,
            ) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                    key(run) {
                        Box(
                            Modifier
                                .testTag("shot")
                                .width(360.dp)
                                .height(780.dp)
                                .background(PersonaTheme.palette.background),
                        ) {
                            InboxEventScreen(repo, InboxEventRoute(record.item.id), navigator)
                        }
                    }
                }
            }
        }

        for (isDark in listOf(false, true)) {
            val mode = if (isDark) "dark" else "light"
            dark = isDark
            run++
            rule.waitForIdle()
            save("inbox-detail-task-links-$mode", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

            // Link task sheet
            rule.onNodeWithText("Link task").performClick()
            rule.waitForIdle()
            save("inbox-link-task-sheet-$mode", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
            rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog())).performClick()
            rule.waitForIdle()

            // Rebind task sheet
            rule.onAllNodes(hasText("Rebind") and hasClickAction())[0].performClick()
            rule.waitForIdle()
            save("inbox-rebind-task-sheet-$mode", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
            rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog())).performClick()
            rule.waitForIdle()

            // Create task sheet
            rule.onNodeWithText("New task").performClick()
            rule.waitForIdle()
            save("inbox-create-task-sheet-$mode", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
            rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog())).performClick()
            rule.waitForIdle()

            // Add personal to-do sheet
            rule.onNodeWithText("Add to to-dos").performClick()
            rule.waitForIdle()
            save("inbox-add-todo-sheet-$mode", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
            rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog())).performClick()
            rule.waitForIdle()
        }
        assertFalse(outDir.listFiles().isNullOrEmpty())
    }
}
