package persona.feature.settings

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.api.PushGradingApi

@EntryPoint
@InstallIn(SingletonComponent::class)
interface PushGradingSettingsEntryPoint {
    fun pushGrading(): PushGradingApi
}

/**
 * Resolves the active [PushGradingApi] for Settings › Notifications & Labs, returning null
 * in demo mode or in standalone unit tests without Hilt wiring when no fake was passed on [SettingsServices].
 */
@Composable
internal fun rememberPushGradingApi(services: SettingsServices): PushGradingApi? {
    if (services.demo) return null
    val explicit = services.pushGrading
    val context = LocalContext.current.applicationContext
    return remember(explicit, context) {
        explicit ?: runCatching {
            EntryPointAccessors.fromApplication(context, PushGradingSettingsEntryPoint::class.java).pushGrading()
        }.getOrNull()
    }
}
