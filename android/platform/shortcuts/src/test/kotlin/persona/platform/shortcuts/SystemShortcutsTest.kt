package persona.platform.shortcuts

import android.appwidget.AppWidgetManager
import android.content.Context
import android.content.Intent
import android.content.pm.ShortcutManager
import android.service.quicksettings.TileService
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class SystemShortcutsTest {
    private val context: Context = ApplicationProvider.getApplicationContext()

    @Test fun publishingWithoutSessionsKeepsOnlyTheEstablishedLauncherCommands() {
        val manager = context.getSystemService(ShortcutManager::class.java)
        ShortcutPublisher.publishFixed(context)
        ShortcutPublisher.publishRecent(context, emptyList())
        assertEquals(listOf("ask", "approve", "new-todo"), manager.dynamicShortcuts.sortedBy { it.rank }.map { it.id })
        assertTrue(manager.pinnedShortcuts.isEmpty())
    }

    @Test fun onlyTheExistingWidgetsAndSystemBoundTileAreOfferedByDefault() {
        val pm = context.packageManager
        val widgets = Intent(AppWidgetManager.ACTION_APPWIDGET_UPDATE).setPackage(context.packageName)
        assertEquals(setOf(
            PersonaWidgetReceiver::class.java.name, MainChatWidgetReceiver::class.java.name,
            AskPersonaWidgetReceiver::class.java.name, SafePauseWidgetReceiver::class.java.name,
        ), pm.queryBroadcastReceivers(widgets, 0).map { it.activityInfo.name }.toSet())
        val tiles = Intent(TileService.ACTION_QS_TILE).setPackage(context.packageName)
        val tile = pm.queryIntentServices(tiles, 0).single().serviceInfo
        assertEquals(PersonaTileService::class.java.name, tile.name)
        assertEquals(android.Manifest.permission.BIND_QUICK_SETTINGS_TILE, tile.permission)
    }
}
