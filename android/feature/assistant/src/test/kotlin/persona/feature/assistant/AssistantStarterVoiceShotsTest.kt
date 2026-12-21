package persona.feature.assistant

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import org.junit.After
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.MessageSendReceipt
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.AppAppearance
import persona.core.designsystem.AppStyle
import persona.core.designsystem.ColorSchemeChoice
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.ComposerStarterAction
import persona.core.moduleapi.ComposerStarterContribution
import persona.core.moduleapi.LocalStarterComposerSlot
import persona.core.moduleapi.StarterComposerSlot
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

/**
 * 360dp light and dark screenshots of the new-chat page with the voice call button and the "Calling…" state
 * (#31272). PNGs are written to `-Dpersona.shots=<dir>` (or `build/i18n-shots/`), never committed.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AssistantStarterVoiceShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    @After fun restoreAppearance() {
        AppAppearance.scheme = ColorSchemeChoice.Default
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h760dp-xhdpi")
    @Test fun captureNewChatCallAndCallingStatesAt360dp() {
        val repo = object : persona.core.contracts.api.AssistantRepository {
            override val assistant: StateFlow<AssistantSnapshot> = MutableStateFlow(AssistantSnapshot())
            override suspend fun refresh() = Unit
        }
        val sender = object : MessageSender {
            override val outbox: StateFlow<List<OutboxMessage>> = MutableStateFlow(emptyList())
            override val sendReceipts: StateFlow<List<MessageSendReceipt>> = MutableStateFlow(emptyList())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        var dark by mutableStateOf(false)
        var calling by mutableStateOf(false)

        val slot = object : StarterComposerSlot {
            @Composable
            override fun contributions(
                canStart: Boolean,
                assistantName: String,
                startsMain: Boolean,
                openConversation: suspend (wanted: () -> Boolean) -> SessionKey?,
            ): List<ComposerStarterContribution> {
                if (calling) {
                    return listOf(
                        ComposerStarterContribution(
                            action = null,
                            banner = { PreviewCallingBanner(onCancel = { calling = false }) },
                            holdComposer = true,
                        ),
                    )
                }
                return listOf(
                    ComposerStarterContribution(
                        action = ComposerStarterAction(
                            id = "voice.starter.call",
                            label = "Call Persona",
                            icon = PersonaIcons.voiceChannel,
                            onClick = { calling = true },
                            testTag = "composer-voice-call",
                            primary = true,
                        ),
                    ),
                )
            }
        }

        rule.setContent {
            CompositionLocalProvider(LocalStarterComposerSlot provides slot) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.testTag("shot").width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                        AssistantScreen(
                            navigator = navigator,
                            repository = repo,
                            messageSender = sender,
                            startConversation = { SessionKey("m", "s") },
                            hubOnline = true,
                        )
                    }
                }
            }
        }

        fun save(name: String) {
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(out(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        // New-chat page with call button (light + dark).
        calling = false
        dark = false
        AppAppearance.scheme = ColorSchemeChoice.Light
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed()
        save("new-chat-with-call-light")

        dark = true
        AppAppearance.scheme = ColorSchemeChoice.Dark
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed()
        save("new-chat-with-call-dark")

        // Calling… state (light + dark).
        calling = true
        dark = false
        AppAppearance.scheme = ColorSchemeChoice.Light
        rule.waitForIdle()
        rule.onNodeWithTag("voice-dialing-bar").assertIsDisplayed()
        save("new-chat-calling-light")

        dark = true
        AppAppearance.scheme = ColorSchemeChoice.Dark
        rule.waitForIdle()
        rule.onNodeWithTag("voice-dialing-bar").assertIsDisplayed()
        save("new-chat-calling-dark")
    }
}

@Composable
private fun PreviewCallingBanner(onCancel: () -> Unit) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.cardShape
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("voice-dialing-bar")
            .clip(shape)
            .background(palette.surfaceOpaque)
            .border(Tokens.Size.line, palette.line, shape)
            .padding(Tokens.Space.sm),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Box(
            modifier = Modifier
                .size(Tokens.Size.slimBar)
                .clip(CircleShape)
                .background(palette.working.tint),
            contentAlignment = Alignment.Center,
        ) {
            JIcon(PersonaIcons.voiceChannel, null, size = Tokens.Size.iconXS, tint = palette.working.dot)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Text("Calling…", style = PersonaTheme.type.headline, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text("Opening the conversation…", style = PersonaTheme.type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        JButton("Cancel", onCancel, kind = JButtonKind.Destructive, size = JButtonSize.Small, icon = PersonaIcons.voiceEnd)
    }
}
