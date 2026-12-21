package persona.module.voice

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.compose.ui.unit.width
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JPage
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/**
 * 360 dp light & dark captures of the voice avatar presentation states (#31058, #30533, #30462):
 * poster (portrait 448×768 before first decoded frame), live video (same portrait box, zero jump),
 * and voice-only (VoiceOrb fallback), plus TalkBack descriptions and trilingual mode labels.
 * Output goes to `build/avatar-shots/` (or `-Dpersona.avatarShots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class VoiceAvatarShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(
        System.getProperty("persona.avatarShots")
            ?: System.getenv("PERSONA_AVATAR_SHOTS")
            ?: "build/avatar-shots",
    ).also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun english360dpLightAndDarkStates() = renderStates(
        lang = "en",
        fullLabel = "Full screen",
        sideLabel = "Side by side",
        voiceLabel = "Voice only",
        posterA11y = "Avatar, still portrait",
        liveA11y = "Avatar, live video",
        userLine = "What is on my schedule this afternoon?",
        assistantLine = "You have a design review at three.",
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun chinese360dpLightAndDarkStates() = renderStates(
        lang = "zh",
        fullLabel = "全屏",
        sideLabel = "边看边聊",
        voiceLabel = "只语音",
        posterA11y = "数字人，静态画面",
        liveA11y = "数字人，实时画面",
        userLine = "今天下午有什么安排？",
        assistantLine = "三点有一个设计评审。",
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test fun japanese360dpLightAndDarkStates() = renderStates(
        lang = "ja",
        fullLabel = "全画面",
        sideLabel = "並べて表示",
        voiceLabel = "音声のみ",
        posterA11y = "アバター、静止画",
        liveA11y = "アバター、ライブ映像",
        userLine = "今日の午後の予定は？",
        assistantLine = "3時にデザインレビューがあります。",
    )

    private fun renderStates(
        lang: String,
        fullLabel: String,
        sideLabel: String,
        voiceLabel: String,
        posterA11y: String,
        liveA11y: String,
        userLine: String,
        assistantLine: String,
    ) {
        val portraitSize = VoiceAvatarVideoSize(448, 768)
        val posterBitmap = syntheticPortrait(448, 768, live = false)
        val liveBitmap = syntheticPortrait(448, 768, live = true)
        val posterImage = VoiceAvatarPosterImage(
            version = "0123456789abcdef",
            etag = "\"0123456789abcdef\"",
            bitmap = posterBitmap,
            size = portraitSize,
            backdropArgb = 0xFF1A2838.toInt(),
        )
        val lines = listOf(
            Line("u1", user = true, text = userLine, final = true),
            Line("a1", user = false, text = assistantLine, final = true),
        )

        var dark by mutableStateOf(false)
        var talk by mutableStateOf(
            VoiceState(
                phase = VoiceState.Phase.Live,
                lines = lines,
                speaking = false,
                avatar = VoiceAvatarSnapshot(
                    negotiated = true,
                    state = VoiceAvatarState.Starting,
                    showingVideo = false,
                    mode = VoiceAvatarMode.Side,
                    poster = VoiceAvatarPosterState.Ready(posterImage),
                    announcedSize = portraitSize,
                ),
            ),
        )
        var liveFrame by mutableStateOf<ImageBitmap?>(null)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val text = rememberVoiceText()
                Box(
                    Modifier
                        .testTag("avatar-shot")
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    JPage(
                        title = text.title,
                        subtitle = "GPT-Live · Calm",
                        onBack = {},
                        bottomBar = {
                            VoiceControlBar {
                                VoiceControl(PersonaIcons.voiceResume, text.string(R.string.voice_mute), {})
                                VoiceControl(PersonaIcons.waitsForYou, text.string(R.string.voice_interrupt), {}, enabled = talk.speaking)
                                VoiceControl(PersonaIcons.voiceEnd, text.string(R.string.voice_hang_up), {}, kind = VoiceControlKind.Danger)
                            }
                        },
                    ) { padding ->
                        VoiceAvatarConversationBody(
                            talk = talk,
                            text = text,
                            padding = padding,
                            level = { 0.35f },
                            onSelectMode = {},
                            onAttachSurface = {},
                            onInterrupt = {},
                            livePreviewFrame = liveFrame,
                            captions = { mod, capPad ->
                                Box(mod.fillMaxSize()) {
                                    androidx.compose.foundation.layout.Column(
                                        Modifier.padding(
                                            start = Tokens.Space.page,
                                            end = Tokens.Space.page,
                                            top = Tokens.Space.s,
                                            bottom = capPad.calculateBottomPadding(),
                                        ),
                                    ) {
                                        lines.forEach { line -> VoiceCaption(line.text, line.user, line.final) }
                                    }
                                }
                            },
                        )
                    }
                }
            }
        }

        fun snap(name: String, expectedA11y: String? = null) {
            for (isDark in listOf(false, true)) {
                dark = isDark
                rule.waitForIdle()
                rule.onNodeWithText(fullLabel).assertExists()
                rule.onNodeWithText(sideLabel).assertExists()
                rule.onNodeWithText(voiceLabel).assertExists()
                expectedA11y?.let { rule.onNodeWithContentDescription(it).assertExists() }
                val bmp = rule.onNodeWithTag("avatar-shot").captureToImage().asAndroidBitmap()
                val theme = if (isDark) "dark" else "light"
                File(outDir(), "voice-avatar-$name-$lang-360dp-$theme.png").outputStream().use {
                    bmp.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
            }
        }

        // 1. Poster state (Side by side, portrait 448×768 before first video frame)
        snap("poster-side", posterA11y)

        // 2. Poster state (Full screen)
        talk = talk.copy(avatar = talk.avatar.copy(mode = VoiceAvatarMode.Full))
        snap("poster-full", posterA11y)

        // 3. Live video state (Full screen, speaking, decoded 448×768 portrait frame)
        liveFrame = liveBitmap
        talk = talk.copy(
            speaking = true,
            avatar = talk.avatar.copy(
                state = VoiceAvatarState.Live,
                showingVideo = true,
                decodedSize = portraitSize,
                mode = VoiceAvatarMode.Full,
            ),
        )
        snap("live-video-full", liveA11y)

        // 4. Live video state (Side by side, same portrait aspect ratio)
        talk = talk.copy(avatar = talk.avatar.copy(mode = VoiceAvatarMode.Side))
        snap("live-video-side", liveA11y)

        // 5. Voice only state (VoiceOrb fallback, video hidden)
        liveFrame = null
        talk = talk.copy(
            speaking = false,
            avatar = talk.avatar.copy(
                showingVideo = false,
                mode = VoiceAvatarMode.Voice,
            ),
        )
        snap("voice-only")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun shownPlaceFallsBackToOrbWithoutVideoOrPosterAndSquareNeverStretches() {
        var talk by mutableStateOf(
            VoiceState(
                phase = VoiceState.Phase.Live,
                avatar = VoiceAvatarSnapshot(
                    negotiated = true,
                    state = VoiceAvatarState.Off,
                    showingVideo = false,
                    mode = VoiceAvatarMode.Full,
                    poster = VoiceAvatarPosterState.None,
                    announcedSize = VoiceAvatarVideoSize(512, 512),
                ),
            ),
        )
        val squarePoster = VoiceAvatarPosterImage(
            version = "square0123456789",
            etag = "\"square0123456789\"",
            bitmap = syntheticPortrait(512, 512, live = false),
            size = VoiceAvatarVideoSize(512, 512),
            backdropArgb = 0xFF1A2838.toInt(),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val text = rememberVoiceText()
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    VoiceAvatarConversationBody(
                        talk = talk,
                        text = text,
                        padding = PaddingValues(),
                        level = { 0f },
                        onSelectMode = {},
                        onAttachSurface = {},
                        onInterrupt = {},
                        captions = { _, _ -> },
                    )
                }
            }
        }
        rule.waitForIdle()
        // Avatar is Off with no poster -> shownPlace resolves to Place.None (classic VoiceOrb fallback).
        rule.onNodeWithTag("voice-avatar-stage").assertDoesNotExist()

        // Square 512x512 in 360dp Cover uses VoiceAvatarLayout.fit() and stays 1:1 within 360dp width.
        talk = talk.copy(
            avatar = talk.avatar.copy(
                state = VoiceAvatarState.Live,
                poster = VoiceAvatarPosterState.Ready(squarePoster),
                announcedSize = VoiceAvatarVideoSize(512, 512),
            ),
        )
        rule.waitForIdle()
        val squareBounds = rule.onNodeWithTag("voice-avatar-stage").getUnclippedBoundsInRoot()
        assertTrue("Square width fits inside 360dp (${squareBounds.width})", squareBounds.width <= 360.5.dp)
        assertEquals(squareBounds.width.value, squareBounds.height.value, 1.5f)

        // Landscape 1280x720 in 360dp Banner stays 16:9 within width without distortion.
        talk = talk.copy(
            avatar = talk.avatar.copy(
                mode = VoiceAvatarMode.Side,
                announcedSize = VoiceAvatarVideoSize(1280, 720),
            ),
        )
        rule.waitForIdle()
        val landscapeBounds = rule.onNodeWithTag("voice-avatar-stage").getUnclippedBoundsInRoot()
        assertTrue("Landscape width fits inside 360dp (${landscapeBounds.width})", landscapeBounds.width <= 360.5.dp)
        assertEquals(1280f / 720f, landscapeBounds.width.value / landscapeBounds.height.value, 0.05f)
    }

    /** Generates a clean synthetic 448×768 portrait silhouette for deterministic Robolectric captures. */
    private fun syntheticPortrait(width: Int, height: Int, live: Boolean): ImageBitmap {
        val bmp = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
        val c = Canvas(bmp)
        // Backdrop color (teal-slate for still poster, warm slate for live speaking)
        c.drawColor(if (live) 0xFF1F3347.toInt() else 0xFF1A2838.toInt())
        val halo = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = if (live) 0xFF3E8E7E.toInt() else 0xFF2B4C6F.toInt()
        }
        c.drawCircle(width * 0.5f, height * 0.34f, width * 0.36f, halo)
        val body = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = if (live) 0xFF2D5973.toInt() else 0xFF283D52.toInt()
        }
        c.drawOval(RectF(width * 0.14f, height * 0.54f, width * 0.86f, height * 1.04f), body)
        val head = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = if (live) 0xFFE9C9B0.toInt() else 0xFFD9C0AC.toInt()
        }
        c.drawCircle(width * 0.5f, height * 0.34f, width * 0.22f, head)
        val eyes = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = 0xFF1E293B.toInt() }
        c.drawCircle(width * 0.43f, height * 0.32f, width * 0.025f, eyes)
        c.drawCircle(width * 0.57f, height * 0.32f, width * 0.025f, eyes)
        val mouth = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = if (live) 0xFFC85A4A.toInt() else 0xFF8B5E52.toInt()
            style = if (live) Paint.Style.FILL else Paint.Style.STROKE
            strokeWidth = 6f
        }
        if (live) {
            c.drawOval(RectF(width * 0.44f, height * 0.39f, width * 0.56f, height * 0.44f), mouth)
        } else {
            c.drawArc(RectF(width * 0.43f, height * 0.37f, width * 0.57f, height * 0.43f), 15f, 150f, false, mouth)
        }
        return bmp.asImageBitmap()
    }
}
