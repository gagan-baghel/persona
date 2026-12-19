package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import kotlinx.coroutines.launch
import persona.core.contracts.api.FeishuBotSettings
import persona.core.contracts.api.FeishuBotStatus
import persona.core.contracts.api.FeishuTokenSource
import persona.core.designsystem.*
import java.time.Instant

/** The bot's state in words (web `lib/feishu-bot.ts` stateText, iOS `FeishuBotModel.stateText`). */
internal fun feishuBotState(res: Resources, status: FeishuBotStatus?, loading: Boolean): String = when {
    status == null -> res.getString(if (loading) R.string.settings_feishu_bot_state_checking else R.string.settings_feishu_bot_state_unreadable)
    !status.enabled -> res.getString(R.string.settings_feishu_bot_state_off)
    !status.isConfigured -> res.getString(R.string.settings_feishu_bot_state_no_credentials)
    !status.connected -> status.error?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_feishu_bot_state_error, it) }
        ?: res.getString(R.string.settings_feishu_bot_state_connecting)
    status.owner == null -> res.getString(R.string.settings_feishu_bot_state_connected_unpaired)
    else -> res.getString(R.string.settings_feishu_bot_state_connected)
}

private fun feishuBotStatus(status: FeishuBotStatus?): Status = when {
    status == null || !status.enabled -> Status.Offline
    status.connected && status.owner != null -> Status.Unread
    else -> Status.Idle
}

@Composable
private fun feishuBotDomainLabel(domain: String): String = when (domain) {
    "feishu" -> stringResource(R.string.settings_feishu_bot_platform_feishu)
    "lark" -> stringResource(R.string.settings_feishu_bot_platform_lark)
    else -> domain
}

/**
 * Settings › Lark bot (#2806, iOS `FeishuBotView`, docs/extensions/bots.md): how the bot is doing and its switch, its app
 * credentials (verified by the hub before it keeps them, or supplied by an installed token-provider extension), the agents
 * chatted with in Feishu and how to make the bot. Pairing, its features and a test message are on its channel's page
 * (Settings › Channels › Lark bot), which links here.
 */
@Composable
internal fun FeishuBotPage(api: FeishuBotSettings?, onBack: () -> Unit, larkBot: LarkBotEntry = LarkBotEntry.Offered) {
    val res = LocalResources.current
    // The hub's Lark module is off (#15995): nothing here can work, so nothing is asked of the hub and no control shows.
    if (larkBot == LarkBotEntry.ModuleOff) {
        LarkBotOffPage(stringResource(R.string.settings_feishu_bot_title), onBack)
        return
    }
    if (api == null) {
        JListPage(title = stringResource(R.string.settings_feishu_bot_title), onBack = onBack) {
            item { JNotice(stringResource(R.string.settings_src_channels_demo)) }
        }
        return
    }
    val model = remember(api) { FeishuBotModel(api) }
    val state by model.state.collectAsState()
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    LaunchedEffect(model) { model.load() }
    val status = state.status
    // The daily sync into the knowledge base (#15392): read again with the bot, so a new chat bot shows there too.
    val sync = remember(api) { api.sync?.let { LarkSyncModel(it, scope) } }
    val syncState = sync?.state?.collectAsState()?.value
    LaunchedEffect(sync, status?.appId) { sync?.load() }
    if (sync != null && syncState != null) LarkSyncEffects(sync, syncState)
    // Group access (#16848): who else may @ the bot. Hidden until the bot is paired and the hub has the route.
    val groupAccess = remember(api) { api.groupAccess?.let { FeishuGroupAccessModel(it) } }
    val groupState = groupAccess?.state?.collectAsState()?.value
    LaunchedEffect(groupAccess, status?.owner) { if (status?.owner != null) groupAccess?.load() }
    JListPage(title = stringResource(R.string.settings_feishu_bot_title), onBack = onBack, largeTitle = false,
        refreshing = state.loading && status != null, onRefresh = { scope.launch { model.load(); sync?.load(); if (status?.owner != null) groupAccess?.load() } }) {
        item("status") {
            Column {
                JGroupItem(GroupPosition(first = true, last = false), Modifier.padding(top = Tokens.Space.s)) {
                    JRow(status?.botName?.takeIf(String::isNotBlank) ?: stringResource(R.string.settings_feishu_bot_title),
                        leading = { JBrandMark(Brand.Lark, Tokens.Space.xl) },
                        trailing = { JStateLabel(feishuBotState(res, status, state.loading), feishuBotStatus(status),
                            problem = status?.enabled == true && !status.connected && !status.error.isNullOrBlank()) })
                }
                JGroupItem(GroupPosition(first = false, last = status?.lastEventAt?.takeIf { it > 0 } == null)) {
                    JSwitchRow(stringResource(R.string.settings_feishu_bot_enable), status?.enabled == true,
                        { on -> scope.launch { model.setEnabled(on) } }, enabled = status != null && !state.busy)
                }
                status?.lastEventAt?.takeIf { it > 0 }?.let { at ->
                    JGroupItem(GroupPosition(first = false, last = true)) {
                        JRow(stringResource(R.string.settings_feishu_bot_last_event), value = agoText(res, Instant.ofEpochSecond(at)))
                    }
                }
                state.error?.let { JNotice(it.resolve(res), Modifier.padding(top = Tokens.Space.s), status = Status.NeedsYou) }
                SettingsCaption(stringResource(R.string.settings_feishu_bot_footer), Modifier.padding(vertical = Tokens.Space.s))
            }
        }
        item("credentials") {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                JSectionHeader(stringResource(R.string.settings_feishu_bot_credentials))
                JTextField(state.appId, { model.edit(appId = it) }, Modifier.fillMaxWidth(), label = "App ID", // i18n-ignore: the Feishu / Lark console's own name, same on iOS / web
                    placeholder = stringResource(R.string.settings_feishu_bot_required), singleLine = true,
                    enabled = !state.appLocked && !state.busy,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Ascii, autoCorrectEnabled = false))
                if (state.supportsTokenSource) {
                    TokenSourceChoice(state, model)
                }
                if (!state.extensionSelected) {
                    JTextField(state.appSecret, { model.edit(appSecret = it) }, Modifier.fillMaxWidth(), label = "App Secret", // i18n-ignore: the Feishu / Lark console's own name, same on iOS / web
                        placeholder = stringResource(if (state.needsSecret) R.string.settings_feishu_bot_required else R.string.settings_feishu_bot_secret_saved),
                        supportingText = if (state.appSecret.isNotEmpty()) stringResource(R.string.settings_feishu_bot_secret_filled) else null,
                        singleLine = true, enabled = !state.busy, visualTransformation = PasswordVisualTransformation(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false))
                    if (state.usesExtension) {
                        SettingsCaption(stringResource(R.string.settings_feishu_bot_token_back_to_secret))
                    }
                }
                if (state.appLocked) {
                    JGroupItem(GroupPosition(first = true, last = true)) {
                        JRow(
                            title = stringResource(R.string.settings_feishu_bot_platform),
                            value = feishuBotDomainLabel(state.domain),
                            enabled = false,
                        )
                    }
                    SettingsCaption(stringResource(R.string.settings_feishu_bot_token_app_locked))
                } else {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        Text(stringResource(R.string.settings_feishu_bot_platform), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2, maxLines = 1)
                        val domains = listOf("feishu", "lark") + listOf(state.domain).filter { it != "feishu" && it != "lark" }
                        JSegmented(domains.map { JSegment(feishuBotDomainLabel(it)) }, domains.indexOf(state.domain).coerceAtLeast(0),
                            { if (!state.busy) model.edit(domain = domains[it]) })
                    }
                }
                if (state.extensionSelected) {
                    TokenProviderControls(state, model, res) {
                        scope.launch {
                            val providerName = state.selectedTokenProviderName
                            when (model.submitTokenSource()) {
                                TokenSourceResult.Tested -> feedback?.notice(res.getString(R.string.settings_feishu_bot_token_test_ok))
                                TokenSourceResult.Switched -> feedback?.notice(
                                    res.getString(
                                        R.string.settings_feishu_bot_token_switched,
                                        model.state.value.selectedTokenProviderName.ifEmpty { providerName },
                                    ),
                                )
                                TokenSourceResult.None -> Unit
                            }
                        }
                    }
                } else {
                    JButton(stringResource(R.string.settings_feishu_bot_verify_save), {
                        scope.launch { if (model.saveCredentials()) feedback?.notice(res.getString(R.string.settings_feishu_bot_credentials_saved)) }
                    }, Modifier.fillMaxWidth(), loading = state.saving, enabled = state.canSave)
                    if (state.unpairs) SettingsCaption(stringResource(R.string.settings_feishu_bot_unpairs))
                    SettingsCaption(stringResource(if (status?.fromConfig == true) R.string.settings_feishu_bot_credentials_from_config
                        else R.string.settings_feishu_bot_credentials_secret_note))
                }
            }
        }
        status?.agents?.takeIf { it.isNotEmpty() }?.let { agents ->
            item("agents-header") { JSectionHeader(stringResource(R.string.settings_feishu_bot_agents), Modifier.padding(top = Tokens.Space.l)) }
            agents.forEachIndexed { i, agent ->
                item("agent-$i-${agent.machineId}-${agent.sessionId}") {
                    JGroupItem(GroupPosition.of(i, agents.size)) { JRow(agent.title, value = agent.machineId) }
                }
            }
        }
        if (sync != null && syncState != null) larkSyncItems(sync, syncState, scope)
        if (status?.owner != null && groupAccess != null && groupState != null) feishuGroupAccessItems(groupAccess, groupState, scope)
        item("howto") {
            Column(Modifier.padding(top = Tokens.Space.l), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                JSectionHeader(stringResource(R.string.settings_feishu_bot_howto))
                listOf(R.string.settings_feishu_bot_step_create_app, R.string.settings_feishu_bot_step_permissions,
                    R.string.settings_feishu_bot_step_sync_permissions, R.string.settings_feishu_bot_step_events, R.string.settings_feishu_bot_step_publish).forEachIndexed { i, step ->
                    Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        Text("${i + 1}", style = PersonaTheme.type.caption, color = PersonaTheme.palette.accent, maxLines = 1)
                        Text(stringResource(step), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                    }
                }
                SettingsCaption(stringResource(R.string.settings_feishu_bot_howto_footer))
            }
        }
    }
}

@Composable
private fun TokenSourceChoice(state: FeishuBotState, model: FeishuBotModel) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(stringResource(R.string.settings_feishu_bot_token_source), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Column {
            JGroupItem(GroupPosition(first = true, last = false)) {
                JRow(
                    title = stringResource(R.string.settings_feishu_bot_token_source_secret),
                    trailing = { JRadio(selected = !state.extensionSelected, onClick = null, enabled = !state.busy) },
                    onClick = { model.selectTokenSource(FeishuTokenSource.Secret) },
                    enabled = !state.busy,
                    role = Role.RadioButton,
                )
            }
            JGroupItem(GroupPosition(first = false, last = true)) {
                val extensionEnabled = state.canSelectExtensionSource && !state.busy
                JRow(
                    title = stringResource(R.string.settings_feishu_bot_token_source_extension),
                    trailing = { JRadio(selected = state.extensionSelected, onClick = null, enabled = extensionEnabled) },
                    onClick = { model.selectTokenSource(FeishuTokenSource.Extension) },
                    enabled = extensionEnabled,
                    role = Role.RadioButton,
                )
            }
        }
        if (state.tokenProviderOptions.isEmpty() && !state.usesExtension) {
            SettingsCaption(stringResource(R.string.settings_feishu_bot_token_source_no_provider))
        }
    }
}

@Composable
private fun TokenProviderControls(
    state: FeishuBotState,
    model: FeishuBotModel,
    res: Resources,
    onSubmit: () -> Unit,
) {
    val status = state.status
    val options = state.tokenProviderOptions
    val canPick = !state.busy && options.size > 1
    var providerMenu by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Column {
            JGroupItem(GroupPosition(first = true, last = !state.usesExtension)) {
                Box {
                    JRow(
                        title = stringResource(R.string.settings_feishu_bot_token_provider),
                        value = state.selectedTokenProviderName,
                        enabled = !state.busy && options.isNotEmpty(),
                        onClick = if (canPick) ({ providerMenu = true }) else null,
                    )
                    if (canPick) {
                        JMenu(
                            expanded = providerMenu,
                            onDismiss = { providerMenu = false },
                            actions = options.map { option ->
                                JAction(label = option.name, checked = option.id == state.tokenProvider) {
                                    model.selectTokenProvider(option.id)
                                }
                            },
                        )
                    }
                }
            }
            if (state.usesExtension) {
                val tokenStatus = status?.validTokenStatus
                val statusText = when {
                    tokenStatus == null -> stringResource(R.string.settings_feishu_bot_token_status_none)
                    tokenStatus.ok -> stringResource(R.string.settings_feishu_bot_token_status_ok, agoText(res, Instant.ofEpochSecond(tokenStatus.at)))
                    else -> stringResource(R.string.settings_feishu_bot_token_status_failed, agoText(res, Instant.ofEpochSecond(tokenStatus.at)))
                }
                val indicatorStatus = when {
                    tokenStatus == null -> Status.Offline
                    tokenStatus.ok -> Status.Unread
                    else -> Status.Idle
                }
                JGroupItem(GroupPosition(first = false, last = true)) {
                    JRow(
                        title = stringResource(R.string.settings_feishu_bot_token_status),
                        subtitle = tokenStatus?.takeIf { !it.ok }?.error,
                        subtitleLines = 4,
                        trailing = {
                            JStateLabel(
                                text = statusText,
                                status = indicatorStatus,
                                problem = tokenStatus?.ok == false,
                            )
                        },
                    )
                }
            }
        }
        if (state.unpairs) {
            JNotice(stringResource(R.string.settings_feishu_bot_token_switch_unpairs), status = Status.NeedsYou)
        }
        state.tokenError?.let {
            JNotice(it.resolve(res), status = Status.NeedsYou)
        }
        JButton(
            text = stringResource(
                if (state.isTestingActiveProvider) R.string.settings_feishu_bot_token_test_again
                else R.string.settings_feishu_bot_token_test_switch,
            ),
            onClick = onSubmit,
            modifier = Modifier.fillMaxWidth(),
            kind = if (state.isTestingActiveProvider) JButtonKind.Secondary else JButtonKind.Primary,
            loading = state.testingTokenSource,
            enabled = state.canSubmitTokenSource,
        )
        if (!state.usesExtension) {
            SettingsCaption(stringResource(R.string.settings_feishu_bot_token_extension_note))
        }
        if (status?.configSecretIgnored == true) {
            JNotice(stringResource(R.string.settings_feishu_bot_token_config_secret_ignored), status = Status.NeedsYou)
        } else if (state.usesExtension) {
            SettingsCaption(stringResource(R.string.settings_feishu_bot_token_extension_secret_note))
        }
    }
}
