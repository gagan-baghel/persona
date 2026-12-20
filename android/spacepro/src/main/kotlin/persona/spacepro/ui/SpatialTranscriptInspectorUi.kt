package persona.spacepro.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import kotlinx.coroutines.delay
import persona.core.contracts.SessionKey
import persona.spacepro.R
import persona.spacepro.state.SpatialQuotedReply
import persona.spacepro.state.SpatialTranscriptActionsModel
import persona.spacepro.state.TranscriptRow

/**
 * Cloud Crystal Transcript Inspector body rendered inside [SpatialSessionFilesPane] (Wave 38).
 * Provides in-session transcript search with circular match stepping and highlight jump,
 * per-row redacted copy, and quote-to-composer insertion (with Markdown export in the tab header).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SpatialTranscriptInspectorBody(
    sessionKey: SessionKey,
    speakerLabel: String,
    canSend: Boolean,
    committedRows: List<TranscriptRow>,
    onInsertQuoteToDraft: ((SessionKey, SpatialQuotedReply) -> Boolean)?,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val context = LocalContext.current
    val focusManager = LocalFocusManager.current
    val keyboardController = LocalSoftwareKeyboardController.current
    val dismissKeyboard: () -> Unit = {
        focusManager.clearFocus()
        keyboardController?.hide()
    }
    val userLabel = stringResource(R.string.spacepro_chat_you_label)
    val effectiveSpeaker = speakerLabel.ifBlank { stringResource(R.string.spacepro_app_name) }

    val searchableSlices = remember(committedRows) {
        SpatialTranscriptActionsModel.searchableSlicesForRows(committedRows)
    }

    var searchQuery by remember(sessionKey) { mutableStateOf("") }
    var lastQuery by remember(sessionKey) { mutableStateOf("") }
    var activeMatchCursor by remember(sessionKey) { mutableIntStateOf(-1) }
    var scrollNonce by remember(sessionKey) { mutableIntStateOf(0) }
    var copiedRowId by remember(sessionKey) { mutableStateOf<String?>(null) }
    var quotedRowId by remember(sessionKey) { mutableStateOf<String?>(null) }

    LaunchedEffect(copiedRowId) {
        if (copiedRowId != null) {
            delay(2_500L)
            copiedRowId = null
        }
    }
    LaunchedEffect(quotedRowId) {
        if (quotedRowId != null) {
            delay(2_500L)
            quotedRowId = null
        }
    }

    val matches = remember(searchableSlices, searchQuery) {
        SpatialTranscriptActionsModel.findTranscriptMatches(searchableSlices, searchQuery)
    }
    val activeMatchIndex = SpatialTranscriptActionsModel.clampMatchIndex(activeMatchCursor, matches.size)
    val activeMatch = matches.getOrNull(activeMatchIndex)

    LaunchedEffect(searchQuery, matches) {
        if (searchQuery != lastQuery) {
            lastQuery = searchQuery
            if (matches.isNotEmpty()) {
                activeMatchCursor = 0
                scrollNonce++
            } else {
                activeMatchCursor = -1
            }
        } else if (activeMatchCursor >= matches.size) {
            activeMatchCursor = SpatialTranscriptActionsModel.clampMatchIndex(activeMatchCursor, matches.size)
        }
    }

    val listState = rememberLazyListState()
    LaunchedEffect(scrollNonce) {
        if (scrollNonce <= 0) return@LaunchedEffect
        val match = activeMatch ?: return@LaunchedEffect
        if (match.rowIndex in committedRows.indices) {
            listState.animateScrollToItem(match.rowIndex)
        }
    }

    Column(
        modifier = modifier.fillMaxSize(),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .adaptiveGlassSurface(
                    fill = palette.cardSurface,
                    rim = palette.subtleBorder,
                    radius = SpatialTokens.ControlRadius,
                )
                .padding(horizontal = 10.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val placeholder = stringResource(R.string.spacepro_chat_search_placeholder)
            val inputShape = RoundedCornerShape(SpatialTokens.ControlRadius)
            Box(
                modifier = Modifier
                    .weight(1f)
                    .defaultMinSize(minHeight = SpatialTokens.CompactHitMin)
                    .clip(inputShape)
                    .background(palette.readingInset)
                    .border(1.dp, palette.subtleBorder, inputShape)
                    .spatialControlFocus(SpatialTokens.ControlRadius)
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                contentAlignment = Alignment.CenterStart,
            ) {
                BasicTextField(
                    value = searchQuery,
                    onValueChange = { searchQuery = it },
                    singleLine = true,
                    textStyle = spatialBodyStyle().copy(color = palette.primaryInk),
                    cursorBrush = SolidColor(palette.accent),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                    keyboardActions = KeyboardActions(onSearch = { dismissKeyboard() }),
                    modifier = Modifier
                        .fillMaxWidth()
                        .semantics { contentDescription = placeholder },
                    decorationBox = { innerField ->
                        if (searchQuery.isEmpty()) {
                            Text(
                                text = placeholder,
                                style = spatialBodyStyle(),
                                color = palette.secondaryInk,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        innerField()
                    },
                )
            }
            if (searchQuery.trim().isNotEmpty()) {
                val countText = if (matches.isNotEmpty() && activeMatchIndex >= 0) {
                    stringResource(R.string.spacepro_chat_search_count, activeMatchIndex + 1, matches.size)
                } else {
                    stringResource(R.string.spacepro_chat_search_no_matches)
                }
                Text(
                    text = countText,
                    style = spatialMetaStyle(),
                    color = if (matches.isNotEmpty()) palette.primaryInk else palette.secondaryInk,
                    maxLines = 1,
                )
            }
            SpatialTranscriptActionChip(
                label = stringResource(R.string.spacepro_chat_search_prev),
                enabled = matches.size > 1,
                onClick = {
                    dismissKeyboard()
                    val next = SpatialTranscriptActionsModel.prevMatchIndex(activeMatchIndex, matches.size)
                    if (next >= 0) {
                        activeMatchCursor = next
                        scrollNonce++
                    }
                },
            )
            SpatialTranscriptActionChip(
                label = stringResource(R.string.spacepro_chat_search_next),
                enabled = matches.size > 1,
                onClick = {
                    dismissKeyboard()
                    val next = SpatialTranscriptActionsModel.nextMatchIndex(activeMatchIndex, matches.size)
                    if (next >= 0) {
                        activeMatchCursor = next
                        scrollNonce++
                    }
                },
            )
            if (searchQuery.isNotEmpty()) {
                SpatialTranscriptActionChip(
                    label = stringResource(R.string.spacepro_close),
                    onClick = {
                        dismissKeyboard()
                        searchQuery = ""
                        activeMatchCursor = -1
                    },
                )
            }
        }

        if (committedRows.isEmpty()) {
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxWidth(),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = stringResource(R.string.spacepro_no_messages),
                    style = spatialBodyStyle(),
                    color = palette.secondaryInk,
                )
            }
        } else {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .weight(1f)
                    .fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
            ) {
                itemsIndexed(committedRows, key = { _, row -> row.stableId }) { idx, row ->
                    val isMatched = activeMatch?.rowIndex == idx && activeMatch.stableId == row.stableId
                    val cardShape = RoundedCornerShape(SpatialTokens.CardRadius)
                    val cardFill = when {
                        row is TranscriptRow.MessageRow && row.isUser -> palette.userBubbleSurface
                        else -> palette.cardSurface
                    }
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(cardShape)
                            .background(cardFill)
                            .border(
                                width = if (isMatched) 2.dp else 1.dp,
                                color = if (isMatched) palette.accent else palette.subtleBorder,
                                shape = cardShape,
                            )
                            .padding(horizontal = 16.dp, vertical = 12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        when (row) {
                            is TranscriptRow.MessageRow -> {
                                val author = if (row.isUser) {
                                    userLabel
                                } else {
                                    row.senderName?.trim()?.takeIf(String::isNotEmpty) ?: effectiveSpeaker
                                }
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = SpatialTranscriptActionsModel.redactForClipboard(author),
                                        style = spatialMetaStyle().copy(fontWeight = FontWeight.SemiBold),
                                        color = if (row.isUser) palette.accent else palette.primaryInk,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    SpatialTranscriptActionsModel.formatDisplayTimestamp(row.timestamp)?.let { ts ->
                                        Text(
                                            text = ts,
                                            style = spatialMetaStyle(),
                                            color = palette.secondaryInk,
                                            maxLines = 1,
                                        )
                                    }
                                }
                                val safeBody = remember(row.stableId, row.text, row.fullSize) {
                                    SpatialTranscriptActionsModel.prepareCopyText(row)
                                }
                                if (safeBody.isNotEmpty()) {
                                    Text(
                                        text = safeBody,
                                        style = spatialBodyStyle(),
                                        color = palette.primaryInk,
                                        maxLines = 8,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                val imgCount = maxOf(row.imageCount, row.imageItemIds.size)
                                if (imgCount > 0) {
                                    Text(
                                        text = pluralStringResource(R.plurals.spacepro_photo_count, imgCount, imgCount),
                                        style = spatialMetaStyle(),
                                        color = palette.secondaryInk,
                                    )
                                }
                                if (safeBody.isNotEmpty()) {
                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        val isCopied = copiedRowId == row.stableId
                                        SpatialTranscriptActionChip(
                                            label = stringResource(
                                                if (isCopied) R.string.spacepro_chat_copied_badge else R.string.spacepro_chat_copy_cta,
                                            ),
                                            highlighted = isCopied,
                                            onClick = {
                                                val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                                val ok = clipboard != null && runCatching {
                                                    clipboard.setPrimaryClip(ClipData.newPlainText("message", safeBody))
                                                }.isSuccess
                                                if (ok) {
                                                    copiedRowId = row.stableId
                                                }
                                            },
                                        )
                                        if (canSend && onInsertQuoteToDraft != null) {
                                            val isQuoted = quotedRowId == row.stableId
                                            SpatialTranscriptActionChip(
                                                label = stringResource(
                                                    if (isQuoted) R.string.spacepro_chat_quoted_badge else R.string.spacepro_chat_quote_cta,
                                                ),
                                                highlighted = isQuoted,
                                                onClick = {
                                                    val quote = SpatialTranscriptActionsModel.buildQuotedReply(
                                                        row = row,
                                                        speakerLabel = effectiveSpeaker,
                                                        userLabel = userLabel,
                                                    )
                                                    if (quote != null && onInsertQuoteToDraft(sessionKey, quote)) {
                                                        quotedRowId = row.stableId
                                                    }
                                                },
                                            )
                                        }
                                    }
                                }
                            }
                            is TranscriptRow.ToolGroupRow -> {
                                Text(
                                    text = stringResource(R.string.spacepro_chat_export_tools_summary, row.steps.size),
                                    style = spatialMetaStyle().copy(fontWeight = FontWeight.SemiBold),
                                    color = palette.secondaryInk,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                val previewSteps = remember(row.stableId, row.steps) {
                                    row.steps.take(4).mapNotNull { step ->
                                        val name = SpatialTranscriptActionsModel.redactForClipboard(step.name).trim()
                                        val detail = SpatialTranscriptActionsModel.redactForClipboard(step.detail).trim()
                                        when {
                                            name.isNotEmpty() && detail.isNotEmpty() -> "$name · $detail"
                                            name.isNotEmpty() -> name
                                            detail.isNotEmpty() -> detail
                                            else -> null
                                        }
                                    }
                                }
                                previewSteps.forEach { line ->
                                    Text(
                                        text = line,
                                        style = spatialMetaStyle(),
                                        color = palette.primaryInk,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

/** Compact Cloud Crystal action chip used inside [SpatialTranscriptInspectorBody]. */
@Composable
internal fun SpatialTranscriptActionChip(
    label: String,
    highlighted: Boolean = false,
    enabled: Boolean = true,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val confirmHaptic = rememberSpatialConfirmHaptic()
    val shape = RoundedCornerShape(SpatialTokens.PillRadius)
    val bg = when {
        !enabled -> Color.Transparent
        highlighted -> palette.accent.copy(alpha = if (palette.isDark) 0.24f else 0.12f)
        else -> Color.Transparent
    }
    val border = when {
        !enabled -> palette.subtleBorder.copy(alpha = 0.55f)
        highlighted -> palette.accent.copy(alpha = 0.45f)
        else -> palette.subtleBorder
    }
    val ink = when {
        !enabled -> PicoTheme.colorScheme.labelSecondary.copy(alpha = 0.42f)
        highlighted -> palette.accent
        else -> PicoTheme.colorScheme.labelSecondary
    }

    Row(
        modifier = modifier
            .spatialCompactHitTarget()
            .clip(shape)
            .background(bg)
            .border(1.dp, border, shape)
            .then(if (enabled) Modifier.spatialControlFocus(SpatialTokens.PillRadius) else Modifier)
            .then(if (enabled && !palette.isDark) Modifier.spatialHoverEffect() else Modifier)
            .clickable(enabled = enabled, role = Role.Button) {
                confirmHaptic()
                onClick()
            }
            .padding(horizontal = 10.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Center,
    ) {
        Text(
            text = label,
            style = spatialMetaStyle().copy(fontWeight = if (highlighted) FontWeight.SemiBold else FontWeight.Medium),
            color = ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
