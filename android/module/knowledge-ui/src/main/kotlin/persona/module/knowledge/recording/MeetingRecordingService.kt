package persona.module.knowledge.recording

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import persona.module.knowledge.R

/**
 * Foreground microphone service (`FOREGROUND_SERVICE_MICROPHONE`) keeping phone meeting recording alive
 * across screen lock and app backgrounding (#4051).
 *
 * - Guards Android 14+ `startForeground(..., FOREGROUND_SERVICE_TYPE_MICROPHONE)` against missing `RECORD_AUDIO`
 *   permission, [SecurityException], and [IllegalStateException] (`ForegroundServiceStartNotAllowedException`).
 * - Displays an ongoing notification with live elapsed duration, sync progress, a tap action opening
 *   `persona://kb/recordings`, and a one-tap Stop action that cleanly stops capture and finishes upload.
 */
class MeetingRecordingService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                MeetingRecorderRuntime.controller(this).stopRecording()
                stopForegroundAndSelf()
                return START_NOT_STICKY
            }
            ACTION_STOP_SERVICE -> {
                stopForegroundAndSelf()
                return START_NOT_STICKY
            }
            else -> {
                if (!hasRecordAudioPermission(this)) {
                    MeetingRecorderRuntime.controller(this).reportPermissionDenied()
                    stopSelf()
                    return START_NOT_STICKY
                }
                ensureChannel(this)
                val state = MeetingRecorderRuntime.controller(this).state.value
                val notification = buildNotification(this, state)
                val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
                } else {
                    0
                }
                val promoted = startForegroundSafely(
                    startBlock = { ServiceCompat.startForeground(this, NOTIFICATION_ID, notification, type) },
                    onRejected = {
                        val controller = MeetingRecorderRuntime.controller(this)
                        if (controller.state.value.phase == MeetingRecordingPhase.Recording) {
                            controller.stopRecording(alertAfterStop = MeetingRecordingAlert.CaptureFailed)
                        } else {
                            controller.reportCaptureFailed()
                        }
                        stopSelf()
                    },
                )
                if (!promoted) return START_NOT_STICKY
                return START_NOT_STICKY
            }
        }
    }

    override fun onDestroy() {
        try {
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        } catch (_: Throwable) {}
        val state = MeetingRecorderRuntime.currentStateOrIdle()
        if (state.phase == MeetingRecordingPhase.Recording) {
            MeetingRecorderRuntime.controller(this).stopRecording()
        }
        super.onDestroy()
    }

    private fun stopForegroundAndSelf() {
        try {
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        } catch (_: Throwable) {}
        stopSelf()
    }

    companion object {
        const val CHANNEL_ID = "persona_meeting_recording"
        const val NOTIFICATION_ID = 4051
        const val ACTION_START = "persona.module.knowledge.recording.ACTION_START"
        const val ACTION_STOP = "persona.module.knowledge.recording.ACTION_STOP"
        const val ACTION_STOP_SERVICE = "persona.module.knowledge.recording.ACTION_STOP_SERVICE"
        const val RECORDINGS_DEEP_LINK = "persona://kb/recordings"

        internal fun hasRecordAudioPermission(context: Context): Boolean =
            ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

        /**
         * Safely invokes `ServiceCompat.startForeground`, catching Android 14+ [SecurityException]
         * and [IllegalStateException] (`ForegroundServiceStartNotAllowedException`) without crashing the process.
         */
        internal fun startForegroundSafely(
            startBlock: () -> Unit,
            onRejected: (Throwable) -> Unit,
        ): Boolean = try {
            startBlock()
            true
        } catch (error: SecurityException) {
            onRejected(error)
            false
        } catch (error: IllegalStateException) {
            onRejected(error)
            false
        }

        internal fun ensureChannel(context: Context) {
            val manager = context.getSystemService(NotificationManager::class.java) ?: return
            val existing = manager.getNotificationChannel(CHANNEL_ID)
            if (existing != null) return
            val channel = NotificationChannel(
                CHANNEL_ID,
                context.getString(R.string.knowledge_ui_record_channel_name),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                description = context.getString(R.string.knowledge_ui_record_channel_description)
                setShowBadge(false)
            }
            manager.createNotificationChannel(channel)
        }

        internal fun updateNotification(context: Context, state: MeetingRecordingUiState) {
            if (!state.isRecording) return
            ensureChannel(context)
            try {
                NotificationManagerCompat.from(context).notify(NOTIFICATION_ID, buildNotification(context, state))
            } catch (_: Throwable) {}
        }

        internal fun openRecordingsIntent(context: Context): Intent =
            Intent(Intent.ACTION_VIEW, Uri.parse(RECORDINGS_DEEP_LINK)).apply {
                setPackage(context.packageName)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            }

        internal fun buildNotification(context: Context, state: MeetingRecordingUiState): Notification {
            val openPending = PendingIntent.getActivity(
                context,
                1,
                openRecordingsIntent(context),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val stopIntent = Intent(context, MeetingRecordingService::class.java).apply {
                action = ACTION_STOP
            }
            val stopPending = PendingIntent.getService(
                context,
                2,
                stopIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val title = state.title.ifBlank { context.getString(R.string.knowledge_ui_record_notification_title) }
            val elapsed = formatElapsedClock(state.elapsedSeconds)
            val syncSummary = notificationSyncText(context, state)
            val contentText = context.getString(R.string.knowledge_ui_record_notification_text, elapsed, syncSummary)

            return NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_meeting_record_tile)
                .setContentTitle(title)
                .setContentText(contentText)
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .setCategory(NotificationCompat.CATEGORY_SERVICE)
                .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
                .setContentIntent(openPending)
                .addAction(
                    0,
                    context.getString(R.string.knowledge_ui_record_stop),
                    stopPending,
                )
                .build()
        }

        private fun notificationSyncText(context: Context, state: MeetingRecordingUiState): String = when (state.syncStatus) {
            RecordingSyncStatus.Uploading -> context.getString(
                R.string.knowledge_ui_record_sync_uploading,
                state.uploadedSegmentCount,
                maxOf(state.finalizedSegmentCount, 1),
            )
            RecordingSyncStatus.Synced -> if (state.uploadedSegmentCount > 0) {
                context.getString(R.string.knowledge_ui_record_sync_uploaded, state.uploadedSegmentCount)
            } else {
                context.getString(R.string.knowledge_ui_record_live_status)
            }
            RecordingSyncStatus.WaitingRetry -> context.getString(
                R.string.knowledge_ui_record_sync_waiting,
                state.finalizedSegmentCount,
            )
            RecordingSyncStatus.Paused -> when (state.pauseReason) {
                RecordingSyncPauseReason.KbDisabled -> context.getString(R.string.knowledge_ui_record_sync_paused_disabled)
                RecordingSyncPauseReason.KbReadOnly -> context.getString(R.string.knowledge_ui_record_sync_paused_readonly)
                else -> context.getString(R.string.knowledge_ui_record_sync_paused_auth)
            }
            RecordingSyncStatus.HubTranscriptionUnavailable -> context.getString(R.string.knowledge_ui_record_sync_hub_unavailable)
            RecordingSyncStatus.Starting -> context.getString(R.string.knowledge_ui_record_sync_starting)
            else -> context.getString(R.string.knowledge_ui_record_live_status)
        }
    }
}
