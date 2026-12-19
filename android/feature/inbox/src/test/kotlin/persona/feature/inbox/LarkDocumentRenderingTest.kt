package persona.feature.inbox

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.JsonCodec
import persona.core.contracts.LarkFeatures
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.InboxEntry
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.inbox.*

/**
 * The reader draws a document as Feishu does (iOS FeishuDocRenderer): a callout's tint and emoji, a quote's bar, people as
 * pills, a table's grid, a placeholder for a picture it cannot show, and text with its marks and links.
 */
@OptIn(ExperimentalTestApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-mdpi")
class LarkDocumentRenderingTest {
    @get:Rule val rule = createComposeRule()

    private val url = "https://example.feishu.cn/docx/D1"

    // The tree the hub's lark-cli read answers (server/internal/extmgr/lark_docs.go), as the Lark gateway's.
    private val sample = """{"title":"Notes","content":{"type":"doc","content":[
        {"type":"callout","attrs":{"emoji":"📀"},"content":[
          {"type":"paragraph","content":[{"type":"text","text":"Author: ","marks":[{"type":"bold"}]},
            {"type":"mention","attrs":{"kind":"user","label":"Example Person","userId":"ou_1"}}]},
          {"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"A quoted line"}]}]}
        ]},
        {"type":"table","content":[
          {"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Ideas"}]}]},
            {"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Work"}]}]}]},
          {"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"First cell"}]}]},
            {"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Second cell"}]}]}]}
        ]},
        {"type":"image","attrs":{"caption":"","alt":"A chart of sales"}}
    ]}}"""

    private inner class Docs : InboxAssistantTransport {
        override val scope = "pairing"
        override suspend fun readDocument(url: String): JsonObject = JsonCodec.parseToJsonElement(sample).jsonObject
        override suspend fun documentExtra(path: String, url: String): JsonObject = JsonObject(emptyMap())
        override suspend fun inbox() = error("unused")
        override suspend fun setDone(itemId: String, done: Boolean) = error("unused")
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String) = error("unused")
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?) = error("unused")
        override suspend fun assistant() = error("unused")
        override suspend fun createConversation(main: Boolean) = error("unused")
        override suspend fun pins() = error("unused")
        override suspend fun mutes() = error("unused")
        override suspend fun media(ref: String) = error("unused")
    }

    private class Feed : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot())
        override val connectionState = flowOf(ConnectionState.Online)
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = error("not used")
    }

    @Test fun aDocumentShowsItsCalloutsQuotesPeopleTablesAndPictures() {
        val cache = LarkDocumentCache(scope = CoroutineScope(Dispatchers.Default))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                // lark_docs alone: the text, no details or comments to wait on.
                CompositionLocalProvider(LocalLarkFeatures provides LarkFeatures.of(setOf("client_ops", "lark_docs"))) {
                    Box(Modifier.width(400.dp).height(900.dp)) {
                        LarkDocumentReader(url, LarkContentSource(Docs()), Feed(), showConnectionTitle = false, cache = cache)
                    }
                }
            }
        }
        rule.waitUntilAtLeastOneExists(hasTestTag("larkDoc.callout"), 5_000)
        rule.onNodeWithText("📀").assertExists()
        rule.onNodeWithText("@Example Person", substring = true).assertExists()
        rule.onNodeWithTag("larkDoc.quote").assertExists()
        rule.onNodeWithText("A quoted line").assertExists()
        rule.onNodeWithTag("larkDoc.table").assertExists()
        rule.onNodeWithText("Second cell").assertExists()
        rule.onNodeWithTag("larkDoc.imagePlaceholder").assertExists()
        rule.onNodeWithText("A chart of sales").assertExists()
    }

    @Test fun marksBecomeStylesLinksOpenAndPeopleArePills() {
        val opened = mutableListOf<String>()
        var text: AnnotatedString? = null
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                text = larkDocumentAnnotated(listOf(
                    LarkDocumentSpan("bold", setOf("bold", "italic")),
                    LarkDocumentSpan("gone", setOf("strike")),
                    LarkDocumentSpan("here", href = "https://example.feishu.cn/docx/A1"),
                    LarkDocumentSpan("@Example Person", mention = "user"),
                    LarkDocumentSpan(" see https://example.feishu.cn/docx/B2."),
                ), PersonaTheme.palette, 12.sp) { opened += it }
            }
        }
        rule.waitForIdle()
        val annotated = requireNotNull(text)
        val bold = annotated.spanStyles.single { annotated.text.substring(it.start, it.end) == "bold" }.item
        assertEquals(FontWeight.SemiBold, bold.fontWeight)
        assertEquals(FontStyle.Italic, bold.fontStyle)
        assertEquals(TextDecoration.LineThrough, annotated.spanStyles.single { annotated.text.substring(it.start, it.end) == "gone" }.item.textDecoration)
        // A marked link, and an address written out as text.
        val links = annotated.getLinkAnnotations(0, annotated.length)
        assertEquals(listOf("here", "https://example.feishu.cn/docx/B2"), links.map { annotated.text.substring(it.start, it.end) })
        links.forEach { (it.item as LinkAnnotation.Url).let { target -> target.linkInteractionListener?.onClick(target) } }
        assertEquals(listOf("https://example.feishu.cn/docx/A1", "https://example.feishu.cn/docx/B2"), opened)
        val pill = annotated.getStringAnnotations("larkDoc.pill", 0, annotated.length).single()
        assertEquals("@Example Person", annotated.text.substring(pill.start, pill.end))
        // Thin spaces keep the pill off its neighbors.
        assertTrue(annotated.text.contains("Person\u2009 see"))
    }
}
