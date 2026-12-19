package persona.spacepro.platform

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.os.Bundle
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.pico.spatial.ui.platform.stub.SpatialLaunchActivity
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.pairing.SpaceProPasswordLogin
import persona.spacepro.state.SpatialAppController
import java.io.File
import java.io.IOException
import java.lang.ref.WeakReference

class LaunchActivity : SpatialLaunchActivity() {
    private val backInvokedCallback = OnBackInvokedCallback {
        if (!SpatialAppController.shared.handleBackNavigation()) {
            moveTaskToBack(true)
        }
    }

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(SpatialLocale.wrapBaseContext(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        synchronized(activityLock) {
            currentActivityRef = WeakReference(this)
        }
        onBackInvokedDispatcher.registerOnBackInvokedCallback(
            OnBackInvokedDispatcher.PRIORITY_DEFAULT,
            backInvokedCallback,
        )
        dispatchIncoming(intent)
    }

    override fun onResume() {
        super.onResume()
        synchronized(activityLock) {
            currentActivityRef = WeakReference(this)
        }
    }

    override fun onDestroy() {
        val _ = runCatching { onBackInvokedDispatcher.unregisterOnBackInvokedCallback(backInvokedCallback) }
        synchronized(activityLock) {
            if (currentActivityRef.get() === this) {
                currentActivityRef = WeakReference(null)
            }
        }
        super.onDestroy()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        dispatchIncoming(intent)
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode in REQ_RECORD_AUDIO_BASE until (REQ_RECORD_AUDIO_BASE + REQ_RECORD_AUDIO_SLOTS)) {
            val requestId = synchronized(activityLock) {
                pendingRecordAudioRequestIds.remove(requestCode)
            }
            val granted = grantResults.isNotEmpty() && grantResults[0] == PackageManager.PERMISSION_GRANTED
            SpatialAppController.shared.onRecordAudioPermissionResult(applicationContext, granted, requestId)
        }
    }

    private fun dispatchIncoming(intent: Intent?) {
        if (intent == null) return
        if (intent.action == ACTION_IMPORT_PAIRING) {
            consumeLocalPairingRequest(intent)
            return
        }
        val dataUri = intent.data
        // Complete RFC 7636 PKCE OPAQUE password login callback without logging or replaying the code.
        if (dataUri != null && dataUri.scheme.equals("persona", ignoreCase = true) && dataUri.host.equals("password-login", ignoreCase = true)) {
            SpaceProPasswordLogin.complete(dataUri)
            intent.data = null
            return
        }

        // Public links use the same confirmation path as a QR scan.
        val pairUriExtra = intent.getStringExtra(EXTRA_PAIR_URI)?.takeIf(String::isNotBlank)
        val deepLinkPairUri = dataUri
            ?.takeIf { it.scheme.equals("persona", ignoreCase = true) && it.host.equals("pair", ignoreCase = true) }
            ?.toString()
        val rawPairUri = pairUriExtra ?: deepLinkPairUri
        if (rawPairUri != null) {
            intent.data = null
            intent.removeExtra(EXTRA_PAIR_URI)
            intent.removeExtra(EXTRA_AUTO_PAIR)
            SpatialAppController.shared.onQrPairingScanned(applicationContext, rawPairUri)
            return
        }

        val command = PicoOsHooks.resolveIntent(intent) ?: return
        SpatialAppController.shared.handleIncomingCommand(applicationContext, command)
    }

    private fun consumeLocalPairingRequest(intent: Intent) {
        val requestId = intent.getStringExtra(EXTRA_PAIR_REQUEST) ?: return
        intent.removeExtra(EXTRA_PAIR_REQUEST)
        if ((applicationInfo.flags and ApplicationInfo.FLAG_DEBUGGABLE) == 0 || !REQUEST_ID.matches(requestId)) return
        val handoff = File(cacheDir, "spacepro-pair-$requestId")
        val link = try {
            if (handoff.length() !in 1L..16384L) return
            handoff.readText(Charsets.UTF_8)
        } catch (_: IOException) {
            return
        } finally {
            handoff.delete()
        }
        val parsed = PairingInputParser.parse(link) ?: return
        if (!PairingInputParser.isSilentAutoPairAllowed(parsed, explicitAutoPair = true)) return
        SpatialAppController.shared.pairFromPrivateHandoff(applicationContext, link)
        // The hub redeems the pairing code asynchronously after the activity accepts it.
        try {
            File(cacheDir, "spacepro-pair-$requestId.accepted").writeText("")
        } catch (_: IOException) {
            // Without a receipt the host reports the handoff as unconfirmed.
        }
    }

    companion object {
        private const val ACTION_IMPORT_PAIRING = "persona.spacepro.action.IMPORT_PAIRING"
        private const val EXTRA_PAIR_REQUEST = "persona.spacepro.EXTRA_PAIR_REQUEST"
        private val REQUEST_ID = Regex("[a-f0-9]{32}")
        const val EXTRA_AUTO_PAIR = "persona.spacepro.EXTRA_AUTO_PAIR"
        const val EXTRA_PAIR_URI = "persona.spacepro.EXTRA_PAIR_URI"
        private const val REQ_RECORD_AUDIO_BASE = 4201
        private const val REQ_RECORD_AUDIO_SLOTS = 512

        private val activityLock = Any()
        private var currentActivityRef: WeakReference<LaunchActivity> = WeakReference(null)
        private var nextRecordAudioSlot = 0
        private val pendingRecordAudioRequestIds = mutableMapOf<Int, Long>()

        /** Requests runtime `RECORD_AUDIO` from the active `LaunchActivity` when available. */
        fun requestRecordAudioPermission(context: Context, requestId: Long = 0L): Boolean {
            if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
                return true
            }
            val (activity, requestCode) = synchronized(activityLock) {
                val act = currentActivityRef.get() ?: return false
                if (act.isFinishing || act.isDestroyed) return false
                val code = REQ_RECORD_AUDIO_BASE + (nextRecordAudioSlot % REQ_RECORD_AUDIO_SLOTS)
                nextRecordAudioSlot += 1
                if (requestId > 0L) {
                    pendingRecordAudioRequestIds[code] = requestId
                } else {
                    pendingRecordAudioRequestIds.remove(code)
                }
                act to code
            }
            activity.runOnUiThread {
                ActivityCompat.requestPermissions(
                    activity,
                    arrayOf(Manifest.permission.RECORD_AUDIO),
                    requestCode,
                )
            }
            return true
        }
    }
}
