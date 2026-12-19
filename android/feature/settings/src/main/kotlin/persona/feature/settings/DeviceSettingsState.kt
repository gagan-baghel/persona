package persona.feature.settings

import android.content.res.Resources
import androidx.annotation.StringRes
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionAlertCategory
import persona.core.contracts.parseTime
import persona.core.designsystem.failureReasonText
import persona.platform.notify.ExtensionNotificationChannels
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

/** Grouping for Settings › Devices, aligned with web and Apple. */
enum class DeviceGroupKind { Devices, Browsers, Links, Integrations }

data class DeviceGroup(val kind: DeviceGroupKind, val devices: List<PairedDevice>)

fun deviceGroupOf(device: PairedDevice): DeviceGroupKind = when {
    device.role == "scoped" -> DeviceGroupKind.Integrations
    device.kind == "web" -> DeviceGroupKind.Browsers
    device.kind == "link" -> DeviceGroupKind.Links
    device.kind == "phone" || device.kind == "watch" || (device.kind == "other" && device.role == "full") -> DeviceGroupKind.Devices
    else -> DeviceGroupKind.Integrations
}

fun groupPairedDevices(devices: PairedDevices): List<DeviceGroup> {
    val buckets = DeviceGroupKind.entries.associateWith { mutableListOf<PairedDevice>() }
    for (device in devices.devices) {
        buckets.getValue(deviceGroupOf(device)).add(device)
    }
    val currentId = devices.currentId
    val onlineIds = devices.onlineIds
    val order = Comparator<PairedDevice> { a, b ->
        when {
            a.id == currentId && b.id != currentId -> -1
            b.id == currentId && a.id != currentId -> 1
            (a.id in onlineIds) != (b.id in onlineIds) -> if (a.id in onlineIds) -1 else 1
            else -> {
                val ta = (a.lastSeen?.takeIf(String::isNotBlank) ?: a.createdAt)?.let(::parseTime)?.toEpochMilli() ?: Long.MIN_VALUE
                val tb = (b.lastSeen?.takeIf(String::isNotBlank) ?: b.createdAt)?.let(::parseTime)?.toEpochMilli() ?: Long.MIN_VALUE
                tb.compareTo(ta).takeIf { it != 0 } ?: a.id.compareTo(b.id)
            }
        }
    }
    return DeviceGroupKind.entries.mapNotNull { kind ->
        val items = buckets.getValue(kind)
        if (items.isEmpty()) null else DeviceGroup(kind, items.sortedWith(order))
    }
}

data class DeviceSettingsUiState(
    val devices: PairedDevices? = null,
    val preferences: DeviceNotificationPreferences? = null,
    /** The hub's low-distraction switch (#8157), for every device; null until read and on a hub without it. */
    val lowDistraction: Boolean? = null,
    val busy: Boolean = false,
    val message: SettingsUiText? = null,
    val needsCleanup: Boolean = false,
)

/** All mutations are serialized on the UI dispatcher; the host owns scoped unpair cleanup. */
class DeviceSettingsState(internal val api: DeviceSettings?, private val unpair: suspend () -> Unit) {
    private val mutable = MutableStateFlow(DeviceSettingsUiState())
    val state = mutable.asStateFlow()

    suspend fun loadDevices() = perform(R.string.settings_devices_load_failed) {
        try {
            mutable.value = mutable.value.copy(devices = requireNotNull(api).devices())
        } catch (unavailable: DeviceCredentialsUnavailable) {
            // Not a passing failure: say why this hub has no list (an older version, no database).
            mutable.value = mutable.value.copy(message = unavailable.message?.let(SettingsUiText::Raw))
        }
    }

    suspend fun loadPreferences() = perform(R.string.settings_notify_prefs_load_failed) {
        mutable.value = mutable.value.copy(preferences = requireNotNull(api).preferences())
    }

    /** Reads the hub's low-distraction switch; a hub without it, or one that does not answer, shows no row. */
    suspend fun loadLowDistraction() {
        val on = try { api?.lowDistraction() } catch (error: CancellationException) { throw error } catch (_: Exception) { null }
        mutable.value = mutable.value.copy(lowDistraction = on)
    }

    /** Shown at once; the hub's answer then stands, and a refusal puts the switch back and says so. */
    suspend fun saveLowDistraction(on: Boolean) {
        val previous = mutable.value.lowDistraction
        if (mutable.value.busy || previous == null || previous == on) return
        perform(R.string.settings_notify_low_distraction_save_failed) {
            mutable.value = mutable.value.copy(lowDistraction = on)
            try {
                mutable.value = mutable.value.copy(lowDistraction = requireNotNull(api).saveLowDistraction(on))
            } catch (error: Exception) {
                mutable.value = mutable.value.copy(lowDistraction = previous)
                throw error
            }
        }
    }

    suspend fun savePreferences(next: DeviceNotificationPreferences) {
        if (mutable.value.busy || mutable.value.preferences == null) return
        val previous = mutable.value.preferences
        perform(R.string.settings_notify_prefs_save_failed) {
            mutable.value = mutable.value.copy(preferences = next)
            try {
                mutable.value = mutable.value.copy(preferences = requireNotNull(api).savePreferences(next))
            } catch (error: Exception) {
                mutable.value = mutable.value.copy(preferences = previous)
                throw error
            }
        }
    }

    /** Only `quiet` goes, in this phone's time zone [zone] (as the web and iOS save it): the other prefs stay as they are. */
    suspend fun saveQuietHours(next: QuietHours, zone: String = java.time.ZoneId.systemDefault().id) {
        val previous = mutable.value.preferences
        if (mutable.value.busy || previous?.quiet == null) return
        val quiet = next.copy(tz = zone)
        perform(R.string.settings_notify_prefs_save_failed) {
            mutable.value = mutable.value.copy(preferences = previous.copy(quiet = quiet))
            try {
                val saved = requireNotNull(api).saveQuietHours(quiet)
                mutable.value = mutable.value.copy(preferences = mutable.value.preferences?.copy(quiet = saved))
            } catch (error: Exception) {
                mutable.value = mutable.value.copy(preferences = previous)
                throw error
            }
        }
    }

    suspend fun revoke(device: PairedDevice) = perform(R.string.settings_devices_revoke_failed) {
        val devices = requireNotNull(mutable.value.devices)
        requireNotNull(api).revoke(device.id)
        mutable.value = mutable.value.copy(devices = devices.copy(devices = devices.devices.filterNot { it.id == device.id },
            revoked = listOf(device.copy(revokedAt = java.time.Instant.now().toString())) + devices.revoked))
        if (device.id == devices.currentId) cleanup()
    }

    /** Revokes another device's credential by id (a desktop app's "Sign out"): it has to pair again; the list is not needed. */
    suspend fun revokeCredential(id: String) = perform(R.string.settings_devices_revoke_failed) {
        if (id.isBlank()) return@perform
        requireNotNull(api).revoke(id)
        mutable.value.devices?.let { devices ->
            mutable.value = mutable.value.copy(devices = devices.copy(devices = devices.devices.filterNot { it.id == id }))
        }
    }

    suspend fun disconnect() = perform(R.string.settings_disconnect_failed) { cleanup() }

    private suspend fun cleanup() {
        mutable.value = mutable.value.copy(needsCleanup = true)
        unpair()
        mutable.value = DeviceSettingsUiState(message = SettingsUiText.Res(R.string.settings_disconnected))
    }

    private suspend fun perform(@StringRes failure: Int, block: suspend () -> Unit) {
        if (mutable.value.busy) return
        mutable.value = mutable.value.copy(busy = true, message = null)
        try { block() }
        catch (error: CancellationException) { throw error }
        catch (_: Exception) {
            mutable.value = mutable.value.copy(message = SettingsUiText.Res(if (mutable.value.needsCleanup)
                R.string.settings_cleanup_failed else failure))
        } finally { mutable.value = mutable.value.copy(busy = false) }
    }
}

/**
 * Settings › Notifications › Extension alerts (#13402, design sections 9 and 14): one owner-wide mute switch per
 * alert category an enabled extension declares with `contributes.notification_categories[]`. The list is
 * `GET /api/v1/extensions/-/notification-categories` ([ExtensionManagement.notificationCategories], generated
 * `ExtensionAlertCategories`); the mute is the same existing contribution PUT the extension page's Provides list uses
 * (`setContribution(extension, [POINT], id, on)`), stored on the hub and enforced for every device. The section is
 * shown only when the hub announces [ExtensionNotificationChannels.FEATURE] and the list is non-empty; the model never
 * derives switch state, titles or status words. The toggle is optimistic and reverts with the composed failure
 * message when the hub refuses. A successful list also invokes [onLoaded] so the T16 per-category channels are
 * non-destructively upserted from this one hub's list when Settings opens; deleting `ext.*` channels stays the
 * exclusive job of the resident all-hub union coordinator (`ExtensionChannelUnionTracker.deletionUnionIfAuthorized`).
 */
internal data class ExtensionAlertsUiState(
    val categories: List<ExtensionAlertCategory> = emptyList(),
    val loading: Boolean = false,
    /** Category keys (`extension/id`) whose PUT is in flight; their rows disable while the write runs. */
    val changing: Set<String> = emptySet(),
    /** A failed toggle's localized message; the section draws it under the rows until the next change. */
    val error: String? = null,
)

internal class ExtensionAlertsState(
    private val extensions: ExtensionManagement?,
    private val res: Resources,
    /** The app's paired credential is the owner's full credential; a test or a scoped session can override. */
    private val fullCredentials: () -> Boolean = { true },
    /** Called after a successful list answer; production wires [ExtensionNotificationChannels.upsert] (never the deleting `sync`, which the all-hub coordinator owns). */
    private val onLoaded: (suspend (List<ExtensionAlertCategory>) -> Unit)? = null,
) {
    private val mutable = MutableStateFlow(ExtensionAlertsUiState())
    val state = mutable.asStateFlow()

    /** The hub advertises category enforcement and the kept list route (`extension_notify_categories`). */
    fun featureAvailable(features: Set<String>): Boolean = ExtensionNotificationChannels.FEATURE in features

    /** The section has rows to draw: the feature gate passed and a non-empty list was loaded. */
    fun showsSection(features: Set<String>): Boolean =
        featureAvailable(features) && mutable.value.categories.isNotEmpty()

    /** A row's switch is usable when the feature is on, the category allows disabling, this device has full owner
     *  credentials and no PUT for this category is in flight. */
    fun canToggle(category: ExtensionAlertCategory, features: Set<String>): Boolean =
        featureAvailable(features) && category.canDisable && fullCredentials() &&
            key(category) !in mutable.value.changing

    /**
     * The plain-language reason a dimmed row's switch cannot be used, drawn on the row's secondary line after the
     * extension name: a save is in flight (reusing the shared `settings_saving` string), the extension is read-only
     * (`can_disable=false`, matching the extension page's Provides list), or the session lacks full owner
     * credentials. Returns null when the switch is usable. The feature gate and page-level busy state are handled
     * by the section visibility and the row's `enabled` flag.
     */
    fun disabledReason(category: ExtensionAlertCategory): String? = when {
        key(category) in mutable.value.changing -> res.getString(R.string.settings_saving)
        !category.canDisable -> res.getString(R.string.settings_extension_alerts_reason_read_only)
        !fullCredentials() -> res.getString(R.string.settings_extension_alerts_reason_owner_only)
        else -> null
    }

    /** Loads the categories once per page open. Behind the feature gate; a missing route or any failure leaves the
     *  list empty so the section hides rather than showing an error row. A null answer is not a successful list and
     *  does not trigger the channel upsert: a failed fetch must never reconcile channels. */
    suspend fun load(features: Set<String>) {
        if (!featureAvailable(features)) {
            mutable.value = ExtensionAlertsUiState()
            return
        }
        mutable.update { it.copy(loading = true, error = null) }
        try {
            val answer = extensions?.notificationCategories()
            val categories = answer?.categories.orEmpty()
            mutable.update { it.copy(categories = categories, loading = false) }
            if (answer != null) {
                // Channel upsert is best-effort side work: a NotificationManager failure must not hide the switches.
                try { onLoaded?.invoke(categories) }
                catch (cancelled: CancellationException) { throw cancelled }
                catch (_: Exception) { }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(categories = emptyList(), loading = false) }
        }
    }

    /** Flips one category at once. The PUT is the existing contribution switch, so the mute is owner-wide, audited and
     *  reaches the extension as `initialize.active`; the returned detail is ignored because the row keeps its
     *  optimistic value and reverts with a message if the hub refuses. */
    suspend fun toggle(category: ExtensionAlertCategory, on: Boolean, features: Set<String>) {
        if (!canToggle(category, features)) return
        val key = key(category)
        val previous = mutable.value.categories.firstOrNull { same(it, category) }?.enabled ?: category.enabled
        mutable.update {
            it.copy(
                categories = it.categories.map { row -> if (same(row, category)) row.copy(enabled = on) else row },
                changing = it.changing + key,
                error = null,
            )
        }
        try {
            extensions?.setContribution(category.extension.raw, POINT, category.id.raw, on)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val reason = failureReasonText(error).resolve(res)
            mutable.update { current ->
                current.copy(
                    categories = current.categories.map { row ->
                        if (same(row, category)) row.copy(enabled = previous) else row
                    },
                    error = res.getString(R.string.settings_extension_alerts_toggle_failed, reason),
                )
            }
        } finally {
            mutable.update { it.copy(changing = it.changing - key) }
        }
    }

    private fun same(lhs: ExtensionAlertCategory, rhs: ExtensionAlertCategory): Boolean =
        lhs.extension == rhs.extension && lhs.id == rhs.id

    private fun key(category: ExtensionAlertCategory): String =
        "${category.extension.raw}/${category.id.raw}"

    companion object {
        /** The manifest contribution point whose items are alert categories (#13402). */
        const val POINT = "notification_categories"
    }
}
