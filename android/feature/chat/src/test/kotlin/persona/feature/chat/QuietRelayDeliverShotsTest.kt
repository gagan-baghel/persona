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
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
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
 * Exports 360dp light/dark English & Simplified Chinese review screenshots for quiet & deferred relay Deliver now.
 * Writes to `-Dpersona.quietRelayShots=<dir>` (or `build/quiet-relay-shots/` by default).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class QuietRelayDeliverShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun outDir(): File =
        File(System.getProperty("persona.quietRelayShots") ?: "build/quiet-relay-shots").also { it.mkdirs() }

    private fun save(name: String) {
        val bitmap: Bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        File(outDir(), name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private class Actions : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
    }

    private class Management(private val count: Int) : AssistantManagement {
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
            QuietRelayDeliveryResult.Admitted(count)
    }

    @Test
    @Config(qualifiers = "en-w360dp-h780dp-xhdpi")
    fun exportEnglishLightQueueAndFeedbackShots() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-en",
            title = "Persona",
            assistant = true,
            status = "idle",
            queued = listOf(
                """From "Daily Brief" (quiet): Morning release digest is ready for review.""",
                """From "Travel Watch" (deferred): Check-in opens in 2 hours for your evening flight.""",
            ),
            queuedRelayed = 2,
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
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
                        initiallyExpanded = true,
                        assistantManagement = Management(2),
                    )
                    ChatComposer(
                        session.key, composer, working = false, sending = false, canClear = false, service = null,
                        onSend = {}, onCommand = {}, onNotice = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Item 1", substring = true).assertExists()
        save("en-light-queue.png")

        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        save("en-light-feedback.png")
    }

    @Test
    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun exportChineseDarkQueueAndFeedbackShots() {
        val session = Session(
            machineId = "box",
            sessionId = "conv-zh",
            title = "Persona",
            assistant = true,
            status = "idle",
            queued = listOf(
                "来自「日报汇总」（不唤醒）：今日版本巡检已完成，未发现异常。",
                "来自「行程提醒」（稍后唤醒）：晚间航班两小时后开放值机，请注意查收。",
            ),
            queuedRelayed = 2,
        )
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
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
                        initiallyExpanded = true,
                        assistantManagement = Management(2),
                    )
                    ChatComposer(
                        session.key, composer, working = false, sending = false, canClear = false, service = null,
                        onSend = {}, onCommand = {}, onNotice = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertExists()
        save("zh-dark-queue.png")

        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        save("zh-dark-feedback.png")
    }
}
