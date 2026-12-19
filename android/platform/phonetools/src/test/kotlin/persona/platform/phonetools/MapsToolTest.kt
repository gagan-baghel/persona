package persona.platform.phonetools

import android.Manifest.permission.ACCESS_COARSE_LOCATION
import android.Manifest.permission.ACCESS_FINE_LOCATION
import android.app.Application
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.ResolveInfo
import android.location.Address
import android.location.Location
import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.double
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.PhoneToolCall
import persona.core.contracts.api.PhoneToolResult
import java.util.Locale

/**
 * Android's maps tools (#4050): places come from the phone's geocoder, sorted and trimmed as iOS's MapKit answers are,
 * and directions open in the maps app, where the user starts them. Nothing here starts navigation.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class MapsToolTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val application: Application get() = ApplicationProvider.getApplicationContext()

    private fun text(result: PhoneToolResult) = result.content.single().jsonObject.getValue("text").jsonPrimitive.content
    private fun body(result: PhoneToolResult): JsonObject = Json.parseToJsonElement(text(result)).jsonObject

    private fun place(
        name: String?, latitude: Double?, longitude: Double?, line: String? = null, number: String? = null,
        phone: String? = null, url: String? = null,
    ) = Address(Locale.ROOT).apply {
        featureName = name
        if (latitude != null) this.latitude = latitude
        if (longitude != null) this.longitude = longitude
        if (line != null) setAddressLine(0, line)
        subThoroughfare = number
        this.phone = phone
        this.url = url
    }

    private fun here(latitude: Double, longitude: Double) = Location("test").apply {
        this.latitude = latitude; this.longitude = longitude
    }

    private inline fun expectFailure(kind: PhoneToolFailure.Kind, block: () -> Unit): String {
        try {
            block()
        } catch (failure: PhoneToolFailure) {
            assertEquals(failure.message, kind, failure.kind)
            return failure.message.orEmpty()
        }
        fail("expected a $kind failure")
        error("unreachable")
    }

    // phone_location_search

    @Test fun placeSearchListsTheGeocodersCandidatesNearestToThePhoneFirst() = runTest {
        val asked = mutableListOf<Triple<String, Int, MapsTool.Bounds?>>()
        val tool = MapsTool(context, geocode = { query, max, bounds ->
            asked += Triple(query, max, bounds)
            listOf(
                place("Far Tower", 40.05, 116.0, line = "1 Far Road"),
                place("No coordinates", null, null),
                place("Near Hall", 40.001, 116.0, line = "2 Near Road"),
            )
        }, lastKnown = { here(40.0, 116.0) })

        val result = tool.search(buildJsonObject { put("query", " hall "); put("limit", 99) })

        assertFalse(text(result), result.isError)
        // Trimmed query, limit clamped to iOS's 10, and no area: the geocoder's own candidates, as MapKit's.
        assertEquals(listOf(Triple("hall", 10, null)), asked)
        val body = body(result)
        assertEquals(2, body.getValue("count").jsonPrimitive.int)
        val places = body.getValue("places").jsonArray.map { it.jsonObject }
        assertEquals(listOf("Near Hall", "Far Tower"), places.map { it.getValue("name").jsonPrimitive.content })
        assertEquals("2 Near Road", places[0].getValue("address").jsonPrimitive.content)
        assertEquals(40.001, places[0].getValue("latitude").jsonPrimitive.double, 0.0)
        assertEquals(116.0, places[0].getValue("longitude").jsonPrimitive.double, 0.0)
        assertEquals(setOf("name", "address", "latitude", "longitude"), places[0].keys)
        assertEquals(setOf("count", "places"), body.keys)
    }

    @Test fun placeSearchWithoutAKnownLocationKeepsTheGeocodersOrderAndDefaultLimit() = runTest {
        var limit = 0
        val tool = MapsTool(context, geocode = { _, max, _ ->
            limit = max
            listOf(place("First", 41.0, 117.0), place("Second", 40.0, 116.0))
        }, lastKnown = { null })

        val places = body(tool.search(buildJsonObject { put("query", "station") })).getValue("places").jsonArray
        assertEquals(5, limit)
        assertEquals(listOf("First", "Second"), places.map { it.jsonObject.getValue("name").jsonPrimitive.content })
    }

    @Test fun placeSearchNeedsAQueryAndSaysWhenNothingIsFound() = runTest {
        val tool = MapsTool(context, geocode = { _, _, _ -> emptyList() }, lastKnown = { null })
        assertEquals("query is required", expectFailure(PhoneToolFailure.Kind.InvalidArgument) {
            tool.search(buildJsonObject { put("query", "  ") })
        })
        assertEquals("no place found for \"nowhere\"", expectFailure(PhoneToolFailure.Kind.InvalidArgument) {
            tool.search(buildJsonObject { put("query", "nowhere") })
        })
    }

    @Test fun aHouseNumberIsNoPlaceName() {
        assertNull(MapsTool.placeName(place("12", 40.0, 116.0, line = "12 Main Street", number = "12")))
        assertNull(MapsTool.placeName(place("12 Main Street", 40.0, 116.0, line = "12 Main Street")))
        assertEquals("City Library", MapsTool.placeName(place(" City Library ", 40.0, 116.0, line = "3 Main Street")))
    }

    // phone_maps_search_nearby

    @Test fun nearbySearchAroundGivenCoordinatesKeepsWhatIsInReachNearestFirst() = runTest {
        var area: MapsTool.Bounds? = null
        var fixes = 0
        val tool = MapsTool(context, geocode = { _, max, bounds ->
            assertEquals(20, max)
            area = bounds
            listOf(
                place("Corner Cafe", 40.004, 116.0, line = "4 Side Street", phone = "+1 555 0100", url = "https://cafe.example"),
                place("Next Door Cafe", 40.001, 116.0),
                // 2.2 km away: past one and a half times the 1 km radius, as iOS drops it.
                place("Far Cafe", 40.02, 116.0),
            )
        }, currentFix = { fixes++; LocationFix.Refused })

        // Persona off screen is fine with coordinates given; numbers as strings are read as iOS reads them.
        val result = tool.searchNearby(buildJsonObject {
            put("query", "cafe"); put("latitude", "40.0"); put("longitude", 116.0); put("radius_meters", 1000); put("limit", 1)
        }, foreground = false)

        assertFalse(text(result), result.isError)
        assertEquals(0, fixes)
        val bounds = requireNotNull(area)
        assertTrue(bounds.south < 40.0 && bounds.north > 40.0 && bounds.west < 116.0 && bounds.east > 116.0)
        assertEquals(1000.0, MapsTool.distanceMeters(bounds.south, 116.0, bounds.north, 116.0) / 2, 1.0)
        val body = body(result)
        assertEquals("cafe", body.getValue("query").jsonPrimitive.content)
        val center = body.getValue("center").jsonObject
        assertEquals("given", center.getValue("from").jsonPrimitive.content)
        assertEquals(40.0, center.getValue("latitude").jsonPrimitive.double, 0.0)
        assertEquals(1000, body.getValue("radius_meters").jsonPrimitive.int)
        assertEquals(1, body.getValue("count").jsonPrimitive.int)
        val first = body.getValue("places").jsonArray.single().jsonObject
        assertEquals("Next Door Cafe", first.getValue("name").jsonPrimitive.content)
        assertEquals(111L, first.getValue("distance_meters").jsonPrimitive.long)
        assertTrue(body.getValue("source").jsonPrimitive.content.startsWith("Android Geocoder"))
        assertTrue(body.getValue("note").jsonPrimitive.content.contains("Opening hours"))

        val all = body(tool.searchNearby(buildJsonObject {
            put("query", "cafe"); put("latitude", 40.0); put("longitude", 116.0); put("radius_meters", 1000)
        }, foreground = false)).getValue("places").jsonArray.map { it.jsonObject }
        assertEquals(listOf("Next Door Cafe", "Corner Cafe"), all.map { it.getValue("name").jsonPrimitive.content })
        assertEquals("+1 555 0100", all[1].getValue("phone").jsonPrimitive.content)
        assertEquals("https://cafe.example", all[1].getValue("url").jsonPrimitive.content)
        assertFalse("Android's geocoder has no categories", all[1].containsKey("category"))
    }

    @Test fun nearbySearchFromTheCurrentFixNeedsPersonaOnScreen() = runTest {
        var fixes = 0
        var area: MapsTool.Bounds? = null
        val tool = MapsTool(context, geocode = { _, _, bounds -> area = bounds; listOf(place("Pharmacy", 40.0005, 116.0)) },
            currentFix = { fixes++; LocationFix.Found(here(40.0, 116.0)) })
        val args = buildJsonObject { put("query", "pharmacy") }

        val background = tool.searchNearby(args, foreground = false)
        assertTrue(background.isError)
        assertTrue(text(background), text(background).contains("open Persona, then retry"))
        assertEquals(0, fixes)

        val body = body(tool.searchNearby(args, foreground = true))
        assertEquals(1, fixes)
        assertEquals("current_location", body.getValue("center").jsonObject.getValue("from").jsonPrimitive.content)
        // Defaults: 1500 m around the fix.
        assertEquals(1500, body.getValue("radius_meters").jsonPrimitive.int)
        assertEquals(1500.0, MapsTool.distanceMeters(area!!.south, 116.0, area!!.north, 116.0) / 2, 1.0)
    }

    @Test fun nearbySearchWhenAndroidRefusesTheFixAnswersAsTheLocationToolDoes() = runTest {
        shadowOf(application).grantPermissions(ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION)
        val tool = MapsTool(context, geocode = { _, _, _ -> error("no search without a center") },
            currentFix = { LocationFix.Refused })
        val result = tool.searchNearby(buildJsonObject { put("query", "pharmacy") }, foreground = true)
        assertTrue(result.isError)
        assertTrue(text(result), text(result).contains("open Persona, then retry"))
    }

    @Test fun nearbySearchFindingNothingSaysWhyInsteadOfGuessing() = runTest {
        val tool = MapsTool(context, geocode = { _, _, _ -> emptyList() })
        val message = expectFailure(PhoneToolFailure.Kind.Unavailable) {
            tool.searchNearby(buildJsonObject { put("query", "quiet cafe"); put("latitude", 40.0); put("longitude", 116.0) }, true)
        }
        assertTrue(message, message.contains("found nothing for \"quiet cafe\""))
        assertTrue(message, message.contains("say so instead of guessing"))
        assertEquals("latitude (-90…90) and longitude (-180…180) must be in range", expectFailure(PhoneToolFailure.Kind.InvalidArgument) {
            tool.searchNearby(buildJsonObject { put("query", "cafe"); put("latitude", 95.0); put("longitude", 116.0) }, true)
        })
    }

    // phone_maps_navigate

    private fun installApp(intent: Intent, packageName: String) {
        val info = ResolveInfo().apply { activityInfo = ActivityInfo().apply { this.packageName = packageName; name = "Maps" } }
        shadowOf(context.packageManager).addResolveInfoForIntent(intent, info)
    }

    private fun directions(uri: String) = Intent(Intent.ACTION_VIEW, Uri.parse(uri)).setPackage(MapsTool.GOOGLE_MAPS)

    @Test fun navigationOpensDirectionsInGoogleMapsWithTheModeAndNeverStartsThem() {
        installApp(directions(DIRECTIONS_URI), MapsTool.GOOGLE_MAPS)
        val result = MapsTool(context).navigate(buildJsonObject {
            put("latitude", 40.0001); put("longitude", -116.5); put("name", " Bund Park "); put("mode", "walking")
        })

        assertFalse(text(result), result.isError)
        val intent = requireNotNull(shadowOf(application).nextStartedActivity)
        assertEquals(Intent.ACTION_VIEW, intent.action)
        assertEquals(MapsTool.GOOGLE_MAPS, intent.`package`)
        assertEquals(Uri.parse(DIRECTIONS_URI), intent.data)
        // The route preview only: Google Maps' dir_action=navigate (or google.navigation:) would start guidance.
        assertFalse(intent.dataString.orEmpty().contains("navigate"))
        assertTrue("an application-context handoff needs NEW_TASK", intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        val body = body(result)
        assertEquals("maps", body.getValue("opened").jsonPrimitive.content)
        assertEquals("Bund Park", body.getValue("destination").jsonPrimitive.content)
        assertEquals("walking", body.getValue("mode").jsonPrimitive.content)
        assertTrue(body.getValue("mode_applied").jsonPrimitive.boolean)
        assertTrue(body.getValue("note").jsonPrimitive.content.contains("not in Persona"))
        assertNull(shadowOf(application).nextStartedActivity)
    }

    @Test fun withoutGoogleMapsAnyGeoAppShowsThePlaceAndTheResultSaysTheModeWasNotPassed() {
        installApp(Intent(Intent.ACTION_VIEW, Uri.parse(GEO_URI)), "com.example.maps")
        val body = body(MapsTool(context).navigate(buildJsonObject {
            put("latitude", 40.0001); put("longitude", -116.5); put("name", "Bund Park")
        }))

        val intent = requireNotNull(shadowOf(application).nextStartedActivity)
        assertEquals(Uri.parse(GEO_URI), intent.data)
        assertNull(intent.`package`)
        assertEquals("driving", body.getValue("mode").jsonPrimitive.content)
        assertFalse(body.getValue("mode_applied").jsonPrimitive.boolean)
        assertTrue(body.getValue("note").jsonPrimitive.content.contains("carries no transport mode"))
    }

    @Test fun noMapsAppAndBadArgumentsOpenNothing() {
        val missing = MapsTool(context).navigate(buildJsonObject { put("latitude", 40.0); put("longitude", 116.0) })
        assertTrue(missing.isError)
        assertTrue(text(missing), text(missing).contains("nothing was opened"))
        for (args in listOf(
            buildJsonObject { put("latitude", 40.0) },
            buildJsonObject { put("latitude", 91.0); put("longitude", 116.0) },
            buildJsonObject { put("latitude", "north"); put("longitude", 116.0) },
        )) {
            assertEquals("latitude (-90…90) and longitude (-180…180) are required",
                expectFailure(PhoneToolFailure.Kind.InvalidArgument) { MapsTool(context).navigate(args) })
        }
        assertEquals("mode must be driving, walking or transit", expectFailure(PhoneToolFailure.Kind.InvalidArgument) {
            MapsTool(context).navigate(buildJsonObject { put("latitude", 40.0); put("longitude", 116.0); put("mode", "cycling") })
        })
        assertNull("no maps intent may be launched", shadowOf(application).nextStartedActivity)
    }

    // runBlocking, not runTest: execute hops to Dispatchers.IO, and virtual time would run out the 30 second limit at once.
    @Test fun throughTheRegistryNavigationNeedsTheLocationSwitchAndPersonaOnScreen() = runBlocking {
        installApp(directions(DIRECTIONS_URI.replace("walking", "transit")), MapsTool.GOOGLE_MAPS)
        var foreground = false
        var sources = setOf(PhoneSource.Location)
        val tools = AndroidPhoneTools(context) { foreground }
        val registry = PhoneToolRegistry({ sources }, { true }, { foreground }, { _, _ -> true },
            { error("maps tools never ask first") }, tools::execute)
        val args = buildJsonObject { put("latitude", 40.0001); put("longitude", -116.5); put("mode", "transit") }

        val background = registry.call(PhoneToolCall("background", "phone_maps_navigate", args))
        assertTrue(text(background).contains("open on screen"))
        sources = emptySet()
        foreground = true
        assertTrue(text(registry.call(PhoneToolCall("off", "phone_maps_navigate", args))).contains("location data source is turned off"))
        assertNull(shadowOf(application).nextStartedActivity)

        sources = setOf(PhoneSource.Location)
        val opened = registry.call(PhoneToolCall("on", "phone_maps_navigate", args))
        assertFalse(text(opened), opened.isError)
        assertEquals("transit", body(opened).getValue("mode").jsonPrimitive.content)
        assertEquals(MapsTool.GOOGLE_MAPS, shadowOf(application).nextStartedActivity?.`package`)
    }

    private companion object {
        const val DIRECTIONS_URI = "https://www.google.com/maps/dir/?api=1&destination=40.0001%2C-116.5&travelmode=walking"
        const val GEO_URI = "geo:40.0001,-116.5?q=40.0001,-116.5(Bund%20Park)"
    }
}
