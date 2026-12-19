package persona.platform.phonetools.control

import android.content.Context
import android.content.ContextWrapper
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.Looper
import android.view.View
import android.view.WindowManager
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File
import java.time.Duration
import java.util.Locale

/**
 * The task status overlay (A8): it attaches as the accessibility service's window, shows the status and the person's
 * controls for each state, forwards the buttons, steps aside for screenshots and gestures, and goes away after the task
 * ends. The capsule is also rendered for review in each language (docs/protocol/i18n.md), light and dark: PNGs go to
 * `build/i18n-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class TaskStatusOverlayTest {
    private val context: Context = ApplicationProvider.getApplicationContext()
    private val pressed = mutableListOf<String>()
    private val actions = object : TaskOverlayActions {
        override fun onPause() { val _ = pressed.add("pause") }
        override fun onResume() { val _ = pressed.add("resume") }
        override fun onTakeOver() { val _ = pressed.add("take_over") }
        override fun onHandBack() { val _ = pressed.add("hand_back") }
        override fun onFullScreen() { val _ = pressed.add("full_screen") }
        override fun onStop() { val _ = pressed.add("stop") }
    }

    private fun overlay() = TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false })

    private fun idle() = shadowOf(Looper.getMainLooper()).idle()

    private fun running(step: Int = 4, summary: String = "Searching for the order") =
        OverlayTaskSummary(taskId = "t1", status = "running", step = step, summary = summary)

    private fun TaskOverlayView.press(button: OverlayButton) {
        val view = findViewWithTag<TextView>(button)
        assertNotNull("$button shown", view)
        assertTrue(view.performClick())
    }

    @Test
    fun showsAsTheAccessibilityWindowAndForwardsTheButtons() {
        val overlay = overlay()
        overlay.update(running())
        idle()
        assertTrue(overlay.isShowing)
        val params = overlay.currentParams!!
        assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, params.type)
        assertTrue(params.flags and WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE != 0)
        assertEquals(TaskStatusOverlay.WINDOW_TITLE, params.title)

        val view = overlay.currentView!!
        assertEquals("Running · Step 4", view.titleText.toString())
        assertFalse("starts as a pill", view.isExpanded)

        // Expanded by the person: a click on the header, which is also what TalkBack and switch access send.
        val header = view.getChildAt(0)
        assertTrue(header.hasOnClickListeners())
        assertTrue(header.performClick())
        assertTrue(view.isExpanded)
        assertEquals("Searching for the order", view.summaryText.toString())
        // Labels stay on one line, so three buttons side by side never wrap or clip.
        assertEquals(1, view.findViewWithTag<TextView>(OverlayButton.TakeOver).maxLines)
        view.press(OverlayButton.Pause)
        view.press(OverlayButton.TakeOver)
        view.press(OverlayButton.Stop)
        assertEquals(listOf("pause", "take_over", "stop"), pressed)

        overlay.update(running().copy(status = "paused", paused = true))
        idle()
        assertEquals(listOf(OverlayButton.Resume, OverlayButton.TakeOver, OverlayButton.Stop), view.shownButtons)
        view.press(OverlayButton.Resume)
        assertEquals("resume", pressed.last())
        assertTrue(header.performClick())
        assertFalse("a second click collapses it", view.isExpanded)
        overlay.close()
        idle()
    }

    @Test
    fun opensByItselfWhenThePersonIsNeeded() {
        val overlay = overlay()
        overlay.update(running())
        idle()
        assertFalse(overlay.currentView!!.isExpanded)

        overlay.update(running(summary = "Confirm the payment").copy(status = "waiting_on_phone", waitingOnPhone = true))
        idle()
        val view = overlay.currentView!!
        assertTrue(view.isExpanded)
        assertEquals("Needs you · Step 4", view.titleText.toString())
        assertEquals("Confirm the payment", view.summaryText.toString())
        assertEquals(listOf(OverlayButton.TakeOver, OverlayButton.Stop), view.shownButtons)
        view.press(OverlayButton.TakeOver)

        // Taken over in place: Hand back, Full screen and Stop.
        overlay.update(running(summary = "Confirm the payment").copy(status = "waiting_on_phone", takenOver = true, handoverPhase = HandoverPhase.INLINE))
        idle()
        assertEquals("You have control · Step 4", view.titleText.toString())
        assertEquals(listOf(OverlayButton.HandBack, OverlayButton.FullScreen, OverlayButton.Stop), view.shownButtons)
        view.press(OverlayButton.FullScreen)
        overlay.update(running().copy(status = "waiting_on_phone", takenOver = true, handoverPhase = HandoverPhase.FULLSCREEN))
        idle()
        assertEquals("On full screen · Step 4", view.titleText.toString())
        assertEquals(listOf(OverlayButton.HandBack, OverlayButton.Stop), view.shownButtons)
        view.press(OverlayButton.HandBack)
        assertEquals(listOf("take_over", "full_screen", "hand_back"), pressed)
        overlay.close()
        idle()
    }

    @Test
    fun stepsAsideForScreenshotsAndGestures() = runTest {
        val overlay = overlay()
        overlay.update(running())
        idle()
        val view = overlay.currentView!!

        val seen = TaskStatusOverlay.hidingActive { view.visibility }
        assertEquals(View.INVISIBLE, seen)
        assertEquals(View.VISIBLE, view.visibility)

        val flagsDuring = TaskStatusOverlay.passingTouchesThroughActive { overlay.currentParams!!.flags }
        assertTrue(flagsDuring and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE != 0)
        assertEquals(0, overlay.currentParams!!.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE)

        // Nested: restored only when the outer block ends.
        TaskStatusOverlay.hidingActive {
            TaskStatusOverlay.hidingActive { Unit }
            assertEquals(View.INVISIBLE, view.visibility)
        }
        assertEquals(View.VISIBLE, view.visibility)
        overlay.close()
        idle()
    }

    @Test
    fun aFinishedTaskFadesOutAndIdleRemovesIt() {
        val overlay = overlay()
        overlay.update(running())
        idle()
        overlay.update(running(summary = "Ordered").copy(status = "done", active = false))
        idle()
        assertTrue("still shown right after", overlay.isShowing)
        assertTrue(overlay.currentView!!.shownButtons.isEmpty())
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(TaskStatusOverlay.DISMISS_DELAY_MS + 1_000L))
        assertFalse(overlay.isShowing)

        overlay.update(running())
        idle()
        assertTrue(overlay.isShowing)
        overlay.update(OverlayTaskSummary.Idle)
        idle()
        assertFalse(overlay.isShowing)
        assertNull(overlay.currentParams)
    }

    private fun handedOver() = running(summary = "Confirm the payment")
        .copy(status = "waiting_on_phone", takenOver = true, handoverPhase = HandoverPhase.INLINE)

    private fun recheckAndSettle(overlay: TaskStatusOverlay) {
        overlay.recheckWindow()
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(TaskStatusOverlay.RECHECK_DELAY_MS * 3))
    }

    @Test
    fun putsTheWindowBackWhenAndroidRemovesItDuringAHandover() {
        var shown: Boolean? = true
        val overlay = TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false }, overlayWindowShown = { shown })
        overlay.update(handedOver())
        idle()
        val first = overlay.currentView!!
        recheckAndSettle(overlay)
        assertSame("a window on the list stays", first, overlay.currentView)

        // An accessibility state change removed the window; the app got no callback, only a window list change.
        shown = false
        recheckAndSettle(overlay)
        val second = overlay.currentView!!
        assertNotSame(first, second)
        assertFalse("the old window is gone", first.isAttachedToWindow)
        assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.currentParams!!.type)
        assertEquals("You have control · Step 4", second.titleText.toString())
        assertEquals(listOf(OverlayButton.HandBack, OverlayButton.FullScreen, OverlayButton.Stop), second.shownButtons)
        second.press(OverlayButton.HandBack)
        assertEquals(listOf("hand_back"), pressed)

        // The new window has not shown on the list yet, so its absence proves nothing: no loop of reattaching.
        recheckAndSettle(overlay)
        assertSame(second, overlay.currentView)
        overlay.close()
        idle()
    }

    @Test
    fun aWindowListThatNeverShowsTheWindowOrAMomentaryGapChangesNothing() {
        var shown: Boolean? = false
        val overlay = TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false }, overlayWindowShown = { shown })
        overlay.update(running())
        idle()
        val view = overlay.currentView!!
        repeat(3) { recheckAndSettle(overlay) }
        assertSame(view, overlay.currentView)

        // Seen once, then missing on a single check only (the list lagging behind a screenshot): kept.
        shown = true
        recheckAndSettle(overlay)
        shown = false
        overlay.recheckWindow()
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(TaskStatusOverlay.RECHECK_DELAY_MS + 10))
        shown = true
        recheckAndSettle(overlay)
        assertSame(view, overlay.currentView)

        shown = null
        recheckAndSettle(overlay)
        assertSame("an unreadable list proves nothing", view, overlay.currentView)
        overlay.close()
        idle()
    }

    @Test
    fun notJudgedWhileHiddenForAScreenshot() = runTest {
        var shown: Boolean? = true
        val overlay = TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false }, overlayWindowShown = { shown })
        overlay.update(running())
        idle()
        val view = overlay.currentView!!
        recheckAndSettle(overlay)
        TaskStatusOverlay.hidingActive {
            shown = false
            recheckAndSettle(overlay)
            recheckAndSettle(overlay)
        }
        shown = true
        recheckAndSettle(overlay)
        assertSame(view, overlay.currentView)
        assertEquals(View.VISIBLE, view.visibility)
        overlay.close()
        idle()
    }

    @Test
    fun followsTheAccessibilityServiceWhenItUnbindsAndConnectsAgain() {
        var service: Context? = ContextWrapper(context)
        val overlay = TaskStatusOverlay(context, actions, accessibilityHost = { service }, canDrawOverlays = { true }, overlayWindowShown = { null })
        overlay.update(handedOver())
        idle()
        val onService = overlay.currentView!!
        assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.currentParams!!.type)

        // Unbound: its windows are dead, so the capsule moves to an app overlay ("Display over other apps").
        service = null
        recheckAndSettle(overlay)
        assertFalse(onService.isAttachedToWindow)
        assertEquals(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, overlay.currentParams!!.type)
        assertEquals("You have control · Step 4", overlay.currentView!!.titleText.toString())

        // Connected again (a new service instance): back to the service's window.
        service = ContextWrapper(context)
        recheckAndSettle(overlay)
        assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.currentParams!!.type)
        val reconnected = overlay.currentView!!

        // Another instance without an unbind in between is also a new host.
        service = ContextWrapper(context)
        recheckAndSettle(overlay)
        assertNotSame(reconnected, overlay.currentView)
        assertTrue(overlay.isShowing)
        overlay.close()
        idle()
    }

    @Test
    fun attachesWhenTheServiceConnectsDuringATaskAndNeverAfterItEndsOrCloses() {
        var service: Context? = null
        val overlay = TaskStatusOverlay(context, actions, accessibilityHost = { service }, canDrawOverlays = { false }, overlayWindowShown = { null })
        overlay.update(running())
        idle()
        assertFalse("nowhere to show it yet", overlay.isShowing)
        service = context
        recheckAndSettle(overlay)
        assertTrue(overlay.isShowing)

        overlay.update(OverlayTaskSummary.Idle)
        idle()
        recheckAndSettle(overlay)
        assertFalse("no task, no window", overlay.isShowing)

        overlay.update(running())
        idle()
        overlay.close()
        recheckAndSettle(overlay)
        assertFalse("a closed overlay stays closed", overlay.isShowing)
    }

    @Test
    fun withoutAccessibilityItUsesAnAppOverlayOnlyWhenAllowed() {
        val none = TaskStatusOverlay(context, actions, accessibilityHost = { null }, canDrawOverlays = { false })
        none.update(running())
        idle()
        assertFalse(none.isShowing)
        none.close()

        val app = TaskStatusOverlay(context, actions, accessibilityHost = { null }, canDrawOverlays = { true })
        app.update(running())
        idle()
        assertEquals(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, app.currentParams!!.type)
        app.close()
        idle()
    }

    @Test
    fun presentationRules() {
        val run = running()
        assertEquals(OverlayTone.Running, OverlayPresentation.tone(run))
        assertEquals(OverlayTone.Paused, OverlayPresentation.tone(run.copy(paused = true)))
        assertEquals(OverlayTone.Attention, OverlayPresentation.tone(run.copy(waitingOnPhone = true)))
        assertEquals(OverlayTone.Attention, OverlayPresentation.tone(run.copy(takenOver = true)))
        assertEquals(OverlayTone.Done, OverlayPresentation.tone(run.copy(status = "done", active = false)))
        assertEquals(OverlayTone.Failed, OverlayPresentation.tone(run.copy(status = "cancelled", active = false)))
        assertEquals(listOf(OverlayButton.HandBack, OverlayButton.Stop), OverlayPresentation.buttons(run.copy(takenOver = true)))
        assertEquals(listOf(OverlayButton.TakeOver, OverlayButton.Stop), OverlayPresentation.buttons(run.copy(waitingOnPhone = true)))
        assertEquals(
            listOf(OverlayButton.HandBack, OverlayButton.FullScreen, OverlayButton.Stop),
            OverlayPresentation.buttons(run.copy(takenOver = true, handoverPhase = HandoverPhase.INLINE)),
        )
        assertTrue(OverlayPresentation.buttons(run.copy(active = false)).isEmpty())
        assertFalse(OverlayPresentation.forcesExpanded(run))
        assertTrue(OverlayPresentation.forcesExpanded(run.copy(waitingOnPhone = true)))
    }

    @Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
    @Test fun shotsEnglish() = shots("en")

    @Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-xhdpi")
    @Test fun shotsSimplifiedChinese() = shots("zh")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h900dp-xhdpi")
    @Test fun shotsJapanese() = shots("ja")

    /** Every state side by side on a neutral backdrop, one sheet per language and theme. */
    private fun shots(language: String) {
        for (dark in listOf(false, true)) {
            val config = Configuration(context.resources.configuration).apply {
                setLocale(Locale.forLanguageTag(language))
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    (if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO)
            }
            val themed = context.createConfigurationContext(config)
            val copy = OverlayCopy.fromResources(themed)
            val states = listOf(
                running(step = 4, summary = copy.readingScreen) to false,
                running(step = 4, summary = copy.readingScreen) to true,
                running(step = 5, summary = copy.paused).copy(status = "paused", paused = true) to true,
                running(step = 6, summary = sampleReason(language)).copy(status = "waiting_on_phone", waitingOnPhone = true) to true,
                running(step = 6, summary = copy.takenOver)
                    .copy(status = "waiting_on_phone", takenOver = true, handoverPhase = HandoverPhase.INLINE) to true,
                running(step = 6, summary = copy.fullScreen)
                    .copy(status = "waiting_on_phone", takenOver = true, handoverPhase = HandoverPhase.FULLSCREEN) to true,
                running(step = 9, summary = copy.done).copy(status = "done", active = false) to true,
            )
            val views = states.map { (summary, expanded) ->
                TaskOverlayView(themed, {}, {}, {}).also { v ->
                    v.bind(summary, expanded)
                    v.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
                    v.layout(0, 0, v.measuredWidth, v.measuredHeight)
                }
            }
            val gap = 24
            val width = views.sumOf { it.measuredWidth } + gap * (views.size + 1)
            val height = views.maxOf { it.measuredHeight } + gap * 2
            val sheet = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(sheet)
            canvas.drawColor(if (dark) 0xFF0B0F14.toInt() else 0xFFE9EDF2.toInt())
            var x = gap
            views.forEach { v ->
                val save = canvas.save()
                canvas.translate(x.toFloat(), gap.toFloat())
                v.draw(canvas)
                canvas.restoreToCount(save)
                x += v.measuredWidth + gap
            }
            val dir = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }
            val _ = File(dir, "task-overlay-$language-${if (dark) "dark" else "light"}.png").outputStream().use {
                sheet.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }

    private fun sampleReason(language: String) = when (language) {
        "zh" -> "请在这台手机上确认付款"
        "ja" -> "このスマートフォンで支払いを確認してください"
        else -> "Confirm the payment on this phone"
    }
}
