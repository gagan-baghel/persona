package persona.module.voice

import android.Manifest
import android.app.Application
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.AudioBroker
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

/**
 * 360dp light and dark screenshots of the connected voice screen bound to an explicit protocol 2 target
 * opened from the new-chat page (#31272). PNGs go to `-Dpersona.shots=<dir>` (or `build/i18n-shots/`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class VoiceStarterShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    @After fun clean() {
        VoiceAudioOverride.factory = null
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h760dp-xhdpi")
    @Test fun captureConnectedVoiceScreenAt360dp() {
        shadowOf(ApplicationProvider.getApplicationContext<Application>()).grantPermissions(Manifest.permission.RECORD_AUDIO)
        VoiceAudioOverride.factory = { FakeAudio() }
        val extensions = FakeExtensions().apply {
            extensionInfo = VoiceExtensionInfo(protocol = 2)
            models = VoiceModelOptions(listOf(VoiceModelOption("deep", "Realtime")), default = "deep")
        }
        val route = VoiceRoute(
            extensionId = "voice",
            title = "Persona",
            targetMachineId = "mac-1",
            targetSessionId = "new-chat-42",
        )
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                    VoiceScreen(
                        route = route,
                        navigator = navigator,
                        extensions = extensions,
                        identity = "starter-shots",
                        audioFocus = AudioBroker.withoutSystem().forModule(VoiceModule),
                        onModelConfiguration = { _, _ -> },
                    )
                }
            }
        }
        rule.waitForIdle()
        extensions.extension.onOpen()
        val start = extensions.socket.texts.single()
        assertTrue(start.contains(""""target":{"machine_id":"mac-1","session_id":"new-chat-42"}"""))
        extensions.extension.onText("""{"type":"ready","protocol":2,"input_rate":16000,"output_rate":24000}""")
        extensions.extension.onText("""{"type":"transcript","id":"u1","role":"user","text":"Plan a weekend trip to Kyoto.","final":true}""")
        extensions.extension.onText("""{"type":"transcript","id":"a1","role":"assistant","text":"I opened this chat and started drafting a two-day Kyoto itinerary.","final":true}""")

        for (isDark in listOf(false, true)) {
            dark = isDark
            rule.waitForIdle()
            rule.onNodeWithText("Listening").assertExists()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            val suffix = if (isDark) "dark" else "light"
            File(out(), "voice-connected-$suffix.png").outputStream().use {
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }
}
