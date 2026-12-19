package persona.android.di

import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Singleton
import persona.android.AppText
import persona.android.R
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.hub.HttpExternalSourcesRepository
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@Module
@InstallIn(SingletonComponent::class)
object ExternalSourcesModule {
    @Provides
    @Singleton
    fun externalSources(runtime: ConnectionRuntime): ExternalSourcesApi = RoutedExternalSourcesApi(runtime, null)
}

private class RoutedExternalSourcesApi(
    private val runtime: ConnectionRuntime,
    private val pinnedManager: String?,
) : ExternalSourcesApi {
    private fun api(): ExternalSourcesApi {
        val data = runtime.scopedData.value
            ?: throw HubFailure(HubError.NoNetwork, AppText.get(R.string.app_error_pair_first), retryable = false)
        val base = HttpExternalSourcesRepository(
            connection = runtime.connectionFor(data),
            isCurrent = { runtime.scopedData.value === data },
        )
        return if (pinnedManager == null) base else base.forManager(pinnedManager)
    }

    override fun forManager(manager: String?): ExternalSourcesApi =
        RoutedExternalSourcesApi(runtime, manager.orEmpty())

    override suspend fun listBindings(
        targetKind: String?,
        targetId: String?,
        provider: String?,
        externalRef: ExternalRef?,
    ) = api().listBindings(targetKind, targetId, provider, externalRef)

    override suspend fun saveBinding(input: ExternalBindingInput, id: String?) =
        api().saveBinding(input, id)

    override suspend fun deleteBinding(id: String) =
        api().deleteBinding(id)

    override suspend fun lookupBindings(externalRef: ExternalRef) =
        api().lookupBindings(externalRef)

    override suspend fun bindingSummary(
        provider: String?,
        channel: String?,
        range: ExternalSummaryRange,
        window: ExternalSummaryWindow?,
    ) = api().bindingSummary(provider, channel, range, window)

    override suspend fun readPolicy(externalRef: ExternalRef) =
        api().readPolicy(externalRef)

    override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) =
        api().readPoliciesBatch(externalRefs)

    override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) =
        api().savePolicy(externalRef, policy)

    override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) =
        api().effectivePolicy(externalRef, bindingId)

    override suspend fun directions() =
        api().directions()

    override suspend fun todos() =
        api().todos()

    override suspend fun readDirectionDetail(id: String, before: String?, limit: Int?) =
        api().readDirectionDetail(id, before, limit)

    override suspend fun renameDirection(id: String, name: String) =
        api().renameDirection(id, name)

    override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?) =
        api().updateDirectionNotes(id, notes, notesAt)

    override suspend fun fileSessionToDirection(machineId: String, sessionId: String, direction: String?) =
        api().fileSessionToDirection(machineId, sessionId, direction)
}
