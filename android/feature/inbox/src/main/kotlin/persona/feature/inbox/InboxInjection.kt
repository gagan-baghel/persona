package persona.feature.inbox

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.LocalContext
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.api.InboxHistoryApi

val LocalInboxHistoryApi = staticCompositionLocalOf<InboxHistoryApi?> { null }

@EntryPoint
@InstallIn(SingletonComponent::class)
interface InboxEntryPoint {
    fun inboxRepository(): InboxRepository
    fun inboxHistoryApi(): InboxHistoryApi
}

@Composable
internal fun injectedInboxRepository(): InboxRepository {
    val context = LocalContext.current.applicationContext
    return remember(context) { EntryPointAccessors.fromApplication(context, InboxEntryPoint::class.java).inboxRepository() }
}

@Composable
internal fun injectedInboxHistoryApiOrNull(): InboxHistoryApi? {
    val context = LocalContext.current.applicationContext
    return remember(context) {
        runCatching { EntryPointAccessors.fromApplication(context, InboxEntryPoint::class.java).inboxHistoryApi() }
            .getOrNull()
    }
}
