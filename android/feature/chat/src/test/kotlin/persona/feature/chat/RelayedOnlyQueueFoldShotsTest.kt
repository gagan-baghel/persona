package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.QuietRelayDeliveryResult
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * Exports 360dp light/dark English & Simplified Chinese screenshots verifying relayed-only queues flatten on one tap
 * without a duplicate inner summary fold while mixed own + relayed queues preserve the #6394 inner summary line.
 * Writes to `-Dpersona.relayedFoldShots=<dir>` (or `build/relayed-only-queue-fold-shots/` by default).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class RelayedOnlyQueueFoldShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun outDir(): File =
        File(System.getProperty("persona.relayedFoldShots") ?: "build/relayed-only-queue-fold-shots").also { it.mkdirs() }

    private fun save(name: String) {
        val bitmap: Bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        File(outDir(), name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private class Actions : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
    }

    private class Management : AssistantManagement {
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = SessionKey("box", id)
        override suspend fun freshTask(id: String): ScheduledTask = ScheduledTask(id = id)
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
        override suspend fun deliverQuietRelays(session: SessionKey): QuietRelayDeliveryResult =
            QuietRelayDeliveryResult.Admitted(5)
    }

    private fun renderStrip(session: Session, darkTheme: Boolean) {
        rule.setContent {
            PersonaTheme(darkTheme = darkTheme, reduceMotion = true, style = AppStyle.Glass) {
                Column(
                    Modifier
                        .testTag("shot-root")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(vertical = Tokens.Space.l),
                ) {
                    val composer = remember { ChatComposerState() }
                    ChatQueueStrip(
                        session = session,
                        actions = Actions(),
                        composer = composer,
                        onNotice = {},
                        refresh = {},
                        initiallyExpanded = false,
                        assistantManagement = Management(),
                    )
                    ChatComposer(
                        session.key, composer, working = session.status == "working", sending = false, canClear = false,
                        service = null, onSend = {}, onCommand = {}, onNotice = {},
                    )
                }
            }
        }
    }

    @Test
    @Config(qualifiers = "en-w360dp-h780dp-xhdpi")
    fun exportEnglishLightRelayedOnlyExpanded() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-en-relayed-only",
            title = "Persona",
            assistant = true,
            status = "idle",
            queued = listOf(
                """From "Daily Brief" (quiet): Morning release digest is ready for review.""",
                """From "Travel Watch" (deferred): Check-in opens in 2 hours for your evening flight.""",
                """From "Calendar Sync" (quiet): Design review moved to Thursday 10:00.""",
                """From "Inbox Digest" (quiet): Two billing receipts were filed into Expenses.""",
                """From "Weather Alert" (deferred): Light rain expected near commute time.""",
            ),
            queuedRelayed = 5,
        )
        renderStrip(session, darkTheme = false)
        rule.waitForIdle()
        rule.onNodeWithContentDescription("5 queued, Collapsed").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("5 queued, Expanded").assertExists()
        rule.onAllNodesWithText("from other conversations", substring = true).assertCountEquals(0)
        rule.onNodeWithTag("queue-deliver-now").assertExists()
        rule.onNodeWithContentDescription("Item 1", substring = true).assertExists()
        save("en-light-relayed-only-expanded.png")
    }

    @Test
    @Config(qualifiers = "en-w360dp-h780dp-xhdpi")
    fun exportEnglishLightMixedExpanded() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-en-mixed",
            title = "Persona",
            assistant = true,
            status = "working",
            queued = listOf(
                "Please confirm the hotel reservation for Friday night.",
                "Also add a reminder to pack the travel adapter.",
                """From "Daily Brief" (quiet): Morning release digest is ready for review.""",
                """From "Travel Watch" (deferred): Check-in opens in 2 hours for your evening flight.""",
            ),
            queuedRelayed = 2,
        )
        renderStrip(session, darkTheme = false)
        rule.waitForIdle()
        rule.onNodeWithContentDescription("4 queued, Collapsed").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("4 queued, Expanded").assertExists()
        rule.onNodeWithContentDescription("2 messages from other conversations are waiting").assertExists()
        rule.onNodeWithTag("queue-deliver-now").assertExists()
        save("en-light-mixed-expanded.png")
    }

    @Test
    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun exportChineseDarkRelayedOnlyExpanded() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-zh-relayed-only",
            title = "Persona",
            assistant = true,
            status = "idle",
            queued = listOf(
                "来自「日报汇总」（不唤醒）：今日版本巡检已完成，未发现异常。",
                "来自「行程提醒」（稍后唤醒）：晚间航班两小时后开放值机，请注意查收。",
                "来自「日程同步」（不唤醒）：周四上午设计评审已改至十点开始。",
                "来自「账单整理」（不唤醒）：两张差旅电子发票已归档到报销目录。",
                "来自「天气提醒」（稍后唤醒）：傍晚通勤时段预计有短时阵雨。",
            ),
            queuedRelayed = 5,
        )
        renderStrip(session, darkTheme = true)
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 5 条，已收起").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 5 条，已展开").assertExists()
        rule.onAllNodesWithContentDescription("还有 5 条别的对话在排队").assertCountEquals(0)
        rule.onNodeWithTag("queue-deliver-now").assertExists()
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertExists()
        save("zh-dark-relayed-only-expanded.png")
    }

    @Test
    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun exportChineseDarkMixedExpanded() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-zh-mixed",
            title = "Persona",
            assistant = true,
            status = "working",
            queued = listOf(
                "顺便帮我确认一下周五晚上的酒店预订。",
                "再加一条出发前带转换插头的提醒。",
                "来自「日报汇总」（不唤醒）：今日版本巡检已完成，未发现异常。",
                "来自「行程提醒」（稍后唤醒）：晚间航班两小时后开放值机，请注意查收。",
            ),
            queuedRelayed = 2,
        )
        renderStrip(session, darkTheme = true)
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 4 条，已收起").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 4 条，已展开").assertExists()
        rule.onNodeWithContentDescription("还有 2 条别的对话在排队").assertExists()
        rule.onNodeWithTag("queue-deliver-now").assertExists()
        save("zh-dark-mixed-expanded.png")
    }
}
