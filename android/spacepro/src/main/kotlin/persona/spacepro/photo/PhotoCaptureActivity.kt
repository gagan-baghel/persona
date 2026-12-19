package persona.spacepro.photo

import android.Manifest
import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Bundle
import android.provider.MediaStore
import android.provider.Settings
import androidx.core.content.FileProvider
import persona.core.contracts.SessionKey
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.state.SpatialAppController
import java.io.File

/**
 * Takes one photo for a conversation through the system camera (`ACTION_IMAGE_CAPTURE`), then closes. Spatial
 * windows are not Activities, so like [persona.spacepro.voice.VoicePermissionActivity] this translucent Activity
 * asks for the camera and hosts the capture. Every way it can fail is reported back as a [PhotoFailure]: no camera
 * apps can use, no system camera app, camera access refused, cancelled (silent), or a capture that produced nothing.
 * Whether PICO OS ships a camera app that answers this intent is unverified; on a headset without one the
 * composer says so and points to the phone.
 */
class PhotoCaptureActivity : Activity() {
    private var captureFile: File? = null
    private var reported = false
    private var rationaleBeforeAsking = false

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(SpatialLocale.wrapBaseContext(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val key = sessionKey()
        val photoId = intent.getStringExtra(EXTRA_PHOTO_ID)
        if (key == null || photoId.isNullOrBlank()) {
            finish()
            return
        }
        savedInstanceState?.getString(STATE_CAPTURE_PATH)?.let { captureFile = File(it) }
        rationaleBeforeAsking = savedInstanceState?.getBoolean(STATE_RATIONALE_BEFORE) ?: false
        if (savedInstanceState != null) return
        when {
            !packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) -> report(PhotoFailure.NoCamera)
            captureIntent().resolveActivity(packageManager) == null -> report(PhotoFailure.NoCameraApp)
            // The app declares CAMERA (QR pairing), so Android refuses to hand the capture intent over until it is granted.
            checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED -> {
                // Read before asking: afterwards a refusal in a real prompt looks the same as "Don't ask again".
                rationaleBeforeAsking = shouldShowRequestPermissionRationale(Manifest.permission.CAMERA)
                requestPermissions(arrayOf(Manifest.permission.CAMERA), REQUEST_PERMISSION)
            }
            else -> startCapture()
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        captureFile?.let { outState.putString(STATE_CAPTURE_PATH, it.absolutePath) }
        outState.putBoolean(STATE_RATIONALE_BEFORE, rationaleBeforeAsking)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != REQUEST_PERMISSION) return
        if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED) {
            startCapture()
            return
        }
        // "Don't ask again": Android answers at once without a prompt. Only a retry the user asked for opens the
        // app's settings page, and only when access was blocked before this request, never right after a refusal.
        val opensSettings = CameraPermissionPolicy.opensSettings(
            retryAskedForSettings = intent.getBooleanExtra(EXTRA_OPEN_SETTINGS_IF_BLOCKED, false),
            rationaleBeforeAsking = rationaleBeforeAsking,
            rationaleAfterAnswer = shouldShowRequestPermissionRationale(Manifest.permission.CAMERA),
            answered = grantResults.isNotEmpty(),
        )
        if (opensSettings) openAppSettings()
        report(PhotoFailure.PermissionDenied)
    }

    @Deprecated("Platform Activity result API; the module has no androidx.activity dependency.")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        @Suppress("DEPRECATION")
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != REQUEST_CAPTURE) return
        val file = captureFile
        val key = sessionKey()
        val photoId = intent.getStringExtra(EXTRA_PHOTO_ID)
        when {
            key == null || photoId.isNullOrBlank() -> deleteCapture()
            resultCode == RESULT_OK && file != null && file.length() > 0L -> {
                reported = true
                SpatialAppController.shared.onPhotoCaptured(key, photoId, file)
            }
            resultCode == RESULT_CANCELED -> {
                deleteCapture()
                report(PhotoFailure.Cancelled)
            }
            else -> {
                deleteCapture()
                report(PhotoFailure.CaptureFailed)
            }
        }
        finish()
    }

    override fun onDestroy() {
        // Closed by the system before an answer (for example the window was dismissed): the tile must not wait forever.
        if (isFinishing && !reported && !isChangingConfigurations) {
            deleteCapture()
            report(PhotoFailure.Cancelled)
        }
        super.onDestroy()
    }

    private fun startCapture() {
        val directory = File(cacheDir, CAPTURE_DIRECTORY)
        if (!directory.isDirectory && !directory.mkdirs()) {
            report(PhotoFailure.CaptureFailed)
            return
        }
        val file = File(directory, "camera-${intent.getStringExtra(EXTRA_PHOTO_ID)}.jpg")
        captureFile = file
        val uri: Uri = try {
            FileProvider.getUriForFile(this, "$packageName$AUTHORITY_SUFFIX", file)
        } catch (_: IllegalArgumentException) {
            report(PhotoFailure.CaptureFailed)
            return
        }
        val capture = captureIntent()
            .putExtra(MediaStore.EXTRA_OUTPUT, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
        try {
            @Suppress("DEPRECATION")
            startActivityForResult(capture, REQUEST_CAPTURE)
        } catch (_: ActivityNotFoundException) {
            deleteCapture()
            report(PhotoFailure.NoCameraApp)
        } catch (_: SecurityException) {
            deleteCapture()
            report(PhotoFailure.CaptureFailed)
        }
    }

    private fun openAppSettings() {
        try {
            startActivity(
                Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        } catch (_: ActivityNotFoundException) {
            // No settings page to open: the composer's words already say where to allow the camera.
        }
    }

    private fun captureIntent(): Intent = Intent(MediaStore.ACTION_IMAGE_CAPTURE)

    private fun sessionKey(): SessionKey? {
        val machineId = intent.getStringExtra(EXTRA_MACHINE_ID)
        val sessionId = intent.getStringExtra(EXTRA_SESSION_ID)
        if (machineId.isNullOrBlank() || sessionId.isNullOrBlank()) return null
        return SessionKey(machineId, sessionId)
    }

    private fun deleteCapture() {
        val file = captureFile ?: return
        if (file.exists() && !file.delete()) file.deleteOnExit()
    }

    /** Reports [reason] once and closes. */
    private fun report(reason: PhotoFailure) {
        if (reported) return
        reported = true
        val key = sessionKey()
        val photoId = intent.getStringExtra(EXTRA_PHOTO_ID)
        if (key != null && !photoId.isNullOrBlank()) {
            SpatialAppController.shared.onPhotoCaptureFailed(key, photoId, reason)
        }
        if (!isFinishing) finish()
    }

    companion object {
        private const val REQUEST_PERMISSION = 0x5043
        private const val REQUEST_CAPTURE = 0x5044
        private const val EXTRA_MACHINE_ID = "session_machine_id"
        private const val EXTRA_SESSION_ID = "session_id"
        private const val EXTRA_PHOTO_ID = "photo_id"
        private const val EXTRA_OPEN_SETTINGS_IF_BLOCKED = "open_settings_if_blocked"
        private const val STATE_CAPTURE_PATH = "capture_path"
        private const val STATE_RATIONALE_BEFORE = "rationale_before"

        /** Under `cacheDir`; must match `res/xml/spacepro_file_paths.xml`. */
        const val CAPTURE_DIRECTORY = "photo-captures"

        /** The FileProvider authority after the package name; unique to this app (the phone uses `.chat.files`). */
        const val AUTHORITY_SUFFIX = ".spacepro.files"

        fun launch(context: Context, sessionKey: SessionKey, photoId: String, openSettingsIfBlocked: Boolean = false) {
            context.startActivity(
                Intent(context, PhotoCaptureActivity::class.java)
                    .putExtra(EXTRA_MACHINE_ID, sessionKey.machineId)
                    .putExtra(EXTRA_SESSION_ID, sessionKey.sessionId)
                    .putExtra(EXTRA_PHOTO_ID, photoId)
                    .putExtra(EXTRA_OPEN_SETTINGS_IF_BLOCKED, openSettingsIfBlocked)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        }
    }
}
