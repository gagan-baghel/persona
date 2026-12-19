package persona.module.knowledge.recording

import android.app.PendingIntent
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import persona.module.knowledge.R

/**
 * Quick Settings tile for one-tap phone meeting recording (#4051).
 *
 * - Reflects active recording state (`STATE_ACTIVE` with elapsed time while recording, `STATE_INACTIVE` when idle).
 * - Tapping when idle opens `persona://kb/recordings` and triggers recording start (checking microphone permission safely).
 * - Tapping while recording returns straight to the live recording view.
 */
class MeetingRecordTileService : TileService() {

    override fun onStartListening() {
        super.onStartListening()
        syncTile()
    }

    override fun onClick() {
        super.onClick()
        val state = MeetingRecorderRuntime.currentStateOrIdle()
        val openAction = Runnable {
            if (!state.isRecording) {
                MeetingRecordIntentBus.requestStart()
            }
            val intent = MeetingRecordingService.openRecordingsIntent(this)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                val pending = PendingIntent.getActivity(
                    this,
                    REQUEST_CODE_TILE,
                    intent,
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
                )
                startActivityAndCollapse(pending)
            } else {
                @Suppress("DEPRECATION")
                startActivityAndCollapse(intent)
            }
        }
        if (isLocked) {
            unlockAndRun(openAction)
        } else {
            openAction.run()
        }
    }

    internal fun syncTile() {
        val tile = qsTile ?: return
        val state = MeetingRecorderRuntime.currentStateOrIdle()
        applyTileState(this, tile, state)
        tile.updateTile()
    }

    companion object {
        private const val REQUEST_CODE_TILE = 4052

        internal fun applyTileState(context: android.content.Context, tile: Tile, state: MeetingRecordingUiState) {
            tile.label = context.getString(R.string.knowledge_ui_record_action)
            if (state.isRecording) {
                tile.state = Tile.STATE_ACTIVE
                tile.subtitle = context.getString(
                    R.string.knowledge_ui_record_tile_active,
                    formatElapsedClock(state.elapsedSeconds),
                )
            } else {
                tile.state = Tile.STATE_INACTIVE
                tile.subtitle = context.getString(R.string.knowledge_ui_record_tile_idle)
            }
        }
    }
}
