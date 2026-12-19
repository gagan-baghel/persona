package persona.platform.phonetools

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.location.Address
import android.location.Geocoder
import android.location.Location
import android.location.LocationManager
import android.net.Uri
import android.os.Build
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runInterruptible
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import persona.core.contracts.api.PhoneToolResult
import java.io.IOException
import java.util.Locale
import kotlin.coroutines.resume
import kotlin.math.asin
import kotlin.math.cos
import kotlin.math.roundToLong
import kotlin.math.sin
import kotlin.math.sqrt

/**
 * phone_location_search, phone_maps_search_nearby and phone_maps_navigate, answering as the iOS app's LocationTool and
 * MapsTool do. Android gives apps no place search like Apple Maps', so places come from the phone's geocoder (by name or
 * address). Directions open in the maps app and the user starts them there: the tool says it opened Maps, never that
 * Persona navigates, and it never starts turn-by-turn navigation itself.
 */
internal class MapsTool(
    private val context: Context,
    /** Test seams: the geocoder's places for a name, where the phone last was, and a current fix. Default to the platform. */
    private val geocode: (suspend (String, Int, Bounds?) -> List<Address>)? = null,
    private val lastKnown: (() -> Location?)? = null,
    private val currentFix: (suspend () -> LocationFix)? = null,
) {
    /** A search area: south-west and north-east corners in degrees. */
    data class Bounds(val south: Double, val west: Double, val north: Double, val east: Double) {
        companion object {
            /** The square around [latitude], [longitude] that holds the circle of [meters]. */
            fun around(latitude: Double, longitude: Double, meters: Double): Bounds {
                val dLat = Math.toDegrees(meters / EARTH_RADIUS_METERS)
                val dLng = Math.toDegrees(meters / (EARTH_RADIUS_METERS * cos(Math.toRadians(latitude)).coerceAtLeast(0.01)))
                return Bounds((latitude - dLat).coerceAtLeast(-90.0), (longitude - dLng).coerceAtLeast(-180.0),
                    (latitude + dLat).coerceAtMost(90.0), (longitude + dLng).coerceAtMost(180.0))
            }
        }
    }

    /** phone_location_search: the geocoder's candidates for a name or address, nearest to the phone first when known. */
    suspend fun search(args: JsonObject): PhoneToolResult {
        val query = args.text("query") ?: invalid("query is required")
        val limit = args.int("limit", 5, 1, 10)
        val here = whereLast()
        val places = find(query, limit, null)
            .let { found -> if (here == null) found else found.sortedBy { distanceMeters(here.latitude, here.longitude, it.latitude, it.longitude) } }
        if (places.isEmpty()) invalid("no place found for \"$query\"")
        return PhoneToolResult.text(buildJsonObject {
            put("count", places.size)
            put("places", buildJsonArray { places.forEach { add(placeJson(it)) } })
        }.toString())
    }

    /**
     * phone_maps_search_nearby: places for [args]' query around the coordinates given or the phone's current fix, nearest
     * first. A current fix needs Persona on screen ([foreground]), as phone_location_current does.
     */
    suspend fun searchNearby(args: JsonObject, foreground: Boolean): PhoneToolResult {
        val query = args.text("query") ?: invalid("query is required")
        val radius = args.int("radius_meters", 1500, 100, 50_000)
        val limit = args.int("limit", 8, 1, 20)
        val givenLatitude = args.double("latitude")
        val givenLongitude = args.double("longitude")
        val center: Pair<Double, Double>
        val from: String
        if (givenLatitude != null && givenLongitude != null) {
            if (givenLatitude !in -90.0..90.0 || givenLongitude !in -180.0..180.0) {
                invalid("latitude (-90…90) and longitude (-180…180) must be in range")
            }
            center = givenLatitude to givenLongitude
            from = "given"
        } else {
            if (!foreground) return PhoneToolText.needsForeground()
            val location = when (val fix = currentFix?.invoke() ?: LocationTool(context).fix()) {
                LocationFix.Refused -> return locationRefused(context)
                is LocationFix.Found -> fix.location
            }
            center = location.latitude to location.longitude
            from = "current_location"
        }
        val found = find(query, NEARBY_CANDIDATES, Bounds.around(center.first, center.second, radius.toDouble()))
        if (found.isEmpty()) unavailable(
            "安卓的地理编码没找到“$query” / Android's geocoder found nothing for \"$query\" there. It looks places up by " +  // i18n-ignore: tool result for the model
                "name or address, so a kind of place (a cafe, a pharmacy) often finds nothing: say so instead of guessing.",
        )
        val nearest = found
            .map { it to distanceMeters(center.first, center.second, it.latitude, it.longitude) }
            .filter { it.second <= radius * 1.5 }
            .sortedBy { it.second }
            .take(limit)
        return PhoneToolResult.text(buildJsonObject {
            put("query", query)
            putJsonObject("center") {
                put("latitude", center.first); put("longitude", center.second); put("from", from)
            }
            put("radius_meters", radius)
            put("count", nearest.size)
            put("places", buildJsonArray {
                nearest.forEach { (place, distance) ->
                    add(placeJson(place) {
                        put("distance_meters", distance.roundToLong())
                        place.phone?.takeIf { it.isNotBlank() }?.let { put("phone", it) }
                        place.url?.takeIf { it.isNotBlank() }?.let { put("url", it) }
                    })
                }
            })
            put("source", "Android Geocoder (the phone's geocoding service)")
            put("note", "Opening hours and categories are not available from Android's geocoder to apps. It finds places " +
                "by name or address, so places of a kind (a cafe, a pharmacy) may be missing.")
        }.toString())
    }

    /**
     * phone_maps_navigate: directions in Google Maps with the transport mode when it is installed, else the place in
     * whichever app opens a geo: link (that link carries no mode). Persona must be on screen: the caller checks.
     */
    fun navigate(args: JsonObject): PhoneToolResult {
        val destination = Destination.parse(args)
        val packages = context.packageManager
        val directions = Intent(Intent.ACTION_VIEW, destination.directionsUri())
            .setPackage(GOOGLE_MAPS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val pin = Intent(Intent.ACTION_VIEW, destination.geoUri()).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val (intent, modeApplied) = when {
            directions.resolveActivity(packages) != null -> directions to true
            pin.resolveActivity(packages) != null -> pin to false
            else -> return mapsFailure()
        }
        try {
            context.startActivity(intent)
        } catch (_: ActivityNotFoundException) {
            return mapsFailure()
        } catch (_: SecurityException) {
            return mapsFailure()
        }
        return PhoneToolResult.text(buildJsonObject {
            put("opened", "maps")
            destination.name?.let { put("destination", it) }
            put("latitude", destination.latitude); put("longitude", destination.longitude)
            put("mode", destination.mode)
            put("mode_applied", modeApplied)
            put("note", if (modeApplied) {
                "Directions are open in the maps app; navigation runs there, not in Persona, and starts only when the " +
                    "user taps Start."
            } else {
                "The maps app shows the destination; navigation runs there, not in Persona. Android's map link carries " +
                    "no transport mode, so the user picks driving, walking or transit there."
            })
        }.toString())
    }

    private fun mapsFailure() = PhoneToolText.unavailable(
        "安卓未能打开地图，什么也没打开 / Android could not open a maps app. Install or enable a maps app and try again; nothing was opened.",  // i18n-ignore: tool result for the model
    )

    private fun placeJson(place: Address, more: JsonObjectBuilder.() -> Unit = {}) = buildJsonObject {
        placeName(place)?.let { put("name", it) }
        formattedAddress(place)?.let { put("address", it) }
        put("latitude", place.latitude); put("longitude", place.longitude)
        more()
    }

    /** At most [max] places with coordinates for [query], in the geocoder's order. */
    private suspend fun find(query: String, max: Int, bounds: Bounds?): List<Address> =
        (geocode?.invoke(query, max, bounds) ?: platformGeocode(query, max, bounds))
            .filter { it.hasLatitude() && it.hasLongitude() }

    private suspend fun platformGeocode(query: String, max: Int, bounds: Bounds?): List<Address> {
        if (!Geocoder.isPresent()) unavailable(
            "这台手机没有地理编码服务 / This phone has no geocoding service (it usually comes with Google Play services), so it cannot look places up.",  // i18n-ignore: tool result for the model
        )
        val geocoder = Geocoder(context, Locale.getDefault())
        val answer: Result<List<Address>>? = try {
            withTimeoutOrNull(SEARCH_TIMEOUT_MILLIS) {
                if (Build.VERSION.SDK_INT >= 33) suspendCancellableCoroutine { continuation ->
                    val listener = object : Geocoder.GeocodeListener {
                        override fun onGeocode(addresses: MutableList<Address>) {
                            if (continuation.isActive) continuation.resume(Result.success(addresses.toList()))
                        }
                        override fun onError(errorMessage: String?) {
                            if (continuation.isActive) continuation.resume(Result.failure(IOException(errorMessage ?: "geocoder error")))
                        }
                    }
                    if (bounds == null) geocoder.getFromLocationName(query, max, listener)
                    else geocoder.getFromLocationName(query, max, bounds.south, bounds.west, bounds.north, bounds.east, listener)
                } else runInterruptible(Dispatchers.IO) {
                    @Suppress("DEPRECATION")
                    Result.success(
                        (if (bounds == null) geocoder.getFromLocationName(query, max)
                        else geocoder.getFromLocationName(query, max, bounds.south, bounds.west, bounds.north, bounds.east)).orEmpty(),
                    )
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: IOException) {
            Result.failure(error)
        }
        if (answer == null) unavailable("安卓的地理编码 10 秒内没有回答 / Android's geocoder did not answer within 10 seconds.")  // i18n-ignore: tool result for the model
        return answer.getOrElse { error ->
            unavailable("安卓的地理编码没能完成搜索 / Android's geocoder could not search: ${error.message ?: error.javaClass.simpleName}")  // i18n-ignore: tool result for the model
        }
    }

    /** The newest fix any provider still has, without waiting for a new one; null when there is none or it is refused. */
    @Suppress("MissingPermission") // PhoneToolRegistry checks the location permission before any call gets here.
    private fun whereLast(): Location? {
        lastKnown?.let { return it() }
        val manager = context.getSystemService(LocationManager::class.java) ?: return null
        return try {
            manager.getProviders(true).mapNotNull { provider ->
                try { manager.getLastKnownLocation(provider) } catch (_: SecurityException) { null }
            }.maxByOrNull { it.time }
        } catch (_: SecurityException) {
            null
        }
    }

    companion object {
        const val GOOGLE_MAPS = "com.google.android.apps.maps"
        private const val NEARBY_CANDIDATES = 20
        private const val SEARCH_TIMEOUT_MILLIS = 10_000L
        private const val EARTH_RADIUS_METERS = 6_371_008.8

        /** Great-circle distance in meters (haversine on the mean Earth radius). */
        fun distanceMeters(lat1: Double, lng1: Double, lat2: Double, lng2: Double): Double {
            val dLat = Math.toRadians(lat2 - lat1)
            val dLng = Math.toRadians(lng2 - lng1)
            val a = sin(dLat / 2) * sin(dLat / 2) +
                cos(Math.toRadians(lat1)) * cos(Math.toRadians(lat2)) * sin(dLng / 2) * sin(dLng / 2)
            return 2 * EARTH_RADIUS_METERS * asin(sqrt(a.coerceIn(0.0, 1.0)))
        }

        /** The place's own name; null when the geocoder only has a house number or the address line for it. */
        internal fun placeName(place: Address): String? = place.featureName?.trim()
            ?.takeIf { it.isNotEmpty() && it != place.subThoroughfare && it != place.getAddressLine(0) }
    }
}

/** A destination handed to the maps app (iOS MapsTool.Destination). */
internal data class Destination(val latitude: Double, val longitude: Double, val name: String?, val mode: String) {
    /** Google Maps' documented directions link: it opens the route preview, and only the user's Start navigates. */
    fun directionsUri(): Uri = Uri.Builder().scheme("https").authority("www.google.com").path("/maps/dir/")
        .appendQueryParameter("api", "1")
        .appendQueryParameter("destination", "${coordinate(latitude)},${coordinate(longitude)}")
        .appendQueryParameter("travelmode", mode)
        .build()

    /** A geo: link any maps app opens, with the name as the pin's label. */
    fun geoUri(): Uri {
        val point = "${coordinate(latitude)},${coordinate(longitude)}"
        val label = name?.let { "(${Uri.encode(it)})" }.orEmpty()
        return Uri.parse("geo:$point?q=$point$label")
    }

    companion object {
        private val modes = listOf("driving", "walking", "transit")

        fun parse(args: JsonObject): Destination {
            val latitude = args.double("latitude")?.takeIf { it in -90.0..90.0 }
            val longitude = args.double("longitude")?.takeIf { it in -180.0..180.0 }
            if (latitude == null || longitude == null) invalid("latitude (-90…90) and longitude (-180…180) are required")
            val mode = args.text("mode") ?: "driving"
            if (mode !in modes) invalid("mode must be driving, walking or transit")
            return Destination(latitude, longitude, args.text("name"), mode)
        }

        /** Seven decimals (about a centimeter), never in exponent notation. */
        private fun coordinate(degrees: Double) =
            String.format(Locale.ROOT, "%.7f", degrees).trimEnd('0').trimEnd('.')
    }
}

/** A finite number, or a string holding one, as iOS JSONValue.double reads it; null otherwise. */
internal fun JsonObject.double(key: String): Double? {
    val value = get(key) as? JsonPrimitive ?: return null
    val number = if (value.isString) value.content.trim().toDoubleOrNull() else value.doubleOrNull
    return number?.takeIf { it.isFinite() }
}
