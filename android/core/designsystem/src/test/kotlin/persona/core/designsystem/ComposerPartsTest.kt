package persona.core.designsystem

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** The composer's parts answer the taps they promise, in every style, and nothing else. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-mdpi")
class ComposerPartsTest {
    @get:Rule val rule = createComposeRule()

    @org.robolectric.annotation.GraphicsMode(org.robolectric.annotation.GraphicsMode.Mode.NATIVE)
    @Test fun sixLineLimitWorksWithUnspecifiedSystemLineHeight() {
        var scale by mutableStateOf(1f)
        rule.setContent {
            val density = androidx.compose.ui.platform.LocalDensity.current
            androidx.compose.runtime.CompositionLocalProvider(androidx.compose.ui.platform.LocalDensity provides
                androidx.compose.ui.unit.Density(density.density, scale)) {
                PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                    assertEquals(androidx.compose.ui.unit.TextUnit.Unspecified, PersonaTheme.type.body.lineHeight)
                    ComposerTextField("First\nSecond\nThird\nFourth\nFifth\nSixth\nSeventh", {}, "")
                }
            }
        }
        rule.onNodeWithText("First\nSecond\nThird\nFourth\nFifth\nSixth\nSeventh").assertExists()
        scale = 2f
        rule.waitForIdle()
        rule.onNodeWithText("First\nSecond\nThird\nFourth\nFifth\nSixth\nSeventh").assertExists()
        assertEquals(6, ComposerGrowLines)
    }

    @Test fun photoThumbnailsRemoveAndRetryOnlyWhenTheyShould() {
        var style by mutableStateOf(AppStyle.Glass)
        var state by mutableStateOf(AttachmentState.Failed)
        val taps = mutableListOf<String>()
        rule.setContent {
            PersonaTheme(style = style, reduceMotion = true) {
                AttachmentThumb(null, "照片 1", state = state, onRemove = { taps += "remove" }, onRetry = { taps += "retry" })
            }
        }
        for (each in AppStyle.entries) {
            style = each
            state = AttachmentState.Failed
            taps.clear()
            rule.onNodeWithContentDescription("照片 1，上传失败").performClick()
            rule.onNodeWithContentDescription("移除这张").performClick()
            assertEquals("$each", listOf("retry", "remove"), taps)
            // Uploading, ready or gone: the photo itself does nothing, only the badge removes it.
            state = AttachmentState.Uploading
            rule.onNodeWithContentDescription("照片 1，正在上传").assertHasNoClickAction()
            state = AttachmentState.Ready
            rule.onNodeWithContentDescription("照片 1").assertHasNoClickAction()
            rule.onNodeWithContentDescription("移除这张").assertHasClickAction()
            state = AttachmentState.Invalid
            rule.onNodeWithContentDescription("照片 1，已失效").assertHasNoClickAction()
        }
    }

    @Test fun aReadyPhotoOpensTheEditorAndOneOnItsWayDoesNot() {
        var state by mutableStateOf(AttachmentState.Ready)
        val taps = mutableListOf<String>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                AttachmentThumb(null, "照片 1", state = state, onRemove = { taps += "remove" }, onRetry = { taps += "retry" },
                    onEdit = { taps += "edit" })
            }
        }
        rule.onNodeWithContentDescription("照片 1").performClick()
        rule.onNodeWithContentDescription("移除这张").performClick()
        assertEquals(listOf("edit", "remove"), taps)
        state = AttachmentState.Uploading
        rule.onNodeWithContentDescription("照片 1，正在上传").assertHasNoClickAction()
        // A failed one still retries when tapped, not edits.
        taps.clear()
        state = AttachmentState.Failed
        rule.onNodeWithContentDescription("照片 1，上传失败").performClick()
        assertEquals(listOf("retry"), taps)
    }

    @Test fun suggestionsHandBackWhatWasPicked() {
        var picked: ComposerSuggestion? = null
        val clear = ComposerSuggestion("/clear", "清空上下文，开新会话", destructive = true)
        rule.setContent {
            PersonaTheme(style = AppStyle.Board, reduceMotion = true) {
                ComposerSuggestions(listOf(ComposerSuggestion("/compact", "压缩上下文"), clear), onPick = { picked = it })
            }
        }
        rule.onNodeWithContentDescription("/clear，清空上下文，开新会话").performClick()
        assertEquals(clear, picked)
    }

    @Test fun queueRowsHandBackTheirIndexUnlessBusyOrReadOnly() {
        val picked = mutableListOf<Int>()
        var busy by mutableStateOf(false)
        var enabled by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(style = AppStyle.Brief, reduceMotion = true) {
                QueueStrip("排队中 2 条 · Claude 忙完会依次处理", listOf("一", "二"), onItem = { picked += it }, busy = busy, enabled = enabled,
                    initiallyExpanded = true)
            }
        }
        rule.onNodeWithContentDescription("第 2 条：二").assertIsEnabled().performClick()
        assertEquals(listOf(1), picked)
        busy = true
        rule.onNodeWithContentDescription("第 1 条：一").assertIsNotEnabled()
        busy = false
        enabled = false
        rule.onNodeWithContentDescription("第 1 条：一").assertIsNotEnabled()
    }

    // Every style shares QueueStrip's fold/expand toggle, Send Now action, and photo count summary (#20048).
    @Test fun everyStyleFoldsTheQueueShowsSendNowAndPhotoCounts() {
        var style by mutableStateOf(AppStyle.Glass)
        var busy by mutableStateOf(false)
        var enabled by mutableStateOf(true)
        var sendNow by mutableStateOf<String?>("立即发送")
        var sent = 0
        val spoken = "正在跑的命令会继续，回复会改由这条消息重新开始"
        rule.setContent {
            PersonaTheme(style = style, reduceMotion = true) {
                QueueStrip(
                    "排队中 2 条 · Claude 忙完会依次处理",
                    listOf("一", "二"),
                    onItem = {},
                    busy = busy,
                    enabled = enabled,
                    sendNow = sendNow,
                    sendNowDescription = spoken,
                    onSendNow = { sent++ },
                    photos = listOf(2, 0),
                )
            }
        }
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        for (s in AppStyle.entries) {
            style = s; busy = false; enabled = true; sendNow = "立即发送"; sent = 0
            rule.waitForIdle()
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertDoesNotExist()
            val button = rule.onNodeWithText("立即发送")
            button.assertHasClickAction()
                .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, spoken))
            rule.onNodeWithText(spoken).assertDoesNotExist()
            val touchBounds = button.fetchSemanticsNode().touchBoundsInRoot
            assertTrue("$s Send now touch width (${touchBounds.width}) >= $minTouchPx", touchBounds.width >= minTouchPx - 0.5f)
            assertTrue("$s Send now touch height (${touchBounds.height}) >= $minTouchPx", touchBounds.height >= minTouchPx - 0.5f)
            button.performClick()
            assertEquals("$s Send now click count", 1, sent)
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertDoesNotExist()
            rule.onNodeWithContentDescription("排队中 2 条 · Claude 忙完会依次处理，已收起").performClick()
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertIsEnabled()
            rule.onNodeWithText("2 张图片").assertExists()
            rule.onNodeWithContentDescription("第 2 条：二").assertIsEnabled()
            rule.onNodeWithText("立即发送").assertHasClickAction()
            // Busy: the spinner takes Send Now's place and locks rows.
            busy = true
            rule.waitForIdle()
            rule.onNodeWithText("立即发送").assertDoesNotExist()
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertIsNotEnabled()
            // Read-only (enabled = false) hides Send Now and locks rows in every style.
            busy = false; enabled = false
            rule.waitForIdle()
            rule.onNodeWithText("立即发送").assertDoesNotExist()
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertIsNotEnabled()
            // Null sendNow hides the button while keeping rows active.
            enabled = true; sendNow = null
            rule.waitForIdle()
            rule.onNodeWithText("立即发送").assertDoesNotExist()
            rule.onNodeWithContentDescription("第 1 条：一。2 张图片").assertIsEnabled()
            sendNow = "立即发送"
            rule.waitForIdle()
            rule.onNodeWithContentDescription("排队中 2 条 · Claude 忙完会依次处理，已展开").performClick()
            rule.onNodeWithContentDescription("第 2 条：二").assertDoesNotExist()
        }
    }

    @Test fun anOpenedQueueShowsAboutThreeRowsBeforeItScrolls() {
        assertEquals(null, queueListCap(0, 2))
        assertEquals(null, queueListCap(120, 0))
        // Fewer than three: all of them.
        assertEquals(120, queueListCap(120, 2))
        assertEquals(180, queueListCap(180, 3))
        // More: three rows' worth of the measured average (spacing included).
        assertEquals(180, queueListCap(240, 4))
        assertEquals(150, queueListCap(500, 10))
    }
}
