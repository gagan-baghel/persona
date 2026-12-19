package persona.module.weeklyreview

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
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.time.ZoneOffset
import java.util.Locale

/**
 * 360dp light and dark screenshots of the weekly review presenter (summary/slot choice, effort, rhythm,
 * sources/booked) and settings/history list. Written to `build/weekly-review-shots/` or `-Dpersona.shots=<dir>`.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class WeeklyReviewShotsTest {
    @get:Rule
    val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/weekly-review-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test
    fun capturePresenterAndSettingsLightAndDark() {
        var dark by mutableStateOf(false)
        var screen by mutableStateOf("cover")
        val offeredReview = sampleReadyReview()
        val bookedReview = sampleReadyReview(
            meeting = WeeklyReviewMeeting(
                rawState = "booked",
                slots = listOf("2026-12-06T10:00:00+08:00"),
                at = "2026-12-05T10:00:00+08:00",
                todoId = "todo_booked",
                minutes = 30,
            ),
        )
        val settingsState = WeeklyReviewSettingsState(
            settings = sampleSettings(),
            reviews = listOf(
                sampleSummary("2026-W49", "ready"),
                sampleSummary("2026-W48", "failed"),
            ),
            loading = false,
        )

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    when (screen) {
                        "cover" -> WeeklyReviewPresenterContent(
                            state = WeeklyReviewPresenterState(review = offeredReview, loading = false),
                            active = true,
                            onClose = {},
                            onRetry = {},
                            onTryAgain = {},
                            onPickMeeting = { _, _ -> },
                            onChangingSlot = {},
                            initialPage = 0,
                            locale = Locale.US,
                            zone = ZoneOffset.ofHours(8),
                        )
                        "effort" -> WeeklyReviewPresenterContent(
                            state = WeeklyReviewPresenterState(review = offeredReview, loading = false),
                            active = true,
                            onClose = {},
                            onRetry = {},
                            onTryAgain = {},
                            onPickMeeting = { _, _ -> },
                            onChangingSlot = {},
                            initialPage = 1,
                            locale = Locale.US,
                            zone = ZoneOffset.ofHours(8),
                        )
                        "rhythm" -> WeeklyReviewPresenterContent(
                            state = WeeklyReviewPresenterState(review = offeredReview, loading = false),
                            active = true,
                            onClose = {},
                            onRetry = {},
                            onTryAgain = {},
                            onPickMeeting = { _, _ -> },
                            onChangingSlot = {},
                            initialPage = 2,
                            locale = Locale.US,
                            zone = ZoneOffset.ofHours(8),
                        )
                        "sources-booked" -> WeeklyReviewPresenterContent(
                            state = WeeklyReviewPresenterState(review = bookedReview, loading = false),
                            active = true,
                            onClose = {},
                            onRetry = {},
                            onTryAgain = {},
                            onPickMeeting = { _, _ -> },
                            onChangingSlot = {},
                            initialPage = 3,
                            locale = Locale.US,
                            zone = ZoneOffset.ofHours(8),
                        )
                        "settings", "settings-history" -> WeeklyReviewSettingsContent(
                            state = settingsState,
                            active = true,
                            onBack = {},
                            onRetry = {},
                            onSave = {},
                            onStartReview = {},
                            onOpenReview = {},
                            locale = Locale.US,
                            zone = ZoneOffset.ofHours(8),
                        )
                    }
                }
            }
        }

        for (target in listOf("cover", "effort", "rhythm", "sources-booked", "settings", "settings-history")) {
            screen = target
            for (isDark in listOf(false, true)) {
                dark = isDark
                rule.waitForIdle()
                if (target == "settings-history") {
                    rule.onNode(hasScrollAction()).performScrollToNode(hasTestTag("weekly-review-row-2026-W48"))
                    rule.waitForIdle()
                }
                val suffix = if (isDark) "dark" else "light"
                File(outDir(), "weekly-review-$target-$suffix.png").outputStream().use { stream ->
                    rule.onNodeWithTag("shot")
                        .captureToImage()
                        .asAndroidBitmap()
                        .compress(Bitmap.CompressFormat.PNG, 100, stream)
                }
            }
        }
    }
}
