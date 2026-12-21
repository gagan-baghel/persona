package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.click
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.DialogOption
import persona.core.contracts.Elicitation
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ScreenDialog
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xxhdpi", application = QuestionTestApplication::class)
class WaitingCardLinksUiTest {
    @get:Rule val rule = createComposeRule()

    @Test fun questionCardLinksTitleBodyOptionsAndPreviewWithoutBreakingSelection() {
        val opened = mutableListOf<String>()
        val resolved = mutableListOf<Resolution>()
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        val card = sampleQuestionCard(english = true)
        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Column(Modifier.width(360.dp)) {
                        InteractionPanel(
                            requests = listOf(card),
                            machine = null,
                            maxHeight = 820.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, resolution -> resolved += resolution },
                            onTerminal = null,
                            onOverlay = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Title: inline code stays unlinked, bare http(s) URL is linked, javascript: stays text.
        val allUrls = collectLinkUrls()
        assertTrue("title URL missing: $allUrls", "http://example.test:18181/" in allUrls)
        assertTrue("body URL missing: $allUrls", "https://example.com/data" in allUrls)
        assertTrue("option label URL missing: $allUrls", "https://example.com/even" in allUrls)
        assertTrue("option description URL missing: $allUrls", "https://example.com/table" in allUrls)
        assertTrue("option preview URL missing: $allUrls", "https://example.com/preview" in allUrls)
        assertTrue("inline code URL must not be linked: $allUrls", "https://example.com/code" !in allUrls)
        assertTrue("javascript scheme must not be linked: $allUrls", allUrls.none { it.startsWith("javascript:") })

        // Tap link in option description -> opens URL, never submits the option.
        val descNode = rule.onNodeWithText("Compare with", substring = true, useUnmergedTree = true)
        descNode.performScrollTo()
        val descOffset = linkCenterOffset(descNode, "https://example.com/table")
        descNode.performTouchInput { click(descOffset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/table"), opened)
        assertTrue("tapping option link must not submit question", resolved.isEmpty())

        // Tap link in option preview -> opens URL, never submits the option.
        val previewNode = rule.onNodeWithText("Demo:", substring = true, useUnmergedTree = true)
        previewNode.performScrollTo()
        val previewOffset = linkCenterOffset(previewNode, "https://example.com/preview")
        previewNode.performTouchInput { click(previewOffset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/table", "https://example.com/preview"), opened)
        assertTrue("tapping preview link must not submit question", resolved.isEmpty())

        // Tap plain text on option 1 -> submits the exact wire label.
        val opt1Node = rule.onNodeWithText("1. Weighted", substring = true, useUnmergedTree = true)
        opt1Node.performScrollTo()
        val plainOffset = substringCenterOffset(opt1Node, "Weighted")
        opt1Node.performTouchInput { click(plainOffset) }
        rule.waitForIdle()
        assertEquals("tapping plain text on line 1 must not trigger link on line 2: $opened", 2, opened.size)
        assertEquals(1, resolved.size)
        assertEquals(
            mapOf(card.questions!!.single().question to "Weighted https://example.com/even"),
            resolved.single().answers,
        )
    }

    @Test fun permissionPlanScreenAndElicitationCardsLinkBareAddressesAndKeepOutwardUrlsWhole() {
        val opened = mutableListOf<String>()
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        val longUrl = "https://example.com/reports/2026/december/the-monthly-summary.html?tab=charts"
        val outwardPermission = Interaction(
            id = "perm_outward",
            kind = "permission",
            toolName = "Chat",
            summary = "Send update with $longUrl to team",
            editableText = "Draft message with $longUrl",
            toolInput = buildJsonObject {
                put("description", JsonPrimitive("Review notes at https://example.com/perm-note"))
            },
        )
        val bashCodePermission = Interaction(
            id = "perm_bash",
            kind = "permission",
            toolName = "Bash",
            toolInput = buildJsonObject {
                put("command", JsonPrimitive("curl https://example.com/cmd-stay-code"))
                put("description", JsonPrimitive("Check docs https://example.com/bash-desc"))
            },
        )
        val plainPlan = Interaction(
            id = "plan_plain",
            kind = "plan",
            summary = "Ship plan https://example.com/plan-spec",
            plan = "",
        )
        val elicitation = sampleElicitationCard(english = true)
        val screenCard = Interaction(
            id = "screen_links",
            kind = "screen",
            dialog = ScreenDialog(
                question = "Continue with https://example.com/screen-q?",
                detail = "More info https://example.com/screen-detail",
                options = listOf(
                    DialogOption("1", "Use https://example.com/screen-opt", detail = "See https://example.com/screen-opt-desc"),
                    DialogOption("2", "Cancel"),
                ),
            ),
        )

        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                PersonaTheme(style = AppStyle.Brief, darkTheme = false, reduceMotion = true) {
                    Column(Modifier.width(360.dp), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        InteractionPanel(
                            requests = listOf(outwardPermission, bashCodePermission, plainPlan, elicitation, screenCard),
                            machine = null,
                            maxHeight = 820.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        val allUrls = collectLinkUrls()
        // Outward permission keeps the long URL whole (verbatim label, not shortened).
        assertTrue("outward permission URL missing: $allUrls", longUrl in allUrls)
        val outwardSummaryText = rule.onAllNodesWithText(longUrl, substring = true, useUnmergedTree = true).onFirst()
            .fetchSemanticsNode().config[SemanticsProperties.Text].single().text
        assertTrue("outward confirmation must display full URL verbatim: $outwardSummaryText", outwardSummaryText.contains(longUrl))

        // Bash command stays code (not linked), while prose description IS linked.
        assertTrue("bash command URL must remain literal code: $allUrls", "https://example.com/cmd-stay-code" !in allUrls)
        assertTrue("bash description URL missing: $allUrls", "https://example.com/bash-desc" in allUrls)

        // Plan plain-text fallback links bare URL.
        assertTrue("plan URL missing: $allUrls", "https://example.com/plan-spec" in allUrls)

        // Elicitation message, field description, and choice option all link bare URLs.
        assertTrue("elicitation message URL missing: $allUrls", "https://example.com/mcp-msg" in allUrls)
        assertTrue("elicitation field description URL missing: $allUrls", "https://example.com/reports/2026/december/token-setup-guide.html?scope=read" in allUrls)
        assertTrue("elicitation choice URL missing: $allUrls", "https://example.com/mcp-choice" in allUrls)

        // Screen dialog question, detail, option label and description all link bare URLs.
        assertTrue("screen question URL missing: $allUrls", "https://example.com/screen-q" in allUrls)
        assertTrue("screen detail URL missing: $allUrls", "https://example.com/screen-detail" in allUrls)
        assertTrue("screen option label URL missing: $allUrls", "https://example.com/screen-opt" in allUrls)
        assertTrue("screen option detail URL missing: $allUrls", "https://example.com/screen-opt-desc" in allUrls)

        // Long non-outward URL in elicitation field description displays a concise short label while linking to full URL.
        val fieldDescNode = rule.onNodeWithText("Create a scoped token at", substring = true, useUnmergedTree = true)
        val fieldDescText = fieldDescNode.fetchSemanticsNode().config[SemanticsProperties.Text].single().text
        assertTrue("long non-outward URL should show short label: $fieldDescText", fieldDescText.contains("example.com/…/token-setup-guide.html"))
    }

    @Test fun elicitationFieldDescriptionShortLinkTapOpensFullUrl() {
        val opened = mutableListOf<String>()
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        val elicitation = sampleElicitationCard(english = true)
        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Column(Modifier.width(360.dp)) {
                        InteractionPanel(
                            requests = listOf(elicitation),
                            machine = null,
                            maxHeight = 760.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        val fieldDescNode = rule.onNodeWithText("Create a scoped token at", substring = true, useUnmergedTree = true)
        fieldDescNode.performScrollTo()
        val offset = linkCenterOffset(fieldDescNode, "https://example.com/reports/2026/december/token-setup-guide.html?scope=read")
        fieldDescNode.performTouchInput { click(offset) }
        rule.waitForIdle()
        assertEquals(listOf("https://example.com/reports/2026/december/token-setup-guide.html?scope=read"), opened)
    }

    @Test fun export360dpEnglishScreenshots() {
        val directory = System.getenv(SHOTS_ENV)?.let(::File) ?: return
        directory.mkdirs()
        var activeStyle by mutableStateOf(AppStyle.Glass)
        var activeDark by mutableStateOf(false)
        val question = sampleQuestionCard(english = true, multiSelect = true)
        val elicitation = sampleElicitationCard(english = true)
        rule.setContent {
            key(activeStyle, activeDark) {
                PersonaTheme(style = activeStyle, darkTheme = activeDark, reduceMotion = true) {
                    Column(
                        Modifier
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.s)
                            .testTag("waiting-links-shot"),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    ) {
                        InteractionPanel(
                            requests = listOf(question),
                            machine = null,
                            maxHeight = 520.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                        InteractionPanel(
                            requests = listOf(elicitation),
                            machine = null,
                            maxHeight = 420.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                    }
                }
            }
        }
        for (style in AppStyle.entries) {
            for (dark in listOf(false, true)) {
                activeStyle = style
                activeDark = dark
                rule.waitForIdle()
                // Select option 1 on the multi-select question to verify selected-state link contrast.
                val firstOption = rule.onNodeWithText("1. Weighted", substring = true, useUnmergedTree = true)
                val plainOffset = substringCenterOffset(firstOption, "Weighted")
                firstOption.performTouchInput { click(plainOffset) }
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("waiting-links-shot").captureToImage().asAndroidBitmap()
                File(directory, "waiting-links-en-${style.name.lowercase()}-${if (dark) "dark" else "light"}.png").outputStream().use {
                    assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
                }
            }
        }
    }

    private fun collectLinkUrls(): List<String> =
        rule.onAllNodes(SemanticsMatcher("any text") { it.config.getOrNull(SemanticsProperties.Text) != null }, useUnmergedTree = true)
            .fetchSemanticsNodes()
            .flatMap { node ->
                node.config.getOrNull(SemanticsProperties.Text).orEmpty().flatMap { annotated ->
                    annotated.getLinkAnnotations(0, annotated.length)
                        .mapNotNull { (it.item as? LinkAnnotation.Url)?.url }
                }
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
        val targetIndex = (range.start + 1).coerceIn(range.start, (range.end - 1).coerceAtLeast(range.start))
        return layout.getBoundingBox(targetIndex.coerceIn(0, annotated.length - 1)).center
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

    companion object {
        const val SHOTS_ENV = "PERSONA_WAITING_CARD_LINKS_SHOTS"

        fun sampleQuestionCard(english: Boolean, multiSelect: Boolean = false): Interaction = Interaction(
            id = if (english) "q_links_en" else "q_links_zh",
            kind = "question",
            toolName = "AskUserQuestion",
            questions = listOf(
                Question(
                    question = if (english) {
                        "Draft ready (open http://example.test:18181/ ) — skip `https://example.com/code` and javascript:alert(1). Which average?"
                    } else {
                        "草稿已生成（打开 http://example.test:18181/ ），跳过 `https://example.com/code`。使用哪种统计口径？"
                    },
                    header = if (english) "Chart" else "图表",
                    body = if (english) {
                        "Measured from https://example.com/data."
                    } else {
                        "基于 https://example.com/data 计算。"
                    },
                    multiSelect = multiSelect,
                    options = listOf(
                        QuestionOption(
                            label = if (english) "Weighted https://example.com/even" else "加权均值 https://example.com/even",
                            description = if (english) "Compare with https://example.com/table" else "参考 https://example.com/table",
                            preview = if (english) "Demo: https://example.com/preview\nAvg = 42.6" else "预览：https://example.com/preview\n均值 = 42.6",
                        ),
                        QuestionOption(
                            label = if (english) "Simple mean" else "简单平均",
                            description = if (english) "Keep current baseline" else "保持当前默认口径",
                        ),
                    ),
                ),
            ),
        )

        fun sampleElicitationCard(english: Boolean): Interaction = Interaction(
            id = if (english) "elicit_links_en" else "elicit_links_zh",
            kind = "elicitation",
            mcpServerName = "docs-mcp",
            elicitation = Elicitation(
                mode = "form",
                message = if (english) {
                    "Configure access via https://example.com/mcp-msg"
                } else {
                    "请参考 https://example.com/mcp-msg 完成访问配置"
                },
                requestedSchema = buildJsonObject {
                    put("type", JsonPrimitive("object"))
                    put("properties", buildJsonObject {
                        put("token", buildJsonObject {
                            put("type", JsonPrimitive("string"))
                            put("title", JsonPrimitive(if (english) "API token" else "访问令牌"))
                            put("description", JsonPrimitive(
                                if (english) {
                                    "Create a scoped token at https://example.com/reports/2026/december/token-setup-guide.html?scope=read"
                                } else {
                                    "请前往 https://example.com/reports/2026/december/token-setup-guide.html?scope=read 创建只读令牌"
                                },
                            ))
                        })
                        put("region", buildJsonObject {
                            put("type", JsonPrimitive("string"))
                            put("title", JsonPrimitive(if (english) "Region" else "服务区域"))
                            put("enum", buildJsonArray {
                                add(JsonPrimitive("primary"))
                                add(JsonPrimitive("secondary"))
                            })
                            put("enumNames", buildJsonArray {
                                add(JsonPrimitive(if (english) "Primary https://example.com/mcp-choice" else "主节点 https://example.com/mcp-choice"))
                                add(JsonPrimitive(if (english) "Secondary" else "备用节点"))
                            })
                        })
                    })
                    put("required", buildJsonArray { add(JsonPrimitive("token")) })
                },
            ),
        )
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h900dp-xxhdpi", application = QuestionTestApplication::class)
class WaitingCardLinksZhShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun export360dpChineseScreenshots() {
        val directory = System.getenv(WaitingCardLinksUiTest.SHOTS_ENV)?.let(::File) ?: return
        directory.mkdirs()
        var activeStyle by mutableStateOf(AppStyle.Glass)
        var activeDark by mutableStateOf(false)
        val question = WaitingCardLinksUiTest.sampleQuestionCard(english = false, multiSelect = true)
        val elicitation = WaitingCardLinksUiTest.sampleElicitationCard(english = false)
        rule.setContent {
            key(activeStyle, activeDark) {
                PersonaTheme(style = activeStyle, darkTheme = activeDark, reduceMotion = true) {
                    Column(
                        Modifier
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.s)
                            .testTag("waiting-links-shot"),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    ) {
                        InteractionPanel(
                            requests = listOf(question),
                            machine = null,
                            maxHeight = 520.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                        InteractionPanel(
                            requests = listOf(elicitation),
                            machine = null,
                            maxHeight = 420.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = null,
                            onOverlay = {},
                        )
                    }
                }
            }
        }
        for (style in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) {
            for (dark in listOf(false, true)) {
                activeStyle = style
                activeDark = dark
                rule.waitForIdle()
                val firstOption = rule.onNodeWithText("1. 加权均值", substring = true, useUnmergedTree = true)
                val semantics = firstOption.fetchSemanticsNode()
                val annotated = semantics.config[SemanticsProperties.Text].single()
                val start = annotated.text.indexOf("加权均值")
                val layouts = mutableListOf<TextLayoutResult>()
                assertTrue(semantics.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts))
                val offset = layouts.single().getBoundingBox(start + 2).center
                firstOption.performTouchInput { click(offset) }
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("waiting-links-shot").captureToImage().asAndroidBitmap()
                File(directory, "waiting-links-zh-${style.name.lowercase()}-${if (dark) "dark" else "light"}.png").outputStream().use {
                    assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
                }
            }
        }
    }
}
