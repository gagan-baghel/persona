package persona.spacepro.voice

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.state.SpatialAppController

/**
 * Asks for the microphone once, then hands the answer back to the voice orb and closes. The orb's volumetric window
 * is not an Activity that can show the system permission prompt itself.
 */
class VoicePermissionActivity : Activity() {
    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(SpatialLocale.wrapBaseContext(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val requestId = intent?.getLongExtra(EXTRA_PERMISSION_REQUEST_ID, 0L)?.takeIf { it > 0L }
        if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            SpatialAppController.shared.onVoicePermissionResult(applicationContext, granted = true, requestId = requestId)
            finish()
            return
        }
        if (savedInstanceState == null) {
            requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQUEST_CODE)
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != REQUEST_CODE) return
        val requestId = intent?.getLongExtra(EXTRA_PERMISSION_REQUEST_ID, 0L)?.takeIf { it > 0L }
        val granted = grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED
        SpatialAppController.shared.onVoicePermissionResult(applicationContext, granted, requestId = requestId)
        finish()
    }

    companion object {
        private const val REQUEST_CODE = 0x5650
        private const val EXTRA_PERMISSION_REQUEST_ID = "persona.spacepro.EXTRA_PERMISSION_REQUEST_ID"

        fun launch(context: Context, requestId: Long = 0L) {
            context.startActivity(
                Intent(context, VoicePermissionActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    .apply {
                        if (requestId > 0L) putExtra(EXTRA_PERMISSION_REQUEST_ID, requestId)
                    },
            )
        }
    }
}
