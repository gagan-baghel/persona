package persona.platform.shortcuts

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.core.designsystem.AppStyle
import persona.platform.phonetools.control.SafePauseController
import persona.platform.phonetools.control.SafePauseStatus
import persona.platform.phonetools.control.SafePauseSwitch
import persona.platform.phonetools.control.SafePauseTapAction

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseWidgetTest {

    private class FakeSafePauseController(initial: SafePauseStatus) : SafePauseController {
        private val state = MutableStateFlow(initial)
        override val status: StateFlow<SafePauseStatus> = state
        var pauseCalls = 0
        var restoreCalls = 0
        var refreshCalls = 0

        override fun refresh(): SafePauseStatus {
            refreshCalls += 1
            return state.value
        }

        override fun pause(): SafePauseStatus {
            pauseCalls += 1
            val next = state.value.copy(
                paused = true,
                pausedAtMillis = 5_000L,
                phoneControlAccessibilityEnabled = false,
                capsuleKeeperAccessibilityEnabled = false,
            )
            state.value = next
            return next
        }

        override fun clearPauseState(): SafePauseStatus {
            val next = state.value.copy(paused = false, pausedAtMillis = 0L)
            state.value = next
            return next
        }

        override fun restore(): SafePauseStatus {
            restoreCalls += 1
            return clearPauseState()
        }
    }

    @Test
    fun receiverIsRegisteredWithAppWidgetProviderMetadataAndNoSafePauseTileExists() {
        val receiver = SafePauseWidgetReceiver()
        assertTrue(receiver.glanceAppWidget is SafePauseWidget)

        val context: Context = ApplicationProvider.getApplicationContext()
        val info = context.packageManager.getReceiverInfo(
            ComponentName(context, SafePauseWidgetReceiver::class.java),
            PackageManager.GET_META_DATA,
        )
        assertTrue(info.exported)
        assertNotNull(info.metaData)
        assertEquals(R.xml.safe_pause_widget_info, info.metaData.getInt("android.appwidget.provider"))

        val tileResult = runCatching {
            context.packageManager.getServiceInfo(
                ComponentName(context.packageName, "persona.platform.shortcuts.SafePauseTileService"),
                0,
            )
        }
        assertTrue("SafePause must remain widget-only without a Quick Settings tile", tileResult.isFailure)
    }

    @Test
    fun presentationHasTwoStatesAndATapAlwaysPausesUnlessPaused() {
        for (status in listOf(
            SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = true),
            SafePauseStatus(paused = false),
        )) {
            val normal = resolveSafePauseWidgetPresentation(status)
            assertEquals(SafePauseWidgetVisualState.Normal, normal.visualState)
            assertEquals(SafePauseTapAction.Pause, normal.action)
            assertEquals(R.string.shortcuts_safe_pause_widget_label, normal.titleRes)
            assertEquals(R.string.shortcuts_safe_pause_widget_subtitle_normal, normal.subtitleRes)
            assertFalse(normal.highlighted)
        }

        for (status in listOf(
            SafePauseStatus(paused = true),
            SafePauseStatus(paused = true, phoneControlAccessibilityEnabled = true),
        )) {
            val paused = resolveSafePauseWidgetPresentation(status)
            assertEquals(SafePauseWidgetVisualState.Paused, paused.visualState)
            assertEquals(SafePauseTapAction.Restore, paused.action)
            assertEquals(R.string.shortcuts_safe_pause_widget_paused_title, paused.titleRes)
            assertEquals(R.string.shortcuts_safe_pause_widget_paused_subtitle, paused.subtitleRes)
            assertTrue(paused.highlighted)
        }

        val partial = resolveSafePauseWidgetPresentation(
            SafePauseStatus(paused = true, switchesLeftOn = setOf(SafePauseSwitch.DeveloperOptions)),
        )
        assertEquals(R.string.shortcuts_safe_pause_widget_paused_partial, partial.subtitleRes)
    }

    @Test
    fun eachStateHasItsOwnIconShortWordAndActionLabel() {
        val normal = resolveSafePauseWidgetPresentation(SafePauseStatus(phoneControlAccessibilityEnabled = true))
        val paused = resolveSafePauseWidgetPresentation(SafePauseStatus(paused = true))

        assertEquals(R.drawable.ic_widget_safe_pause, normal.iconRes)
        assertEquals(R.drawable.ic_widget_safe_paused, paused.iconRes)
        assertEquals(R.string.shortcuts_safe_pause_widget_action_pause, normal.actionLabelRes)
        assertEquals(R.string.shortcuts_safe_pause_widget_action_restore, paused.actionLabelRes)
        assertEquals(R.string.shortcuts_safe_pause_widget_normal_short, normal.shortTitleRes)
        assertEquals(R.string.shortcuts_safe_pause_widget_paused_short, paused.shortTitleRes)
    }

    @Test
    fun layoutModesAdaptToCellGeometryAndFontScale() {
        assertEquals(SafePauseWidgetLayoutMode.Compact1x1, resolveSafePauseWidgetLayoutMode(56f, 56f))
        assertEquals(SafePauseWidgetLayoutMode.Wide2x1, resolveSafePauseWidgetLayoutMode(160f, 60f))
        assertEquals(SafePauseWidgetLayoutMode.Stacked, resolveSafePauseWidgetLayoutMode(150f, 150f))

        assertFalse(safePauseWidgetShowsChip(160f, fontScale = 1f))
        assertTrue(safePauseWidgetShowsChip(240f, fontScale = 1f))
        assertFalse(safePauseWidgetShowsChip(240f, fontScale = 1.3f))
    }

    @Test
    fun widgetColorsDistinguishNormalAndPausedAcrossAllStyles() {
        for (style in AppStyle.entries) {
            val look = WidgetLook.of(style)
            val normal = SafePauseWidgetColors.of(look, SafePauseWidgetVisualState.Normal)
            val paused = SafePauseWidgetColors.of(look, SafePauseWidgetVisualState.Paused)
            assertNotEquals(normal.surface, paused.surface)
            assertNotEquals(normal.title, paused.title)
        }
    }

    @Test
    fun widgetTapTogglesPauseAndRestoreAndRefreshesWidget() = runTest {
        val controller = FakeSafePauseController(SafePauseStatus(paused = false))
        var refreshes = 0

        val firstAction = handleSafePauseWidgetTap(controller) { refreshes += 1 }
        assertEquals(SafePauseTapAction.Pause, firstAction)
        assertEquals(1, controller.pauseCalls)
        assertEquals(0, controller.restoreCalls)
        assertTrue(controller.status.value.paused)
        assertEquals(1, refreshes)

        val secondAction = handleSafePauseWidgetTap(controller) { refreshes += 1 }
        assertEquals(SafePauseTapAction.Restore, secondAction)
        assertEquals(1, controller.pauseCalls)
        assertEquals(1, controller.restoreCalls)
        assertFalse(controller.status.value.paused)
        assertEquals(2, refreshes)
    }

    @Test
    fun refreshNoOpsWhenNoWidgetIsPlaced() = runTest {
        val context: Context = ApplicationProvider.getApplicationContext()
        var updates = 0

        SafePauseWidget.refreshDataInternal(
            context = context,
            hasPlaced = { false },
            updateAll = { updates += 1 },
        )
        SafePauseWidget.refreshAppearanceInternal(
            context = context,
            hasPlaced = { false },
            updateAll = { updates += 1 },
        )
        assertEquals(0, updates)

        SafePauseWidget.refreshDataInternal(
            context = context,
            hasPlaced = { true },
            updateAll = { updates += 1 },
        )
        assertEquals(1, updates)
    }
}
