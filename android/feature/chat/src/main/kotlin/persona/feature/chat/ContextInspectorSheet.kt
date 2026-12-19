package persona.feature.chat

import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JHue
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.hue
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.rowPadding

/**
 * Progressive 3-layer Context Inspector bottom sheet (overview share bar -> category entries -> bounded payload preview
 * & jump to source message), built solely from already-loaded chat messages.
 */
@Composable
internal fun ContextInspectorSheet(
    inspection: ContextInspection,
    onDismiss: () -> Unit,
    onJumpToMessage: ((String) -> Unit)? = null,
) {
    JSheet(onDismiss = onDismiss, scrollable = false) {
        ContextInspectorContent(
            inspection = inspection,
            onDismiss = onDismiss,
            onJumpToMessage = onJumpToMessage,
        )
    }
}

@Composable
internal fun ContextInspectorContent(
    inspection: ContextInspection,
    onDismiss: () -> Unit,
    onJumpToMessage: ((String) -> Unit)? = null,
    initialBucket: ContextInspectorBucketKey? = null,
    initialSegmentId: String? = null,
) {
    var selectedBucket by remember(inspection, initialBucket) { mutableStateOf(initialBucket) }
    var selectedSegment by remember(inspection, initialSegmentId) {
        val initial = initialSegmentId?.let { target ->
            inspection.topSegments.firstOrNull { it.id == target }
                ?: inspection.buckets.asSequence().flatMap { it.segments.asSequence() }.firstOrNull { it.id == target }
        }
        mutableStateOf(initial)
    }
    var jumpCommitted by remember(inspection) { mutableStateOf(false) }

    val activeSegment = selectedSegment
    val activeBucketKey = selectedBucket

    Column(
        modifier = Modifier.fillMaxWidth().testTag("context-inspector-root"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        ContextInspectorHeader(
            canGoBack = activeSegment != null || activeBucketKey != null,
            title = stringResource(
                if (activeSegment != null) R.string.chat_context_inspector_preview_title
                else R.string.chat_context_inspector_title,
            ),
            onBack = {
                if (activeSegment != null) selectedSegment = null
                else selectedBucket = null
            },
            onClose = onDismiss,
        )

        when {
            activeSegment != null -> ContextInspectorPayloadLayer(
                segment = activeSegment,
                onJump = if (activeSegment.canJump && onJumpToMessage != null) {
                    {
                        if (!jumpCommitted) {
                            jumpCommitted = true
                            val targetId = activeSegment.itemId
                            onDismiss()
                            if (!targetId.isNullOrBlank()) onJumpToMessage(targetId)
                        }
                    }
                } else {
                    null
                },
            )
            activeBucketKey != null -> ContextInspectorBucketLayer(
                inspection = inspection,
                selectedKey = activeBucketKey,
                onSelectBucket = { selectedBucket = it },
                onSelectSegment = { selectedSegment = it },
            )
            else -> ContextInspectorOverviewLayer(
                inspection = inspection,
                onSelectBucket = { selectedBucket = it },
                onSelectSegment = { selectedSegment = it },
            )
        }
    }
}

@Composable
private fun ContextInspectorHeader(
    canGoBack: Boolean,
    title: String,
    onBack: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (canGoBack) {
            JIconButton(
                icon = PersonaIcons.back,
                contentDescription = stringResource(R.string.chat_context_inspector_back),
                onClick = onBack,
                modifier = Modifier
                    .sizeIn(minWidth = Tokens.MinTouch.android, minHeight = Tokens.MinTouch.android)
                    .testTag("context-inspector-back"),
            )
        }
        Text(
            text = title,
            style = PersonaTheme.type.title,
            color = palette.ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        JIconButton(
            icon = PersonaIcons.close,
            contentDescription = stringResource(R.string.chat_status_close),
            onClick = onClose,
            modifier = Modifier
                .sizeIn(minWidth = Tokens.MinTouch.android, minHeight = Tokens.MinTouch.android)
                .testTag("context-inspector-close"),
        )
    }
}

@Composable
private fun ContextInspectorOverviewLayer(
    inspection: ContextInspection,
    onSelectBucket: (ContextInspectorBucketKey) -> Unit,
    onSelectSegment: (ContextInspectorSegment) -> Unit,
) {
    val res = LocalResources.current
    val palette = PersonaTheme.palette
    LazyColumn(
        modifier = Modifier.fillMaxWidth().testTag("context-inspector-overview"),
        contentPadding = PaddingValues(bottom = Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        item(key = "overview-summary") {
            JGroupItem(GroupPosition.Single) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        Text(
                            text = stringResource(R.string.chat_context_inspector_overview_label),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = stringResource(
                                R.string.chat_context_inspector_loaded_tokens,
                                formatTokens(inspection.loadedEstimatedTokens, res),
                            ),
                            style = PersonaTheme.type.headline,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    overviewWindowLine(inspection, res)?.let { windowLine ->
                        Text(
                            text = windowLine,
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (inspection.loadedEstimatedTokens > 0L) {
                        ContextShareBar(
                            buckets = inspection.buckets,
                            res = res,
                            onSelectBucket = onSelectBucket,
                        )
                    }
                }
            }
        }

        item(key = "overview-scope") {
            Column(
                modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(R.string.chat_context_inspector_scope_note),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                if (inspection.hasOlder || inspection.limited) {
                    Text(
                        text = stringResource(R.string.chat_context_inspector_limited_note),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                }
            }
        }

        if (inspection.isEmpty) {
            item(key = "overview-empty") {
                JGroupItem(GroupPosition.Single) {
                    Text(
                        text = stringResource(R.string.chat_context_inspector_empty_all),
                        style = PersonaTheme.type.callout,
                        color = palette.ink2,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                    )
                }
            }
        }

        item(key = "categories-header") {
            JSectionHeader(
                title = stringResource(R.string.chat_context_inspector_categories_section),
                sub = true,
            )
        }

        itemsIndexed(inspection.buckets, key = { _, bucket -> "bucket:${bucket.key.name}" }) { index, bucket ->
            ContextBucketRow(
                bucket = bucket,
                position = GroupPosition.of(index, inspection.buckets.size),
                res = res,
                onClick = { onSelectBucket(bucket.key) },
            )
        }

        if (inspection.topSegments.isNotEmpty()) {
            item(key = "largest-header") {
                JSectionHeader(
                    title = stringResource(R.string.chat_context_inspector_largest_section),
                    sub = true,
                )
            }
            itemsIndexed(inspection.topSegments, key = { _, seg -> "top:${seg.id}" }) { index, seg ->
                ContextSegmentRow(
                    segment = seg,
                    position = GroupPosition.of(index, inspection.topSegments.size),
                    res = res,
                    tagPrefix = "context-inspector-top",
                    onClick = { onSelectSegment(seg) },
                )
            }
        }
    }
}

@Composable
private fun ContextShareBar(
    buckets: List<ContextInspectorBucket>,
    res: Resources,
    onSelectBucket: (ContextInspectorBucketKey) -> Unit,
) {
    val palette = PersonaTheme.palette
    val activeBuckets = buckets.filter { (it.estimatedTokens ?: 0L) > 0L }
    if (activeBuckets.isEmpty()) return
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = Tokens.MinTouch.android)
            .testTag("context-inspector-share-bar"),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .height(Tokens.Size.dotXL)
                .clip(CircleShape)
                .background(palette.sunken),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Size.line),
        ) {
            for (bucket in activeBuckets) {
                val weight = (bucket.estimatedTokens ?: 0L).toFloat().coerceAtLeast(1f)
                Box(
                    modifier = Modifier
                        .weight(weight)
                        .height(Tokens.Size.dotXL)
                        .background(bucketColor(bucket.key)),
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Size.line),
        ) {
            for (bucket in activeBuckets) {
                val weight = (bucket.estimatedTokens ?: 0L).toFloat().coerceAtLeast(1f)
                val label = bucketLabel(bucket.key, res)
                val valueText = bucketPortionText(bucket, res)
                val spoken = res.getString(R.string.chat_context_inspector_bar_segment_cd, label, valueText)
                Box(
                    modifier = Modifier
                        .weight(weight)
                        .heightIn(min = Tokens.MinTouch.android)
                        .clickable(role = Role.Button, onClickLabel = label) { onSelectBucket(bucket.key) }
                        .semantics { contentDescription = spoken }
                        .testTag("context-inspector-bar-${bucket.key.name}"),
                )
            }
        }
    }
}

@Composable
private fun ContextBucketRow(
    bucket: ContextInspectorBucket,
    position: GroupPosition,
    res: Resources,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val label = bucketLabel(bucket.key, res)
    val valueText = bucketPortionText(bucket, res)
    JGroupItem(position) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clickable(role = Role.Button, onClick = onClick)
                .padding(horizontal = rowPadding, vertical = Tokens.Space.s)
                .testTag("context-inspector-bucket-${bucket.key.name}"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Box(
                modifier = Modifier
                    .size(Tokens.Size.dotL)
                    .clip(CircleShape)
                    .background(bucketColor(bucket.key)),
            )
            Text(
                text = label,
                style = PersonaTheme.type.callout,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = valueText,
                style = PersonaTheme.type.micro,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            JIcon(
                icon = PersonaIcons.disclosure,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink3,
                decorative = true,
            )
        }
    }
}

@Composable
private fun ContextInspectorBucketLayer(
    inspection: ContextInspection,
    selectedKey: ContextInspectorBucketKey,
    onSelectBucket: (ContextInspectorBucketKey) -> Unit,
    onSelectSegment: (ContextInspectorSegment) -> Unit,
) {
    val res = LocalResources.current
    val palette = PersonaTheme.palette
    val bucket = inspection.bucket(selectedKey)

    Column(
        modifier = Modifier.fillMaxWidth().testTag("context-inspector-bucket-detail"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        ContextBucketTabs(
            buckets = inspection.buckets,
            selectedKey = bucket.key,
            res = res,
            onSelect = onSelectBucket,
        )

        LazyColumn(
            modifier = Modifier.fillMaxWidth(),
            contentPadding = PaddingValues(bottom = Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            item(key = "bucket-summary") {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = bucketLabel(bucket.key, res),
                        style = PersonaTheme.type.headline,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        text = bucketSummaryMeta(bucket, res),
                        style = PersonaTheme.type.micro,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            if (bucket.segments.isEmpty()) {
                item(key = "bucket-empty") {
                    JGroupItem(GroupPosition.Single) {
                        Text(
                            text = stringResource(R.string.chat_context_inspector_empty_bucket),
                            style = PersonaTheme.type.callout,
                            color = palette.ink2,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                        )
                    }
                }
            } else {
                itemsIndexed(bucket.segments, key = { _, seg -> "seg:${seg.id}" }) { index, seg ->
                    ContextSegmentRow(
                        segment = seg,
                        position = GroupPosition.of(index, bucket.segments.size),
                        res = res,
                        tagPrefix = "context-inspector-segment",
                        onClick = if (seg.hasPayload) ({ onSelectSegment(seg) }) else null,
                    )
                }
            }
        }
    }
}

@Composable
private fun ContextBucketTabs(
    buckets: List<ContextInspectorBucket>,
    selectedKey: ContextInspectorBucketKey,
    res: Resources,
    onSelect: (ContextInspectorBucketKey) -> Unit,
) {
    val rows = remember(buckets) { buckets.chunked(2) }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        for (pair in rows) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                for (bucket in pair) {
                    val isSelected = bucket.key == selectedKey
                    val palette = PersonaTheme.palette
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = Tokens.MinTouch.android)
                            .clip(RoundedCornerShape(Tokens.Radius.control))
                            .background(if (isSelected) palette.surfaceStrong else palette.sunken)
                            .clickable(role = Role.Tab) { onSelect(bucket.key) }
                            .semantics { selected = isSelected }
                            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                            .testTag("context-inspector-tab-${bucket.key.name}"),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(Tokens.Size.dotS)
                                .clip(CircleShape)
                                .background(bucketColor(bucket.key)),
                        )
                        Text(
                            text = bucketLabel(bucket.key, res),
                            style = PersonaTheme.type.caption.copy(
                                fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                            ),
                            color = if (isSelected) palette.ink else palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun ContextSegmentRow(
    segment: ContextInspectorSegment,
    position: GroupPosition,
    res: Resources,
    tagPrefix: String,
    onClick: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val title = segmentTitle(segment, res)
    val kindLabel = segmentKindLabel(segment.kind, res)
    val sizeText = segmentSizeText(segment, res)

    JGroupItem(position) {
        if (onClick != null) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = Tokens.MinTouch.android)
                    .clickable(role = Role.Button, onClick = onClick)
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.s)
                    .testTag("$tagPrefix-${segment.id}"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = title,
                        style = PersonaTheme.type.callout,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        JTag(text = kindLabel, hue = segmentKindHue(segment.kind))
                        Text(
                            text = sizeText,
                            style = PersonaTheme.type.micro,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                JIcon(
                    icon = PersonaIcons.disclosure,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = palette.ink3,
                    decorative = true,
                )
            }
        } else {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                    .testTag("$tagPrefix-${segment.id}"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = title,
                        style = PersonaTheme.type.callout,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        text = sizeText,
                        style = PersonaTheme.type.micro,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                val note = when (segment.kind) {
                    ContextSegmentKind.Runtime -> stringResource(R.string.chat_context_inspector_runtime_missing)
                    ContextSegmentKind.Other -> stringResource(R.string.chat_context_inspector_overflow_note)
                    else -> stringResource(R.string.chat_context_inspector_payload_missing)
                }
                Text(
                    text = note,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
        }
    }
}

@Composable
private fun ContextInspectorPayloadLayer(
    segment: ContextInspectorSegment,
    onJump: (() -> Unit)?,
) {
    val res = LocalResources.current
    val palette = PersonaTheme.palette
    val copyText = rememberCopy()
    val preview = segment.preview
    val copiedMessage = stringResource(R.string.chat_context_inspector_copied)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(bottom = Tokens.Space.m)
            .testTag("context-inspector-preview"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Text(
            text = segmentTitle(segment, res),
            style = PersonaTheme.type.headline,
            color = palette.ink,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JTag(text = segmentKindLabel(segment.kind, res), hue = segmentKindHue(segment.kind))
            Text(
                text = listOf(bucketLabel(segment.bucket, res), segmentSizeText(segment, res)).joinToString(" · "),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }
        if (segment.kind == ContextSegmentKind.Tools) {
            Text(
                text = stringResource(R.string.chat_context_inspector_tools_missing),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }
        if (preview?.truncated == true) {
            Text(
                text = stringResource(
                    R.string.chat_context_inspector_truncated,
                    CONTEXT_PREVIEW_CHAR_LIMIT,
                    CONTEXT_PREVIEW_LINE_LIMIT,
                ),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                modifier = Modifier.testTag("context-inspector-truncated-note"),
            )
        }
        if (preview != null && preview.text.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = Tokens.Size.box300)
                    .clip(RoundedCornerShape(Tokens.Radius.control))
                    .background(palette.sunken),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState())
                        .padding(Tokens.Space.m),
                ) {
                    Text(
                        text = preview.text,
                        style = PersonaTheme.type.codeSmall,
                        color = palette.ink,
                        modifier = Modifier.testTag("context-inspector-preview-text"),
                    )
                }
            }
        } else {
            JGroupItem(GroupPosition.Single) {
                Text(
                    text = stringResource(R.string.chat_context_inspector_payload_missing),
                    style = PersonaTheme.type.callout,
                    color = palette.ink2,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                )
            }
        }

        if (onJump == null && segment.kind != ContextSegmentKind.Tools) {
            Text(
                text = stringResource(R.string.chat_context_inspector_jump_unavailable),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                modifier = Modifier.testTag("context-inspector-jump-unavailable"),
            )
        }

        Spacer(Modifier.height(Tokens.Space.xxs))

        if (onJump != null) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (preview != null && preview.text.isNotEmpty()) {
                    JButton(
                        text = stringResource(R.string.chat_context_inspector_copy),
                        onClick = { copyText(preview.text, copiedMessage) },
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Large,
                        icon = PersonaIcons.copy,
                        modifier = Modifier.testTag("context-inspector-copy"),
                    )
                }
                JButton(
                    text = stringResource(R.string.chat_context_inspector_jump),
                    onClick = onJump,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Large,
                    modifier = Modifier.weight(1f).testTag("context-inspector-jump"),
                )
            }
        } else if (preview != null && preview.text.isNotEmpty()) {
            JButton(
                text = stringResource(R.string.chat_context_inspector_copy),
                onClick = { copyText(preview.text, copiedMessage) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Large,
                icon = PersonaIcons.copy,
                modifier = Modifier.fillMaxWidth().testTag("context-inspector-copy"),
            )
        }
    }
}

@Composable
private fun bucketColor(key: ContextInspectorBucketKey): Color {
    val palette = PersonaTheme.palette
    return when (key) {
        ContextInspectorBucketKey.SystemAndRules -> palette.hue(JHue.Purple).dot
        ContextInspectorBucketKey.ToolsAndMcp -> palette.hue(JHue.Amber).dot
        ContextInspectorBucketKey.PersonaContext -> palette.hue(JHue.Teal).dot
        ContextInspectorBucketKey.TurnsAndOutputs -> palette.hue(JHue.Blue).dot
    }
}

private fun segmentKindHue(kind: ContextSegmentKind): JHue = when (kind) {
    ContextSegmentKind.Runtime, ContextSegmentKind.System -> JHue.Purple
    ContextSegmentKind.Tools -> JHue.Amber
    ContextSegmentKind.Context, ContextSegmentKind.Recovery -> JHue.Teal
    ContextSegmentKind.User -> JHue.Blue
    ContextSegmentKind.Assistant -> JHue.Indigo
    ContextSegmentKind.Thinking -> JHue.Pink
    ContextSegmentKind.Tool -> JHue.Orange
    ContextSegmentKind.Other -> JHue.Gray
}

private fun bucketLabel(key: ContextInspectorBucketKey, res: Resources): String = res.getString(
    when (key) {
        ContextInspectorBucketKey.SystemAndRules -> R.string.chat_context_inspector_bucket_system_and_rules
        ContextInspectorBucketKey.ToolsAndMcp -> R.string.chat_context_inspector_bucket_tools_and_mcp
        ContextInspectorBucketKey.PersonaContext -> R.string.chat_context_inspector_bucket_persona_context
        ContextInspectorBucketKey.TurnsAndOutputs -> R.string.chat_context_inspector_bucket_turns_and_outputs
    },
)

private fun segmentKindLabel(kind: ContextSegmentKind, res: Resources): String = res.getString(
    when (kind) {
        ContextSegmentKind.Runtime -> R.string.chat_context_inspector_kind_runtime
        ContextSegmentKind.System -> R.string.chat_context_inspector_kind_system
        ContextSegmentKind.Tools -> R.string.chat_context_inspector_kind_tools
        ContextSegmentKind.Context -> R.string.chat_context_inspector_kind_context
        ContextSegmentKind.Recovery -> R.string.chat_context_inspector_kind_recovery
        ContextSegmentKind.User -> R.string.chat_context_inspector_kind_user
        ContextSegmentKind.Assistant -> R.string.chat_context_inspector_kind_assistant
        ContextSegmentKind.Thinking -> R.string.chat_context_inspector_kind_thinking
        ContextSegmentKind.Tool -> R.string.chat_context_inspector_kind_tool
        ContextSegmentKind.Other -> R.string.chat_context_inspector_kind_other
    },
)

private fun segmentTitle(segment: ContextInspectorSegment, res: Resources): String {
    if (segment.title.isNotBlank()) return segment.title
    val previewSnippet = segment.preview?.text
        ?.lineSequence()
        ?.map(String::trim)
        ?.firstOrNull(String::isNotEmpty)
        ?.takeIf { segment.kind == ContextSegmentKind.User || segment.kind == ContextSegmentKind.Assistant || segment.kind == ContextSegmentKind.Thinking }
    if (!previewSnippet.isNullOrBlank()) return clipSurrogateSafe(previewSnippet, 80)
    return segmentKindLabel(segment.kind, res)
}

private fun overviewWindowLine(inspection: ContextInspection, res: Resources): String? {
    val reported = inspection.reportedContextTokens ?: return null
    return formatContextMeter(res, reported, inspection.contextWindowTokens)
}

private fun bucketPortionText(bucket: ContextInspectorBucket, res: Resources): String {
    val tokens = bucket.estimatedTokens ?: return res.getString(R.string.chat_context_inspector_not_reported)
    return res.getString(
        R.string.chat_context_inspector_tokens_share,
        formatTokens(tokens, res),
        formatContextShare(bucket.sharePercent),
    )
}

private fun bucketSummaryMeta(bucket: ContextInspectorBucket, res: Resources): String {
    val portion = bucketPortionText(bucket, res)
    val count = bucket.inspectableCount
    return if (count > 0) {
        "$portion · ${res.getString(R.string.chat_context_inspector_item_count, count)}"
    } else {
        portion
    }
}

private fun segmentSizeText(segment: ContextInspectorSegment, res: Resources): String {
    val tokens = segment.estimatedTokens ?: return res.getString(
        if (segment.kind == ContextSegmentKind.Runtime) R.string.chat_context_inspector_not_reported
        else R.string.chat_context_inspector_unmeasured,
    )
    return res.getString(
        R.string.chat_context_inspector_tokens_share,
        formatTokens(tokens, res),
        formatContextShare(segment.sharePercent),
    )
}
