package persona.android.di

import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Singleton
import persona.android.AppText
import persona.android.R
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.UrgentCallRingStatus
import persona.core.hub.HttpPushGradingRepository
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@Module
@InstallIn(SingletonComponent::class)
object PushGradingModule {
    @Provides
    @Singleton
    fun pushGrading(runtime: ConnectionRuntime, stacks: GroupStacks): PushGradingApi =
        RoutedPushGradingApi(runtime, stacks)
}

private class RoutedPushGradingApi(
    private val runtime: ConnectionRuntime,
    private val stacks: GroupStacks,
) : PushGradingApi {
    private fun api(): PushGradingApi {
        val data = runtime.scopedData.value
            ?: throw HubFailure(HubError.NoNetwork, AppText.get(R.string.app_error_pair_first), retryable = false)
        return HttpPushGradingRepository(
            connection = runtime.connectionFor(data),
            isCurrent = { runtime.scopedData.value === data },
            knownTodoIdsProvider = ::knownTodoIds,
        )
    }

    override fun knownTodoIds(): Set<String> =
        stacks.selected.value?.tasks?.todos?.value?.mapTo(mutableSetOf()) { it.id }.orEmpty()

    override suspend fun pushGradingEnabled() = api().pushGradingEnabled()

    override suspend fun setPushGradingEnabled(enabled: Boolean) = api().setPushGradingEnabled(enabled)

    override suspend fun heldPushes() = api().heldPushes()

    override suspend fun attentionMode(manager: String?) = api().attentionMode(manager)

    override suspend fun setAttentionMode(request: AttentionUpdateRequest, manager: String?) =
        api().setAttentionMode(request, manager)

    override suspend fun urgentCallRing(manager: String?) = api().urgentCallRing(manager)

    override suspend fun setUrgentCallRingComputers(
        current: UrgentCallRingStatus,
        ringComputers: Boolean,
        manager: String?,
    ) = api().setUrgentCallRingComputers(current, ringComputers, manager)

    override suspend fun workspaceAttentionPrefs(manager: String?) = api().workspaceAttentionPrefs(manager)

    override suspend fun saveWorkspaceDigestWindow(minutes: Int, manager: String?) =
        api().saveWorkspaceDigestWindow(minutes, manager)
}
