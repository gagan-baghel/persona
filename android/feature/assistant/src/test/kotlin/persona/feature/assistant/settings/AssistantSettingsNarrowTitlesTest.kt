package persona.feature.assistant.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.api.*
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h2400dp-xhdpi")
class AssistantSettingsNarrowTitlesTest {
    @get:Rule val rule = createComposeRule()

    private val machines = listOf(
        Machine("workstation", name = "workstation", kind = "local", online = true, home = "/home/me"),
    )

    private val fullConfig = AssistantConfig(
        manager = "assistant",
        machineId = "workstation",
        cwd = "~/.persona/assistant",
        mainTasksQuiet = false,
        mainBackgroundFolded = true,
        interjectBackground = true,
        recentTaskChats = true,
        nextSuggestions = true,
        mainSupervisesOwnTasks = true,
        autoSupervisionMode = AutoSupervisionMode.Outcomes,
        autoSupervisionMessages = true,
        supervisionDigestEnabled = true,
        supervisionBatchMinutes = 5,
        supervisionTodoIntervalMinutes = 15,
        supervisionDedupWindowMinutes = 60,
        memoryExtensionStandingBytes = StandingMemoryBytes.Kb8,
        closeEndedTerminals = false,
        ownerReplyApproval = true,
        persistentOwnerActionCards = true,
        ownerReplyApprovalPhrases = listOf("approve"),
        waitUntil = true,
        parkWatchAutoApprove = false,
    )

    private fun assertNoOverflow(label: String) {
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText(label))
        rule.waitForIdle()
        val layouts = mutableListOf<TextLayoutResult>()
        val node = rule.onNodeWithText(label, useUnmergedTree = true).fetchSemanticsNode()
        val action = node.config[SemanticsActions.GetTextLayoutResult].action!!
        assertTrue("Expected text layout for '$label'", action(layouts))
        val layout = layouts.single()
        val lastLine = layout.lineCount - 1
        assertFalse("Setting title '$label' must not ellipsize on 360dp", layout.isLineEllipsized(lastLine))
        assertFalse("Setting title '$label' must not overflow vertically on 360dp", layout.didOverflowHeight)
        assertEquals(
            "Setting title '$label' must display all characters on 360dp",
            label.length,
            layout.getLineEnd(lastLine, visibleEnd = true),
        )
    }

    @Test fun longAssistantSettingTitlesDoNotTruncateOn360dp() {
        var dark by mutableStateOf(false)
        val management = AssistantSettingsManagerTest.Hub(mutableMapOf("assistant" to fullConfig))
        val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
        AssistantManagerChoice.choose("hub", null, "assistant")
        try {
            rule.setContent {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    CompositionLocalProvider(LocalManagerRoster provides roster) {
                        Box(Modifier.testTag("shot").width(360.dp).height(2200.dp).background(PersonaTheme.palette.background)) {
                            AssistantSettingsScreen(management, machines, onBack = {}, onModelConfiguration = { _, _ -> })
                        }
                    }
                }
            }
            val out = File(System.getProperty("persona.shots") ?: "build/assistant-narrow-shots").also { it.mkdirs() }
            rule.waitForIdle()

            val topTitles = listOf(
                "Scheduled tasks, follow-ups and runs",
                "About me, scheduled tasks and settings",
                "Memory kept in every chat",
                "Notify only in the main chat",
                "Follow-up messages while replying",
                "Show scheduled task chats",
                "Suggest the next message",
            )
            for (title in topTitles) assertNoOverflow(title)

            val lowerTitles = listOf(
                "Main chat supervises its own tasks",
                "Automatic supervision messages",
                "Combine routine supervision reminders",
                "Combined message window",
                "Minimum gap for the same task",
                "Similar reminder dedup window",
                "Background supervisor model",
                "Close an Agent's terminal when it ends",
                "Approve a batch with an exact reply",
                "Keep unanswered proposals until answered",
                "Let Agents wait for external results",
                "Approve command watches without asking",
            )
            for (title in lowerTitles) assertNoOverflow(title)

            for (d in listOf(false, true)) {
                rule.runOnIdle { dark = d }
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                File(out, "assistant-titles-after-${if (d) "dark" else "light"}.png").outputStream()
                    .use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }
}
