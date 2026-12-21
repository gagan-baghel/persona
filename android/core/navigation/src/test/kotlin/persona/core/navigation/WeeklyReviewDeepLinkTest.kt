package persona.core.navigation

import org.junit.Assert.assertEquals
import org.junit.Test

class WeeklyReviewDeepLinkTest {
    private val hubs = listOf(HubLinks.Hub("hub1", listOf("https://hub.example.com")))

    @Test
    fun parsesWebAndAppDeepLinksForWeeklyReviews() {
        val webReview = HubLinks.parse("https://hub.example.com/reviews/2026-W49", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewRoute("2026-W49")), "hub1"), webReview)

        val scopedWebReview = HubLinks.parse("https://hub.example.com/reviews/2026-W49?manager=work", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewRoute("2026-W49", manager = "work")), "hub1"), scopedWebReview)

        val openPath = HubLinks.parse("persona://open/reviews/2026-W49", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewRoute("2026-W49")), null), openPath)

        val pushRoute = HubLinks.parse("persona://open?route=%2Freviews%2F2026-W49", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewRoute("2026-W49")), null), pushRoute)

        val settingsTab = HubLinks.parse("https://hub.example.com/settings?tab=weekly-review&manager=work", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewSettingsRoute(manager = "work")), "hub1"), settingsTab)

        val integrationBuiltin = HubLinks.parse("https://hub.example.com/settings/integrations/builtin:weekly-review", hubs)
        assertEquals(HubLinks.Result.Page(HubPage.Screen(WeeklyReviewSettingsRoute()), "hub1"), integrationBuiltin)

        val resolved = Router().parse(RouteInput.DeepLink("persona://open?route=%2Freviews%2F2026-W49"))
        assertEquals(AppTab.Persona, resolved?.tab)
        assertEquals(WeeklyReviewRoute("2026-W49"), resolved?.key)

        val stack = mutableListOf<androidx.navigation3.runtime.NavKey>(AssistantRoute, WeeklyReviewSettingsRoute())
        restoreSecondaryParents(stack)
        assertEquals(listOf(AssistantRoute, SettingsRoute, WeeklyReviewSettingsRoute()), stack)
    }
}
