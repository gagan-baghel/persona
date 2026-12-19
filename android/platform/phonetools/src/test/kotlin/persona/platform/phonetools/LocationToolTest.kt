package persona.platform.phonetools

import android.Manifest.permission.ACCESS_COARSE_LOCATION
import android.Manifest.permission.ACCESS_FINE_LOCATION
import android.app.Application
import android.location.LocationManager
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.PhoneToolResult

/**
 * #26114: when Android refuses location to Persona (SecurityException), phone_location_current says why at once
 * instead of waiting out the 15-second fix timeout and blaming the signal indoors.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class LocationToolTest {
    private val app: Application = ApplicationProvider.getApplicationContext()

    private fun text(result: PhoneToolResult) = ((result.content.single() as JsonObject).getValue("text") as JsonPrimitive).content

    @Before fun locationOn() {
        val manager = shadowOf(app.getSystemService(LocationManager::class.java))
        manager.setLocationEnabled(true)
        manager.setProviderEnabled(LocationManager.GPS_PROVIDER, true)
        manager.setProviderEnabled(LocationManager.NETWORK_PROVIDER, true)
    }

    private fun refusingTool() = LocationTool(app,
        freshFix = { _, _ -> throw SecurityException("not allowed in this context") },
        lastKnownFix = { _, _ -> throw SecurityException("not allowed in this context") })

    @Test fun aRefusalWithThePermissionGrantedAsksToOpenPersona() = runTest {
        shadowOf(app).grantPermissions(ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION)

        val result = refusingTool().current()

        assertTrue(result.isError)
        assertTrue(text(result), text(result).contains("open Persona, then retry"))
        assertEquals("answered at once, not after the fix timeout", 0L, testScheduler.currentTime)
    }

    @Test fun aRefusalWithoutThePermissionIsAPermissionDenial() = runTest {
        shadowOf(app).denyPermissions(ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION)

        val result = refusingTool().current()

        assertTrue(result.isError)
        assertTrue(text(result), text(result).startsWith("没有权限：位置"))  // i18n-ignore: tool result for the model
    }

    @Test fun noFixWithoutARefusalStillReportsTheTimeout() = runTest {
        shadowOf(app).grantPermissions(ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION)
        val tool = LocationTool(app, freshFix = { _, _ -> null }, lastKnownFix = { _, _ -> null })

        try {
            tool.current()
            fail("expected the no-fix failure")
        } catch (failure: PhoneToolFailure) {
            assertTrue(failure.message.orEmpty().contains("No location fix within 15 seconds"))
        }
    }
}
