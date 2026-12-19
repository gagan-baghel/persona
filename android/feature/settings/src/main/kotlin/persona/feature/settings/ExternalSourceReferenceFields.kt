package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalRef
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.externalsources.ExternalReferenceDraft
import persona.core.domain.externalsources.ExternalReferenceScope
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.domain.externalsources.SourceChoice

@Composable
internal fun ChannelRefFields(
    provider: String,
    channel: String,
    onChange: (String, String) -> Unit,
    fixedProvider: Boolean = false,
    disabled: Boolean = false,
) {
    val res = LocalResources.current
    val kind = ExternalSourcesDraft.providerOf(provider)
    val channelLabelRes = if (kind == "github") R.string.settings_ext_src_github_instance else R.string.settings_ext_src_channel
    val channelPlaceholder = if (kind == "mail") null else stringResource(R.string.settings_ext_src_default_channel)

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (!fixedProvider) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                ExternalSourcesDraft.PROVIDERS.forEach { known ->
                    JChip(
                        text = ExternalSourcesText.providerLabel(res, known),
                        selected = kind == known,
                        onClick = if (disabled) null else ({ onChange(known, channel) }),
                    )
                }
            }
        }
        JTextField(
            value = if (fixedProvider) ExternalSourcesText.providerLabel(res, provider) else provider,
            onValueChange = { if (!fixedProvider) onChange(it, channel) },
            modifier = Modifier.fillMaxWidth().testTag("ext-src-provider-input"),
            label = stringResource(R.string.settings_ext_src_provider),
            singleLine = true,
            enabled = !disabled && !fixedProvider,
        )
        JTextField(
            value = channel,
            onValueChange = { onChange(provider, it) },
            modifier = Modifier.fillMaxWidth().testTag("ext-src-channel-input"),
            label = stringResource(channelLabelRes),
            placeholder = channelPlaceholder,
            singleLine = true,
            enabled = !disabled,
        )
    }
}

@Composable
private fun NodeFields(
    node: ExternalNode,
    kinds: List<String>,
    isContainer: Boolean,
    optional: Boolean,
    disabled: Boolean,
    onChange: (ExternalNode) -> Unit,
) {
    val res = LocalResources.current
    val idLabelRes = when {
        node.kind == "repository" -> R.string.settings_ext_src_repository_path
        node.kind == "issue" || node.kind == "pull_request" -> R.string.settings_ext_src_number
        isContainer -> R.string.settings_ext_src_container_id
        else -> R.string.settings_ext_src_item_id
    }
    val typeLabelRes = if (isContainer) R.string.settings_ext_src_container_type else R.string.settings_ext_src_item_type
    val numeric = idLabelRes == R.string.settings_ext_src_number

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (kinds.size > 1) {
            Text(
                text = stringResource(typeLabelRes),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
            )
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                kinds.forEach { k ->
                    JChip(
                        text = ExternalSourcesText.nodeLabel(res, k),
                        selected = node.kind == k,
                        onClick = if (disabled) null else ({ onChange(node.copy(kind = k)) }),
                    )
                }
            }
        } else if (kinds.isEmpty()) {
            JTextField(
                value = node.kind,
                onValueChange = { onChange(node.copy(kind = it)) },
                modifier = Modifier.fillMaxWidth(),
                label = stringResource(typeLabelRes),
                singleLine = true,
                enabled = !disabled,
            )
        }
        JTextField(
            value = node.id,
            onValueChange = { onChange(node.copy(id = it)) },
            modifier = Modifier
                .fillMaxWidth()
                .testTag(if (isContainer) "ext-src-container-id" else "ext-src-item-id"),
            label = stringResource(idLabelRes),
            placeholder = if (optional) stringResource(R.string.settings_ext_src_optional) else null,
            singleLine = true,
            enabled = !disabled,
            keyboardOptions = if (numeric) KeyboardOptions(keyboardType = KeyboardType.Number) else KeyboardOptions.Default,
        )
    }
}

@Composable
internal fun ReferenceFields(
    value: ExternalReferenceDraft,
    onChange: (ExternalReferenceDraft) -> Unit,
    sources: List<SourceChoice>,
    disabled: Boolean = false,
) {
    val res = LocalResources.current
    var showDetails by remember { mutableStateOf(false) }
    var pickingSource by remember { mutableStateOf(false) }

    val provider = ExternalSourcesDraft.providerOf(value.provider)
    val currentKey = ExternalSourcesDraft.refKey(
        ExternalRef(
            provider = provider,
            channel = value.channel.takeIf { it.isNotEmpty() },
            container = value.container.takeIf { it.id.isNotEmpty() },
            item = value.item.takeIf { it.id.isNotEmpty() },
        ),
    )
    val current = sources.firstOrNull { ExternalSourcesDraft.refKey(it.ref) == currentKey }

    val changeChannel: (String, String) -> Unit = { nextProvider, nextChannel ->
        if (ExternalSourcesDraft.providerOf(nextProvider) == provider) {
            onChange(value.copy(provider = nextProvider, channel = nextChannel))
        } else {
            val fresh = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = ExternalSourcesDraft.providerOf(nextProvider)))
            onChange(fresh.copy(provider = nextProvider, scope = value.scope))
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSectionHeader(stringResource(R.string.settings_ext_src_source))
        if (sources.isNotEmpty()) {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.settings_ext_src_inbox_source),
                    value = current?.label ?: stringResource(R.string.settings_ext_src_manual_source),
                    enabled = !disabled,
                    onClick = { pickingSource = true },
                )
            }
        }
        Text(
            text = stringResource(R.string.settings_ext_src_scope),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            listOf(
                ExternalReferenceScope.Channel to stringResource(R.string.settings_ext_src_scope_channel),
                ExternalReferenceScope.Container to ExternalSourcesText.containerScopeLabel(res, value),
                ExternalReferenceScope.Item to ExternalSourcesText.itemScopeLabel(res, value),
            ).forEach { (scope, label) ->
                JChip(
                    text = label,
                    selected = value.scope == scope,
                    onClick = if (disabled) null else ({
                        if (scope != ExternalReferenceScope.Channel) showDetails = true
                        onChange(value.copy(scope = scope))
                    }),
                )
            }
        }
        if (current == null) {
            ChannelRefFields(
                provider = value.provider,
                channel = value.channel,
                onChange = changeChannel,
                disabled = disabled,
            )
        }
        if (current != null || value.scope != ExternalReferenceScope.Channel) {
            val configured = current != null || value.container.id.isNotEmpty() || value.item.id.isNotEmpty()
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.settings_ext_src_advanced_source),
                    trailing = if (configured) {
                        { JTag(stringResource(R.string.settings_ext_src_advanced_configured)) }
                    } else null,
                    leadingIcon = if (showDetails) PersonaIcons.collapse else PersonaIcons.expand,
                    chevron = false,
                    enabled = !disabled,
                    onClick = { showDetails = !showDetails },
                )
            }
            if (showDetails) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    if (current != null) {
                        ChannelRefFields(
                            provider = value.provider,
                            channel = value.channel,
                            onChange = changeChannel,
                            disabled = disabled,
                        )
                    }
                    if (value.scope != ExternalReferenceScope.Channel) {
                        NodeFields(
                            node = value.container,
                            kinds = ExternalSourcesDraft.containerKinds(provider),
                            isContainer = true,
                            optional = provider == "mail" && value.scope == ExternalReferenceScope.Item,
                            disabled = disabled,
                            onChange = { onChange(value.copy(container = it)) },
                        )
                    }
                    if (value.scope == ExternalReferenceScope.Item) {
                        NodeFields(
                            node = value.item,
                            kinds = ExternalSourcesDraft.itemKinds(provider),
                            isContainer = false,
                            optional = false,
                            disabled = disabled,
                            onChange = { onChange(value.copy(item = it)) },
                        )
                    }
                }
            }
        }
    }

    if (pickingSource) {
        val actions = buildList {
            add(
                JAction(
                    label = stringResource(R.string.settings_ext_src_manual_source),
                    checked = current == null,
                    onClick = {
                        showDetails = false
                        onChange(ExternalSourcesDraft.referenceDraft(null))
                    },
                ),
            )
            sources.forEach { choice ->
                add(
                    JAction(
                        label = choice.label,
                        checked = current != null && ExternalSourcesDraft.refKey(current.ref) == ExternalSourcesDraft.refKey(choice.ref),
                        onClick = {
                            showDetails = false
                            onChange(ExternalSourcesDraft.referenceDraft(choice.ref))
                        },
                    ),
                )
            }
        }
        JActionSheet(
            actions = actions,
            onDismiss = { pickingSource = false },
            title = stringResource(R.string.settings_ext_src_inbox_source),
        )
    }
}
