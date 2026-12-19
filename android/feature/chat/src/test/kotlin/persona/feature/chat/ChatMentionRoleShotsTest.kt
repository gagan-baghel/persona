package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.Density
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.ResolvedBinding
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.nio.file.Files

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ChatMentionRoleShotsTest {
    @get:Rule val rule = createComposeRule()

    private companion object {
        val output by lazy {
            val base = System.getProperty("persona.shots")?.let(::File)
            if (base == null) Files.createTempDirectory("persona-chat-role-mention-shots-").toFile()
            else File(base, "chat-role-mention-shots").also { it.mkdirs() }
        }
    }

    private val catalog = linkedMapOf(
        "review" to ModelRole(tier = ModelProfileTier(description = "Check the evidence and suggest corrections")),
        "outline" to ModelRole(resolved = ResolvedBinding(modelName = "Fast reasoning")),
    )
    private val composer = ChatComposerState()

    @Composable
    private fun Page(source: MentionRoles?, dark: Boolean, fontScale: Float) {
        val density = LocalDensity.current.density
        CompositionLocalProvider(LocalDensity provides Density(density, fontScale)) {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("composer-page"),
                    contentAlignment = Alignment.BottomCenter) {
                    ChatComposer(
                        SessionKey("computer", "conversation"), composer, working = false, sending = false,
                        canClear = false, service = null, onSend = {}, onCommand = {}, onNotice = {},
                        assistantChat = true, mentions = starterMentionSource(emptyList(), null, source),
                    )
                }
            }
        }
    }

    private fun type(text: String, caret: Int = text.length) {
        rule.runOnUiThread { composer.value = TextFieldValue(text, TextRange(caret)) }
        rule.waitForIdle()
    }

    @Test fun suggestionsLoadOnlyForOpenMentionsAndHideWhenTheTrialTurnsOff() {
        var reads = 0
        val source = MentionRoles { reads++; catalog }
        val enabled = mutableStateOf(false)
        rule.setContent { Page(source.takeIf { enabled.value }, dark = false, fontScale = 1f) }

        type("@re")
        rule.onNodeWithText("@review").assertDoesNotExist()
        assertEquals(0, reads)
        type("A message")
        rule.runOnUiThread { enabled.value = true }
        rule.waitForIdle()
        assertEquals(0, reads)

        type("Ask @r to check this", caret = 6)
        rule.onNodeWithText("@review").assertIsDisplayed()
        rule.onNodeWithText("Check the evidence and suggest corrections").assertIsDisplayed()
        type("Ask @re to check this", caret = 7)
        assertEquals(1, reads)
        rule.onNodeWithText("@review").performClick()
        rule.waitForIdle()
        assertEquals("Ask @review to check this", composer.value.text)
        assertEquals(TextRange(12), composer.value.selection)

        type("@")
        rule.onNodeWithText("Fast reasoning").assertIsDisplayed()
        rule.runOnUiThread { enabled.value = false }
        rule.onNodeWithText("@outline").assertDoesNotExist()
        assertEquals(2, reads)
    }

    private fun shot(dark: Boolean, fontScale: Float) {
        val source = MentionRoles { catalog }
        rule.setContent { Page(source, dark, fontScale) }
        type("Ask @")
        rule.onNodeWithText("@review").assertIsDisplayed()
        val mode = if (dark) "dark" else "light"
        File(output, "$mode-$fontScale.png").outputStream().use { out ->
            rule.onNodeWithTag("composer-page").captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Test fun light() = shot(dark = false, fontScale = 1f)
    @Test fun dark() = shot(dark = true, fontScale = 1f)
    @Test fun lightLargestText() = shot(dark = false, fontScale = 2f)
    @Test fun darkLargestText() = shot(dark = true, fontScale = 2f)
}
