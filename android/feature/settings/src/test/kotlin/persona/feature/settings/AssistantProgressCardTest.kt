package persona.feature.settings

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.isPopup
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonElement
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantViewAnswer
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
import persona.core.contracts.generated.ExtensionViewAction
import persona.core.contracts.generated.ExtensionViewActionInput
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalAssistantCards
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.views.AssistantCardActions
import persona.core.domain.views.AssistantCardsHost
import persona.core.domain.views.AssistantViewStore
import java.io.File

/**
 * Progress card interactions and 360dp visual checks (#25911): sort button (200 ok keeps card pressable, 503
 * hand_off_failed surfaces server message), sorting loading line, sort_record page row `...` menu Undo with confirm
 * dialog and `page = "sort_record"`, 409 task_started refusal notice, and answered/read-only lock state.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
class AssistantProgressCardTest {
    @get:Rule val rule = createComposeRule()

    private fun repoFile(relative: String): String =
        generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")).absoluteFile) { it.parentFile }
            .map { File(it, relative) }.first { it.exists() }.readText()

    private fun progressGolden(lang: String): String =
        repoFile("server/internal/assistant/ownerwords/progress/testdata/cards/progress_card.$lang.golden")

    private fun json(text: String): JsonElement = JsonCodec.parseToJsonElement(text)

    private class CodedError(
        override val status: Int,
        override val code: String,
        override val rawBody: String,
        message: String,
    ) : Exception(message), HubCodedFailure

    private class Notices : AppFeedback {
        val messages = mutableListOf<String>()
        override fun failure(error: Throwable, operation: Boolean): Boolean {
            error.message?.let(messages::add)
            return true
        }
        override fun notice(message: String): Boolean {
            messages += message
            return true
        }
    }

    private class Api : TasksApi {
        override val features = MutableStateFlow(setOf("assistant_views", "assistant_html_bridge"))
        val sent = mutableListOf<Pair<String, ExtensionViewActionInput>>()
        var answer: (String, ExtensionViewActionInput) -> AssistantViewAnswer = { _, _ -> AssistantViewAnswer.Handled }
        override suspend fun todos() = emptyList<Todo>()
        override suspend fun feed(conversation: String, since: String?) = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer {
            sent += key to input
            return answer(key, input)
        }
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer = error("unused")
    }

    private fun host(api: Api = Api(), interactive: Boolean = true): AssistantCardsHost {
        val store = AssistantViewStore()
        return AssistantCardsHost("c1", store, AssistantCardActions(api, store, reload = {}), interactive)
    }

    private fun liveEnvelope(id: String, version: Long, viewJson: String): JsonElement =
        json("""{"id":"$id","version":$version,"view":$viewJson}""")

    private fun progressCardWithSortAndRecordEn(): String = """{
        "title": "How your matters stand",
        "fallback": "How your matters stand",
        "sections": [
            {
                "key": "status",
                "items": [{"type": "text", "text": "Updated at 14:20", "style": "caption"}]
            },
            {
                "key": "confirm",
                "title": "New tasks and unsure sorting",
                "icon": "tag",
                "icon_color": "purple",
                "items": [
                    {"type": "button", "title": "Let Persona sort these 3", "action": {"id": "sort", "reply": "Sort the 3 items waiting to be sorted for me"}},
                    {"type": "row", "title": "Write the release notes for 2.3", "badge": {"text": "New task", "color": "purple"}, "action": {"id": "a5", "open": "persona://task/todo_notes"}},
                    {"type": "row", "title": "“the logout too?”", "subtitle": "Not sure which task this belongs to", "action": {"id": "a7", "open": "persona://session/mac-hub/main-1"}},
                    {"type": "row", "title": "Persona sorted 2", "subtitle": "1 created · 1 not a task", "action": {"id": "a9", "push": {"page": "sort_record", "title": "Persona sorted"}}},
                    {"type": "button", "title": "Review and confirm", "action": {"id": "a8", "push": {"page": "confirm", "title": "Confirm"}}}
                ]
            }
        ],
        "pages": {
            "confirm": {
                "title": "Confirm",
                "sections": [{"items": [{"type": "text", "text": "Review items.", "style": "caption"}]}]
            },
            "sort_record": {
                "title": "Persona sorted",
                "sections": [{
                    "items": [
                        {"type": "text", "text": "What Persona sorted from this card. Open a row's menu to undo it.", "style": "caption"},
                        {
                            "type": "row",
                            "title": "Book a dentist appointment",
                            "subtitle": "Created task · On your answer · Confirmed in main chat",
                            "action": {"id": "r1-open", "open": "persona://task/todo_dentist"},
                            "actions": [{
                                "title": "Undo",
                                "action": {
                                    "id": "undo:r1",
                                    "reply": "Undo “Book a dentist appointment”",
                                    "confirm": "The task is closed and its messages go back to be sorted."
                                }
                            }]
                        },
                        {
                            "type": "row",
                            "title": "“skip that one”",
                            "subtitle": "Not a task · Quick side remark",
                            "action": {"id": "r2-open", "open": "persona://session/mac-hub/main-1"},
                            "actions": [{
                                "title": "Undo",
                                "action": {
                                    "id": "undo:r2",
                                    "reply": "Undo “skip that one”"
                                }
                            }]
                        }
                    ]
                }]
            }
        }
    }"""

    private fun progressCardSortingEn(): String = """{
        "title": "How your matters stand",
        "fallback": "How your matters stand\nPersona is sorting these 3; see the chat",
        "sections": [
            {
                "key": "status",
                "items": [{"type": "text", "text": "Updated at 14:20", "style": "caption"}]
            },
            {
                "key": "confirm",
                "title": "New tasks and unsure sorting",
                "icon": "tag",
                "icon_color": "purple",
                "items": [
                    {"type": "loading", "title": "Persona is sorting these 3; see the chat"},
                    {"type": "row", "title": "Write the release notes for 2.3", "badge": {"text": "New task", "color": "purple"}, "action": {"id": "a5", "open": "persona://task/todo_notes"}},
                    {"type": "row", "title": "“the logout too?”", "subtitle": "Not sure which task this belongs to", "action": {"id": "a7", "open": "persona://session/mac-hub/main-1"}}
                ]
            }
        ]
    }"""

    private fun progressCardSortingZh(): String = """{
        "title": "各件事的进展",
        "fallback": "各件事的进展\nPersona 正在整理这 3 条，进展在对话里",
        "sections": [
            {
                "key": "status",
                "items": [{"type": "text", "text": "更新于 14:20", "style": "caption"}]
            },
            {
                "key": "confirm",
                "title": "新任务和不确定的归类",
                "icon": "tag",
                "icon_color": "purple",
                "items": [
                    {"type": "loading", "title": "Persona 正在整理这 3 条，进展在对话里"},
                    {"type": "row", "title": "整理 2.3 发布说明", "badge": {"text": "新任务", "color": "purple"}, "action": {"id": "a5", "open": "persona://task/todo_notes"}},
                    {"type": "row", "title": "预约牙科检查", "subtitle": "来自你的 2 句话；你点了才会建成任务", "badge": {"text": "建议新建", "color": "purple"}, "action": {"id": "a6", "open": "persona://session/mac-hub/main-1"}},
                    {"type": "row", "title": "“登出流程也要改吗？”", "subtitle": "不确定这句属于哪件任务", "action": {"id": "a7", "open": "persona://session/mac-hub/main-1"}}
                ]
            }
        ]
    }"""

    private fun progressCardWithRecordZh(): String = """{
        "title": "各件事的进展",
        "fallback": "各件事的进展",
        "sections": [
            {
                "key": "confirm",
                "title": "新任务和不确定的归类",
                "icon": "tag",
                "icon_color": "purple",
                "items": [
                    {"type": "button", "title": "让 Persona 整理这 3 条", "action": {"id": "sort", "reply": "帮我整理待归类的 3 条"}},
                    {"type": "row", "title": "Persona 整理了 2 条", "subtitle": "新建 1 件 · 非任务 1 条", "action": {"id": "a9", "push": {"page": "sort_record", "title": "Persona 整理过"}}}
                ]
            }
        ],
        "pages": {
            "sort_record": {
                "title": "Persona 整理过",
                "sections": [{
                    "items": [
                        {"type": "text", "text": "这张卡片上由 Persona 整理过的条目，打开行菜单可以撤销。", "style": "caption"},
                        {
                            "type": "row",
                            "title": "预约牙科检查",
                            "subtitle": "已建成任务 · 按你的答复 · 已在主对话确认",
                            "action": {"id": "r1-open", "open": "persona://task/todo_dentist"},
                            "actions": [{
                                "title": "撤销",
                                "action": {
                                    "id": "undo:r1",
                                    "reply": "撤销「预约牙科检查」",
                                    "confirm": "这件任务会关掉，它的话回到待归类。"
                                }
                            }]
                        },
                        {
                            "type": "row",
                            "title": "“这条先不用管”",
                            "subtitle": "不是任务 · 对话中的顺口一提",
                            "action": {"id": "r2-open", "open": "persona://session/mac-hub/main-1"},
                            "actions": [{
                                "title": "撤销",
                                "action": {
                                    "id": "undo:r2",
                                    "reply": "撤销「这条先不用管」"
                                }
                            }]
                        }
                    ]
                }]
            }
        }
    }"""

    @Test fun sortButtonPostsStaysPressableAfter200OkAndSurfaces503Error() {
        val api = Api()
        val notices = Notices()
        val h = host(api)
        h.store.view("c1", liveEnvelope("view_progress_r1", 1, progressGolden("en")))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAssistantCards provides h, LocalAppFeedback provides notices) {
                    AssistantLiveCard("view_progress_r1")
                }
            }
        }

        // Tap sort button -> 200 {"ok": true} (Handled): must NOT lock card.
        rule.onNodeWithText("Let Persona sort these 3").performClick()
        rule.waitForIdle()
        assertEquals(1, api.sent.size)
        val (key, input) = api.sent.single()
        assertEquals("view_progress_r1", key)
        assertEquals("sort", input.action)
        assertNull(input.page)
        assertEquals(1L, input.expectedVersion)
        assertNull(h.store.of("c1").answers["view_progress_r1"])

        // Still pressable: next tap triggers 503 hand_off_failed and surfaces the server message.
        val serverMsg = "The items could not be handed to the main chat; try again in a moment."
        api.answer = { _, _ ->
            throw CodedError(503, "hand_off_failed", """{"code":"hand_off_failed","error":"$serverMsg"}""", serverMsg)
        }
        rule.onNodeWithText("Let Persona sort these 3").performClick()
        rule.waitForIdle()
        assertEquals(2, api.sent.size)
        assertEquals(listOf(serverMsg), notices.messages)

        // Live card update to v2 switches section to the sorting loading line.
        h.store.view("c1", liveEnvelope("view_progress_r1", 2, progressCardSortingEn()))
        rule.waitForIdle()
        rule.onNodeWithText("Persona is sorting these 3; see the chat").assertExists()
        rule.onAllNodesWithText("Let Persona sort these 3").assertCountEquals(0)
        rule.onAllNodesWithText("Review and confirm").assertCountEquals(0)
    }

    @Test fun sortRecordRowMenuUndoConfirmsSubmitsPageAndSurfaces409TaskStarted() {
        val api = Api()
        val notices = Notices()
        val h = host(api)
        h.store.view("c1", liveEnvelope("view_progress_r2", 2, progressCardWithSortAndRecordEn()))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAssistantCards provides h, LocalAppFeedback provides notices) {
                    AssistantLiveCard("view_progress_r2")
                }
            }
        }

        // Push sort_record page.
        rule.onNodeWithText("Persona sorted 2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Persona sorted").assertExists()

        // Row 2 (no confirm): open `...` menu and tap Undo -> posts immediately with page = "sort_record".
        rule.onAllNodesWithContentDescription("More actions")[1].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Undo").performClick()
        rule.waitForIdle()
        assertEquals(1, api.sent.size)
        assertEquals("undo:r2", api.sent[0].second.action)
        assertEquals("sort_record", api.sent[0].second.page)
        assertNull(api.sent[0].second.confirmed)
        assertEquals(2L, api.sent[0].second.expectedVersion)
        assertNull(h.store.of("c1").answers["view_progress_r2"])

        // Row 1 (with confirm): open `...` menu -> tap Undo -> confirm dialog appears -> Cancel sends nothing.
        rule.onAllNodesWithContentDescription("More actions")[0].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Undo").performClick()
        rule.waitForIdle()
        assertEquals(1, api.sent.size)
        rule.onNode(hasText("The task is closed and its messages go back to be sorted.", substring = true) and hasAnyAncestor(isDialog())).assertExists()
        rule.onNode(hasText("Cancel") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertEquals(1, api.sent.size)

        // Confirm Undo -> submits with confirmed = true and page = "sort_record"; 409 task_started surfaces server message.
        val startedMsg = "Someone has started on this task, so it stays open: change it in the task."
        api.answer = { _, _ ->
            throw CodedError(409, "task_started", """{"code":"task_started","error":"$startedMsg"}""", startedMsg)
        }
        rule.onAllNodesWithContentDescription("More actions")[0].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Undo").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Undo").let { nodes ->
            nodes[nodes.fetchSemanticsNodes().size - 1].performClick()
        }
        rule.waitForIdle()
        assertEquals(2, api.sent.size)
        assertEquals("undo:r1", api.sent[1].second.action)
        assertEquals("sort_record", api.sent[1].second.page)
        assertEquals(true, api.sent[1].second.confirmed)
        assertEquals(2L, api.sent[1].second.expectedVersion)
        assertEquals(listOf(startedMsg), notices.messages)
    }

    @Test fun lockedCardStripsReplyRowActionsAndKeepsAnsweredBehavior() {
        val api = Api()
        val h = host(api, interactive = false)
        h.store.view("c1", liveEnvelope("view_progress_ro", 1, progressCardWithSortAndRecordEn()))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAssistantCards provides h) {
                    AssistantLiveCard("view_progress_ro")
                }
            }
        }
        // Push still works on read-only cards, but reply row-menu actions (Undo) are stripped so no dead menu button remains.
        rule.onNodeWithText("Persona sorted 2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Book a dentist appointment").assertExists()
        rule.onAllNodesWithContentDescription("More actions").assertCountEquals(0)

        // Answered card with recorded action also strips reply row actions and preserves locked state.
        val answeredHost = host(api, interactive = true)
        answeredHost.store.view("c1", liveEnvelope("view_progress_ans", 1, progressCardWithSortAndRecordEn()))
        answeredHost.store.answer(
            "c1",
            ExtensionViewAction(key = "view_progress_ans", action = "apply", clientMsgId = "m1", status = "sent", revision = 1, at = "2026-12-14T10:00:00Z"),
        )
        val parsed = persona.core.domain.views.AssistantCards.parse(progressCardWithSortAndRecordEn())!!
        val recordPresented = AssistantCardPresentation.page(
            parsed.page("sort_record")!!,
            parsed,
            answeredHost.store.of("c1").answers["view_progress_ans"],
            locked = true,
            words = AssistantCardWords("Selected", "On", "Off", "Load more"),
        )
        val rows = recordPresented.sections.single().items.filter { it.type == "row" }
        assertTrue(rows.all { it.actions.isNullOrEmpty() })
        assertTrue("Non-reply open action on row stays", rows.all { it.action != null })
    }

    private fun shotsDir(): File = File(System.getProperty("persona.shots") ?: "build/progress-card-shots").also { it.mkdirs() }

    private fun saveShot(name: String, bitmap: Bitmap) {
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) if (bitmap.getPixel(x, y) != background) other++
        assertTrue("$name drew nothing", other > 100)
        File(shotsDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun compositeOverlay(base: Bitmap, overlay: Bitmap, dim: Boolean, alignTopRight: Boolean = false): Bitmap {
        val out = base.copy(Bitmap.Config.ARGB_8888, true)
        val canvas = Canvas(out)
        if (dim) {
            canvas.drawRect(0f, 0f, out.width.toFloat(), out.height.toFloat(), Paint().apply { color = Color.argb(120, 0, 0, 0) })
        }
        val left = if (alignTopRight) (out.width - overlay.width - 32).coerceAtLeast(16) else ((out.width - overlay.width) / 2).coerceAtLeast(0)
        val top = if (alignTopRight) (out.height * 58 / 100).coerceAtMost((out.height - overlay.height - 16).coerceAtLeast(0)) else ((out.height - overlay.height) / 2).coerceAtLeast(0)
        canvas.drawBitmap(overlay, left.toFloat(), top.toFloat(), null)
        return out
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    fun shots360dpEnLight() {
        val h = host()
        h.store.view("c1", liveEnvelope("view_progress_en", 1, progressCardWithSortAndRecordEn()))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background)) {
                    Column(Modifier.fillMaxWidth().padding(Tokens.Space.l)) {
                        CompositionLocalProvider(LocalAssistantCards provides h) {
                            AssistantLiveCard("view_progress_en")
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        saveShot("progress-card-sort-en-light", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Navigate to sort_record and open the row `...` menu.
        rule.onNodeWithText("Persona sorted 2").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithContentDescription("More actions")[0].performClick()
        rule.waitForIdle()
        val base = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val popup = rule.onNode(isPopup()).captureToImage().asAndroidBitmap()
        saveShot("progress-card-record-menu-en-light", compositeOverlay(base, popup, dim = false, alignTopRight = true))
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    fun shots360dpZhDarkLoading() {
        val h = host()
        h.store.view("c1", liveEnvelope("view_progress_zh_load", 2, progressCardSortingZh()))
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background)) {
                    Column(Modifier.fillMaxWidth().padding(Tokens.Space.l)) {
                        CompositionLocalProvider(LocalAssistantCards provides h) {
                            AssistantLiveCard("view_progress_zh_load")
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        saveShot("progress-card-loading-zh-dark", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    fun shots360dpZhDarkRecordConfirm() {
        val h = host()
        h.store.view("c1", liveEnvelope("view_progress_zh_rec", 2, progressCardWithRecordZh()))
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background)) {
                    Column(Modifier.fillMaxWidth().padding(Tokens.Space.l)) {
                        CompositionLocalProvider(LocalAssistantCards provides h) {
                            AssistantLiveCard("view_progress_zh_rec")
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Persona 整理了 2 条").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithContentDescription("更多操作")[0].performClick()
        rule.waitForIdle()
        rule.onNodeWithText("撤销").performClick()
        rule.waitForIdle()
        val base = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val dialog = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        saveShot("progress-card-record-confirm-zh-dark", compositeOverlay(base, dialog, dim = true))
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    fun shots360dpBoardZhDark() {
        val h = host()
        h.store.view("c1", liveEnvelope("view_progress_board", 1, progressGolden("zh-Hans")))
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Board) {
                Box(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background)) {
                    Column(Modifier.fillMaxWidth().padding(Tokens.Space.l)) {
                        CompositionLocalProvider(LocalAssistantCards provides h) {
                            AssistantLiveCard("view_progress_board")
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        saveShot("progress-card-sort-board-zh-dark", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }
}
