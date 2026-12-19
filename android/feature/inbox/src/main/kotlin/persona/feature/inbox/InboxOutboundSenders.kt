package persona.feature.inbox

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.CancellationException
import persona.core.contracts.SenderOption
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.core.domain.answer.OutboundSenderRules
import persona.core.domain.answer.OutboundSenderState
import persona.core.inbox.OutboundSendersSnapshot

/** True when a `/suggestion` or `/reply` failure indicates cached `/senders` options may be stale (never when delivery is unknown). */
internal fun isInboxSenderInvalidation(error: Throwable, hadSenderSelection: Boolean = false): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return OutboundSenderRules.shouldInvalidateInboxSenders(
        code = coded.code,
        delivered = coded.delivered,
        status = coded.status,
        hadSenderSelection = hadSenderSelection,
    )
}

/** True when a messaging send failure indicates cached `/messaging/.../senders` options should refresh (never when delivery is unknown). */
internal fun isMessagingSenderInvalidation(error: Throwable, hadSenderSelection: Boolean = false): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return OutboundSenderRules.shouldInvalidateMessagingSenders(
        code = coded.code,
        delivered = coded.delivered,
        status = coded.status,
        hadSenderSelection = hadSenderSelection,
    )
}

@Stable
internal class OutboundSenderPickerState(
    initialSnapshot: OutboundSendersSnapshot? = null,
    initialLoading: Boolean = false,
    private val onInvalidateAndReload: () -> Unit,
) {
    var snapshot by mutableStateOf<OutboundSendersSnapshot?>(initialSnapshot)
    var loading by mutableStateOf(initialLoading)
    var userChoice by mutableStateOf<String?>(null)
    var refreshedAfterInvalidation by mutableStateOf(false)

    val selection: OutboundSenderState
        get() = OutboundSenderState.resolve(snapshot?.options, snapshot?.defaultSender, userChoice, loading)

    fun select(key: String) {
        userChoice = key
        refreshedAfterInvalidation = false
    }

    fun refreshAfterInvalidation() {
        refreshedAfterInvalidation = true
        onInvalidateAndReload()
    }
}

@Composable
internal fun rememberInboxSenders(
    repository: InboxRepository?,
    itemId: String,
    version: Long?,
    enabled: Boolean,
): OutboundSenderPickerState {
    var reloadNonce by remember(repository, itemId, version) { mutableIntStateOf(0) }
    val holder = remember(repository, itemId, version, enabled) {
        val cached = if (enabled && repository != null) repository.peekInboxSenders(itemId, version) else null
        OutboundSenderPickerState(
            initialSnapshot = cached,
            initialLoading = enabled && repository != null && cached == null,
            onInvalidateAndReload = {
                repository?.invalidateInboxSenders(itemId)
                reloadNonce++
            },
        )
    }
    LaunchedEffect(repository, itemId, version, enabled, reloadNonce) {
        if (!enabled || repository == null) {
            holder.snapshot = null
            holder.loading = false
            return@LaunchedEffect
        }
        holder.loading = true
        try {
            val fetched = repository.inboxSenders(itemId, version, force = reloadNonce > 0)
            // Only null on initial load (confirmed legacy 404/405) fails open; refresh failure keeps prior snapshot.
            if (fetched != null || holder.snapshot == null) {
                holder.snapshot = fetched
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Preserve existing non-null snapshot on transient errors so sending never degrades to blind send.
        } finally {
            holder.loading = false
        }
    }
    return holder
}

@Composable
internal fun rememberMessagingSenders(
    repository: InboxRepository?,
    source: String,
    conversationId: String?,
    account: String? = null,
    replyTo: String? = null,
    thread: Boolean = false,
    enabled: Boolean = true,
): OutboundSenderPickerState {
    var reloadNonce by remember(repository, source, conversationId, account, replyTo, thread) { mutableIntStateOf(0) }
    val active = enabled && repository != null && !conversationId.isNullOrBlank()
    val holder = remember(repository, source, conversationId, account, replyTo, thread, active) {
        val cached = if (active) {
            repository!!.peekMessagingSenders(source, conversationId!!, account, replyTo, thread)
        } else null
        OutboundSenderPickerState(
            initialSnapshot = cached,
            initialLoading = active && cached == null,
            onInvalidateAndReload = {
                if (!conversationId.isNullOrBlank()) repository?.invalidateMessagingSenders(source, conversationId)
                reloadNonce++
            },
        )
    }
    LaunchedEffect(repository, source, conversationId, account, replyTo, thread, enabled, reloadNonce) {
        if (!active) {
            holder.snapshot = null
            holder.loading = false
            return@LaunchedEffect
        }
        holder.loading = true
        try {
            val fetched = repository!!.messagingSenders(
                source = source,
                conversationId = conversationId!!,
                account = account,
                replyTo = replyTo,
                thread = thread,
                force = reloadNonce > 0,
            )
            if (fetched != null || holder.snapshot == null) {
                holder.snapshot = fetched
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Preserve existing non-null snapshot on transient errors so sending never degrades to blind send.
        } finally {
            holder.loading = false
        }
    }
    return holder
}

/** Shared sender identity picker for Inbox suggestions, Inbox drafts, and Messaging composers. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun OutboundSenderPicker(
    holder: OutboundSenderPickerState,
    enabled: Boolean = true,
    compact: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val state = holder.selection
    if (!state.hasOptions) {
        if (state.loading) {
            Text(
                text = stringResource(R.string.inbox_sender_loading),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
                modifier = modifier.testTag("inbox-sender-loading"),
            )
        }
        return
    }
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .selectableGroup()
            .testTag("inbox-sender-picker"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (holder.refreshedAfterInvalidation) {
            JNotice(
                text = stringResource(R.string.inbox_sender_refreshed_notice),
                status = Status.NeedsYou,
                modifier = Modifier.testTag("inbox-sender-refreshed-notice"),
            )
        }
        Text(
            text = stringResource(R.string.inbox_sender_label),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        if (compact) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                state.options.forEach { option ->
                    val picked = option.key == state.selectedKey && option.key.isNotEmpty()
                    CompactSenderChip(
                        option = option,
                        selected = picked,
                        enabled = enabled && !option.disabled,
                        onSelect = { holder.select(option.key) },
                    )
                }
            }
            if (!state.allUnavailable && !state.isSelectedDisabled) {
                state.options
                    .filter { it.disabled && !it.unavailableReason.isNullOrBlank() }
                    .forEach { disabledOption ->
                        Text(
                            text = stringResource(
                                R.string.inbox_sender_option_unavailable_reason,
                                disabledOption.label,
                                disabledOption.unavailableReason.orEmpty().trim(),
                            ),
                            style = PersonaTheme.type.caption,
                            color = palette.cautionText,
                            modifier = Modifier.testTag("inbox-sender-disabled-reason-${disabledOption.key}"),
                        )
                    }
            }
        } else {
            state.options.forEach { option ->
                val picked = option.key == state.selectedKey && option.key.isNotEmpty()
                FullSenderOptionRow(
                    option = option,
                    selected = picked,
                    enabled = enabled && !option.disabled,
                    onSelect = { holder.select(option.key) },
                )
            }
        }
        SenderGuidanceLine(state)
    }
}

@Composable
private fun CompactSenderChip(
    option: SenderOption,
    selected: Boolean,
    enabled: Boolean,
    onSelect: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.control)
    val borderColor = if (selected && !option.disabled) palette.accent else palette.line
    val bgColor = if (selected && !option.disabled) palette.accentSoft else palette.surface
    Row(
        modifier = Modifier
            .clip(shape)
            .background(bgColor)
            .border(Tokens.Size.hairline, borderColor, shape)
            .stableAlpha(if (option.disabled) 0.6f else 1f)
            .semantics { this.selected = selected }
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onSelect)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .testTag("inbox-sender-option-${option.key}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JIcon(
            icon = if (selected && !option.disabled) PersonaIcons.success else PersonaIcons.notChecked,
            contentDescription = null,
            size = Tokens.Size.markS,
            tint = if (selected && !option.disabled) palette.accent else palette.ink3,
        )
        Text(option.label, style = PersonaTheme.type.caption, color = palette.ink)
        if (option.disabled) JTag(stringResource(R.string.inbox_sender_unavailable))
    }
}

@Composable
private fun FullSenderOptionRow(
    option: SenderOption,
    selected: Boolean,
    enabled: Boolean,
    onSelect: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val scopeLabel = when (option.chatScope) {
        "owner_dm" -> stringResource(R.string.inbox_sender_scope_owner_dm)
        "bot_dm" -> stringResource(R.string.inbox_sender_scope_bot_dm)
        "group" -> stringResource(R.string.inbox_sender_scope_group)
        else -> null
    }
    val shape = RoundedCornerShape(Tokens.Radius.card)
    val borderColor = if (selected && !option.disabled) palette.accent else palette.line
    val bgColor = if (selected && !option.disabled) palette.accentSoft else palette.surface
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(bgColor)
            .border(Tokens.Size.hairline, borderColor, shape)
            .stableAlpha(if (option.disabled) 0.6f else 1f)
            .semantics { this.selected = selected }
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onSelect)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("inbox-sender-option-${option.key}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = if (selected && !option.disabled) PersonaIcons.success else PersonaIcons.notChecked,
            contentDescription = null,
            size = Tokens.Size.markS,
            tint = if (selected && !option.disabled) palette.accent else palette.ink3,
        )
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(option.label, style = PersonaTheme.type.callout, color = palette.ink)
                if (scopeLabel != null) JTag(scopeLabel)
                if (option.disabled) JTag(stringResource(R.string.inbox_sender_unavailable))
            }
            option.detail?.takeIf(String::isNotBlank)?.let { detail ->
                Text(detail, style = PersonaTheme.type.caption, color = palette.ink2)
            }
            if (option.disabled) {
                option.unavailableReason?.takeIf(String::isNotBlank)?.let { reason ->
                    Text(reason, style = PersonaTheme.type.caption, color = palette.cautionText)
                }
            }
        }
    }
}

@Composable
private fun SenderGuidanceLine(state: OutboundSenderState) {
    val palette = PersonaTheme.palette
    when {
        state.allUnavailable -> Text(
            text = state.unavailableReason ?: stringResource(R.string.inbox_sender_none_available),
            style = PersonaTheme.type.caption,
            color = palette.cautionText,
            modifier = Modifier.testTag("inbox-sender-unavailable"),
        )
        state.isSelectedDisabled -> {
            val reason = state.unavailableReason
            Text(
                text = if (reason != null) stringResource(R.string.inbox_sender_unavailable_reason, reason)
                else stringResource(R.string.inbox_sender_unavailable_choose),
                style = PersonaTheme.type.caption,
                color = palette.cautionText,
                modifier = Modifier.testTag("inbox-sender-unavailable"),
            )
        }
        state.needsExplicitPick -> Text(
            text = stringResource(R.string.inbox_sender_pick_prompt),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
            modifier = Modifier.testTag("inbox-sender-pick-prompt"),
        )
        else -> {
            if (state.isPersonalIdentity) {
                Text(
                    text = stringResource(R.string.inbox_sender_personal_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.cautionText,
                    modifier = Modifier.testTag("inbox-sender-personal-hint"),
                )
            }
            state.hintText?.let { hint ->
                Text(
                    text = hint,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    modifier = Modifier.testTag("inbox-sender-hint"),
                )
            }
        }
    }
}
