package persona.feature.settings

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.api.HubOpsApi

@EntryPoint
@InstallIn(SingletonComponent::class)
interface HubOpsSettingsEntryPoint {
    fun hubOps(): HubOpsApi
}

/**
 * Resolves the active [HubOpsApi] for Settings › Hub, returning null in demo mode or in
 * standalone unit tests without Hilt wiring when no test fake was supplied on [SettingsServices].
 */
@Composable
internal fun rememberHubOpsApi(services: SettingsServices): HubOpsApi? {
    if (services.demo) return null
    val explicit = services.hubOps
    val context = LocalContext.current.applicationContext
    return remember(explicit, context) {
        explicit ?: runCatching {
            EntryPointAccessors.fromApplication(context, HubOpsSettingsEntryPoint::class.java).hubOps()
        }.getOrNull()
    }
}
