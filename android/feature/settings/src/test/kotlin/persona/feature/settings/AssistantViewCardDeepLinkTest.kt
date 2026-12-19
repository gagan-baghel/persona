package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.AndroidUriHandler
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.util.Locale
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantViewAnswer
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
import persona.core.contracts.generated.ExtensionViewAction
import persona.core.contracts.generated.ExtensionViewActionInput
import persona.core.contracts.generated.ExtensionViewActionKind
import persona.core.contracts.generated.ExtensionViewActionStatus
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalAssistantCards
import persona.core.designsystem.PersonaTheme
import persona.core.domain.views.AssistantCardActions
import persona.core.domain.views.AssistantCards
import persona.core.domain.views.AssistantCardsHost
import persona.core.domain.views.AssistantViewStore

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AssistantViewCardDeepLinkTest {
    @get:Rule val rule = createComposeRule()

    private class FakeTasksApi : TasksApi {
        override val features = MutableStateFlow(setOf("assistant_views", "assistant_html_bridge"))
        override suspend fun todos(): List<Todo> = emptyList()
        override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer = error("unused")
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer = error("unused")
    }

    private class RecordingFeedback : AppFeedback {
        val notices = mutableListOf<String>()
        override fun failure(error: Throwable, operation: Boolean): Boolean = true
        override fun notice(message: String): Boolean {
            notices += message
            return true
        }
    }

    private fun host(
        store: AssistantViewStore = AssistantViewStore(),
        interactive: Boolean = true,
        openFile: ((String, String) -> Unit)? = null,
    ): AssistantCardsHost = AssistantCardsHost(
        conversation = "c1",
        store = store,
        actions = AssistantCardActions(FakeTasksApi(), store, reload = {}),
        interactive = interactive,
        openFile = openFile,
    )

    @Test fun htmlAnswerDoesNotMarkDeclarativeChosenBadgeAndShowsReplyText() {
        val raw = """{"title":"Review","fallback":"Fallback text","sections":[{"items":[
            {"type":"row","title":"Option A","action":{"id":"approve","reply":"Approved"}},
            {"type":"button","title":"Confirm","action":{"id":"confirm","reply":"Confirmed"}}
        ]}]}"""
        val card = requireNotNull(AssistantCards.parse(raw))
        val htmlRowCollision = ExtensionViewAction(
            key = "i1/0",
            action = "approve",
            status = ExtensionViewActionStatus.SENT,
            kind = ExtensionViewActionKind.HTML,
            text = "Confirmed from HTML card",
            at = "2026-12-05T05:00:00Z",
        )
        val words = AssistantCardWords("Selected", "On", "Off", "Load more")
        val presentedRow = AssistantCardPresentation.page(
            page = card.root,
            card = card,
            answer = htmlRowCollision,
            locked = true,
            words = words,
        )
        // Row stays visible without a false Chosen badge and without its action; reply button is dropped.
        val htmlRowItems = presentedRow.sections.single().items
        assertEquals(1, htmlRowItems.size)
        assertEquals("Option A", htmlRowItems.single().title)
        assertNull(htmlRowItems.single().badge)
        assertNull(htmlRowItems.single().action)
        // When an HTML answer shares a button action id, the button is also dropped instead of falsely turned into a Chosen row.
        val presentedButton = AssistantCardPresentation.page(
            page = card.root,
            card = card,
            answer = htmlRowCollision.copy(action = "confirm"),
            locked = true,
            words = words,
        )
        assertEquals(1, presentedButton.sections.single().items.size)
        assertNull(presentedButton.sections.single().items.single().badge)
        // Contrast: a declarative answer with the same action id marks the Chosen badge.
        val declared = AssistantCardPresentation.page(
            page = card.root,
            card = card,
            answer = htmlRowCollision.copy(kind = null),
            locked = true,
            words = words,
        )
        assertEquals("Selected", declared.sections.single().items.first().badge?.text)

        val store = AssistantViewStore()
        store.snapshot(
            conversation = "c1",
            views = emptyMap(),
            answers = mapOf(
                "i1/0" to JsonCodec.parseToJsonElement(
                    """{"key":"i1/0","action":"approve","client_msg_id":"m1","status":"sent","kind":"html","text":"Confirmed from HTML card","at":"2026-12-05T05:00:00Z"}"""
                )
            ),
            blocks = listOf("i1/0"),
        )
        val h = host(store = store)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAssistantCards provides h) {
                    AssistantBlock("i1/0", raw, complete = true)
                }
            }
        }
        rule.onAllNodesWithText(ctx.getString(R.string.settings_card_chosen)).assertCountEquals(0)
        rule.onNodeWithText(ctx.getString(R.string.settings_card_sent)).assertIsDisplayed()
        rule.onNodeWithText("Confirmed from HTML card").assertIsDisplayed()
    }

    @Test fun openActionsRouteWebSessionTaskKnowledgeAndFileInApp() {
        val raw = """{"title":"Links","fallback":"Links","sections":[{"items":[
            {"type":"button","title":"Open Web","action":{"id":"o1","open":"https://example.com/guide"}},
            {"type":"button","title":"Open Session","action":{"id":"o2","open":"persona://session/my-mac/s-1"}},
            {"type":"button","title":"Open Task","action":{"id":"o3","open":"persona://task/todo_42"}},
            {"type":"button","title":"Open KB Entry","action":{"id":"o4","open":"persona://kb/docs/notes/plan.md"}},
            {"type":"button","title":"Open KB Kind","action":{"id":"o5","open":"persona://kb/people"}},
            {"type":"button","title":"Open File","action":{"id":"o6","open":"persona://file/my-mac/%2Ftmp%2Freport.md"}},
            {"type":"button","title":"Bad KB Kind","action":{"id":"o7","open":"persona://kb/unknown-kind/a.md"}}
        ]}]}"""
        val openedUris = mutableListOf<String>()
        val openedFiles = mutableListOf<Pair<String, String>>()
        val feedback = RecordingFeedback()
        val store = AssistantViewStore()
        store.block("c1", "i1/0")
        val h = host(store = store, openFile = { m, p -> openedFiles += m to p })
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(
                    LocalAssistantCards provides h,
                    LocalAppFeedback provides feedback,
                    LocalUriHandler provides object : UriHandler {
                        override fun openUri(uri: String) { openedUris += uri }
                    },
                ) {
                    AssistantBlock("i1/0", raw, complete = true)
                }
            }
        }
        for (label in listOf("Open Web", "Open Session", "Open Task", "Open KB Entry", "Open KB Kind", "Open File", "Bad KB Kind")) {
            rule.onNodeWithText(label).performClick()
        }
        rule.waitForIdle()
        assertEquals(
            listOf(
                "https://example.com/guide",
                "persona://session/my-mac/s-1",
                "persona://task/todo_42",
                "persona://kb/docs/notes/plan.md",
                "persona://open/kb/people",
            ),
            openedUris,
        )
        assertEquals(listOf("my-mac" to "/tmp/report.md"), openedFiles)
        assertEquals(listOf(ctx.getString(R.string.settings_card_target_unsupported)), feedback.notices)
    }

    @Test fun externalAndroidUriHandlerIsRefusedForAllCardLinks() {
        val raw = """{"title":"Links","fallback":"Links","sections":[{"items":[
            {"type":"button","title":"Web Action","action":{"id":"w1","open":"https://example.com/escape"}},
            {"type":"button","title":"Task Action","action":{"id":"t1","open":"persona://task/todo_42"}},
            {"type":"link","title":"Inline Link","url":"https://example.com/inline"}
        ]}]}"""
        val feedback = RecordingFeedback()
        val store = AssistantViewStore()
        store.block("c1", "i1/0")
        val h = host(store = store)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(
                    LocalAssistantCards provides h,
                    LocalAppFeedback provides feedback,
                    LocalUriHandler provides AndroidUriHandler(ctx),
                ) {
                    AssistantBlock("i1/0", raw, complete = true)
                }
            }
        }
        rule.onNodeWithText("Web Action").performClick()
        rule.onNodeWithText("Task Action").performClick()
        rule.onNodeWithText("Inline Link").performClick()
        rule.waitForIdle()
        val expected = ctx.getString(R.string.settings_card_target_unsupported)
        assertEquals(listOf(expected, expected, expected), feedback.notices)
    }

    @Test fun fileOpenWithoutHostOpenerNotifiesUnsupported() {
        val raw = """{"title":"File","fallback":"File","sections":[{"items":[
            {"type":"button","title":"Open File","action":{"id":"f1","open":"persona://file/my-mac/%2Ftmp%2Freport.md"}}
        ]}]}"""
        val openedUris = mutableListOf<String>()
        val feedback = RecordingFeedback()
        val store = AssistantViewStore()
        store.block("c1", "i1/0")
        val h = host(store = store, openFile = null)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(
                    LocalAssistantCards provides h,
                    LocalAppFeedback provides feedback,
                    LocalUriHandler provides object : UriHandler {
                        override fun openUri(uri: String) { openedUris += uri }
                    },
                ) {
                    AssistantBlock("i1/0", raw, complete = true)
                }
            }
        }
        rule.onNodeWithText("Open File").performClick()
        rule.waitForIdle()
        assertTrue(openedUris.isEmpty())
        assertEquals(listOf(ctx.getString(R.string.settings_card_target_unsupported)), feedback.notices)
    }

    @Test fun updatedHtmlStringsFormatInEnZhAndJa() {
        val base = ApplicationProvider.getApplicationContext<Context>()
        for (locale in listOf(Locale.ENGLISH, Locale.SIMPLIFIED_CHINESE, Locale.JAPANESE)) {
            val config = Configuration(base.resources.configuration).apply { setLocale(locale) }
            val localized = base.createConfigurationContext(config)
            val fallback = localized.getString(R.string.settings_card_html_fallback)
            assertTrue("blank fallback for $locale", fallback.isNotBlank())
            assertFalse("stale fallback copy in $locale", fallback.contains("doesn't run on Android yet"))
            val replyText = localized.getString(R.string.settings_card_html_reply_text, "Sample reply")
            assertTrue("reply text missing placeholder in $locale", replyText.contains("Sample reply"))
            assertTrue("reply text missing credential warning in $locale", replyText.lines().size >= 4)
        }
    }
}
