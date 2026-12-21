package persona.feature.settings

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.SharingSite
import persona.core.contracts.api.SharingSiteApi
import persona.core.contracts.api.SharingSiteOrigin
import persona.core.designsystem.UiText

internal enum class SharingSiteSavedNotice { Saved, RestoredDefault, Cleared }

internal enum class SharingSiteSaveDisabledReason { EmptyOptional, EmptyPrivate, Unchanged }

internal data class SharingSiteSettingsUiState(
    val site: SharingSite? = null,
    val suggestedPublicOrigin: String? = null,
    val draftOrigin: String = "",
    val loading: Boolean = false,
    val saving: Boolean = false,
    val olderHub: Boolean = false,
    val errorCode: String? = null,
    val savedNotice: SharingSiteSavedNotice? = null,
) {
    val trimmedDraft: String get() = draftOrigin.trim()
    val hasOrigin: Boolean get() = site?.origin?.isNotBlank() == true
    val isCustomOrigin: Boolean get() = site?.source == SharingSite.SOURCE_SETTINGS && hasOrigin
    val canSaveDraft: Boolean
        get() = !loading && !saving && site?.canEdit == true &&
            trimmedDraft.isNotEmpty() && (!isCustomOrigin || trimmedDraft != site.origin)
    val canRevertToHubAddress: Boolean
        get() = !loading && !saving && site?.canEdit == true && isCustomOrigin
    val saveDisabledReason: SharingSiteSaveDisabledReason?
        get() {
            if (loading || saving || site?.canEdit != true || canSaveDraft) return null
            return when {
                trimmedDraft.isNotEmpty() && isCustomOrigin && trimmedDraft == site.origin -> SharingSiteSaveDisabledReason.Unchanged
                hasOrigin -> SharingSiteSaveDisabledReason.EmptyOptional
                else -> SharingSiteSaveDisabledReason.EmptyPrivate
            }
        }
}

/** Controller for Settings › Hub › Sharing links (`GET`/`PUT /api/v1/sharing/site`). */
internal class SharingSiteSettingsModel(private val api: SharingSiteApi) {
    private val mutable = MutableStateFlow(
        SharingSiteSettingsUiState(suggestedPublicOrigin = SharingSiteOrigin.publicOrigin(api.connectedHubUrl)),
    )
    val state: StateFlow<SharingSiteSettingsUiState> = mutable.asStateFlow()

    fun updateDraft(value: String) {
        mutable.update { current ->
            if (current.saving) current else current.copy(draftOrigin = value, errorCode = null, savedNotice = null)
        }
    }

    suspend fun load() {
        if (mutable.value.loading) return
        val suggested = SharingSiteOrigin.publicOrigin(api.connectedHubUrl)
        mutable.update {
            it.copy(
                loading = true,
                olderHub = false,
                errorCode = null,
                savedNotice = null,
                suggestedPublicOrigin = suggested,
            )
        }
        try {
            val loaded = api.site()
            mutable.update {
                it.copy(
                    site = loaded,
                    draftOrigin = if (loaded.source == SharingSite.SOURCE_SETTINGS) loaded.origin else "",
                    loading = false,
                    olderHub = false,
                    errorCode = null,
                    suggestedPublicOrigin = SharingSiteOrigin.publicOrigin(api.connectedHubUrl),
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val coded = error as? HubCodedFailure
            if (isMissingSharingSiteEndpoint(coded)) {
                mutable.update {
                    it.copy(site = null, loading = false, olderHub = true, errorCode = null)
                }
            } else {
                mutable.update {
                    it.copy(loading = false, errorCode = coded?.code ?: "site_unavailable")
                }
            }
        }
    }

    suspend fun saveDraft() {
        val current = mutable.value
        if (!current.canSaveDraft) return
        save(current.trimmedDraft)
    }

    suspend fun useSuggestedOrigin() {
        val current = mutable.value
        val suggested = current.suggestedPublicOrigin ?: return
        if (current.loading || current.saving || current.site?.canEdit != true) return
        save(suggested)
    }

    suspend fun useHubAddress() {
        if (!mutable.value.canRevertToHubAddress) return
        save("")
    }

    suspend fun save(origin: String) {
        if (mutable.value.saving) return
        val trimmed = origin.trim()
        mutable.update { it.copy(saving = true, errorCode = null, savedNotice = null) }
        try {
            val updated = api.setSite(trimmed)
            val notice = when {
                trimmed.isNotEmpty() -> SharingSiteSavedNotice.Saved
                updated.defaultOrigin.isNotBlank() -> SharingSiteSavedNotice.RestoredDefault
                else -> SharingSiteSavedNotice.Cleared
            }
            mutable.update {
                it.copy(
                    site = updated,
                    draftOrigin = if (updated.source == SharingSite.SOURCE_SETTINGS) updated.origin else "",
                    saving = false,
                    errorCode = null,
                    savedNotice = notice,
                    suggestedPublicOrigin = SharingSiteOrigin.publicOrigin(api.connectedHubUrl),
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val coded = error as? HubCodedFailure
            mutable.update {
                it.copy(saving = false, errorCode = coded?.code ?: "site_unavailable")
            }
        }
    }

    companion object {
        internal fun isMissingSharingSiteEndpoint(failure: HubCodedFailure?): Boolean {
            if (failure == null) return false
            if (failure.status in setOf(404, 405, 501)) return true
            return failure.code in setOf("route_not_found", "method_not_allowed", "not_implemented", "hub_outdated")
        }
    }
}

/** Plain-language mapping for `PUT /api/v1/sharing/site` error codes (preserving `site_same_as_app` for older hubs). */
internal fun sharingSiteErrorText(code: String?): UiText = UiText.Res(when (code) {
    "site_invalid" -> R.string.settings_sharing_site_invalid
    "site_private_address" -> R.string.settings_sharing_site_private_address
    "site_same_as_app" -> R.string.settings_sharing_site_same_as_app
    "site_conflict" -> R.string.settings_sharing_site_conflict
    "site_private_network" -> R.string.settings_sharing_site_private_network
    "site_config" -> R.string.settings_sharing_site_config
    "site_member_hub" -> R.string.settings_sharing_site_member_hub
    "site_needs_admin" -> R.string.settings_sharing_site_needs_admin
    else -> R.string.settings_sharing_site_failure
})

internal fun sharingSiteReadOnlyText(site: SharingSite): UiText = UiText.Res(when {
    site.reason == "config" -> R.string.settings_sharing_from_config
    site.reason == "private_network" -> R.string.settings_sharing_site_private_network
    site.reason == "member_hub" -> R.string.settings_sharing_site_member_hub
    site.privateNetwork && site.origin.isBlank() -> R.string.settings_sharing_private_needs_admin
    else -> R.string.settings_sharing_site_needs_admin
})
