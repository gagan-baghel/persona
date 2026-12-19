package persona.android.privacy

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import androidx.core.app.NotificationCompat
import dagger.hilt.android.EntryPointAccessors
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.phonetools.control.SafePauseSwitch
import persona.platform.phonetools.control.TcpAdbRestoreOutcome

/**
 * Ongoing notification while Safe Pause is active: reports what was turned off, what remained on and how to handle
 * it, with Restore one tap away so tapping the widget is never a silent failure. After a restore, informs the user if
 * a computer's ADB-over-TCP connection (`adb connect <phone>:5555`) did not come back automatically.
 */
internal object SafePauseNotice {
    private const val CHANNEL = "safe-pause"
    private const val ID = 7302
    private const val PAUSE_ID = 7303
    private const val REQUEST_OPEN = 7304
    private const val REQUEST_RESTORE = 7305

    /** Posts the ongoing pause report, or cancels it when [report] is null (the pause ended). */
    fun showPause(context: Context, report: SafePauseReport?) {
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        if (report == null) {
            manager.cancel(PAUSE_ID)
            return
        }
        channel(context, manager)
        fun names(switches: Set<SafePauseSwitch>) = switches.sortedBy { it.ordinal }
            .joinToString(context.getString(persona.android.R.string.app_safe_pause_list_separator)) {
                context.getString(switchName(it))
            }
        val title = when {
            report.leftOn.isNotEmpty() -> context.getString(persona.android.R.string.app_safe_pause_report_partial_title, report.leftOn.size)
            report.turnedOff.isNotEmpty() -> context.getString(persona.android.R.string.app_safe_pause_report_done_title, report.turnedOff.size)
            else -> context.getString(persona.android.R.string.app_safe_pause_report_nothing_title)
        }
        val lines = buildList {
            if (report.turnedOff.isNotEmpty()) {
                add(context.getString(persona.android.R.string.app_safe_pause_report_turned_off, names(report.turnedOff)))
            }
            if (report.leftOn.isNotEmpty()) {
                add(context.getString(persona.android.R.string.app_safe_pause_report_left_on, names(report.leftOn)))
                add(
                    context.getString(
                        if (report.canWriteSecureSettings) persona.android.R.string.app_safe_pause_report_fix_refused
                        else persona.android.R.string.app_safe_pause_report_fix_grant,
                    ),
                )
            }
            if (report.turnedOff.isEmpty() && report.leftOn.isEmpty()) {
                add(context.getString(persona.android.R.string.app_safe_pause_report_nothing_text))
            }
        }
        val text = lines.joinToString("\n")
        val restore = PendingIntent.getBroadcast(
            context,
            REQUEST_RESTORE,
            Intent(context, SafePauseRestoreReceiver::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val builder = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(persona.core.designsystem.R.drawable.ic_stat)
            .setContentTitle(title)
            .setContentText(lines.first())
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .addAction(0, context.getString(persona.android.R.string.app_safe_pause_restore_action), restore)
        if (report.leftOn.isNotEmpty()) {
            val targetIntent = if (report.leftOn == setOf(SafePauseSwitch.Accessibility)) {
                PrivacySafePauseStore.accessibilitySettingsIntent()
            } else {
                PrivacySafePauseStore.developerOptionsIntent()
            }
            val open = PendingIntent.getActivity(
                context,
                REQUEST_OPEN,
                targetIntent,
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            builder.setContentIntent(open)
        }
        val _ = runCatching { manager.notify(PAUSE_ID, builder.build()) }
    }

    private fun switchName(switch: SafePauseSwitch): Int = when (switch) {
        SafePauseSwitch.Accessibility -> persona.android.R.string.app_safe_pause_switch_accessibility
        SafePauseSwitch.WirelessDebugging -> persona.android.R.string.app_safe_pause_switch_wireless
        SafePauseSwitch.UsbDebugging -> persona.android.R.string.app_safe_pause_switch_usb
        SafePauseSwitch.DeveloperOptions -> persona.android.R.string.app_safe_pause_switch_developer
    }

    private fun channel(context: Context, manager: NotificationManager) {
        manager.createNotificationChannel(
            NotificationChannel(
                CHANNEL,
                context.getString(persona.android.R.string.app_safe_pause_channel),
                NotificationManager.IMPORTANCE_DEFAULT,
            ),
        )
    }

    fun show(context: Context, outcome: TcpAdbRestoreOutcome, port: Int) {
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        if (outcome != TcpAdbRestoreOutcome.ManualRequired) {
            manager.cancel(ID)
            return
        }
        channel(context, manager)
        val text = context.getString(persona.android.R.string.app_safe_pause_tcp_adb_manual_text, port)
        val notification = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(persona.core.designsystem.R.drawable.ic_stat)
            .setContentTitle(context.getString(persona.android.R.string.app_safe_pause_tcp_adb_manual_title))
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setAutoCancel(true)
            .build()
        val _ = runCatching { manager.notify(ID, notification) }
    }
}

/** The pause notification's Restore button: runs the same restore a tap on the widget runs. */
class SafePauseRestoreReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val _ = EntryPointAccessors.fromApplication(context.applicationContext, SafePauseShellReceiver.Deps::class.java)
            .safePause().restore()
    }
}
