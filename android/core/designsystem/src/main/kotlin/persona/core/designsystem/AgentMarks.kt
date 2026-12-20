package persona.core.designsystem

import androidx.annotation.DrawableRes
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.Paint
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.painter.Painter
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import kotlin.math.cos
import kotlin.math.sin
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons

/**
 * Which agent runs in a session, as its mark draws it (#6390, the web's `AgentMark`, iOS `AgentKind`), with optional
 * [hostingEngine] badge metadata. Pure data, built by `core:domain` from the session.
 */
@Immutable
data class AgentMarkSpec(
    val kind: AgentMarkKind?,
    val name: String,
    val surface: AgentSurface?,
    val hostingEngine: HostingEngine? = null,
    val directApi: Boolean = false,
    val glyph: String? = null,
)

/** The agents whose own mark the design system draws. */
enum class AgentMarkKind(
    @DrawableRes internal val drawable: Int,
    internal val tinted: Boolean,
    internal val fit: Float,
    @DrawableRes internal val darkDrawable: Int = drawable,
) {
    Claude(R.drawable.brand_claude, tinted = false, fit = 1f),
    Codex(R.drawable.brand_openai, tinted = true, fit = 1f),
    Trae(R.drawable.brand_trae, tinted = false, fit = 0.92f, darkDrawable = R.drawable.brand_trae_dark),
    OpenCode(R.drawable.brand_opencode, tinted = true, fit = 0.88f),
    Pi(R.drawable.brand_pi, tinted = true, fit = 0.88f),
    Gemini(R.drawable.brand_gemini, tinted = false, fit = 1f),
    Cursor(R.drawable.brand_cursor, tinted = true, fit = 0.92f),
    Grok(R.drawable.brand_grok, tinted = true, fit = 1f),
    Antigravity(R.drawable.brand_agy, tinted = false, fit = 1f),
    Dsh(R.drawable.brand_dsh, tinted = false, fit = 1f),
    Kimi(R.drawable.brand_kimi, tinted = true, fit = 0.88f),
    Copilot(R.drawable.brand_copilot, tinted = true, fit = 1f),
}

/** The client an agent runs in: its desktop app, or its command line (the mark carries </>). */
enum class AgentSurface { Desktop, Cli }

/** The box an agent's mark is drawn in: beside a row's state mark, in a chat's title line. */
private val MarkBox = 14.dp
private const val BadgeShare = 0.62f
private const val EngineBadgeShare = 0.48f
private val EngineBadgeMin = Tokens.Space.Standard.s
private val EngineBadgeMax = Tokens.Space.Standard.l
internal const val EngineCutoutHaloShare = 0.14f
private const val CustomEngineCutoutShare = 0.48f
private val CutoutAngles = DoubleArray(8) { it * (Math.PI / 4.0) }
private const val BadgeOffsetX = 0.22f
private const val BadgeOffsetY = 0.18f
private const val CompactBadgeOffsetX = 0.16f
private const val CompactBadgeOffsetY = 0.14f
private val BadgeCorner = 3.dp
private const val TileShare = 0.92f
private const val LetterScale = 0.6f
private val Hairline = 1.dp
private const val BadgeInset = 0.14f

internal fun engineBadgeSize(markSize: Dp): Dp = (markSize * EngineBadgeShare).coerceIn(EngineBadgeMin, EngineBadgeMax)

@Composable
internal fun rememberHostingEnginePainter(engine: HostingEngine?): Painter? {
    val dark = PersonaTheme.darkTheme
    return (engine as? HostingEngine.Known)?.let {
        painterResource(if (dark) it.known.darkDrawable else it.known.lightDrawable)
    }
}

@Composable
internal fun agentMarkSpoken(spec: AgentMarkSpec, showEngineBadge: Boolean): String {
    val baseSpoken = when (spec.surface) {
        AgentSurface.Cli -> stringResource(R.string.designsystem_agent_mark_cli, spec.name)
        AgentSurface.Desktop -> stringResource(R.string.designsystem_agent_mark_desktop, spec.name)
        null -> spec.name
    }
    val engine = if (showEngineBadge) spec.hostingEngine else null
    return if (engine != null) "$baseSpoken · ${engine.displayName}" else baseSpoken
}

/** Neutral connection mark for direct API providers (`kind == "api"`), never an Agent brand mark. */
@Composable
fun JDirectApiMark(
    modifier: Modifier = Modifier,
    size: Dp = Tokens.Size.markS,
    decorative: Boolean = true,
) {
    JIcon(
        PersonaIcons.servedPage,
        contentDescription = if (decorative) null else stringResource(R.string.designsystem_modelpanel_direct_api),
        modifier = modifier,
        size = size,
        tint = PersonaTheme.palette.ink2,
    )
}

/** Compact neutral `API` pill shown beside direct API providers so they stay distinct from same-named runtime launchers. */
@Composable
fun JDirectApiTag(modifier: Modifier = Modifier) {
    val palette = PersonaTheme.palette
    val shape = CircleShape
    Text(
        text = stringResource(R.string.designsystem_modelpanel_direct_api_badge),
        style = PersonaTheme.type.micro.copy(fontWeight = FontWeight.Medium),
        color = palette.ink2,
        maxLines = 1,
        softWrap = false,
        modifier = modifier
            .clip(shape)
            .background(palette.surfaceStrong)
            .border(Tokens.Size.hairline, palette.line, shape)
            .padding(horizontal = Tokens.Space.sm, vertical = Tokens.Space.xxs),
    )
}

/** Draws just the Agent brand artwork, neutral direct API icon, or monogram initial tile, without corner badges or cutout layers. */
@Composable
internal fun JAgentMarkGlyph(spec: AgentMarkSpec, size: Dp) {
    val palette = PersonaTheme.palette
    val dark = PersonaTheme.darkTheme
    val kind = spec.kind
    if (spec.directApi) {
        JDirectApiMark(size = size, decorative = true)
    } else if (kind != null) {
        val res = if (dark) kind.darkDrawable else kind.drawable
        Image(
            painterResource(res), null, Modifier.size(size * kind.fit), contentScale = ContentScale.Fit,
            colorFilter = if (kind.tinted) ColorFilter.tint(palette.ink2) else null,
        )
    } else {
        val tile = size * TileShare
        // The initial is the mark artwork, so it fits its tile even at maximum text size.
        val letterSize = with(LocalDensity.current) { (tile * LetterScale).toSp() }
        val initial = spec.glyph?.trim()?.firstOrNull()?.uppercase()
            ?: spec.name.firstOrNull { it.isLetterOrDigit() }?.uppercase()
            ?: "?"
        Box(Modifier.size(tile).clip(RoundedCornerShape(BadgeCorner)).background(palette.surfaceStrong), contentAlignment = Alignment.Center) {
            Text(
                initial, color = palette.ink2, maxLines = 1,
                style = PersonaTheme.type.label.copy(fontWeight = FontWeight.SemiBold,
                    fontSize = letterSize, lineHeight = letterSize),
            )
        }
    }
}

/** Draws the compact `</>` CLI badge when a mark has no hosting engine badge in its bottom-end corner. */
@Composable
internal fun JAgentCliBadge(markSize: Dp, modifier: Modifier = Modifier) {
    val palette = PersonaTheme.palette
    val badge = markSize * BadgeShare
    val shape = RoundedCornerShape(BadgeCorner)
    Box(
        modifier.size(badge).clip(shape).background(palette.ink).border(Hairline, palette.background, shape),
        contentAlignment = Alignment.Center,
    ) {
        JIcon(PhIcons.Code, null, size = badge, tint = palette.background, modifier = Modifier.padding(badge * BadgeInset))
    }
}

/**
 * Punches a tight silhouette cutout behind a bottom-end [JHostingEngineBadge] inside an `Offscreen` graphics layer.
 * Uses `DstOut` over an 8-way offset silhouette for known vector engines so open marks (such as Antigravity) keep
 * their shapes intact, falling back to a compact clear circle for custom initial badges.
 */
internal fun DrawScope.drawHostingEngineCutout(
    badgePainter: Painter?,
    badgeSizePx: Float,
    badgeLeft: Float,
    badgeTop: Float,
    haloPx: Float,
    fallbackColor: Color,
) {
    if (badgePainter != null) {
        drawIntoCanvas { canvas ->
            val layerBounds = Rect(
                badgeLeft - haloPx,
                badgeTop - haloPx,
                badgeLeft + badgeSizePx + haloPx,
                badgeTop + badgeSizePx + haloPx,
            )
            val dstOutPaint = Paint().apply { blendMode = BlendMode.DstOut }
            canvas.saveLayer(layerBounds, dstOutPaint)
            try {
                val badgeSize = Size(badgeSizePx, badgeSizePx)
                translate(badgeLeft, badgeTop) {
                    with(badgePainter) { draw(size = badgeSize) }
                }
                for (angle in CutoutAngles) {
                    val dx = (cos(angle) * haloPx).toFloat()
                    val dy = (sin(angle) * haloPx).toFloat()
                    translate(badgeLeft + dx, badgeTop + dy) {
                        with(badgePainter) { draw(size = badgeSize) }
                    }
                }
            } finally {
                canvas.restore()
            }
        }
    } else {
        val cutoutRadius = badgeSizePx * CustomEngineCutoutShare
        drawCircle(
            color = fallbackColor,
            radius = cutoutRadius,
            center = Offset(badgeLeft + badgeSizePx / 2f, badgeTop + badgeSizePx / 2f),
            blendMode = BlendMode.Clear,
        )
    }
}

/**
 * The mark of the agent in a session, in a square [size] box so a column of rows lines up; drawn before the state
 * mark, never in its place. Colored brands (`Claude`, `Trae`, `Gemini`, `Antigravity`, `Dsh`) render in their own
 * brand colors; monochrome brands adapt to `palette.ink2`; unknown agents draw an uppercase letter tile.
 * When [AgentMarkSpec.hostingEngine] is present and [showEngineBadge] is true, draws a cutout [JHostingEngineBadge]
 * at the bottom-end corner (taking precedence over the CLI `</>` badge so corners never collide).
 */
@Composable
fun JAgentMark(
    spec: AgentMarkSpec,
    modifier: Modifier = Modifier,
    size: Dp = MarkBox,
    showEngineBadge: Boolean = false,
) {
    val palette = PersonaTheme.palette
    val rtl = LocalLayoutDirection.current == LayoutDirection.Rtl
    val engine = if (showEngineBadge) spec.hostingEngine else null
    val enginePainter = rememberHostingEnginePainter(engine)
    val spoken = agentMarkSpoken(spec, showEngineBadge)
    val engineBadge = engineBadgeSize(size)
    val offsetX = if (size <= Tokens.Size.iconXS) CompactBadgeOffsetX else BadgeOffsetX
    val offsetY = if (size <= Tokens.Size.iconXS) CompactBadgeOffsetY else BadgeOffsetY
    Box(modifier.size(size).clearAndSetSemantics { contentDescription = spoken }, contentAlignment = Alignment.Center) {
        Box(
            Modifier.matchParentSize().then(
                if (engine != null) {
                    Modifier.graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }
                        .drawWithContent {
                            drawContent()
                            val badgePx = engineBadge.toPx()
                            val badgeLeft = if (rtl) -badgePx * offsetX else this.size.width - badgePx + badgePx * offsetX
                            val badgeTop = this.size.height - badgePx + badgePx * offsetY
                            val haloPx = maxOf(Tokens.Size.lineMedium.toPx(), badgePx * EngineCutoutHaloShare)
                            drawHostingEngineCutout(enginePainter, badgePx, badgeLeft, badgeTop, haloPx, palette.ink)
                        }
                } else {
                    Modifier
                }
            ),
            contentAlignment = Alignment.Center,
        ) {
            JAgentMarkGlyph(spec, size)
        }
        if (engine != null) {
            JHostingEngineBadge(
                engine,
                size = engineBadge,
                modifier = Modifier.align(Alignment.BottomEnd).offset(engineBadge * offsetX, engineBadge * offsetY),
            )
        } else if (spec.surface == AgentSurface.Cli) {
            JAgentCliBadge(size, Modifier.align(Alignment.BottomEnd).offset(size * BadgeOffsetX, size * BadgeOffsetY))
        }
    }
}
