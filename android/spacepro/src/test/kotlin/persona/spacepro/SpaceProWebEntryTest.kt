package persona.spacepro

import java.net.URI
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.spacepro.state.HubWebAccess
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.SpatialAppController

class SpaceProWebEntryTest {
    private val hub = HubWebAccess(hubUrl = "https://hub.example.com:8443", bearerToken = "example value")

    @Test
    fun onlyWorkspaceEntriesBuildTokenlessHubUrls() {
        val route = HubWebDestination.Extensions.routePath
        val built = requireNotNull(SpatialAppController.buildAuthenticatedWebUrl(hub, route))
        val uri = URI(built)
        assertEquals("hub.example.com:8443", uri.rawAuthority)
        assertEquals("/settings", uri.path)
        assertEquals("tab=extensions", uri.query)
        assertNull(uri.rawFragment)
        assertEquals("https://hub.example.com:8443/settings?tab=extensions", built)
    }

    @Test
    fun ambiguousOrCallerSuppliedRoutesReceiveNoCredential() {
        val invalid = listOf("/bad\\segment", "/%2ftodos", "/todos\n", "/todos#extra", "/unregistered")
        invalid.forEach { assertNull(SpatialAppController.buildAuthenticatedWebUrl(hub, it)) }
        assertNull(SpatialAppController.buildAuthenticatedWebUrl(hub.copy(hubUrl = hub.hubUrl + "?x=1"), "/todos"))
        assertNull(SpatialAppController.buildAuthenticatedWebUrl(hub.copy(hubUrl = hub.hubUrl + "#bookmark"), "/todos"))
    }
}
