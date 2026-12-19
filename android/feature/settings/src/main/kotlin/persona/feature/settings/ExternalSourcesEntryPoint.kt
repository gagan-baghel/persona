package persona.feature.settings

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.designsystem.currentAssistant

@EntryPoint
@InstallIn(SingletonComponent::class)
interface ExternalSourcesSettingsEntryPoint {
    fun externalSources(): ExternalSourcesApi
}

/**
 * Resolves the active [ExternalSourcesApi] scoped to the current assistant, returning null in demo mode
 * or in standalone unit tests without Hilt wiring when no test fake was supplied on [SettingsServices].
 */
@Composable
internal fun rememberExternalSourcesApi(services: SettingsServices): ExternalSourcesApi? {
    if (services.demo) return null
    val assistant = currentAssistant()
    val explicit = services.externalSources
    val context = LocalContext.current.applicationContext
    val base = remember(explicit, context) {
        explicit ?: runCatching {
            EntryPointAccessors.fromApplication(context, ExternalSourcesSettingsEntryPoint::class.java).externalSources()
        }.getOrNull()
    } ?: return null
    val roster = assistant.roster
    val id = assistant.id
    return remember(base, roster?.defaultManagerId, id) {
        if (explicit != null) {
            base
        } else if (roster != null && id.isNotBlank() && id != roster.defaultManagerId) {
            base.forManager(id)
        } else if (roster != null) {
            base.forManager("")
        } else {
            base
        }
    }
}
