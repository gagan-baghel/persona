package persona.feature.agents

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoDelivery
import persona.core.contracts.TodoPRStatus
import persona.core.contracts.TodoSpace
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.time.Instant

/**
 * The live agent-to-do picker ([TodoPickerSheet], hosted by the task kernel) keeps parity with the iOS link sheet: the
 * "New to-do…" entry reveals "Create and link". Every style, light and dark.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1400dp-xhdpi")
class TodosParityShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    private val now = Instant.parse("2026-11-05T09:30:00Z")
    private fun ago(minutes: Long) = now.minusSeconds(minutes * 60).toString()
    private val sessions = listOf(
        Session("mac", "s1", title = "修登录页", cwd = "/code/app", state = "needs_you", spaceId = "w1", spaceName = "app", slotName = "1",
            lastText = "要跑一下测试吗？", updatedAt = ago(2)),
        Session("mac", "s2", title = "补测试", cwd = "/code/app", state = "working", spaceId = "w1", spaceName = "app", slotName = "2",
            lastText = "在写 AuthService 的测试", updatedAt = ago(1)),
    )
    private val todos = listOf(
        Todo("t1", title = "发登录修复", notes = "先跑测试再提 PR。", createdAt = ago(90), updatedAt = ago(3),
            spaces = listOf(TodoSpace("mac", "app"), TodoSpace("box", "ci")),
            agents = listOf(TodoAgent("mac", "s1", title = "修登录页", cwd = "/code/app"),
                TodoAgent("mac", "s2", title = "补测试", cwd = "/code/app", source = "spawned", via = "mac/s1"))),
        // Done as asked, held at its PR (#3306): the row and the page say where and who can unhold it.
        Todo("t2", title = "写发布说明", notes = "这周合并的 PR 都要提到", createdAt = ago(300), spaces = emptyList(), origin = "conv",
            prUrl = "https://example.com/pull/2", prStatus = TodoPRStatus(url = "https://example.com/pull/2", state = "open", checkedAt = ago(0)),
            delivery = TodoDelivery("pr", gate = "等你批准合并", unblock = "user", at = ago(20))),
        Todo("t3", title = "轮换 API Key", createdAt = ago(400), spaces = emptyList()),
        Todo("delivered", title = "验证交付状态", createdAt = ago(390), updatedAt = ago(8), spaces = emptyList(), origin = "conv",
            supervision = Supervision(supervisor = "main", state = "pending_review"),
            delivery = TodoDelivery("live", at = ago(8))),
        Todo("t4", title = "整理崩溃报告", createdAt = ago(600), doneAt = ago(120), doneBy = "auto", doneReason = "Agent 已经把报告整理好并发到群里",
            spaces = emptyList()),
        // An open PR that is not held for the owner's approval belongs to PR to merge, not Needs you or Shelved.
        Todo("t5", title = "发布补丁", createdAt = ago(80), updatedAt = ago(5), origin = "conv", spaces = emptyList(),
            prUrl = "https://example.com/pull/5", prStatus = TodoPRStatus(url = "https://example.com/pull/5", state = "open", checkedAt = ago(0)),
            delivery = TodoDelivery("pr", unblock = "agent", at = ago(5))),
    )

    private fun pickerShot(style: AppStyle, dark: Boolean) {
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot").width(400.dp).height(1400.dp).background(PersonaTheme.palette.background)) {
                    TodoPickerSheet(todos, { k -> sessions.firstOrNull { it.key == k } }, onDismiss = {}, onPick = {},
                        onCreate = {}, unlink = "移出待办" to {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("新建待办…").performClick()
        rule.waitForIdle()
        assertTrue("picker shows create-and-link",
            rule.onAllNodesWithText("创建并挂上", substring = true, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty())
        val bitmap = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        File(out(), "todos-picker-${style.name.lowercase()}-${if (dark) "dark" else "light"}.png").outputStream()
            .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun pickerGlass() = pickerShot(AppStyle.Glass, false)
    @Test fun pickerGlassDark() = pickerShot(AppStyle.Glass, true)
    @Test fun pickerBrief() = pickerShot(AppStyle.Brief, false)
    @Test fun pickerBoard() = pickerShot(AppStyle.Board, false)
}
