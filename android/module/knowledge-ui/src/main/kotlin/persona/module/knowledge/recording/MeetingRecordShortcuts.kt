package persona.module.knowledge.recording

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.core.content.pm.ShortcutInfoCompat
import androidx.core.content.pm.ShortcutManagerCompat
import androidx.core.graphics.drawable.IconCompat
import persona.module.knowledge.R

/**
 * Lightweight launcher trampoline for the dynamic "Record" home-screen shortcut (#4051).
 * Lives inside `:module:knowledge-ui` so `:app` never references module classes and core-only builds stay unaffected.
 * Strictly validates [MeetingRecordShortcuts.ACTION_RECORD_MEETING] so external apps cannot trigger recording with
 * arbitrary or malformed intents.
 */
class MeetingRecordLaunchActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (!isAuthorizedLaunchIntent(intent)) {
            finish()
            return
        }
        if (!MeetingRecorderRuntime.currentStateOrIdle().isRecording) {
            MeetingRecordIntentBus.requestStart()
        }
        try {
            startActivity(MeetingRecordingService.openRecordingsIntent(this))
        } catch (_: Throwable) {}
        finish()
    }

    companion object {
        internal fun isAuthorizedLaunchIntent(intent: Intent?): Boolean =
            intent?.action == MeetingRecordShortcuts.ACTION_RECORD_MEETING
    }
}

/**
 * Dynamically publishes or removes the "Record" launcher shortcut via [ShortcutManagerCompat]
 * (`docs/apple/recording.md` "Meeting recordings").
 */
internal object MeetingRecordShortcuts {
    const val SHORTCUT_ID = "meeting-record"
    const val ACTION_RECORD_MEETING = "persona.module.knowledge.recording.ACTION_RECORD_MEETING"

    fun sync(context: Context, enabled: Boolean) {
        val app = context.applicationContext
        try {
            if (!enabled) {
                ShortcutManagerCompat.removeDynamicShortcuts(app, listOf(SHORTCUT_ID))
                return
            }
            val intent = Intent(app, MeetingRecordLaunchActivity::class.java).apply {
                action = ACTION_RECORD_MEETING
            }
            val shortcut = ShortcutInfoCompat.Builder(app, SHORTCUT_ID)
                .setShortLabel(app.getString(R.string.knowledge_ui_record_action))
                .setLongLabel(app.getString(R.string.knowledge_ui_record_shortcut_long))
                .setIcon(IconCompat.createWithResource(app, R.drawable.ic_meeting_record_tile))
                .setIntent(intent)
                .setRank(3)
                .build()
            ShortcutManagerCompat.pushDynamicShortcut(app, shortcut)
        } catch (_: Throwable) {}
    }
}
