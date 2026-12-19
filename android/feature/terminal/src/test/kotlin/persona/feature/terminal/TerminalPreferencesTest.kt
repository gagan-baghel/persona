package persona.feature.terminal

import android.content.Context
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.designsystem.AppStyleStore

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class TerminalPreferencesTest {
    @Test fun terminalReadsTheSameDevicePreferenceAsLabs() {
        val context = RuntimeEnvironment.getApplication()
        val styleStore = AppStyleStore(context)
        val preferences = SharedTerminalPreferences(context, styleStore)
        assertFalse(preferences.nativeVtEnabled)
        styleStore.setTerminalNativeVt(true)
        assertTrue(preferences.nativeVtEnabled)
        assertTrue(SharedTerminalPreferences(context, AppStyleStore(context)).nativeVtEnabled)
        assertFalse(SharedTerminalPreferences(context, null).nativeVtEnabled)
        assertFalse(MemoryTerminalPreferences().nativeVtEnabled)
        styleStore.setTerminalNativeVt(false)
        assertFalse(preferences.nativeVtEnabled)
        assertFalse(SharedTerminalPreferences(context, AppStyleStore(context)).nativeVtEnabled)
    }

    @Test fun sharedTerminalPreferencesPersistOptionsAndFallbackSafely() {
        val context = RuntimeEnvironment.getApplication()
        val rawPrefs = context.getSharedPreferences("persona-terminal", Context.MODE_PRIVATE)
        rawPrefs.edit().clear().commit()

        val prefs = SharedTerminalPreferences(context, null)
        // Backward-compatible defaults when unset.
        assertEquals(TerminalThemeMode.Dark, prefs.themeMode)
        assertEquals(TerminalCursorStyle.Block, prefs.cursorStyle)
        assertFalse(prefs.cursorBlink)
        assertTrue(prefs.mouseReporting)
        assertNull(prefs.savedCommands)

        // Persist values and verify a fresh instance reads them back.
        prefs.themeMode = TerminalThemeMode.Light
        prefs.cursorStyle = TerminalCursorStyle.Underline
        prefs.cursorBlink = true
        prefs.mouseReporting = false
        prefs.savedCommands = listOf("git status", "htop")

        val reloaded = SharedTerminalPreferences(context, null)
        assertEquals(TerminalThemeMode.Light, reloaded.themeMode)
        assertEquals(TerminalCursorStyle.Underline, reloaded.cursorStyle)
        assertTrue(reloaded.cursorBlink)
        assertFalse(reloaded.mouseReporting)
        assertEquals(listOf("git status", "htop"), reloaded.savedCommands)

        // Reset savedCommands removes the key so defaults return.
        reloaded.savedCommands = null
        assertNull(SharedTerminalPreferences(context, null).savedCommands)

        // Corrupted preference types safely fall back to defaults without crashing.
        rawPrefs.edit()
            .putInt("theme_mode", 42)
            .putInt("cursor_style", 99)
            .putString("cursor_blink", "not-a-bool")
            .putString("mouse_reporting", "not-a-bool")
            .commit()
        val safe = SharedTerminalPreferences(context, null)
        assertEquals(TerminalThemeMode.Dark, safe.themeMode)
        assertEquals(TerminalCursorStyle.Block, safe.cursorStyle)
        assertFalse(safe.cursorBlink)
        assertTrue(safe.mouseReporting)
    }
}
