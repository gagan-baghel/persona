package persona.android.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import persona.android.R
import persona.core.hub.SignedUrlResult
import persona.core.navigation.ChatRoute
import persona.core.navigation.HubFileRoute
import persona.core.navigation.Navigator
import persona.feature.files.FilesPane
import persona.feature.files.SessionFilesScreen

/**
 * Handles tokenless `/file?...` links copied from web conversations (`web/src/views/FileOpenPage.tsx`).
 *
 * - Machine files (`?machine=<mid>&path=<path>` or `?target=/api/v1/machines/<mid>/file/download?...`) open
 *   directly in the native [SessionFilesScreen] over `Authorization: Bearer`.
 * - Other allowed `/api/v1/...` targets mint a short-lived single-resource signed URL via `POST /api/v1/auth/url-sign`
 *   when the hub advertises `url_sign`, without ever placing long-lived device tokens in URLs.
 */
@Composable
internal fun HubFileHandoffPage(
    route: HubFileRoute,
    session: ShellSession,
    navigator: Navigator,
    uriHandler: UriHandler,
) {
    val files = session.files
    if (route.isMachineFile && files != null) {
        val machines by session.sessions.machines.collectAsStateWithLifecycle()
        val machineId = requireNotNull(route.machineId)
        val machine = machines.firstOrNull { it.id == machineId }
        SessionFilesScreen(
            session = ChatRoute(machineId, ""),
            cwd = route.cwd.orEmpty().ifBlank { "~" },
            api = files,
            onBackToChat = navigator::back,
            onInsertPath = {},
            initialPane = FilesPane.Files,
            initialPath = route.path,
            connection = session.connection.state,
            home = machine?.home,
            machineOs = machine?.os,
        )
        return
    }

    val targetApiPath = route.targetApiPath
    val signer = session.urlSigner
    if (targetApiPath == null || signer == null) {
        UnavailablePage(stringResource(R.string.app_page_unavailable), navigator)
        return
    }

    var unavailable by remember(route) { mutableStateOf(false) }
    LaunchedEffect(route, signer) {
        val result = try {
            signer.sign(targetApiPath, fresh = true)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        if (result is SignedUrlResult.Signed) {
            val opened = runCatching { uriHandler.openUri(result.url) }.isSuccess
            if (opened) navigator.back() else unavailable = true
        } else {
            unavailable = true
        }
    }

    if (unavailable) {
        UnavailablePage(stringResource(R.string.app_page_unavailable), navigator)
    } else {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator()
        }
    }
}
