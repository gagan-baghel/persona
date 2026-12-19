package persona.android.privacy

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.platform.phonetools.control.SafePauseController

/**
 * Safe pause for ADB automation, the same pause and restore a widget tap runs. Only the shell user and the system
 * hold `android.permission.DUMP`, which the manifest requires of the sender, so no third-party app can trigger it:
 *
 * `adb shell am broadcast -n <package>/persona.android.privacy.SafePauseShellReceiver
 *  [--es command pause|restore] [--ei restore_after_seconds N]`
 *
 * A pause turns off USB debugging and with it ADB, so a computer cannot send the restore: `restore_after_seconds`
 * (10 to 3600), with or without a command, arms what a tap does after that long (restore, when still paused), and a
 * pause that follows keeps it.
 */
class SafePauseShellReceiver : BroadcastReceiver() {
    @EntryPoint
    @InstallIn(SingletonComponent::class)
    interface Deps {
        fun safePause(): SafePauseController
    }

    override fun onReceive(context: Context, intent: Intent) {
        val controller = EntryPointAccessors.fromApplication(context.applicationContext, Deps::class.java).safePause()
        val seconds = intent.getIntExtra(EXTRA_RESTORE_AFTER_SECONDS, 0)
        if (seconds in MIN_RESTORE_AFTER_SECONDS..MAX_RESTORE_AFTER_SECONDS) {
            (controller as? SafePauseControllerImpl)?.scheduleRestore(seconds * 1_000L)
        }
        when (intent.getStringExtra(EXTRA_COMMAND)) {
            COMMAND_PAUSE -> {
                val _ = controller.pause()
            }
            COMMAND_RESTORE -> {
                val _ = controller.restore()
            }
        }
    }

    companion object {
        const val EXTRA_COMMAND = "command"
        const val EXTRA_RESTORE_AFTER_SECONDS = "restore_after_seconds"
        const val COMMAND_PAUSE = "pause"
        const val COMMAND_RESTORE = "restore"
        private const val MIN_RESTORE_AFTER_SECONDS = 10
        private const val MAX_RESTORE_AFTER_SECONDS = 3_600
    }
}
