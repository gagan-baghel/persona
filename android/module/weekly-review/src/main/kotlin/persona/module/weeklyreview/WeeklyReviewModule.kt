package persona.module.weeklyreview

import androidx.compose.runtime.getValue
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.designsystem.icons.PersonaIcons
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.moduleapi.ModuleHub
import persona.core.moduleapi.ModuleNavContext
import persona.core.moduleapi.ModuleRegistry
import persona.core.moduleapi.ModuleServices
import persona.core.moduleapi.ModuleSettingsPage
import persona.core.moduleapi.PersonaModule
import persona.core.navigation.WeeklyReviewRoute
import persona.core.navigation.WeeklyReviewSettingsRoute

/**
 * The weekly review module (#19128, `docs/assistant/weekly-review.md`):
 * registers Settings › Weekly Review (`WeeklyReviewSettingsRoute`) and the full-screen presenter (`WeeklyReviewRoute`)
 * behind `module.weekly-review`, with no Core sidebar entry so primary screens stay unchanged.
 */
object WeeklyReviewModule : PersonaModule {
    override val id = "weekly-review"
    override val feature = ModuleRegistry.moduleFeature(id)
    override val keepsHistory = true
    override val places = setOf(WeeklyReviewSettingsRoute::class, WeeklyReviewRoute::class)

    override fun services(hub: ModuleHub): ModuleServices = WeeklyReviewServices(
        features = hub.features,
        api = object : WeeklyReviewApi {
            private fun live(): WeeklyReviewApi {
                if (!hub.isCurrent()) throw CancellationException("Pairing changed")
                val address = hub.address() ?: throw HubFailure(HubError.NoNetwork)
                return HttpWeeklyReviewApi(address, hub.token, hub.http, hub::isCurrent)
            }

            override suspend fun listReviews(manager: String?) = live().listReviews(manager)
            override suspend fun getReview(id: String, manager: String?) = live().getReview(id, manager)
            override suspend fun startReview(manager: String?) = live().startReview(manager)
            override suspend fun pickMeeting(id: String, pick: WeeklyReviewMeetingPick, manager: String?) =
                live().pickMeeting(id, pick, manager)
            override suspend fun getSettings(manager: String?) = live().getSettings(manager)
            override suspend fun putSettings(settings: WeeklyReviewSettings, manager: String?) =
                live().putSettings(settings, manager)
        },
    )

    override fun settingsPages(): List<ModuleSettingsPage> = listOf(
        ModuleSettingsPage(
            id = id,
            title = R.string.weekly_review_title,
            icon = PersonaIcons.recent,
            route = WeeklyReviewSettingsRoute(),
        ),
    )

    override fun navEntries(entries: EntryProviderScope<NavKey>, context: ModuleNavContext) {
        val services = context.services as? WeeklyReviewServices
        if (services == null) {
            entries.entry<WeeklyReviewSettingsRoute> {
                context.unavailable(stringResource(R.string.weekly_review_demo_unavailable))
            }
            entries.entry<WeeklyReviewRoute> {
                context.unavailable(stringResource(R.string.weekly_review_demo_unavailable))
            }
            return
        }
        entries.entry<WeeklyReviewSettingsRoute> { route ->
            val features by services.features.collectAsStateWithLifecycle()
            val choice by AssistantManagerChoice.current.collectAsStateWithLifecycle()
            val active = ModuleRegistry.isActive(this@WeeklyReviewModule, features)
            val effectiveManager = resolveManagerHeader(route.manager, choice)
            WeeklyReviewSettingsScreen(
                api = services.api,
                active = active,
                onBack = context.navigator::back,
                onOpenReview = { id -> context.navigator.navigate(WeeklyReviewRoute(id, effectiveManager)) },
                manager = effectiveManager,
            )
        }
        entries.entry<WeeklyReviewRoute> { route ->
            val features by services.features.collectAsStateWithLifecycle()
            val choice by AssistantManagerChoice.current.collectAsStateWithLifecycle()
            val active = ModuleRegistry.isActive(this@WeeklyReviewModule, features)
            val effectiveManager = resolveManagerHeader(route.manager, choice)
            WeeklyReviewPresenterScreen(
                reviewId = route.reviewId,
                api = services.api,
                active = active,
                onClose = context.navigator::back,
                manager = effectiveManager,
                onOpenReview = { id -> context.navigator.navigate(WeeklyReviewRoute(id, effectiveManager)) },
            )
        }
    }

    override fun debugPages(): Map<String, NavKey> = mapOf(
        "weekly-review" to WeeklyReviewSettingsRoute(),
    )
}

internal fun resolveManagerHeader(explicit: String?, choice: AssistantManagerChoice.Choice): String? {
    val clean = explicit?.trim()?.takeIf { it.isNotEmpty() }
    if (clean != null) return clean.takeIf { it != choice.defaultId }
    return choice.manager?.takeIf { it.isNotBlank() && it != choice.defaultId }
}

internal class WeeklyReviewServices(
    val features: StateFlow<Set<String>>,
    val api: WeeklyReviewApi,
) : ModuleServices
