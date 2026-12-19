package persona.core.designsystem

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Color
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.StandardTestDispatcher
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.PersonaInfo
import persona.core.contracts.api.PersonaManifest
import java.io.File

/** A pane dragged to an edge can constrain the face to zero width without giving it zero height. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w400dp-h900dp-mdpi")
class PersonaFaceTest {
    @get:Rule val rule = createComposeRule()

    @Test fun failedStateSwitchShowsTheCurrentBuiltInFace() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val decoding = StandardTestDispatcher()
        val store = PersonaStore(context, AppStyleStore(context), decoding) { null }
        val states = mapOf("idle" to PersonaManifest.DotState("idle.png"), "offline" to PersonaManifest.DotState("offline.png"))
        val pack = PersonaInfo("sample", "rev", manifest = PersonaManifest(1, "sample", "Sample",
            avatar = PersonaManifest.Avatar(emptyMap()), dot = PersonaManifest.Dot(states = states)))
        val dir = File(context.filesDir, "personas/${pack.id}/${pack.rev}").apply { mkdirs() }
        val bitmap = Bitmap.createBitmap(40, 40, Bitmap.Config.ARGB_8888).apply { eraseColor(Color.MAGENTA) }
        File(dir, "idle.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        File(dir, "offline.png").writeText("broken PNG")
        val state = mutableStateOf(PersonaState.Idle)
        val dark = mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                CompositionLocalProvider(LocalPersonaStore provides store) {
                    Row {
                        Box(Modifier.testTag("chosen")) { PersonaFace(state.value, pack = pack) }
                        Box(Modifier.testTag("builtin")) { PersonaFace(state.value, pack = null) }
                    }
                }
            }
        }
        fun capture(tag: String) = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        rule.waitForIdle()
        decoding.scheduler.runCurrent()
        assertEquals(Color.MAGENTA, capture("chosen").getPixel(20, 20))
        rule.runOnIdle { state.value = PersonaState.Offline }
        assertTrue("Offline while decoding", capture("builtin").sameAs(capture("chosen")))
        decoding.scheduler.runCurrent()
        assertTrue("Offline after decode failure", capture("builtin").sameAs(capture("chosen")))
        rule.runOnIdle { dark.value = true }
        assertTrue("Dark offline face", capture("builtin").sameAs(capture("chosen")))
    }

    @Test fun zeroWidthDoesNotCrashWhenDrawn() {
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Box(Modifier.testTag("face-parent").size(40.dp)) {
                    PersonaFace(PersonaState.Idle, Modifier.width(0.dp).height(40.dp))
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("face-parent").captureToImage()
    }
}
