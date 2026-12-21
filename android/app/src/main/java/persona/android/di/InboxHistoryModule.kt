package persona.android.di

import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Singleton
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.map
import persona.android.AppText
import persona.android.R
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.AssistantNotificationsEvent
import persona.core.contracts.AssistantNotificationsResponse
import persona.core.contracts.PushGradingEvent
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult
import persona.core.contracts.api.InteractionCenter
import persona.core.hub.HttpInboxHistoryApi
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@Module
@InstallIn(SingletonComponent::class)
object InboxHistoryModule {
    @Provides
    @Singleton
    fun inboxHistory(
        runtime: ConnectionRuntime,
        stacks: GroupStacks,
        interactions: InteractionCenter,
        assistant: AssistantRepository,
    ): InboxHistoryApi = RoutedInboxHistoryApi(runtime, stacks, interactions, assistant)
}

@OptIn(ExperimentalCoroutinesApi::class)
private class RoutedInboxHistoryApi(
    private val runtime: ConnectionRuntime,
    private val stacks: GroupStacks,
    private val interactions: InteractionCenter,
    private val assistant: AssistantRepository,
) : InboxHistoryApi {
    private fun api(): InboxHistoryApi {
        val data = runtime.scopedData.value
            ?: throw HubFailure(HubError.NoNetwork, AppText.get(R.string.app_error_pair_first), retryable = false)
        return HttpInboxHistoryApi(
            connection = runtime.connectionFor(data),
            isCurrent = { runtime.scopedData.value === data },
            knownTodoIdsProvider = ::knownTodoIds,
            waitingRequestIdsProvider = ::waitingRequestIds,
            defaultMachineIdProvider = ::defaultMachineId,
            invalidations = invalidations,
        )
    }

    override val invalidations: Flow<Unit> = runtime.scopedData.flatMapLatest { data ->
        if (data == null) emptyFlow()
        else runtime.connectionFor(data).events
            .filter { it is AssistantNotificationsEvent || it is PushGradingEvent }
            .map { Unit }
    }

    override fun knownTodoIds(): Set<String> =
        stacks.selected.value?.tasks?.todos?.value?.mapTo(mutableSetOf()) { it.id }.orEmpty()

    override fun waitingRequestIds(): Set<String> {
        val ids = mutableSetOf<String>()
        interactions.pending.value.mapTo(ids) { it.id }
        stacks.selected.value?.tasks?.todos?.value.orEmpty()
            .filter { it.doneAt == null && it.cancelledAt == null && (it.ask != null || it.decisionReview != null) }
            .mapTo(ids) { it.id }
        return ids
    }

    override fun defaultMachineId(): String? = assistant.assistant.value.mainSession?.machineId

    override suspend fun notifications(
        limit: Int,
        manager: String?,
    ): InboxHistoryFetchResult<AssistantNotificationsResponse> =
        if (runtime.scopedData.value == null) InboxHistoryFetchResult.Unsupported
        else api().notifications(limit, manager)

    override suspend fun setNotificationAck(
        id: String,
        handled: Boolean,
        manager: String?,
    ): AssistantNotificationRecord? = api().setNotificationAck(id, handled, manager)

    override suspend fun pushGradingEnabled(): Boolean? =
        if (runtime.scopedData.value == null) null else api().pushGradingEnabled()

    override suspend fun heldPushes(): PushInterceptsResponse? =
        if (runtime.scopedData.value == null) null else api().heldPushes()
}
