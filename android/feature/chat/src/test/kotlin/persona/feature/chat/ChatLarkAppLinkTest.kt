package persona.feature.chat

import android.app.Application
import android.content.Intent
import android.content.pm.PackageInfo
import android.view.View
import android.view.ViewGroup
import androidx.compose.foundation.clickable
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.LarkFeatures
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.inbox.LarkApps
import persona.feature.inbox.LocalInboxRepository

/**
 * Feishu links in the real link host: the Feishu app opens those with no native view and those a native view would show
 * as a web page, its "Open in Lark" sits in the card's menu, and without that app everything opens as before.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-mdpi")
class ChatLarkAppLinkTest {
    @get:Rule val rule = createComposeRule()

    private val app get() = ApplicationProvider.getApplicationContext<Application>()
    private val minutes = "https://example.feishu.cn/minutes/obcnExampleMinutes"
    private val document = "https://example.feishu.cn/docx/LarkAppDocument"
    private lateinit var composeView: View

    @Before fun choose() = AssistantManagerChoice.choose(null, null, "assistant")
    @After fun reset() = AssistantManagerChoice.reset()

    @Test fun aFeishuLinkWithoutANativeViewOpensInTheFeishuApp() {
        installFeishu()
        setHost(minutes)
        openLink()
        assertStarted(minutes)
        rule.onNodeWithTag("chat_link_card").assertDoesNotExist()
        assertTrue(rule.runOnIdle { webViews().isEmpty() })
    }

    @Test fun withoutTheAppTheLinkOpensInTheCardAsBefore() {
        setHost(minutes)
        openLink()
        assertNull(shadowOf(app).nextStartedActivity)
        rule.onNodeWithTag("chat_link_card").assertExists()
        assertEquals(minutes, rule.runOnIdle { shadowOf(webViews().single()).lastLoadedUrl })
        rule.onNodeWithContentDescription("Page actions").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Open in browser").assertExists()
        rule.onNodeWithText("Open in Lark").assertDoesNotExist()
    }

    @Test fun aNativeDocumentStaysInTheReaderWithOpenInLarkInItsMenu() {
        installFeishu()
        setHost(document)
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        assertNull(shadowOf(app).nextStartedActivity)

        // The reader's own button at the end of the text now goes to the app as well (the top bar's switch comes after it).
        rule.onAllNodesWithText("Open in Lark").onFirst().performClick()
        rule.waitForIdle()
        assertStarted(document)

        rule.onNodeWithContentDescription("Page actions").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Open in Lark").assertCountEquals(3)
        rule.onAllNodesWithText("Open in Lark").onLast().performClick()
        rule.waitForIdle()
        assertStarted(document)
        rule.onNodeWithTag("chat_link_card").assertExists()
    }

    @Test fun whereTheReaderWouldShowTheWebPageTheFeishuAppOpensAndTheCardCloses() {
        installFeishu()
        setHost(document)
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }

        // The top bar's switch (after the footer's button), which opens the Feishu app here and says so.
        rule.onAllNodesWithText("Open in Lark").onLast().performClick()
        rule.waitForIdle()
        assertStarted(document)
        rule.onNodeWithTag("chat_link_card").assertDoesNotExist()
        assertTrue(rule.runOnIdle { webViews().isEmpty() })
    }

    @Test fun withoutTheAppTheReadersSwitchStillSaysOpenAsWebPage() {
        setHost(document)
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        rule.onAllNodesWithText("Open as web page").onFirst().assertExists()
        // Only the footer's button.
        rule.onAllNodesWithText("Open in Lark").assertCountEquals(1)
    }

    @Test fun whereTheFeishuAppTakesThePageTheReadersSwitchSaysOpenInLark() {
        installFeishu()
        setHost(document)
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        rule.onAllNodesWithText("Open as web page").assertCountEquals(0)
        // The top bar's switch and the footer's button.
        rule.onAllNodesWithText("Open in Lark").assertCountEquals(2)
    }

    @Test fun aSourceArrivingLateKeepsTheDocumentInTheReaderWithoutTheFeishuApp() {
        installFeishu()
        // The pairing's source is not there yet when the card opens (the connection is still coming up).
        val repository = ChatLinkReopenTest.LinkRepository()
        val ready = requireNotNull(repository.snapshot.value.contentSource)
        repository.snapshot.value = repository.snapshot.value.copy(contentSource = null)
        setHost(document, repository)
        openLink()
        rule.onNodeWithText("Loading the document").assertExists()
        assertNull(shadowOf(app).nextStartedActivity)
        rule.onNodeWithTag("chat_link_card").assertExists()
        assertTrue(rule.runOnIdle { webViews().isEmpty() })

        rule.runOnIdle { repository.snapshot.value = repository.snapshot.value.copy(contentSource = ready) }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        assertNull(shadowOf(app).nextStartedActivity)
        rule.onNodeWithTag("chat_link_card").assertExists()
        assertTrue(rule.runOnIdle { webViews().isEmpty() })
    }

    @Test fun aHubReadingDocumentsThroughLarkCliKeepsThemInTheReader() {
        installFeishu()
        // lark_docs without the extension's lark (#22873): the text in the native reader, no Feishu app, no comments.
        setHost(document, lark = LarkFeatures.of(setOf("client_ops", "lark_docs")))
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        assertNull(shadowOf(app).nextStartedActivity)
        rule.onNodeWithTag("chat_link_card").assertExists()
        rule.onNodeWithTag("docComments.open").assertDoesNotExist()
        assertTrue(rule.runOnIdle { webViews().isEmpty() })
    }

    @Test fun aDocumentTheHubCannotReadOpensInTheFeishuApp() {
        installFeishu()
        // lark_docs with a signed-out lark-cli (#22873): the read fails, the Feishu app takes the document, nothing breaks.
        val repository = ChatLinkReopenTest.LinkRepository()
        repository.snapshot.value = repository.snapshot.value.copy(
            contentSource = persona.core.inbox.LarkContentSource(ChatLinkReopenTest.Documents(failing = true)))
        // A document of its own: the reader's cache (LarkDocumentCache.shared) keeps the other tests' reads.
        val unreadable = "https://example.feishu.cn/docx/UnreadableDocument"
        setHost(unreadable, repository, LarkFeatures.of(setOf("client_ops", "lark_docs")))
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("chat_link_card").fetchSemanticsNodes().isEmpty() }
        assertStarted(unreadable)
        assertTrue(rule.runOnIdle { webViews().isEmpty() })
    }

    @Test fun aHubWithTheExtensionStillOffersComments() {
        setHost(document, lark = LarkFeatures.of(setOf("client_ops", "lark", "lark_docs")))
        openLink()
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Native document body").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("docComments.open").assertExists()
    }

    private fun installFeishu() =
        shadowOf(app.packageManager).installPackage(PackageInfo().apply { packageName = LarkApps.FEISHU })

    private fun assertStarted(url: String) {
        val started = requireNotNull(shadowOf(app).nextStartedActivity) { "nothing started" }
        assertEquals(Intent.ACTION_VIEW, started.action)
        assertEquals(LarkApps.FEISHU, started.`package`)
        assertEquals(url, started.dataString)
    }

    private fun setHost(target: String, repository: ChatLinkReopenTest.LinkRepository = ChatLinkReopenTest.LinkRepository(),
        lark: LarkFeatures = LarkFeatures.All) {
        rule.setContent {
            composeView = LocalView.current
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalInboxRepository provides repository,
                    LocalChatWebFeatures provides NoWebFeatures, LocalLarkFeatures provides lark) {
                    ChatLinkHost(onContext = {}) { _ ->
                        val uri = LocalUriHandler.current
                        Text("Open test link", Modifier.clickable { uri.openUri(target) })
                    }
                }
            }
        }
    }

    private fun openLink() {
        rule.onNodeWithText("Open test link").performClick()
        rule.waitForIdle()
    }

    private fun webViews(): List<ChatSelectionWebView> {
        val found = mutableListOf<ChatSelectionWebView>()
        fun visit(view: View) {
            if (view is ChatSelectionWebView) found += view
            if (view is ViewGroup) repeat(view.childCount) { index -> visit(view.getChildAt(index)) }
        }
        visit(composeView)
        return found
    }
}
