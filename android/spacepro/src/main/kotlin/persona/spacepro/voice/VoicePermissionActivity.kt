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
        if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            SpatialAppController.shared.onVoicePermissionResult(applicationContext, granted = true)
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
        val granted = grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED
        SpatialAppController.shared.onVoicePermissionResult(applicationContext, granted)
        finish()
    }

    companion object {
        private const val REQUEST_CODE = 0x5650

        fun launch(context: Context) {
            context.startActivity(
                Intent(context, VoicePermissionActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        }
    }
}
