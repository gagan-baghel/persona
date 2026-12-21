package persona.android.di

import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Singleton
import persona.android.AppText
import persona.android.R
import persona.core.contracts.api.AgentShareFailure
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.SharingSite
import persona.core.contracts.api.SharingSiteApi
import persona.core.hub.HttpHubOpsRepository
import persona.core.hub.HttpSharingSite
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@Module
@InstallIn(SingletonComponent::class)
object HubOpsModule {
    @Provides
    @Singleton
    fun hubOps(runtime: ConnectionRuntime): HubOpsApi = RoutedHubOpsApi(runtime)

    @Provides
    @Singleton
    fun sharingSite(runtime: ConnectionRuntime): SharingSiteApi = RoutedSharingSiteApi(runtime)
}

private class RoutedSharingSiteApi(
    private val runtime: ConnectionRuntime,
) : SharingSiteApi {
    override val connectedHubUrl: String?
        get() {
            val data = runtime.scopedData.value ?: return null
            return runtime.connectionFor(data).route.value?.endpoint?.url
        }

    private fun api(): SharingSiteApi {
        val data = runtime.scopedData.value ?: throw AgentShareFailure("unavailable")
        return HttpSharingSite(
            connection = runtime.connectionFor(data),
            isCurrent = { runtime.scopedData.value === data },
        )
    }

    override suspend fun site(): SharingSite = api().site()

    override suspend fun setSite(origin: String): SharingSite = api().setSite(origin)
}

private class RoutedHubOpsApi(
    private val runtime: ConnectionRuntime,
) : HubOpsApi {
    private fun api(): HubOpsApi {
        val data = runtime.scopedData.value
            ?: throw HubFailure(HubError.NoNetwork, AppText.get(R.string.app_error_pair_first), retryable = false)
        return HttpHubOpsRepository(
            connection = runtime.connectionFor(data),
            isCurrent = { runtime.scopedData.value === data },
        )
    }

    override suspend fun listBackups() = api().listBackups()

    override suspend fun backupScope(path: String?) = api().backupScope(path)

    override suspend fun backupEntries(id: String, path: String?) = api().backupEntries(id, path)

    override suspend fun applyBackup(id: String) = api().applyBackup(id)

    override suspend fun saveBackupSettings(directory: String?, retain: Int?) =
        api().saveBackupSettings(directory, retain)

    override suspend fun getExtensionMarketSettings(manager: String) =
        api().getExtensionMarketSettings(manager)

    override suspend fun setExtensionMarketSettings(manager: String, settings: ExtensionMarketSettings) =
        api().setExtensionMarketSettings(manager, settings)
}
