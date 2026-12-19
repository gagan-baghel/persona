package persona.spatialcockpit.app

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator

/**
 * Asks for the microphone once, then finishes. Spatial windows are not activities, so they cannot show the system
 * permission prompt themselves; the voice controller opens this when the permission is missing.
 */
class MicrophonePermissionActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            finish()
            return
        }
        if (savedInstanceState == null) requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQUEST_CODE)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQUEST_CODE) {
            val granted = grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED
            CockpitCoordinator.instance.onMicrophonePermissionResult(granted)
        }
        finish()
    }

    companion object {
        private const val REQUEST_CODE = 41

        fun launch(context: Context) {
            runCatching {
                context.startActivity(
                    Intent(context, MicrophonePermissionActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                )
            }
        }
    }
}
