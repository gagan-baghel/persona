package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.DelegatedAnswer
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.answer.AnswerDraft
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xxhdpi", application = QuestionTestApplication::class)
class QuestionOptionPreviewUiTest {
    @get:Rule val rule = createComposeRule()

    @Test fun plainAndBlankPreviewOptionsRenderNoPreviewWells() {
        val card = Interaction(
            id = "q_plain",
            kind = "question",
            questions = listOf(
                Question(
                    question = "Pick a runner",
                    options = listOf(
                        QuestionOption("Local", description = "Run on this machine"),
                        QuestionOption("Remote", description = "Run on build host", preview = "  \n  "),
                        QuestionOption("Empty fence", preview = "```\n\n```"),
                    ),
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                InteractionPanel(listOf(card), null, 640.dp, null, emptySet(), { _, _ -> }, null, {})
            }
        }
        rule.onAllNodesWithTag("question-option-preview").assertCountEquals(0)
        rule.onAllNodesWithTag("question-option-preview-toggle").assertCountEquals(0)
        rule.onNodeWithText("1. Local").assertIsDisplayed()
        rule.onNodeWithText("2. Remote").assertIsDisplayed()
    }

    @Test fun shortAsciiAndLongFoldedPreviewsNeverSubmitWhenReadOrToggled() {
        val answers = mutableListOf<Resolution>()
        val card = samplePreviewCard(english = true)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Column(
                    Modifier
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.m)
                        .testTag("option-preview-shot"),
                ) {
                    InteractionPanel(
                        requests = listOf(card),
                        machine = null,
                        maxHeight = 760.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, resolution -> answers += resolution },
                        onTerminal = null,
                        onOverlay = {},
                    )
                }
            }
        }

        // Only the two options with non-blank previews render preview wells; option 3 has none.
        rule.onAllNodesWithTag("question-option-preview").assertCountEquals(2)
        // Short 4-line ASCII mockup is displayed whole with spaces/indentation preserved, with no fold toggle.
        rule.onNodeWithText(ShortAsciiPreview).assertIsDisplayed()
        // Only the long 10-line code preview renders a fold toggle, initially collapsed.
        rule.onAllNodesWithTag("question-option-preview-toggle").assertCountEquals(1)
        val toggle = rule.onNodeWithTag("question-option-preview-toggle")
        toggle.performScrollTo().assertIsDisplayed()
        assertEquals("Collapsed", toggle.fetchSemanticsNode().config[SemanticsProperties.StateDescription])
        assertTrue(toggle.getBoundsInRoot().height >= Tokens.MinTouch.android)
        rule.onNodeWithText("Show full text").assertIsDisplayed()
        rule.onNodeWithText(LongTailMarker, substring = true).assertDoesNotExist()

        // Tapping the short preview text does NOT submit the question.
        rule.onNodeWithText(ShortAsciiPreview).performScrollTo().performClick()
        rule.runOnIdle { assertTrue(answers.isEmpty()) }

        // Clicking expand reveals the tail lines without submitting the option.
        toggle.performScrollTo().performClick()
        rule.onNodeWithText("Show less").assertIsDisplayed()
        assertEquals("Expanded", toggle.fetchSemanticsNode().config[SemanticsProperties.StateDescription])
        rule.onNodeWithText(LongTailMarker, substring = true).performScrollTo().assertIsDisplayed()
        rule.runOnIdle { assertTrue(answers.isEmpty()) }

        // Clicking collapse folds the preview again without submitting.
        toggle.performScrollTo().performClick()
        rule.onNodeWithText("Show full text").assertIsDisplayed()
        rule.onNodeWithText(LongTailMarker, substring = true).assertDoesNotExist()
        rule.runOnIdle { assertTrue(answers.isEmpty()) }

        // Tapping the choice itself submits the exact wire label.
        rule.onNodeWithText("1. Compact list").performScrollTo().performClick()
        rule.runOnIdle {
            assertEquals(1, answers.size)
            assertEquals(mapOf("Which layout should we use?" to "Compact list"), answers.single().answers)
        }
    }

    @Test fun multiSelectMultiStepReadOnlyAndDelegatedReanswerShowPreviewsSafely() {
        val answers = mutableListOf<Resolution>()
        val multiStep = Interaction(
            id = "q_multi",
            kind = "question",
            questions = listOf(
                Question(
                    question = "Pick sections to include",
                    header = "Sections",
                    multiSelect = true,
                    options = listOf(
                        QuestionOption("Summary", preview = LongCodePreview),
                        QuestionOption("Timeline", preview = ShortAsciiPreview),
                    ),
                ),
                Question(
                    question = "Pick output format",
                    header = "Format",
                    multiSelect = false,
                    options = listOf(
                        // Same label "Summary" on page 2 to verify per-page fold state isolation.
                        QuestionOption("Summary", preview = LongCodePreview),
                        QuestionOption("Plain text"),
                    ),
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(multiStep),
                    machine = null,
                    maxHeight = 760.dp,
                    busyId = null,
                    uncertainIds = emptySet(),
                    onResolve = { _, resolution -> answers += resolution },
                    onTerminal = null,
                    onOverlay = {},
                )
            }
        }

        // Expand preview on step 1 -> does not select the multi-select option.
        rule.onNodeWithTag("question-option-preview-toggle").performScrollTo().performClick()
        rule.onNodeWithText(LongTailMarker, substring = true).performScrollTo().assertIsDisplayed()
        // Select both multi-select options and advance to step 2.
        rule.onNodeWithText("1. Summary").performScrollTo().performClick()
        rule.onNodeWithText("2. Timeline").performScrollTo().performClick()
        rule.onNodeWithText("Next").performClick()

        // Step 2's same-labeled option must start collapsed independently.
        rule.onNodeWithText("Pick output format").assertIsDisplayed()
        rule.onNodeWithText("Show full text").assertIsDisplayed()
        rule.onNodeWithText(LongTailMarker, substring = true).assertDoesNotExist()
        rule.onNodeWithText("1. Summary").performScrollTo().performClick()
        rule.onNodeWithText("Submit").performClick()
        rule.runOnIdle {
            assertEquals(
                mapOf(
                    "Pick sections to include" to "Summary, Timeline",
                    "Pick output format" to "Summary",
                ),
                answers.single().answers,
            )
        }
    }

    @Test fun readOnlyAndDelegatedReanswerSheetRenderOptionPreviewsWithoutMutatingSelection() {
        val delegated = DelegatedAnswer(
            interaction = samplePreviewCard(english = true),
            answers = mapOf("Which layout should we use?" to "Compact list"),
            reason = "Matched recent preference",
            at = null,
        )
        val sent = mutableListOf<Map<String, String>>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                ReanswerSheet(
                    answer = delegated,
                    before = delegated.answers,
                    onDismiss = {},
                    send = { sent += it },
                )
            }
        }

        rule.onAllNodesWithTag("question-option-preview").assertCountEquals(2)
        rule.onNodeWithText(ShortAsciiPreview).assertIsDisplayed()
        // Toggle long preview in ReanswerSheet: must NOT mark a change or enable Send.
        rule.onNodeWithTag("question-option-preview-toggle").performScrollTo().performClick()
        rule.onNodeWithText(LongTailMarker, substring = true).performScrollTo().assertIsDisplayed()
        assertTrue(sent.isEmpty())

        // Selecting option 2 enables Send and submits the new wire label.
        rule.onNodeWithText("Structured config").performScrollTo().performClick()
        rule.onNode(hasText("Send") and hasClickAction()).performScrollTo().performClick()
        rule.waitUntil(5_000) { sent.isNotEmpty() }
        assertEquals(mapOf("Which layout should we use?" to "Structured config"), sent.single())
    }

    @Test fun readOnlyQuestionFormRendersOptionPreviews() {
        val card = samplePreviewCard(english = true)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                InteractionForm(
                    interaction = card,
                    machine = null,
                    draft = AnswerDraft(),
                    update = {},
                    busy = false,
                    uncertain = false,
                    full = true,
                    onAnswer = { _, _, _ -> error("Read-only form cannot submit") },
                    onTerminal = null,
                    onExpand = {},
                    readOnly = true,
                )
            }
        }
        rule.onAllNodesWithTag("question-option-preview").assertCountEquals(2)
        rule.onNodeWithText(ShortAsciiPreview).assertIsDisplayed()
        rule.onNodeWithTag("question-option-preview-toggle").performScrollTo().performClick()
        rule.onNodeWithText(LongTailMarker, substring = true).performScrollTo().assertIsDisplayed()
    }

    @Test fun exportEnglishLight360dpScreenshots() {
        val directory = System.getenv(SHOTS_ENV)?.let(::File) ?: return
        directory.mkdirs()
        val card = samplePreviewCard(english = true)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Column(
                    Modifier
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.m)
                        .testTag("option-preview-shot"),
                ) {
                    InteractionPanel(
                        requests = listOf(card),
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
        rule.waitForIdle()
        saveShot(directory, "en-light-collapsed.png")
        rule.onNodeWithTag("question-option-preview-toggle").performScrollTo().performClick()
        rule.waitForIdle()
        saveShot(directory, "en-light-expanded.png")
    }

    private fun saveShot(directory: File, fileName: String) {
        val bitmap = rule.onNodeWithTag("option-preview-shot").captureToImage().asAndroidBitmap()
        File(directory, fileName).outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    companion object {
        const val SHOTS_ENV = "PERSONA_OPTION_PREVIEW_SHOTS"

        val ShortAsciiPreview = """
            +--------------------------+
            | [x] Build      passed    |
            | [x] Unit tests 42/42     |
            +--------------------------+
        """.trimIndent()

        const val LongTailMarker = "retryBackoffMs = 500"

        val LongCodePreview = """
            ```yaml
            pipeline:
              name: release-check
              concurrency: 2
              steps:
                - id: build
                  command: ./gradlew test
                - id: verify
                  timeoutSeconds: 120
                - id: publish
                  $LongTailMarker
            ```
        """.trimIndent()

        fun samplePreviewCard(english: Boolean): Interaction = Interaction(
            id = if (english) "q_en" else "q_zh",
            kind = "question",
            toolName = "AskUserQuestion",
            questions = listOf(
                Question(
                    question = if (english) "Which layout should we use?" else "希望采用哪种输出布局？",
                    header = if (english) "Layout" else "布局",
                    multiSelect = false,
                    options = listOf(
                        QuestionOption(
                            label = if (english) "Compact list" else "紧凑列表",
                            description = if (english) "Single-line status rows" else "单行展示状态与进度",
                            preview = "\n$ShortAsciiPreview\n",
                        ),
                        QuestionOption(
                            label = if (english) "Structured config" else "结构化配置",
                            description = if (english) "Full pipeline YAML preview" else "完整流水线 YAML 配置示例",
                            preview = LongCodePreview,
                        ),
                        QuestionOption(
                            label = if (english) "Keep current" else "保持当前方案",
                            description = if (english) "No layout change" else "不做布局调整",
                        ),
                    ),
                ),
            ),
        )
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h900dp-xxhdpi", application = QuestionTestApplication::class)
class QuestionOptionPreviewZhDarkShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun exportChineseDark360dpScreenshots() {
        val card = QuestionOptionPreviewUiTest.samplePreviewCard(english = false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                Column(
                    Modifier
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.m)
                        .testTag("option-preview-shot"),
                ) {
                    InteractionPanel(
                        requests = listOf(card),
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
        rule.onNodeWithText("展开全文").performScrollTo().assertIsDisplayed()
        val directory = System.getenv(QuestionOptionPreviewUiTest.SHOTS_ENV)?.let(::File)
        if (directory != null) {
            directory.mkdirs()
            saveShot(directory, "zh-dark-collapsed.png")
        }
        rule.onNodeWithTag("question-option-preview-toggle").performScrollTo().performClick()
        rule.onNodeWithText("收起").assertIsDisplayed()
        rule.onNodeWithText(QuestionOptionPreviewUiTest.LongTailMarker, substring = true).performScrollTo().assertIsDisplayed()
        if (directory != null) {
            saveShot(directory, "zh-dark-expanded.png")
        }
    }

    private fun saveShot(directory: File, fileName: String) {
        val bitmap = rule.onNodeWithTag("option-preview-shot").captureToImage().asAndroidBitmap()
        File(directory, fileName).outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }
}
