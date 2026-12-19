package persona.feature.settings

import android.content.ClipboardManager
import android.widget.Toast
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionWebBundleTier
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons

@Composable
internal fun ExtensionWebBundleEntry(
    extensions: ExtensionManagement, destination: WebBundleDestination, title: String, onBack: (() -> Unit)?, onStandard: (String) -> Unit,
) {
    val (manager, place, api) = destination
    val fallback = place?.fallbackUi?.takeIf { it.isNotBlank() }?.let { id -> { onStandard(id) } }
    if (place == null || api == null) {
        JListPage(title = title, onBack = onBack, actions = { ExtensionSheetClose() }) {
            item {
                if (place == null) JLoading() else JNotice(stringResource(R.string.settings_ext_unavailable),
                    actionLabel = fallback?.let { stringResource(R.string.settings_bundle_standard) }, onAction = fallback)
            }
        }
    } else ExtensionWebBundleHost(extensions, api, place, manager, title, onBack, fallback)
}

@Composable
internal fun ExtensionWebBundleHost(
    extensions: ExtensionManagement,
    api: ExtensionWebBundleApi,
    place: ExtensionUiPlace,
    manager: String?,
    title: String,
    onBack: (() -> Unit)?,
    onFallback: (() -> Unit)?,
) {
    val hostContext = LocalContext.current
    val context = hostContext.applicationContext
    val scope = rememberCoroutineScope()
    val palette = PersonaTheme.palette
    val shapes = PersonaTheme.shapes
    val theme = remember(palette, shapes) { HtmlThemeTokens.from(palette, shapes) }
    val latestTheme by rememberUpdatedState(theme)
    val page = remember(api, place.extension, place.id, place.webBundle, manager, hostContext, title) {
        WebBundlePage(scope, api, place, manager, assemble = { status ->
            val payload = api.loadWebBundlePayload(place.extension, place.id, status.digest, status.identity.manager)
            withContext(Dispatchers.Default) {
                val script = context.resources.openRawResource(R.raw.extension_web_bundle).bufferedReader().use { it.readText() }
                WebBundleAssembler(payload).build(status, latestTheme, script)
            }
        }, copy = { action ->
            val clipboard = context.getSystemService(ClipboardManager::class.java)
            clipboard != null && ExtensionClipboard.shared.write(clipboard, action)
        }, biometrics = AndroidWebBundleBiometrics(hostContext, title), reportError = { message ->
            Toast.makeText(hostContext, message, Toast.LENGTH_SHORT).show()
        })
    }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(page) { onDispose(page::stop) }
    LaunchedEffect(page, lifecycle) {
        launch { api.revocations.collect(page::revoked) }
        launch { extensions.uiEvents.collect(page::invalidate) }
        launch { extensions.changes.collect { page.refresh() } }
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { page.refresh() }
    }
    JPage(title, onBack = onBack, actions = { ExtensionSheetClose() }, edges = false) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
            WebBundleControls(page.status, page.busy, onFallback?.let { { page.stop(); it() } }) { page.decide(false) }
            val status = page.status
            val run = page.run
            when {
                page.failure -> JNotice(
                    stringResource(if (page.revokeFailed) R.string.settings_bundle_revoke_failed else R.string.settings_bundle_failed),
                    Modifier.padding(Tokens.Space.l), actionLabel = stringResource(R.string.settings_ext_retry),
                    onAction = { if (page.revokeFailed) page.decide(false) else page.refresh() },
                )
                status != null && !status.enabled -> WebBundleReview(status, page.busy) { page.decide(true) }
                run != null -> key(run) {
                    LaunchedEffect(run) {
                        delay(15_000)
                        if (!run.bridge.ready && page.run === run) page.failed()
                    }
                    AndroidView(
                        modifier = Modifier.weight(1f).fillMaxWidth().clipToBounds(),
                        factory = { activity -> WebBundleSandbox(activity).also { sandbox ->
                            run.sandbox = sandbox
                            try { sandbox.open(run.document, run.bridge, page::failed) }
                            catch (_: Exception) { page.failed() }
                        } },
                        update = { run.bridge.updateTheme(theme) },
                        onRelease = { it.release() },
                    )
                }
                else -> JLoading()
            }
        }
    }
    page.confirmation?.let { WebBundleConfirmation(title, it) }
}

@Composable
internal fun WebBundleConfirmation(title: String, prompt: WebBundlePage.Confirmation) {
    JDialog(onDismiss = { prompt.answer.complete(false) }, title = stringResource(R.string.settings_bundle_confirm),
        text = stringResource(R.string.settings_bundle_action, title, prompt.name), destructive = prompt.destructive,
        confirm = stringResource(R.string.settings_bundle_continue) to { val _ = prompt.answer.complete(true) })
}

@Composable
internal fun WebBundleControls(status: WebBundleStatus?, busy: Boolean, fallback: (() -> Unit)?, revoke: () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Box(Modifier.weight(1f)) {
            when (status?.provenance) {
                null -> Unit
                WebBundleSource.Official -> Text(stringResource(R.string.settings_bundle_official),
                    style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                WebBundleSource.ThirdParty -> JTag(stringResource(R.string.settings_bundle_signed, status.publisher), Tone.Caution)
                else -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    JIcon(PersonaIcons.allowEverything, null, tint = PersonaTheme.palette.danger.dot, decorative = true)
                    Text(stringResource(R.string.settings_bundle_unsigned), color = PersonaTheme.palette.danger.text,
                        style = PersonaTheme.type.callout, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        if (fallback != null) JButton(stringResource(R.string.settings_bundle_standard), fallback, enabled = !busy, kind = JButtonKind.Quiet, size = JButtonSize.Medium)
        if (status?.enabled == true) JIconButton(PersonaIcons.interrupt, stringResource(R.string.settings_bundle_stop), revoke,
            enabled = !busy, tint = PersonaTheme.palette.danger.text)
    }
}

@Composable
internal fun WebBundleReview(status: WebBundleStatus, busy: Boolean, allow: () -> Unit) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(Tokens.Space.l),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        JCard(Modifier.fillMaxWidth()) {
            Text(stringResource(if (status.revoked) R.string.settings_bundle_stopped else R.string.settings_bundle_review),
                style = type.headline, color = palette.ink)
            Text(stringResource(if (status.tier == ExtensionWebBundleTier.Static) R.string.settings_bundle_static else R.string.settings_bundle_risk),
                Modifier.padding(top = Tokens.Space.s), style = type.body, color = palette.ink2)
            if (status.queries.isNotEmpty()) WebBundleDetail(stringResource(R.string.settings_bundle_queries), status.queries)
            if (status.actions.allowed.isNotEmpty()) WebBundleDetail(stringResource(R.string.settings_bundle_actions), status.actions.allowed)
            if (status.biometricActions.isNotEmpty()) WebBundleDetail(stringResource(R.string.settings_bundle_biometric), status.biometricActions)
            if (status.biometricOrConfirmActions.isNotEmpty()) WebBundleDetail(stringResource(R.string.settings_bundle_biometric_or_confirm), status.biometricOrConfirmActions)
            WebBundleDetail(stringResource(R.string.settings_bundle_files), status.files.map { it.path })
        }
        JButton(stringResource(R.string.settings_bundle_allow), allow, Modifier.fillMaxWidth(), enabled = !busy, loading = busy)
    }
}

@Composable
private fun WebBundleDetail(label: String, items: List<String>) {
    Text(label, Modifier.padding(top = Tokens.Space.m), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink)
    Text(items.joinToString("\n"), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
}
