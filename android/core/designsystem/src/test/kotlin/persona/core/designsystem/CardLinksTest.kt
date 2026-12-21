package persona.core.designsystem

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.click
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xxhdpi")
class CardLinksTest {
    @get:Rule val rule = createComposeRule()

    @Test fun parsesHttpAndHttpsWithPunctuationAndBalancedBrackets() {
        val text = "Open (http://example.test:18181/) or https://example.com/a_(b)). Also （见：https://example.com/x） and https://example.com/q?a=1&b=2!"
        val links = CardLinks.parse(text).filterIsInstance<CardLinkSegment.Link>()
        assertEquals(
            listOf(
                "http://example.test:18181/",
                "https://example.com/a_(b)",
                "https://example.com/x",
                "https://example.com/q?a=1&b=2",
            ),
            links.map { it.url },
        )
    }

    @Test fun skipsInlineBacktickCodeSpansAndRejectsUnsafeSchemes() {
        val text = "Run `https://example.com/code` or `curl https://example.com/cmd` or `tag`https://example.com/glued then open https://example.com/live"
        val segments = CardLinks.parse(text)
        val links = segments.filterIsInstance<CardLinkSegment.Link>()
        assertEquals(listOf("https://example.com/live"), links.map { it.url })
        val codeSpans = segments.filterIsInstance<CardLinkSegment.InlineCode>()
        assertEquals(
            listOf("https://example.com/code", "curl https://example.com/cmd", "tag"),
            codeSpans.map { it.code },
        )

        val unsafe = "Try javascript:alert(1), file:///etc/hosts, data:text/html,hi, ftp://example.com/x, mailto:me@example.com, https://, https://user@example.com"
        assertTrue(CardLinks.parse(unsafe).filterIsInstance<CardLinkSegment.Link>().isEmpty())
        listOf(
            "javascript:alert(1)",
            "file:///etc/hosts",
            "data:text/html,hi",
            "ftp://example.com/x",
            "mailto:me@example.com",
            "https://",
            "https://user@example.com",
        ).forEach { assertNull(it, CardLinks.webUrl(it)) }
    }

    @Test fun shortensLongUrlsUnlessWholeModeIsRequested() {
        assertEquals("example.com/…/report", CardLinks.shortLinkLabel("https://www.example.com/a/b/report?x=1"))
        assertEquals("example.com/report", CardLinks.shortLinkLabel("https://example.com/report"))
        assertEquals("example.com", CardLinks.shortLinkLabel("https://example.com/"))
        assertEquals(
            "example.com/…/agy-11111111-2222-3333-…",
            CardLinks.shortLinkLabel("https://example.com/runs/agy-11111111-2222-3333-4444-555555555555"),
        )
        assertEquals("example.test:18181/…/report", CardLinks.shortLinkLabel("http://example.test:18181/a/b/report"))
        assertEquals("example.com/report", CardLinks.shortLinkLabel("https://example.com:443/report"))
        assertEquals("example.com/…/report v2+final", CardLinks.shortLinkLabel("https://example.com/a/report%20v2+final"))
        assertEquals("example.com/…/%FF%FE", CardLinks.shortLinkLabel("https://example.com/a/%FF%FE"))
        assertEquals("https://example.com/a/100%zz", CardLinks.shortLinkLabel("https://example.com/a/100%zz"))

        val longUrl = "https://example.com/reports/2026/december/the-monthly-summary.html?tab=charts"
        val shortLink = CardLinks.parse("Read $longUrl first", whole = false).filterIsInstance<CardLinkSegment.Link>().single()
        assertEquals(longUrl, shortLink.url)
        assertEquals("example.com/…/the-monthly-summary.html", shortLink.label)

        val wholeLink = CardLinks.parse("Posting $longUrl", whole = true).filterIsInstance<CardLinkSegment.Link>().single()
        assertEquals(longUrl, wholeLink.url)
        assertEquals(longUrl, wholeLink.label)
    }

    @Test fun inverseLinkUsesInverseForegroundColorToken() {
        var normalColor: androidx.compose.ui.graphics.Color? = null
        var inverseColor: androidx.compose.ui.graphics.Color? = null
        var expectedNormal: androidx.compose.ui.graphics.Color? = null
        var expectedInverse: androidx.compose.ui.graphics.Color? = null
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                expectedNormal = PersonaTheme.palette.link
                expectedInverse = PersonaTheme.palette.onAction
                val normal = cardLinkAnnotatedString("Open https://example.com/a", inverse = false)
                val inverse = cardLinkAnnotatedString("Open https://example.com/a", inverse = true)
                normalColor = (normal.getLinkAnnotations(0, normal.length).single().item as LinkAnnotation.Url).styles?.style?.color
                inverseColor = (inverse.getLinkAnnotations(0, inverse.length).single().item as LinkAnnotation.Url).styles?.style?.color
            }
        }
        rule.waitForIdle()
        assertEquals(expectedNormal, normalColor)
        assertEquals(expectedInverse, inverseColor)
    }

    @Test fun decisionOptionLinkTapOpensUriWithoutSelectingOption() {
        val opened = mutableListOf<String>()
        var picked = 0
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(340.dp)) {
                        DecisionOption(
                            label = "Pick this https://example.com/opt",
                            onClick = { picked++ },
                            modifier = Modifier.testTag("opt-row"),
                            detail = "Details at https://example.com/detail",
                            selected = true,
                            fullText = true,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        val labelNode = rule.onNodeWithText("Pick this", substring = true, useUnmergedTree = true)
        val labelOffset = linkCenterOffset(labelNode, "https://example.com/opt")
        labelNode.performTouchInput { click(labelOffset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/opt"), opened)
        assertEquals("tapping link in label must not pick option", 0, picked)

        val detailNode = rule.onNodeWithText("Details at", substring = true, useUnmergedTree = true)
        val detailOffset = linkCenterOffset(detailNode, "https://example.com/detail")
        detailNode.performTouchInput { click(detailOffset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/opt", "https://example.com/detail"), opened)
        assertEquals("tapping link in detail must not pick option", 0, picked)

        val plainOffset = substringCenterOffset(labelNode, "Pick")
        labelNode.performTouchInput { click(plainOffset) }
        rule.waitForIdle()
        assertEquals(2, opened.size)
        assertEquals("tapping plain text on option must pick option", 1, picked)
    }

    @Test fun decisionDockTitleAndCollapsedPreviewLinksOpenWithoutBreakingFoldToggle() {
        val opened = mutableListOf<String>()
        var folded by mutableStateOf(false)
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(360.dp)) {
                        DecisionDock(
                            kind = DecisionKind.Question,
                            headline = "Review `https://example.com/code` and https://example.com/live",
                            collapsed = folded,
                            onCollapsedChange = { folded = it },
                            preview = "Preview https://example.com/prev",
                        ) {
                            Text("Body content")
                        }
                    }
                }
            }
        }
        rule.waitForIdle()

        val titleNode = rule.onNodeWithText("Review ", substring = true, useUnmergedTree = true)
        val annotated = titleNode.fetchSemanticsNode().config.getOrNull(SemanticsProperties.Text)!!.single()
        val links = annotated.getLinkAnnotations(0, annotated.length).mapNotNull { (it.item as? LinkAnnotation.Url)?.url }
        assertEquals(listOf("https://example.com/live"), links)

        // Tap the link inside expanded title -> opens URL, does NOT fold the dock.
        val liveOffset = linkCenterOffset(titleNode, "https://example.com/live")
        titleNode.performTouchInput { click(liveOffset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/live"), opened)
        assertFalse("tapping title link should not collapse dock", folded)

        // Tap plain word "Review" -> folds the dock without opening any link.
        val reviewOffset = substringCenterOffset(titleNode, "Review")
        titleNode.performTouchInput { click(reviewOffset) }
        rule.waitForIdle()
        assertTrue("tapping non-link headline should collapse dock", folded)
        assertEquals(1, opened.size)

        // Collapsed state: preview link is also clickable without expanding the dock.
        val collapsedNode = rule.onNodeWithText("Review ", substring = true, useUnmergedTree = true)
        val collapsedAnnotated = collapsedNode.fetchSemanticsNode().config.getOrNull(SemanticsProperties.Text)!!.single()
        val collapsedLinks = collapsedAnnotated.getLinkAnnotations(0, collapsedAnnotated.length)
            .mapNotNull { (it.item as? LinkAnnotation.Url)?.url }
        assertEquals(listOf("https://example.com/live", "https://example.com/prev"), collapsedLinks)

        // Tapping plain "Review" in collapsed mode expands the dock again.
        val collapsedReviewOffset = substringCenterOffset(collapsedNode, "Review")
        collapsedNode.performTouchInput { click(collapsedReviewOffset) }
        rule.waitForIdle()
        assertFalse("tapping non-link area in collapsed header should expand dock", folded)
    }

    private fun linkCenterOffset(
        node: androidx.compose.ui.test.SemanticsNodeInteraction,
        url: String,
    ): Offset {
        val semantics = node.fetchSemanticsNode()
        val annotated = semantics.config[SemanticsProperties.Text].single()
        val range = annotated.getLinkAnnotations(0, annotated.length)
            .first { (it.item as? LinkAnnotation.Url)?.url == url }
        val layouts = mutableListOf<TextLayoutResult>()
        assertTrue(semantics.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts))
        val layout = layouts.single()
        val mid = (range.start + range.end) / 2
        val box = layout.getBoundingBox(mid.coerceIn(0, annotated.length - 1))
        return box.center
    }

    private fun substringCenterOffset(
        node: androidx.compose.ui.test.SemanticsNodeInteraction,
        substring: String,
    ): Offset {
        val semantics = node.fetchSemanticsNode()
        val annotated = semantics.config[SemanticsProperties.Text].single()
        val start = annotated.text.indexOf(substring)
        assertTrue("expected '$substring' in '${annotated.text}'", start >= 0)
        val layouts = mutableListOf<TextLayoutResult>()
        assertTrue(semantics.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts))
        val layout = layouts.single()
        val mid = start + substring.length / 2
        return layout.getBoundingBox(mid).center
    }
}
