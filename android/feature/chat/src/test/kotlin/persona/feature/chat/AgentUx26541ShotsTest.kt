package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ConnectionState
import persona.core.designsystem.AssistantTrayBar
import persona.core.designsystem.AssistantTrayEntry
import persona.core.designsystem.AssistantTrayTone
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * 360dp light and dark screenshots for #26541 chat surfaces (written outside the repository when `-Dpersona.shots` is set).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi", application = QuestionTestApplication::class)
class AgentUx26541ShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun outDir(): File = File(
        System.getProperty("persona.shots")
            ?: System.getenv("PERSONA_SHOTS")
            ?: "build/shots-26541-chat",
    ).also { it.mkdirs() }

    private fun save(name: String) {
        rule.waitForIdle()
        val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use {
            assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test
    fun captureChatSurfaces360dpLightAndDark() {
        var dark by mutableStateOf(false)
        var screen by mutableStateOf("banner")
        val noOpActions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        }
        val autoSession = Session(
            machineId = "mac",
            sessionId = "s1",
            status = "running",
            permissionMode = "auto",
            capabilities = SessionCapabilities(modes = true, permissionModes = listOf("default", "auto")),
            turnError = "The server-side auto mode classifier gave no verdict.",
        )
        val bypassSession = Session(
            machineId = "mac",
            sessionId = "s2",
            status = "running",
            permissionMode = SessionModes.BYPASS,
            capabilities = SessionCapabilities(modes = true, permissionModes = listOf("default", SessionModes.BYPASS)),
            bypassAvailable = true,
        )
        val readOnlyIx = Interaction(
            id = "ix-read",
            machineId = "mac",
            sessionId = "s1",
            kind = "permission",
            toolName = "Bash",
            toolInput = buildJsonObject { put("command", JsonPrimitive("find ~/docs -maxdepth 2 | sort")) },
            alwaysHonored = true,
            alwaysLabel = "Always allow",
        )
        val pushIx = Interaction(
            id = "ix-push",
            machineId = "mac",
            sessionId = "s1",
            kind = "permission",
            toolName = "Bash",
            toolInput = buildJsonObject { put("command", JsonPrimitive("git push origin main")) },
            alwaysHonored = true,
            alwaysLabel = "Always allow",
        )

        rule.setContent {
            val scope = rememberCoroutineScope()
            val resources = LocalResources.current
            val controls = remember { ChatChromeState(resources, noOpActions, scope, {}, {}) }
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Column(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(vertical = Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    when (screen) {
                        "banner" -> AutoClassifierBannerHost(
                            session = autoSession,
                            items = emptyList(),
                            controls = controls,
                            connection = ConnectionState.Online,
                            readOnly = false,
                        )
                        "readonly" -> InteractionPanel(
                            requests = listOf(readOnlyIx),
                            machine = null,
                            maxHeight = 520.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = {},
                            onOverlay = {},
                        )
                        "push" -> InteractionPanel(
                            requests = listOf(pushIx),
                            machine = null,
                            maxHeight = 520.dp,
                            busyId = null,
                            uncertainIds = emptySet(),
                            onResolve = { _, _ -> },
                            onTerminal = {},
                            onOverlay = {},
                        )
                        "badges" -> Column(
                            Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.m),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                        ) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                                HeaderModeButton(bypassSession, controls, online = true, onOverlay = {})
                            }
                            AssistantTrayBar {
                                AssistantTrayEntry("Needs you", 2, AssistantTrayTone.Pending, false, "Collapsed", {}, hint = "Questions waiting for you")
                                AssistantTrayEntry("In progress", 0, AssistantTrayTone.Progress, false, "Collapsed", {}, hint = "Nothing in progress right now")
                                AssistantTrayEntry("Finished", 1, AssistantTrayTone.Finished, false, "Collapsed", {}, hint = "Recently completed work")
                            }
                        }
                    }
                }
            }
        }

        for (d in listOf(false, true)) {
            val suffix = if (d) "dark" else "light"
            dark = d
            screen = "banner"
            save("chat-auto-classifier-banner-$suffix")
            screen = "readonly"
            save("chat-approval-read-only-$suffix")
            screen = "push"
            rule.waitForIdle()
            rule.onNodeWithText("Allow").performClick()
            save("chat-approval-dangerous-confirm-$suffix")
            screen = "badges"
            save("chat-composer-calm-badge-trays-$suffix")
        }
    }
}
