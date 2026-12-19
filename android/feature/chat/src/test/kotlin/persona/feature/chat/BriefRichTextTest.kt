package persona.feature.chat

import android.content.ClipboardManager
import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.contextmenu.provider.LocalTextContextMenuToolbarProvider
import androidx.compose.foundation.text.contextmenu.provider.TextContextMenuDataProvider
import androidx.compose.foundation.text.contextmenu.provider.TextContextMenuProvider
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.Clipboard
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.click
import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.mikepenz.markdown.annotator.DefaultAnnotatorSettings
import com.mikepenz.markdown.annotator.buildMarkdownAnnotatedString
import com.mikepenz.markdown.model.State as MarkdownResult
import com.mikepenz.markdown.model.parseMarkdown
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancel
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.SessionPathStat
import persona.core.contracts.api.SessionPathStats
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

/**
 * Unit and Compose UI verification for Brief editorial rich-text rendering:
 * inline file chips vs borderless inline code, editorial ink-blue hyperlinks with soft underlines and
 * non-breaking external micro-arrows, full-message selection fidelity, and BriefDark URL-bearing code blocks and quotes.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1200dp-xhdpi")
@OptIn(ExperimentalTestApi::class)
class BriefRichTextTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val context: Context get() = ApplicationProvider.getApplicationContext()

    @After fun tearDown() {
        scope.cancel()
    }

    @Test fun scanAndAnnotateDistinguishInlineFileChipsOrdinaryInlineCodeAndExternalLinks() {
        val existing = setOf("~/Documents/specs/design-spec.md", "src/Chat.kt")
        val raw = "Read\u6F22`~/Documents/specs/design-spec.md`\u6F22and src/Chat.kt:520, run `npm run test`, see [Persona Docs](https://example.com/docs) and [Session](persona://session/dev/s1)."
        val linked = PathLinks.markdown(raw, existing)
        val parsed = parseMarkdown(linked) as MarkdownResult.Success
        val scan = scanRichTextInlines(parsed.node, linked)

        assertEquals(2, scan.fileChips.size)
        val chipPaths = scan.fileChips.values.map { it.path to it.line }
        assertEquals(
            listOf("~/Documents/specs/design-spec.md" to null, "src/Chat.kt" to 520),
            chipPaths,
        )
        // External web URL gets an atomic tail spec; internal persona:// link and localhost do not.
        assertEquals(1, scan.externalLinks.size)
        val ext = scan.externalLinks.values.single()
        assertEquals("https://example.com/docs", ext.url)
        assertEquals("Persona Doc", ext.prefix)
        assertEquals("s", ext.lastCluster)
        assertTrue(isExternalWebUrl("https://example.com/docs"))
        assertFalse(isExternalWebUrl("http://localhost:3000/dev"))
        assertFalse(isExternalWebUrl("persona://session/dev/s1"))
        assertFalse(isExternalWebUrl(PathLinks.uri("src/Chat.kt", 520)))

        var briefPalette: PersonaPalette? = null
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                briefPalette = PersonaTheme.palette
            }
        }
        rule.waitForIdle()
        val palette = checkNotNull(briefPalette)
        val copiedCode = mutableListOf<String>()
        val codeAnnotator = copyingCode(
            root = parsed.node,
            ink = palette.replyCodeInk,
            copy = { copiedCode += it },
            inlineCodeBackground = palette.inlineCodeFill,
        )
        val linkStyles = TextLinkStyles(SpanStyle(color = palette.link, fontWeight = FontWeight.Medium, textDecoration = TextDecoration.Underline))
        val annotator = richTextAnnotator(scan, codeAnnotator, linkStyles, palette.ink, selecting = false)
        val settings = DefaultAnnotatorSettings(
            linkTextSpanStyle = linkStyles,
            codeSpanStyle = SpanStyle(fontFamily = FontFamily.Monospace, background = palette.inlineCodeFill),
            annotator = annotator,
            highlightSpanStyle = SpanStyle(),
        )
        val annotated = linked.buildMarkdownAnnotatedString(parsed.node.children.first(), TextStyle.Default, settings)

        // Alternate text preserves exact raw labels for TalkBack and copy/selection without adding "↗" characters.
        assertTrue(annotated.text.contains("~/Documents/specs/design-spec.md"))
        assertTrue(annotated.text.contains("src/Chat.kt:520"))
        assertTrue(annotated.text.contains("Persona Docs"))
        assertFalse(annotated.text.contains("\u2197"))

        // Ordinary inline code gets inlineCodeFill + monospace + click-to-copy, while file chips use persona-path: URL links.
        val monoSpans = annotated.spanStyles.filter { it.item.fontFamily == FontFamily.Monospace }
        assertEquals(1, monoSpans.size)
        assertEquals("npm run test", annotated.text.substring(monoSpans.single().start, monoSpans.single().end))
        assertEquals(palette.inlineCodeFill, monoSpans.single().item.background)

        val pillPainter = InlineCodePillSpanPainter(palette.inlineCodeFill)
        val decorated = buildAnnotatedStringWithPainter(annotated, pillPainter)
        val bgTags = decorated.getStringAnnotations("persona.inline_code_bg", 0, decorated.length)
        assertEquals(1, bgTags.size)
        assertEquals("npm run test", decorated.text.substring(bgTags.single().start, bgTags.single().end))

        val underlinePainter = SoftLinkUnderlineSpanPainter(palette.linkUnderline, mapOf(ext.tailId to 14))
        val softDecorated = buildAnnotatedStringWithLinksPainter(annotated, underlinePainter)
        val softUnderlineTags = softDecorated.getStringAnnotations("persona.soft_link_underline", 0, softDecorated.length)
        // Web link and internal persona:// link receive soft underline; persona-path: file chips have NO underline!
        assertEquals(2, softUnderlineTags.size)
        val underlinedTexts = softUnderlineTags.map { softDecorated.text.substring(it.start, it.end) }
        assertEquals(listOf("Persona Docs", "Session"), underlinedTexts)
    }

    @Test fun inlineFileChipOpensOnTapAndLongPressMenuCopiesFullUnfoldedPath() {
        val deepPath = "~/Documents/specs/design-spec.md"
        val codePath = "src/Chat.kt"
        val there = mapOf(deepPath to "file", codePath to "file")
        val presence = PathPresence(scope, { paths -> SessionPathStats(paths.map { SessionPathStat(it, there[it] ?: "missing") }) })
        presence.ask(listOf(deepPath, codePath))
        val deadline = System.currentTimeMillis() + 5_000
        while ((presence.kind(codePath) == null || presence.kind(deepPath) == null) && System.currentTimeMillis() < deadline) Thread.sleep(20)

        val openedPaths = mutableListOf<Pair<String, Int?>>()
        val messageMenu = MessageMenuState()
        val rowActions = ChatRowActions(
            SessionKey("dev", "s1"),
            fullText = { it.text.orEmpty() },
            openPath = { path, line -> openedPaths += path to line },
            photos = null,
            pictures = { emptyList() },
            openImages = { _, _ -> },
            menu = messageMenu,
            retryLineId = null,
            onRetry = {},
            paths = presence,
        )
        val md = "`$deepPath`\n\n`$codePath:520`"
        val target = MessageTarget("m-chip", md, user = false)
        var clipboardManager: ClipboardManager? = null

        rule.setContent {
            clipboardManager = LocalContext.current.getSystemService(ClipboardManager::class.java)
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                ChatLinkHost(Modifier.width(380.dp)) {
                    CompositionLocalProvider(LocalChatRowActions provides rowActions) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .padding(Tokens.Space.m)
                                .messageMenu(target),
                        ) {
                            ChatMarkdown(md, id = "m-chip", selectable = false)
                        }
                    }
                }
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText(deepPath, substring = true).fetchSemanticsNodes().isNotEmpty() &&
                rule.onAllNodesWithText("$codePath:520", substring = true).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()

        // Short tap on the right half of the multi-character file chip opens the file preview at line 520.
        // A chip only opens once its path is known to exist (PathPresence resolves off the compose clock), so a tap on a
        // starved runner can land before the chip is wired: tap again until the open arrives instead of racing it once.
        rule.waitUntil(10_000) {
            if (openedPaths.isEmpty()) {
                rule.onNodeWithText("$codePath:520", substring = true).performTouchInput {
                    click(Offset(width * 0.65f, centerY))
                }
                rule.waitForIdle()
            }
            openedPaths.isNotEmpty()
        }
        assertEquals(listOf(codePath to 520), openedPaths)
        assertNull(messageMenu.target)

        // Long press on the folded deep-path chip opens the path menu (not MessageMenu) and copies the full unfolded path.
        rule.onNodeWithText(deepPath, substring = true).performTouchInput {
            longClick(Offset(width * 0.5f, centerY))
        }
        rule.waitForIdle()
        rule.onNodeWithTag(CHAT_PATH_MENU_TAG).assertIsDisplayed()
        assertNull("MessageMenu must stay closed when long-pressing a file chip", messageMenu.target)

        rule.onNodeWithText(context.getString(R.string.chat_file_copy_path)).performClick()
        rule.waitForIdle()
        assertEquals(deepPath, clipboardManager?.primaryClip?.getItemAt(0)?.text?.toString())
    }

    @Test fun selectModeCopiesExactRawPathsAndExternalLinkTextWithoutArtifacts() {
        val deepPath = "~/Documents/specs/design-spec.md"
        val there = mapOf(deepPath to "file")
        val presence = PathPresence(scope, { paths -> SessionPathStats(paths.map { SessionPathStat(it, there[it] ?: "missing") }) })
        presence.ask(listOf(deepPath))
        val deadline = System.currentTimeMillis() + 5_000
        while (presence.kind(deepPath) == null && System.currentTimeMillis() < deadline) Thread.sleep(20)

        val menu = MessageMenuState()
        val copied = mutableListOf<String>()
        val clipboard = object : Clipboard {
            override suspend fun getClipEntry(): ClipEntry? = null
            override suspend fun setClipEntry(clipEntry: ClipEntry?) {
                copied += clipEntry?.clipData?.getItemAt(0)?.text.toString()
            }
            override val nativeClipboard get() = error("unused")
        }
        val toolbar = object : TextContextMenuProvider {
            override suspend fun showTextContextMenu(dataProvider: TextContextMenuDataProvider) {
                awaitCancellation()
            }
        }
        val rowActions = ChatRowActions(
            SessionKey("dev", "s1"),
            fullText = { it.text.orEmpty() },
            openPath = { _, _ -> },
            photos = null,
            pictures = { emptyList() },
            openImages = { _, _ -> },
            menu = menu,
            retryLineId = null,
            onRetry = {},
            paths = presence,
        )
        val md = "See [Persona Docs](https://example.com/docs), updated \u6F22`$deepPath`\u6F22 and ran `npm test`."

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                CompositionLocalProvider(
                    LocalChatRowActions provides rowActions,
                    LocalClipboard provides clipboard,
                    LocalTextContextMenuToolbarProvider provides toolbar,
                ) {
                    Box(Modifier.width(380.dp).endSelectionOnTapOutside(menu)) {
                        MessageContent(Item("m-sel", role = "assistant", kind = "text", text = md), user = false)
                    }
                }
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Persona Docs", substring = true).fetchSemanticsNodes().isNotEmpty()
        }
        rule.runOnIdle { menu.select(MessageTarget("m-sel", md, user = false)) }
        rule.waitForIdle()
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()

        rule.onAllNodes(isRoot()).onFirst().performKeyInput {
            keyDown(Key.CtrlLeft); keyDown(Key.C); keyUp(Key.C); keyUp(Key.CtrlLeft)
        }
        rule.waitForIdle()
        assertTrue(copied.isNotEmpty())
        assertEquals(
            "See Persona Docs, updated \u6F22$deepPath\u6F22 and ran npm test.",
            copied.last(),
        )
    }

    @Test fun briefDarkUrlCodeBlockRendersDistinctSurfaceTappableLinkAndLightQuote() {
        val urlInCode = "https://example.com/bootstrap.sh"
        val openedLinks = mutableListOf<String>()
        val md = buildString {
            appendLine("```sh")
            appendLine("curl -fsSL $urlInCode | sh")
            appendLine("```")
            appendLine()
            appendLine("> First summary line verifying that the Brief dark quote card keeps a quiet wash and leading bar.")
            appendLine("> Second line adding extra editorial context without a heavy ink bar or oversized quote mark.")
            appendLine("> Third line extending the quoted paragraph well past the four-line collapse threshold so the fold chevron appears.")
            appendLine("> Fourth line detailing verification steps, rollback expectations, and contrast targets across dark surfaces.")
            appendLine("> Fifth line ensuring the block stays comfortably taller than four rendered lines on a 400dp viewport.")
        }

        var briefDarkPalette: PersonaPalette? = null
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Brief) {
                briefDarkPalette = PersonaTheme.palette
                CompositionLocalProvider(
                    LocalChatHubLinks provides { link -> openedLinks += link; true },
                    LocalReplyStreaming provides false,
                ) {
                    ChatLinkHost(Modifier.width(400.dp)) {
                        Column(
                            Modifier
                                .testTag("brief-dark-shot")
                                .width(400.dp)
                                .background(PersonaTheme.palette.background)
                                .padding(Tokens.Space.l),
                        ) {
                            MessageContent(Item("m-dark", role = "assistant", kind = "text", text = md), user = false)
                        }
                    }
                }
            }
        }
        val copyLabel = context.getString(R.string.chat_content_copy)
        val expandLabel = context.getString(R.string.chat_content_quote_more)
        val collapseLabel = context.getString(R.string.chat_content_quote_less)
        rule.waitUntil(5_000) { rule.onAllNodesWithText(copyLabel).fetchSemanticsNodes().isNotEmpty() }
        rule.waitForIdle()

        // Capture BriefDark bitmap and prove codeSurface (#141820) and codeHeader (#1A1F2A) are rendered distinctly from page (#111113).
        val darkPalette = checkNotNull(briefDarkPalette)
        val bitmap = rule.onNodeWithTag("brief-dark-shot").captureToImage().asAndroidBitmap()
        val bgArgb = darkPalette.background.toArgb()
        val codeSurfaceArgb = darkPalette.codeSurface.toArgb()
        var foundCodeSurface = false
        for (y in 0 until bitmap.height step 2) {
            for (x in 0 until bitmap.width step 4) {
                if (bitmap.getPixel(x, y) == codeSurfaceArgb) {
                    foundCodeSurface = true
                    break
                }
            }
            if (foundCodeSurface) break
        }
        assertTrue("BriefDark URL-bearing code block must draw distinct codeSurface (#141820), not vanish into background (#111113)", foundCodeSurface)
        assertTrue(codeSurfaceArgb != bgArgb)

        // Tapping the URL inside the code block still opens it via LocalUriHandler.
        rule.onNodeWithText(urlInCode, substring = true).performClick()
        rule.waitForIdle()
        assertEquals(listOf(urlInCode), openedLinks)

        // Long quote (> 4 lines) folds and expands cleanly in BriefDark.
        rule.onAllNodesWithContentDescription(expandLabel).onLast().performClick()
        rule.onNodeWithContentDescription(collapseLabel).assertExists().performClick()
    }

    private fun buildAnnotatedStringWithPainter(
        input: AnnotatedString,
        painter: InlineCodePillSpanPainter,
    ): AnnotatedString {
        val builder = AnnotatedString.Builder(input.text)
        for (range in input.spanStyles) {
            builder.addStyle(painter.decorate(range.item, range.start, range.end, input, builder), range.start, range.end)
        }
        return builder.toAnnotatedString()
    }

    private fun buildAnnotatedStringWithLinksPainter(
        input: AnnotatedString,
        painter: SoftLinkUnderlineSpanPainter,
    ): AnnotatedString {
        val builder = AnnotatedString.Builder(input.text)
        for (range in input.getLinkAnnotations(0, input.length)) {
            when (val decorated = painter.decorate(range.item, range.start, range.end, input, builder)) {
                is LinkAnnotation.Url -> builder.addLink(decorated, range.start, range.end)
                is LinkAnnotation.Clickable -> builder.addLink(decorated, range.start, range.end)
            }
        }
        return builder.toAnnotatedString()
    }
}
