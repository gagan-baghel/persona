package persona.android.di

import java.io.File
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * T13402-16 / #13402: `ExtensionManagement.notificationCategories()` has a null default so older test fakes and
 * delegations compile, but the production Hilt binding in [MachineManagementModule] is an anonymous delegating
 * wrapper. If that wrapper does not override the method, the default wins and the shipped Android app never asks the
 * hub for the alert category list: per-category notification channels would never sync (the K2b lesson of #16266,
 * see [KnowledgeSelectionSourcesWiringTest]). The override must forward to the fresh `HttpExtensionManagement`
 * built from the selected connection, and the HTTP client must call the hub-wide route and map failures to null.
 */
class ExtensionAlertCategoriesWiringTest {
    private val repoRoot: File = generateSequence(File(".").canonicalFile) { it.parentFile }
        .first { File(it, "android/app/src/main/java/persona/android/di/MachineManagementModule.kt").isFile }

    private fun read(relative: String): String = File(repoRoot, relative).readText()

    @Test fun productionExtensionManagementForwardsNotificationCategoriesToHttpClient() {
        val module = read("android/app/src/main/java/persona/android/di/MachineManagementModule.kt")
        val facade = module.substringAfter(
            "fun extensions(runtime: ConnectionRuntime, application: Application): ExtensionManagement = object : ExtensionManagement {",
        ).substringBefore("fun extensionNotificationEnvironment(")
        assertTrue(
            "The production ExtensionManagement provider must override notificationCategories() instead of inheriting the null default",
            facade.contains("override suspend fun notificationCategories()"),
        )
        assertTrue(
            "…and forward the call to the HttpExtensionManagement built from the current selected connection",
            facade.contains("override suspend fun notificationCategories() = api().notificationCategories()"),
        )
        // The delegation sits beside the other hub-wide list delegations and the same api() helper they use.
        assertTrue(
            "notificationCategories() must sit beside subscriptionSummary() in the same facade",
            facade.contains("override suspend fun subscriptionSummary() = api().subscriptionSummary()") &&
                facade.indexOf("subscriptionSummary()") < facade.indexOf("notificationCategories()"),
        )
    }

    @Test fun httpClientCallsTheCategoryRouteAndReturnsNullOnFailure() {
        val http = read("android/core/hub/src/main/kotlin/persona/core/hub/HttpExtensionManagement.kt")
        assertTrue(
            "HttpExtensionManagement must implement notificationCategories()",
            http.contains("override suspend fun notificationCategories(): ExtensionAlertCategories?"),
        )
        assertTrue(
            "…on the hub-wide reserved route /api/v1/extensions/-/notification-categories",
            http.contains("hubPath(\"notification-categories\")"),
        )
        assertTrue(
            "…and contain the 404/failure-to-null contract (catch Exception -> null)",
            http.contains("catch (_: Exception)") && http.contains("null"),
        )
    }

    @Test fun contractsDeclareTheCategoryListType() {
        val contracts = read("android/core/contracts/src/main/kotlin/persona/core/contracts/api/ExtensionManagement.kt")
        assertTrue(
            "ExtensionManagement must declare notificationCategories() returning the generated ExtensionAlertCategories?",
            contracts.contains("suspend fun notificationCategories(): ExtensionAlertCategories? = null"),
        )
        val wire = read("android/core/contracts/src/main/kotlin/persona/core/contracts/generated/ExtensionNotificationsWire.kt")
        assertTrue(wire.contains("data class ExtensionAlertCategories("))
        assertTrue(wire.contains("data class ExtensionAlertCategory("))
    }

    // Round-3 GPT multi-hub finding (#23066): alerts arrive from every connected group, so the channel sync must
    // cover every group's snapshot and reconcile their union, not only the selected hub. These source-text guards
    // pin the production wiring in the style of the K2b guard above; the behavioral rules are held by
    // ExtensionChannelUnionReconciliationTest.
    @Test fun multiHubSyncSourceEmitsOneKeyPerOpenGroupAndFetchesOnThatGroupsConnection() {
        val module = read("android/app/src/main/java/persona/android/di/MachineManagementModule.kt")
        assertTrue(
            "MachineManagementModule must provide the notify module's ExtensionChannelSyncSource seam",
            module.contains("fun extensionChannelSyncSource(runtime: ConnectionRuntime): ExtensionChannelSyncSource"),
        )
        val provider = module.substringAfter("fun extensionChannelSyncSource(")
            .substringBefore("// Settings › Hub version")
        assertTrue(
            "the key flow must be built from runtime.groups (every open group), not runtime.selected",
            provider.contains("runtime.groups") && provider.contains("flatMapLatest"),
        )
        assertTrue(
            "every group's current hello must map to an ExtensionChannelConnection key",
            provider.contains("ExtensionChannelConnection(") && provider.contains("channelConnectionFlow()"),
        )
        assertTrue(
            "fetchCategories must resolve the keyed group by its stable id and use that group's own connection",
            provider.contains("firstOrNull { it.id == key.connectionId }") && provider.contains("connectionOrNull"),
        )
        assertTrue(
            "the per-group fetch must build HttpExtensionManagement on the group connection with the legacy-base rule",
            provider.contains("HttpExtensionManagement(") &&
                provider.contains("legacy = \"extensions\" !in connection.serverFeatures.value") &&
                provider.contains(".notificationCategories()"),
        )
    }

    @Test fun hubServiceDrivesTheUnionCoordinatorFromTheMultiHubSource() {
        val service = read("android/platform/notify/src/main/kotlin/persona/platform/notify/HubService.kt")
        assertTrue(
            "HubService must inject ExtensionChannelSyncSource",
            service.contains("@Inject lateinit var extensionChannelSyncSource: ExtensionChannelSyncSource"),
        )
        assertTrue(
            "HubService must collect the multi-connection union coordinator",
            service.contains("collectExtensionChannelUnions(") &&
                service.contains("connections = extensionChannelSyncSource.connections"),
        )
        // Round-4 deletion-safety split (#23066): per-hub non-destructive upserts are applied immediately, and
        // the deleting sync is wired only as the authorized reconcile callback. Round-6 freshness fix: the
        // callback also receives the ids lazily created during the authorizing sweep and forwards them as
        // sync's protectedIds, so a raced stale list cannot delete a channel a new alert just created.
        assertTrue(
            "the coordinator must wire the non-destructive upsert applier",
            service.contains("applyUpsert = { categories ->") &&
                service.contains("ExtensionNotificationChannels.upsert(this@HubService, categories)"),
        )
        assertTrue(
            "the deleting sync must be wired as the gated reconcile callback with the lazy-protection ids",
            service.contains("applyReconcile = { union, protectedIds ->") &&
                service.contains("ExtensionNotificationChannels.sync(this@HubService, union, protectedIds)"),
        )
        assertFalse(
            "the superseded selected-only coordinator/key must no longer be wired",
            service.contains("collectExtensionChannelSyncs(") || service.contains("ExtensionChannelSyncKey"),
        )
        val runtime = read("android/app/src/main/java/persona/android/di/ConnectionRuntime.kt")
        assertFalse(
            "ConnectionRuntime must not expose the removed selected-only helloGeneration trigger",
            runtime.contains("override val helloGeneration"),
        )
        val contract = read("android/core/contracts/src/main/kotlin/persona/core/contracts/api/HubConnection.kt")
        assertFalse(
            "the HubConnection contract must not carry the removed ConnectionGeneration/helloGeneration seam",
            contract.contains("ConnectionGeneration") || contract.contains("val helloGeneration"),
        )
    }
}
