package persona.platform.phonetools

import android.Manifest.permission.ACCESS_COARSE_LOCATION
import android.Manifest.permission.ACCESS_FINE_LOCATION
import android.content.Context
import android.content.pm.PackageManager
import android.location.Address
import android.location.Geocoder
import android.location.Location
import android.location.LocationManager
import android.os.Build
import androidx.core.content.ContextCompat
import androidx.core.location.LocationManagerCompat
import androidx.core.os.CancellationSignal
import persona.core.contracts.api.PhoneToolResult
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.serialization.json.*
import java.time.ZoneId
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.resume

/** Where the phone is, or Android refusing to say (see [locationRefused]). */
internal sealed interface LocationFix {
    class Found(val location: Location) : LocationFix
    data object Refused : LocationFix
}

/** phone_location_current, answering as the iOS app's LocationTool does, plus which coordinate system it is in. */
internal class LocationTool(
    private val context: Context,
    /** Test seams: one provider's fresh fix, and the newest fix it still has. Default to the platform. */
    private val freshFix: (suspend (LocationManager, String) -> Location?)? = null,
    private val lastKnownFix: ((LocationManager, String) -> Location?)? = null,
) {
    suspend fun current(): PhoneToolResult {
        val location = when (val fix = fix()) {
            LocationFix.Refused -> return locationRefused(context)
            is LocationFix.Found -> fix.location
        }
        val address = try { geocode(location) }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { buildJsonObject { put("note", "Reverse geocoding failed: ${error.message ?: error.javaClass.simpleName}") } }
        return PhoneToolResult.text(buildJsonObject {
            put("latitude", location.latitude); put("longitude", location.longitude)
            put("accuracy_meters", location.accuracy.toDouble())
            if (location.hasAltitude()) put("altitude_meters", location.altitude)
            put("timestamp", iso(location.time)); put("timezone", ZoneId.systemDefault().id)
            address?.let { put("address", it) }
            put("provider", location.provider.orEmpty())
            put("coordinate_system", if (location.provider == LocationManager.GPS_PROVIDER) "WGS-84" else "provider_defined")
            put("coordinate_note", "GPS 使用 WGS-84；厂商融合或网络定位的坐标系须由地图侧核对，未转换为 GCJ-02。")  // i18n-ignore: tool result for the model
        }.toString())
    }

    /**
     * A fresh fix within 15 seconds, else the newest one any provider still has (phone_location_current, and
     * phone_maps_search_nearby's center). Throws [PhoneToolFailure] when location is off or there is no fix at all.
     */
    @Suppress("MissingPermission") // PhoneToolRegistry checks the location permission before any call gets here.
    suspend fun fix(): LocationFix {
        val manager = context.getSystemService(LocationManager::class.java)
        if (!manager.isLocationEnabled) unavailable("定位服务已关闭 / Location services are turned off on the phone.")  // i18n-ignore: tool result for the model
        val enabled = manager.getProviders(true)
        val providers = listOf("fused", LocationManager.GPS_PROVIDER, LocationManager.NETWORK_PROVIDER).filter { it in enabled }
        // Android throws SecurityException when it refuses location to the caller. That is not "no fix indoors":
        // the answer below says what the user can do instead of waiting out the timeout.
        val refused = AtomicBoolean(false)
        val location = (if (providers.isEmpty()) null else withTimeoutOrNull(FIX_TIMEOUT_MILLIS) {
            coroutineScope {
                val results = Channel<Location?>(providers.size)
                val jobs = providers.map { provider -> launch {
                    val fix = try { if (freshFix != null) freshFix(manager, provider) else locate(manager, provider) }
                    catch (cancelled: CancellationException) { throw cancelled }
                    catch (_: SecurityException) { refused.set(true); null }
                    catch (_: Exception) { null }
                    results.send(fix)
                } }
                try {
                    var fix: Location? = null
                    repeat(providers.size) { if (fix == null) fix = results.receive() }
                    fix
                } finally { jobs.forEach { it.cancel() }; results.close() }
            }
        })
            // No fresh fix in time (indoors): the newest one any provider still has, as the old Android app did.
            ?: enabled.mapNotNull { provider ->
                try { if (lastKnownFix != null) lastKnownFix(manager, provider) else manager.getLastKnownLocation(provider) }
                catch (_: SecurityException) { refused.set(true); null }
                catch (_: Exception) { null }
            }.maxByOrNull { it.time }
            ?: if (refused.get()) return LocationFix.Refused else unavailable("15 秒内没拿到定位 / No location fix within 15 seconds. The phone may be indoors or location services may be off.")  // i18n-ignore: tool result for the model
        return LocationFix.Found(location)
    }

    /** The address in iOS's shape; null when the phone has no geocoder or found nothing there. */
    private suspend fun geocode(location: Location): JsonObject? {
        if (!Geocoder.isPresent()) return null
        val geocoder = Geocoder(context, Locale.getDefault())
        val place = withTimeoutOrNull(GEOCODE_TIMEOUT_MILLIS) {
            if (Build.VERSION.SDK_INT >= 33) suspendCancellableCoroutine<Address?> { continuation ->
                geocoder.getFromLocation(location.latitude, location.longitude, 1, object : Geocoder.GeocodeListener {
                    override fun onGeocode(addresses: MutableList<Address>) {
                        if (continuation.isActive) continuation.resume(addresses.firstOrNull())
                    }
                    override fun onError(errorMessage: String?) {
                        if (continuation.isActive) continuation.resume(null)
                    }
                })
            } else runInterruptible(Dispatchers.IO) {
                @Suppress("DEPRECATION") geocoder.getFromLocation(location.latitude, location.longitude, 1)?.firstOrNull()
            }
        } ?: return null
        return addressJson(place)
    }

    private suspend fun locate(manager: LocationManager, provider: String): Location? = suspendCancellableCoroutine { continuation ->
        val cancellation = CancellationSignal()
        continuation.invokeOnCancellation { cancellation.cancel() }
        @Suppress("MissingPermission")
        LocationManagerCompat.getCurrentLocation(manager, provider, cancellation, context.mainExecutor) { location ->
            if (continuation.isActive) continuation.resume(location)
        }
    }

    private companion object {
        const val FIX_TIMEOUT_MILLIS = 15_000L
        const val GEOCODE_TIMEOUT_MILLIS = 3_000L
    }
}

/**
 * Android refused location to Persona. With a location permission granted that is the current context (Persona
 * not on screen, a while-in-use grant): the model should ask the user to open Persona and retry, as for any
 * foreground-only tool. Without one it is an ordinary permission refusal.
 */
internal fun locationRefused(context: Context): PhoneToolResult {
    val granted = listOf(ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION)
        .any { ContextCompat.checkSelfPermission(context, it) == PackageManager.PERMISSION_GRANTED }
    return if (granted) PhoneToolText.locationRefusedHere() else PhoneToolText.denied(PhoneSource.Location)
}

/** iOS LocationTool's address keys; Chinese addresses read best joined without separators (iOS `formatted`). */
internal fun addressJson(place: Address): JsonObject = buildJsonObject {
    fun opt(key: String, value: String?) { value?.takeIf { it.isNotBlank() }?.let { put(key, it) } }
    opt("name", place.featureName)
    opt("country", place.countryName); opt("province", place.adminArea); opt("city", place.locality)
    opt("district", place.subLocality); opt("street", place.thoroughfare); opt("street_number", place.subThoroughfare)
    opt("postal_code", place.postalCode)
    opt("formatted", formattedAddress(place) ?: place.featureName)
}

/** The geocoder's own one-line address, else the parts joined as iOS `formatted` joins them; null when it has none. */
internal fun formattedAddress(place: Address): String? =
    place.getAddressLine(0)?.takeIf { it.isNotBlank() }
        ?: listOf(place.countryName, place.adminArea, place.locality, place.subLocality, place.thoroughfare, place.subThoroughfare)
            .filterNot { it.isNullOrBlank() }.joinToString("").ifEmpty { null }
