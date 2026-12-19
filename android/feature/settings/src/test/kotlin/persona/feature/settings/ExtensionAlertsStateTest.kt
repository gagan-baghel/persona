package persona.feature.settings

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.AppUpdates
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.generated.ExtensionAlertCategory
import persona.core.contracts.generated.ExtensionAlertCategoryID
import persona.core.contracts.generated.ExtensionAlertCategories
import persona.core.contracts.generated.ExtensionAlertPriority
import persona.core.contracts.generated.ExtensionID
import persona.platform.notify.ExtensionNotificationChannels
import java.lang.reflect.Proxy

/** A category row for the fake list (the nested fake's default arguments cannot call an outer-class member). */
private fun alertCategory(
    extension: String = "health-reminders",
    id: String = "hydration",
    title: String = "Water reminders",
    enabled: Boolean = true,
    canDisable: Boolean = true,
) = ExtensionAlertCategory(
    extension = ExtensionID(extension),
    extensionName = "Health reminders",
    id = ExtensionAlertCategoryID(id),
    title = title,
    priority = ExtensionAlertPriority.P1,
    enabled = enabled,
    canDisable = canDisable,
)

/**
 * T13402-17 / #13402: the Settings › Notifications "Extension alerts" model. The section is hidden without the hub
 * feature, loads the manager's category list behind that gate, flips a category's contribution switch optimistically,
 * and reverts with the failure message when the hub refuses. A successful load also runs the T16 non-destructive
 * channel-upsert hook (the production page wires `ExtensionNotificationChannels.upsert`; deletion stays with the
 * all-hub union coordinator). Robolectric supplies the module's string resources for the composed messages.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ExtensionAlertsStateTest {
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources
    private val feature = setOf(ExtensionNotificationChannels.FEATURE)

    private class FakeAlertsApi(
        var answer: ExtensionAlertCategories? = ExtensionAlertCategories(listOf(
            alertCategory(),
            alertCategory(id = "medication", title = "Medication reminders", canDisable = false),
        )),
        var failLoad: Boolean = false,
        var refuseWrite: Boolean = false,
        var writeGate: CompletableDeferred<Unit>? = null,
    ) : ExtensionApiStub() {
        val categoryCalls = mutableListOf<Unit>()
        val writes = mutableListOf<Triple<String, String, Boolean>>()
        val pinnedManagers = mutableListOf<Pair<String, String?>>()

        override suspend fun notificationCategories(): ExtensionAlertCategories? {
            categoryCalls += Unit
            pinnedManagers += "list" to currentCoroutineContext()[ManagerPins]?.manager(
                listOf("extensions", "-", "notification-categories"),
                "hub",
            )
            if (failLoad) throw RuntimeException("network down")
            return answer
        }

        override suspend fun setContribution(
            id: String, point: String, contribution: String, enabled: Boolean,
        ): persona.core.contracts.api.ExtensionDetail {
            pinnedManagers += "put" to currentCoroutineContext()[ManagerPins]?.manager(
                listOf("extensions", id, "-", "contributions", point, contribution),
                "hub",
            )
            writes += Triple(id, contribution, enabled)
            writeGate?.await()
            if (refuseWrite) throw RuntimeException("hub refused the switch")
            // The real PUT returns the refreshed detail; the alerts model ignores it and keeps its optimistic row.
            return persona.core.contracts.api.ExtensionDetail(
                persona.core.contracts.api.HubExtension(id = id, name = id, status = "running", enabled = true),
            )
        }
    }

    private fun state(
        api: ExtensionManagement?,
        fullCredentials: () -> Boolean = { true },
        onLoaded: (suspend (List<ExtensionAlertCategory>) -> Unit)? = null,
    ) = ExtensionAlertsState(api, res, fullCredentials, onLoaded)

    @Test fun hiddenWithoutTheFeatureAndNeverFetches() = runBlocking {
        val api = FakeAlertsApi()
        val alerts = state(api)
        alerts.load(emptySet())
        assertEquals(0, api.categoryCalls.size)
        assertFalse(alerts.featureAvailable(emptySet()))
        assertFalse(alerts.showsSection(emptySet()))
        assertTrue(alerts.state.value.categories.isEmpty())
        // Even with a loaded list in state, the gate hides the section when the feature disappears.
        alerts.load(feature)
        assertTrue(alerts.showsSection(feature))
        assertFalse(alerts.showsSection(emptySet()))
    }

    @Test fun loadsCategoriesBehindTheFeatureAndRunsTheChannelUpsertHook() = runBlocking {
        val api = FakeAlertsApi()
        val synced = mutableListOf<List<ExtensionAlertCategory>>()
        val alerts = state(api, onLoaded = { synced += it })
        alerts.load(feature)
        assertEquals(1, api.categoryCalls.size)
        val ui = alerts.state.value
        assertEquals(2, ui.categories.size)
        assertNull(ui.error)
        assertTrue(alerts.showsSection(feature))
        // The load hook receives exactly the successful single-hub list. The production page passes it to
        // ExtensionNotificationChannels.upsert (non-destructive); the sync/delete call site is pinned by
        // ExtensionAlertsChannelWiringTest and the all-hub coordinator tests.
        assertEquals(ui.categories, synced.single())
        // A category the server marks cannot be disabled is a read-only, config-managed extension (can_disable=false
        // only for hub.json/manager.json-sourced extensions or an identity problem), not a required alert.
        val locked = ui.categories.first { it.id.raw == "medication" }
        val mutable = ui.categories.first { it.id.raw == "hydration" }
        assertFalse(alerts.canToggle(locked, feature))
        assertTrue(alerts.canToggle(mutable, feature))
        // The dimmed read-only row carries the shared plain-language config reason; a usable row carries none.
        assertEquals(res.getString(R.string.settings_extension_alerts_reason_read_only), alerts.disabledReason(locked))
        assertNull(alerts.disabledReason(mutable))
    }

    @Test fun inFlightRowReasonIsTheSharedSavingWordAndClearsAfterSettlement() = runBlocking {
        val gate = CompletableDeferred<Unit>()
        val api = FakeAlertsApi(writeGate = gate)
        val alerts = state(api)
        alerts.load(feature)
        val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
        val pending = launch { alerts.toggle(target, false, feature) }
        yield()
        assertEquals(res.getString(R.string.settings_saving), alerts.disabledReason(target))
        gate.complete(Unit)
        pending.join()
        assertNull(alerts.disabledReason(target))
    }

    @Test fun scopedCredentialsRowExplainsThatOnlyTheOwnerCanChangeIt() = runBlocking {
        val api = FakeAlertsApi()
        val alerts = state(api, fullCredentials = { false })
        alerts.load(feature)
        val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertFalse(alerts.canToggle(target, feature))
        assertEquals(
            res.getString(R.string.settings_extension_alerts_reason_owner_only),
            alerts.disabledReason(target),
        )
    }

    @Test fun optimisticToggleUpdatesAtOnceAndSendsTheContributionPut() = runBlocking {
        val gate = CompletableDeferred<Unit>()
        val api = FakeAlertsApi(writeGate = gate)
        val alerts = state(api)
        alerts.load(feature)
        val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertEquals(true, target.enabled)

        val pending = launch { alerts.toggle(target, false, feature) }
        yield()
        // The switch follows the click before the PUT answers (principle 7 fast feedback).
        val optimistic = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertEquals(false, optimistic.enabled)
        assertTrue("the category's key is in flight", "health-reminders/hydration" in alerts.state.value.changing)
        assertFalse("the row disables while its own write runs", alerts.canToggle(target, feature))

        gate.complete(Unit)
        pending.join()
        assertEquals(listOf(Triple("health-reminders", "hydration", false)), api.writes)
        val after = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertEquals(false, after.enabled)
        assertTrue(alerts.state.value.changing.isEmpty())
        assertNull(alerts.state.value.error)
    }

    @Test fun refusedToggleRevertsAndHoldsTheFailureMessage() = runBlocking {
        val api = FakeAlertsApi(refuseWrite = true)
        val alerts = state(api)
        alerts.load(feature)
        val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
        alerts.toggle(target, false, feature)
        val reverted = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertEquals("the optimistic switch goes back when the hub refuses", true, reverted.enabled)
        val error = alerts.state.value.error
        assertTrue("a localized failure message is held", error?.contains("无法更改这类提醒") == true)
        assertTrue("the hub's reason is in the message", error?.contains("hub refused the switch") == true)
        assertTrue(alerts.state.value.changing.isEmpty())
        // A later successful toggle clears the error and keeps the new value.
        api.refuseWrite = false
        alerts.toggle(target, true, feature)
        assertEquals(true, alerts.state.value.categories.first { it.id.raw == "hydration" }.enabled)
        assertNull(alerts.state.value.error)
    }

    @Test fun devicesWithoutFullCredentialsCannotToggleAndSendNothing() = runBlocking {
        val api = FakeAlertsApi()
        val alerts = state(api, fullCredentials = { false })
        alerts.load(feature)
        val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
        assertFalse(alerts.canToggle(target, feature))
        alerts.toggle(target, false, feature)
        assertTrue(api.writes.isEmpty())
        assertEquals(true, alerts.state.value.categories.first { it.id.raw == "hydration" }.enabled)
    }

    @Test fun failedOrNullLoadHidesTheSectionAndDoesNotSync() = runBlocking {
        val failed = FakeAlertsApi(failLoad = true)
        val syncedFailed = mutableListOf<List<ExtensionAlertCategory>>()
        val failedState = state(failed, onLoaded = { syncedFailed += it })
        failedState.load(feature)
        assertTrue(failedState.state.value.categories.isEmpty())
        assertFalse(failedState.showsSection(feature))
        assertTrue(syncedFailed.isEmpty())

        // An older hub/manager answers the route with the interface default null: same hiding, no sync.
        val nullApi = FakeAlertsApi(answer = null)
        val syncedNull = mutableListOf<List<ExtensionAlertCategory>>()
        val nullState = state(nullApi, onLoaded = { syncedNull += it })
        nullState.load(feature)
        assertFalse(nullState.showsSection(feature))
        assertTrue(syncedNull.isEmpty())
    }

    @Suppress("UNCHECKED_CAST")
    private fun <T> unusedService(type: Class<T>): T =
        Proxy.newProxyInstance(type.classLoader, arrayOf(type)) { proxy, method, args ->
            when (method.name) {
                "hashCode" -> System.identityHashCode(proxy)
                "equals" -> proxy === args?.get(0)
                "toString" -> type.simpleName
                else -> throw UnsupportedOperationException(method.name)
            }
        } as T

    @Test fun assistantScopedSettingsPinsListAndToggleToTheSameNonDefaultManager() = runBlocking {
        val roster = ManagerRoster(
            listOf(
                HubManager("assistant", "Assistant", online = true, isDefault = true),
                HubManager("m-2", "Work", online = true),
            ),
            defaultId = "assistant",
        )
        val api = FakeAlertsApi()
        val services = SettingsServices(
            pairing = unusedService(PairingService::class.java),
            connection = unusedService(HubConnection::class.java),
            sessions = unusedService(SessionsRepository::class.java),
            updates = unusedService(AppUpdates::class.java),
            extensions = api,
        )
        try {
            // Non-default assistant: both GET notification-categories and PUT setContribution name "m-2".
            AssistantManagerChoice.choose("hub", "m-2", "assistant")
            val nonDefault = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", "m-2", "assistant"))
            val scoped = services.forAssistant(nonDefault)
            val alerts = state(scoped.extensions)
            alerts.load(feature)
            val target = alerts.state.value.categories.first { it.id.raw == "hydration" }
            alerts.toggle(target, false, feature)
            assertEquals(listOf("list" to "m-2", "put" to "m-2"), api.pinnedManagers)
            assertEquals(false, alerts.state.value.categories.first { it.id.raw == "hydration" }.enabled)
            assertNull(alerts.state.value.error)

            // Default assistant: neither list nor toggle carries a non-default pin (both target default manager).
            api.pinnedManagers.clear()
            AssistantManagerChoice.choose("hub", null, "assistant")
            val defaultAssistant = CurrentAssistant(roster, AssistantManagerChoice.Choice("hub", "assistant", "assistant"))
            val defaultAlerts = state(services.forAssistant(defaultAssistant).extensions)
            defaultAlerts.load(feature)
            val defaultTarget = defaultAlerts.state.value.categories.first { it.id.raw == "hydration" }
            defaultAlerts.toggle(defaultTarget, false, feature)
            assertEquals(listOf("list" to null, "put" to null), api.pinnedManagers)
        } finally {
            AssistantManagerChoice.reset()
        }
    }
}
