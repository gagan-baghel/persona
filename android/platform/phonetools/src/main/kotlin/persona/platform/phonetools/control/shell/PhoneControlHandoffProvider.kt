package persona.platform.phonetools.control.shell

import android.content.ContentProvider
import android.content.ContentValues
import android.database.Cursor
import android.net.Uri
import android.os.Binder
import android.os.Bundle
import androidx.annotation.Keep
import persona.platform.phonetools.control.PhoneControlGateState

/**
 * Exported ContentProvider gated by `android.permission.INTERACT_ACROSS_USERS_FULL`
 * (held by shell uid 2000, never by ordinary apps). Routes verified attach calls to
 * [PrivilegedShellHub] only while the optional privileged shell gate is active.
 */
@Keep
class PhoneControlHandoffProvider : ContentProvider() {
    override fun onCreate(): Boolean = true

    override fun call(method: String, arg: String?, extras: Bundle?): Bundle? {
        if (method != ShellHandoff.METHOD_ATTACH) return null
        val ctx = context ?: return null
        val manager = PrivilegedShellRegistry.peek()
        if (!PhoneControlGateState.isPrivilegedShellActive() && (manager == null || !manager.isActive)) {
            return Bundle().apply {
                putBoolean(ShellHandoff.KEY_ACCEPTED, false)
                putString(ShellHandoff.KEY_REASON, ShellHandoff.Reject.GateDisabled.name)
            }
        }
        return (manager ?: PrivilegedShellRegistry.get(ctx)).hub.offer(
            extras = extras,
            callingUid = Binder.getCallingUid(),
            callingPid = Binder.getCallingPid(),
        )
    }

    override fun query(
        uri: Uri,
        projection: Array<out String>?,
        selection: String?,
        selectionArgs: Array<out String>?,
        sortOrder: String?,
    ): Cursor? = null

    override fun getType(uri: Uri): String? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int = 0
}
