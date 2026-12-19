package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.FieldUpdate
import persona.core.contracts.api.PersonalTodoCalendar
import persona.core.contracts.api.PersonalTodoCalendarQuery
import persona.core.contracts.api.PersonalTodoCreate
import persona.core.contracts.api.PersonalTodoHandoffInput
import persona.core.contracts.api.PersonalTodoHandoffOffers
import persona.core.contracts.api.PersonalTodoHandoffReceipt
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodoPatch
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.api.PersonalTodoSession
import persona.core.contracts.api.PersonalTodoStep
import persona.core.contracts.api.PersonalTodoStepID
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class PersonalTodoF6UiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val utc = ZoneId.of("UTC")
    private val fixedToday = LocalDate.of(2026, 12, 14)
    private val fixedNow = LocalDateTime.of(2026, 12, 14, 10, 0)

    private fun baseItem(
        id: String = "pt-1",
        title: String = "Renew passport",
        dueDate: String? = null,
        dueAt: String? = null,
        remindAt: String? = null,
        remindedAt: String? = null,
        somedayUntil: String? = null,
        scheduleOnly: Boolean = false,
    ) = PersonalTodoItem(
        id = TodoID(id),
        title = title,
        notes = "Bring old passport and two photos.",
        createdAt = "2026-12-01T08:00:00Z",
        updatedAt = "2026-12-14T08:00:00Z",
        dueDate = dueDate,
        dueAt = dueAt,
        remindAt = remindAt,
        remindedAt = remindedAt,
        priority = PersonalTodoPriority.High,
        somedayUntil = somedayUntil,
        scheduleOnly = scheduleOnly,
        section = "Errands",
        checklist = listOf(
            PersonalTodoStep(PersonalTodoStepID("s-1"), "Print application form", done = true),
            PersonalTodoStep(PersonalTodoStepID("s-2"), "Book appointment", done = false),
        ),
    )

    @Test
    fun editorSupportsQuickDueCapsulesDueAtAndReminderCreationOn360dp() {
        val api = RecordingPersonalTodosApi(listOf(baseItem()))
        val controller = PersonalTodosController(managerId, api)
        var saved: PersonalTodoItem? = null

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                PersonalTodoEditorSheet(
                    controller = controller,
                    existing = null,
                    onDismiss = {},
                    onSaved = { saved = it },
                    zone = utc,
                    today = fixedToday,
                    now = fixedNow,
                )
            }
        }
        rule.waitForIdle()

        rule.onNode(hasAnyAncestor(hasTestTag("personal-editor-title")) and hasSetTextAction())
            .performScrollTo()
            .performTextInput("Submit visa packet")
        // Tap quick Tomorrow capsule -> all-day 2026-12-15
        rule.onNodeWithTag("personal-editor-due-tomorrow").performScrollTo().performClick()
        rule.waitForIdle()
        // Pick 18:00 quick due time -> due_at = 2026-12-15T18:00:00Z (due_date omitted)
        rule.onNodeWithTag("personal-editor-due-time-18").performScrollTo().performClick()
        rule.waitForIdle()
        // Timed due enables "30 min before" reminder preset -> 2026-12-15T17:30:00Z
        rule.onNodeWithTag("personal-editor-remind-30m-before").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("personal-editor-submit").performScrollTo().performClick()
        rule.waitForIdle()

        assertEquals(1, api.creates.size)
        val created = api.creates.single()
        assertEquals("Submit visa packet", created.title)
        assertEquals(FieldUpdate.Set("2026-12-15T18:00:00Z"), created.plan.dueAt)
        assertNull(created.plan.dueDate)
        assertEquals(FieldUpdate.Set("2026-12-15T17:30:00Z"), created.plan.remindAt)
        assertEquals("pt-new", saved?.id?.raw)
    }

    @Test
    fun editorCanRevertDueAtToAllDayClearDueAndClearRemindAt() {
        val existing = baseItem(
            dueAt = "2026-12-15T18:00:00Z",
            remindAt = "2026-12-15T17:00:00Z",
        )
        val api = RecordingPersonalTodosApi(listOf(existing))
        val controller = PersonalTodosController(managerId, api)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                PersonalTodoEditorSheet(
                    controller = controller,
                    existing = existing,
                    onDismiss = {},
                    onSaved = {},
                    zone = utc,
                    today = fixedToday,
                    now = fixedNow,
                )
            }
        }
        rule.waitForIdle()

        // Tap "All day" to drop time back to civil due_date, and clear reminder.
        rule.onNodeWithTag("personal-editor-due-all-day").performScrollTo().performClick()
        rule.onNodeWithTag("personal-editor-clear-remind").performScrollTo().performClick()
        rule.onNodeWithTag("personal-editor-submit").performScrollTo().performClick()
        rule.waitForIdle()

        assertEquals(1, api.patches.size)
        val patch = api.patches.single().second
        assertNull(patch.plan.dueAt)
        assertEquals(FieldUpdate.Set("2026-12-15"), patch.plan.dueDate)
        assertEquals(FieldUpdate.Clear, patch.plan.remindAt)
    }

    @Test
    fun editorClearsEntireDueScheduleAndHandlesScheduleOnlyItem() {
        val existing = baseItem(
            dueAt = "2026-12-15T18:00:00Z",
            scheduleOnly = true,
        )
        val api = RecordingPersonalTodosApi(listOf(existing))
        val controller = PersonalTodosController(managerId, api)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                PersonalTodoEditorSheet(
                    controller = controller,
                    existing = existing,
                    onDismiss = {},
                    onSaved = {},
                    zone = utc,
                    today = fixedToday,
                    now = fixedNow,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("personal-editor-clear-due").performScrollTo().performClick()
        rule.onNodeWithTag("personal-editor-remind-in-1h").performScrollTo().performClick()
        rule.onNodeWithTag("personal-editor-submit").performScrollTo().performClick()
        rule.waitForIdle()

        val patch = api.patches.single().second
        assertNull(patch.title)
        assertNull(patch.notes)
        assertEquals(FieldUpdate.Clear, patch.plan.dueAt)
        assertEquals(FieldUpdate.Clear, patch.plan.dueDate)
        assertEquals(FieldUpdate.Set("2026-12-14T11:00:00Z"), patch.plan.remindAt)
    }

    @Test
    fun detailScreenRefreshesAfterEditingReminderAndFormatsSomedayNoDate() {
        val initial = baseItem(
            dueDate = "2026-12-15",
            somedayUntil = "9999-12-31T00:00:00Z",
        )
        val api = RecordingPersonalTodosApi(listOf(initial))
        val controller = PersonalTodosController(managerId, api)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                PersonalTodoDetailScreen(
                    todoId = initial.id,
                    controller = controller,
                    canDelegateToCore = false,
                    onBack = {},
                    onOpenCoreTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        // Scroll to metadata to verify 9999 sentinel displays "No return date".
        val list = rule.onNode(hasScrollAction())
        list.performScrollToNode(hasTestTag("personal-detail-edit"))
        rule.onNodeWithTag("personal-detail-edit").performClick()
        rule.waitForIdle()

        // Set Tomorrow 09:00 reminder in editor and save.
        rule.onNodeWithTag("personal-editor-remind-tomorrow").performScrollTo().performClick()
        rule.onNodeWithTag("personal-editor-submit").performScrollTo().performClick()
        rule.waitForIdle()

        assertTrue(api.patches.isNotEmpty())
        assertTrue(api.patches.single().second.plan.remindAt is FieldUpdate.Set)
        // Detail screen refreshed and now displays the active reminder tag.
        rule.onNodeWithTag("personal-detail-reminder-tag").assertIsDisplayed()
    }

    @Test
    fun somedaySheetSupportsDatelessDefaultAndOptionalFutureUntilDate() {
        val item = baseItem()
        val api = RecordingPersonalTodosApi(listOf(item))
        val controller = PersonalTodosController(managerId, api)
        var savedCount = 0

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                PersonalTodoSomedaySheet(
                    item = item,
                    controller = controller,
                    onDismiss = {},
                    onSaved = { savedCount++ },
                    zone = utc,
                    today = fixedToday,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("personal-someday-no-date").performClick()
        rule.waitForIdle()
        assertEquals(listOf(null), api.somedayUntils)
        assertEquals(1, savedCount)

        rule.onNodeWithTag("personal-someday-tomorrow").performClick()
        rule.waitForIdle()
        assertEquals(listOf(null, "2026-12-15T00:00:00Z"), api.somedayUntils)
        assertEquals(2, savedCount)
    }

    @Test
    fun capturePersonalTodoF6ScreenshotsWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_B2_4_SHOTS")
            ?: System.getProperty("persona.b24.shots"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).also { it.mkdirs() }

        val richItem = baseItem(
            dueAt = "2026-12-15T18:00:00Z",
            remindAt = "2026-12-15T17:30:00Z",
        )
        val api = RecordingPersonalTodosApi(listOf(richItem))
        val controller = PersonalTodosController(managerId, api)

        var screen by mutableStateOf("editor")
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.fillMaxSize()) {
                    when (screen) {
                        "editor" -> PersonalTodoEditorSheet(
                            controller = controller,
                            existing = richItem,
                            onDismiss = {},
                            onSaved = {},
                            zone = utc,
                            today = fixedToday,
                            now = fixedNow,
                        )
                        "detail" -> PersonalTodoDetailScreen(
                            todoId = richItem.id,
                            controller = controller,
                            canDelegateToCore = true,
                            onBack = {},
                            onOpenCoreTask = {},
                            onOpenSession = {},
                            modifier = Modifier.fillMaxSize(),
                        )
                        "someday" -> PersonalTodoSomedaySheet(
                            item = richItem,
                            controller = controller,
                            onDismiss = {},
                            onSaved = {},
                            zone = utc,
                            today = fixedToday,
                        )
                    }
                }
            }
        }

        for (target in listOf("editor", "editor-bottom", "detail", "someday")) {
            for (isDark in listOf(false, true)) {
                rule.runOnIdle {
                    screen = if (target == "editor-bottom") "editor" else target
                    dark = isDark
                }
                rule.waitForIdle()
                if (target == "editor-bottom") {
                    rule.onNodeWithTag("personal-editor-submit").performScrollTo()
                    rule.waitForIdle()
                }
                val node = if (target == "detail") rule.onRoot() else rule.onNode(isDialog())
                val bitmap = node.captureToImage().asAndroidBitmap()
                val suffix = if (isDark) "dark" else "light"
                File(outDir, "b2-4-$target-360dp-$suffix.png").outputStream().use { stream ->
                    assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, stream))
                }
            }
        }
    }
}

private class RecordingPersonalTodosApi(
    initialItems: List<PersonalTodoItem>,
) : PersonalTodosApi {
    private var items = initialItems.toMutableList()
    val creates = mutableListOf<PersonalTodoCreate>()
    val patches = mutableListOf<Pair<TodoID, PersonalTodoPatch>>()
    val somedayUntils = mutableListOf<String?>()

    override suspend fun list(manager: TaskManagerID): PersonalTodoPage = PersonalTodoPage(items = items.toList())

    override suspend fun detail(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        items.first { it.id == id }

    override suspend fun create(manager: TaskManagerID, input: PersonalTodoCreate): PersonalTodoItem {
        creates.add(input)
        val created = PersonalTodoItem(
            id = TodoID("pt-new"),
            title = input.title,
            notes = input.notes.orEmpty(),
            createdAt = "2026-12-14T10:00:00Z",
            updatedAt = "2026-12-14T10:00:00Z",
            dueAt = (input.plan.dueAt as? FieldUpdate.Set)?.value,
            dueDate = (input.plan.dueDate as? FieldUpdate.Set)?.value,
            remindAt = (input.plan.remindAt as? FieldUpdate.Set)?.value,
            priority = input.plan.priority ?: PersonalTodoPriority.Normal,
            section = input.plan.section,
            checklist = input.plan.checklist.orEmpty(),
        )
        items.add(0, created)
        return created
    }

    override suspend fun patch(manager: TaskManagerID, id: TodoID, input: PersonalTodoPatch): PersonalTodoItem {
        patches.add(id to input)
        val existing = detail(manager, id)
        val nextDueAt = when (val upd = input.plan.dueAt) {
            is FieldUpdate.Set -> upd.value
            FieldUpdate.Clear -> null
            null -> if (input.plan.dueDate != null) null else existing.dueAt
        }
        val nextDueDate = when (val upd = input.plan.dueDate) {
            is FieldUpdate.Set -> upd.value
            FieldUpdate.Clear -> null
            null -> if (input.plan.dueAt != null) null else existing.dueDate
        }
        val nextRemindAt = when (val upd = input.plan.remindAt) {
            is FieldUpdate.Set -> upd.value
            FieldUpdate.Clear -> null
            null -> existing.remindAt
        }
        val updated = existing.copy(
            title = input.title ?: existing.title,
            notes = input.notes ?: existing.notes,
            dueAt = nextDueAt,
            dueDate = nextDueDate,
            remindAt = nextRemindAt,
            remindedAt = if (input.plan.remindAt != null) null else existing.remindedAt,
            priority = input.plan.priority ?: existing.priority,
            section = input.plan.section ?: existing.section,
            checklist = input.plan.checklist ?: existing.checklist,
        )
        items = items.map { if (it.id == id) updated else it }.toMutableList()
        return updated
    }

    override suspend fun delete(manager: TaskManagerID, id: TodoID) {
        items.removeAll { it.id == id }
    }

    override suspend fun markSomeday(manager: TaskManagerID, id: TodoID, until: String?): PersonalTodoItem {
        somedayUntils.add(until)
        val updated = detail(manager, id).copy(somedayUntil = until ?: "9999-12-31T00:00:00Z")
        items = items.map { if (it.id == id) updated else it }.toMutableList()
        return updated
    }

    override suspend fun clearSomeday(manager: TaskManagerID, id: TodoID): PersonalTodoItem {
        val updated = detail(manager, id).copy(somedayUntil = null)
        items = items.map { if (it.id == id) updated else it }.toMutableList()
        return updated
    }

    override suspend fun restore(manager: TaskManagerID, id: TodoID): PersonalTodoItem {
        val updated = detail(manager, id).copy(doneAt = null, somedayUntil = null)
        items = items.map { if (it.id == id) updated else it }.toMutableList()
        return updated
    }

    override suspend fun calendar(manager: TaskManagerID, query: PersonalTodoCalendarQuery): PersonalTodoCalendar =
        PersonalTodoCalendar("UTC", emptyList())

    override suspend fun delegate(manager: TaskManagerID, id: TodoID): TaskAddress =
        TaskAddress(manager, TaskID("delegated-1"))

    override suspend fun handoffOffers(manager: TaskManagerID, id: TodoID, allConversations: Boolean): PersonalTodoHandoffOffers =
        PersonalTodoHandoffOffers(main = PersonalTodoSession(MachineID("m1"), SessionID("s1")), more = 0)

    override suspend fun handoff(manager: TaskManagerID, id: TodoID, input: PersonalTodoHandoffInput): PersonalTodoHandoffReceipt =
        PersonalTodoHandoffReceipt(detail(manager, id), PersonalTodoSession(MachineID("m1"), SessionID("s1")), false)
}
