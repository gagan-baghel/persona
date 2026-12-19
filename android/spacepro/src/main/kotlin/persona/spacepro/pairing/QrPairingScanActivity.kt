package persona.spacepro.pairing

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.view.KeyEvent
import android.view.View
import android.widget.Button
import android.widget.TextView
import com.google.zxing.client.android.Intents
import com.journeyapps.barcodescanner.CaptureManager
import com.journeyapps.barcodescanner.DecoratedBarcodeView
import persona.spacepro.R
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.state.SpatialAppController

/**
 * Headset camera QR scanner for PICO Space Pro.
 * Space Pro exposes camera access with macro autofocus, enabling direct QR pairing inside the headset.
 */
class QrPairingScanActivity : Activity() {
    private lateinit var capture: CaptureManager
    private lateinit var scannerView: DecoratedBarcodeView

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(SpatialLocale.wrapBaseContext(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.spacepro_qr_scan)

        scannerView = findViewById(R.id.spacepro_zxing_scanner)
        capture = object : CaptureManager(this, scannerView) {
            override fun returnResult(rawResult: com.journeyapps.barcodescanner.BarcodeResult) {
                val scanned = rawResult.text?.trim().orEmpty()
                if (scanned.isNotEmpty()) {
                    SpatialAppController.shared.onQrPairingScanned(applicationContext, scanned)
                }
                super.returnResult(rawResult)
            }

            override fun displayFrameworkBugMessageAndExit(message: String) {
                showCameraUnavailable()
            }
        }

        val scanIntent = Intent(intent).apply {
            action = Intents.Scan.ACTION
            putExtra(Intents.Scan.MODE, Intents.Scan.QR_CODE_MODE)
            putExtra(Intents.Scan.BEEP_ENABLED, false)
            putExtra(Intents.Scan.ORIENTATION_LOCKED, false)
        }
        capture.initializeFromIntent(scanIntent, savedInstanceState)
        capture.decode()

        findViewById<Button>(R.id.spacepro_qr_manual).setOnClickListener {
            SpatialAppController.shared.openManualPairingSettings()
            finish()
        }
        findViewById<Button>(R.id.spacepro_qr_close).setOnClickListener {
            finish()
        }
    }

    override fun onResume() {
        super.onResume()
        capture.onResume()
    }

    override fun onPause() {
        super.onPause()
        capture.onPause()
    }

    override fun onDestroy() {
        super.onDestroy()
        capture.onDestroy()
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        capture.onSaveInstanceState(outState)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean =
        scannerView.onKeyDown(keyCode, event) || super.onKeyDown(keyCode, event)

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        if (requestCode == CaptureManager.getCameraPermissionReqCode() &&
            grantResults.firstOrNull() != PackageManager.PERMISSION_GRANTED
        ) {
            showCameraUnavailable()
            return
        }
        capture.onRequestPermissionsResult(requestCode, permissions, grantResults)
    }

    private fun showCameraUnavailable() {
        findViewById<TextView>(R.id.spacepro_qr_error).visibility = View.VISIBLE
    }

    companion object {
        fun launch(context: Context) {
            val intent = Intent(context, QrPairingScanActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            context.startActivity(intent)
        }
    }
}
