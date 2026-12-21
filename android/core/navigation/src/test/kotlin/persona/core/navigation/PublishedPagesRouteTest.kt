package persona.core.navigation

import org.junit.Assert.assertEquals
import org.junit.Test

class PublishedPagesRouteTest {
    @Test
    fun parsesHubAndDeepLinkPublishedRoute() {
        val hubs = listOf(HubLinks.Hub(id = "hub-1", addresses = listOf("https://hub.example.com")))
        val fromDeepLink = HubLinks.parse("persona://open/published", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(PublishedPagesRoute)), fromDeepLink)

        val fromHubUrl = HubLinks.parse("https://hub.example.com/published", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(PublishedPagesRoute), hub = "hub-1"), fromHubUrl)

        val resolved = Router().parse(RouteInput.Internal(PublishedPagesRoute))
        assertEquals(AppTab.Persona, resolved?.tab)
        assertEquals(PublishedPagesRoute, resolved?.key)
    }
}
