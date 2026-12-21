package persona.core.designsystem

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import kotlin.math.ceil

/**
 * Shared Persona brand lockup constants and layout rules for chat screenshot banners
 * (#9578, #10175; aligned with iOS `PersonaBrandLockup.swift` and `DESIGN_SYSTEM.md` 3.8).
 *
 * Exported picture signatures ("Persona" / "(Persona)") stay unchanged and are not routed here.
 */
object PersonaBrandLockup {
    /** The product's own name, never translated. */
    const val PRODUCT: String = "Persona"

    /**
     * Persona's GitHub owner and repository shown in the chat screenshot banner (#10175).
     * Never translated; the single constant definition used by the Android app.
     */
    const val REPOSITORY: String = "nwverse/persona" // i18n-ignore: repository identifier

    /** Minimum leading characters of the assistant name (before ellipsis) kept beside the repository slug. */
    const val BANNER_NAME_LEAST: Int = 2

    private const val ELLIPSIS: String = "\u2026"

    /** Whether "(Persona)" should follow [name] in contexts that show the product suffix. */
    fun showsProduct(after: String): Boolean = !after.trim().equals(PRODUCT, ignoreCase = true)

    /** Resolves a non-blank display name for the banner, falling back to [PRODUCT]. */
    fun resolvedBannerName(name: String): String = name.trim().ifEmpty { PRODUCT }

    /**
     * Returns the minimum prefix string the banner name asks for before the repository slug yields
     * (its first [least] Unicode code points plus an ellipsis, or the full name when shorter).
     */
    fun minBannerNamePrefix(name: String, least: Int = BANNER_NAME_LEAST): String {
        val clean = resolvedBannerName(name)
        if (least <= 0) return clean
        val count = clean.codePointCount(0, clean.length)
        if (count <= least) return clean
        val endIndex = clean.offsetByCodePoints(0, least)
        return clean.substring(0, endIndex) + ELLIPSIS
    }
}

/** Adaptive layout tiers for [PersonaBrandLockupBanner], matching iOS `ViewThatFits` order. */
enum class BannerRowVariant(val slim: Boolean, val showsRepository: Boolean) {
    LargeWithRepository(slim = false, showsRepository = true),
    SlimWithRepository(slim = true, showsRepository = true),
    SlimMarkOnly(slim = true, showsRepository = false),
}

/**
 * Picks the highest-fidelity [BannerRowVariant] that fits within [availableWidthPx]:
 * 1. [BannerRowVariant.LargeWithRepository] when the full name fits in the large row, OR when the
 *    name is already too long to fit whole in the slim row and the large row still fits the
 *    minimum name prefix beside the repository slug.
 * 2. [BannerRowVariant.SlimWithRepository] when the slim row fits the minimum name prefix beside
 *    the repository slug (and keeps short names whole instead of truncating them in the large row).
 * 3. [BannerRowVariant.SlimMarkOnly] when not even the slim row has room beside the repository text.
 */
fun selectBannerRowVariant(
    availableWidthPx: Int,
    largeMinWidthPx: Int,
    slimMinWidthPx: Int,
    largeFullWidthPx: Int = largeMinWidthPx,
    slimFullWidthPx: Int = slimMinWidthPx,
): BannerRowVariant = when {
    availableWidthPx <= 0 -> BannerRowVariant.SlimMarkOnly
    largeFullWidthPx <= availableWidthPx -> BannerRowVariant.LargeWithRepository
    slimFullWidthPx <= availableWidthPx -> BannerRowVariant.SlimWithRepository
    largeMinWidthPx <= availableWidthPx -> BannerRowVariant.LargeWithRepository
    slimMinWidthPx <= availableWidthPx -> BannerRowVariant.SlimWithRepository
    else -> BannerRowVariant.SlimMarkOnly
}

/**
 * Adaptive chat screenshot banner (#9578, #10175):
 * - Leading: current assistant's avatar and name only (no "(Persona)" suffix).
 * - Trailing: Primer Octicons `mark-github` tinted in secondary text color + [PersonaBrandLockup.REPOSITORY],
 *   vertically centered on the name, one type level smaller than the name.
 * - Two-tier degradation: truncates long names with tail ellipsis first while keeping the GitHub group whole,
 *   then drops to slim typography, and hides `nwverse/persona` text (leaving only the GitHub mark) only when
 *   even the name's first two characters plus ellipsis cannot fit beside it.
 * - Purely visual: non-interactive, takes no touches, and is not a link.
 */
@Composable
fun PersonaBrandLockupBanner(
    name: String = LocalPersonaName.current,
    modifier: Modifier = Modifier,
    avatar: (@Composable (Dp) -> Unit)? = null,
) {
    val shownName = remember(name) { PersonaBrandLockup.resolvedBannerName(name) }
    val minPrefix = remember(shownName) { PersonaBrandLockup.minBannerNamePrefix(shownName) }
    val type = PersonaTheme.type
    val density = LocalDensity.current
    val textMeasurer = rememberTextMeasurer()

    val largeAvatarSize = ContentTokens.mediumAvatar
    val slimAvatarSize = Tokens.Size.wellXS
    val largeMarkSize = Tokens.Size.iconS
    val slimMarkSize = Tokens.Size.markS
    val rowGap = Tokens.Space.m
    val leadingGap = Tokens.Space.s
    val largeMarkGap = Tokens.Space.sm
    val slimMarkGap = Tokens.Space.xs

    BoxWithConstraints(modifier.fillMaxWidth()) {
        val availableWidthPx = if (constraints.hasBoundedWidth) constraints.maxWidth else Constraints.Infinity
        val variant = remember(
            availableWidthPx,
            shownName,
            minPrefix,
            type,
            density,
            largeAvatarSize,
            slimAvatarSize,
            largeMarkSize,
            slimMarkSize,
            rowGap,
            leadingGap,
            largeMarkGap,
            slimMarkGap,
        ) {
            if (availableWidthPx == Constraints.Infinity) {
                BannerRowVariant.LargeWithRepository
            } else {
                val largeRepoWidthPx = textMeasurer.measureSingleLineWidth(PersonaBrandLockup.REPOSITORY, type.title)
                val slimRepoWidthPx = textMeasurer.measureSingleLineWidth(PersonaBrandLockup.REPOSITORY, type.labelSmall)
                val largeMinPx = with(density) {
                    measureBannerRowMinWidthPx(
                        avatarPx = largeAvatarSize.toPx(),
                        leadingGapPx = leadingGap.toPx(),
                        rowGapPx = rowGap.toPx(),
                        markPx = largeMarkSize.toPx(),
                        markGapPx = largeMarkGap.toPx(),
                        minPrefixWidthPx = textMeasurer.measureSingleLineWidth(minPrefix, type.largeTitle),
                        repoWidthPx = largeRepoWidthPx,
                    )
                }
                val largeFullPx = with(density) {
                    measureBannerRowMinWidthPx(
                        avatarPx = largeAvatarSize.toPx(),
                        leadingGapPx = leadingGap.toPx(),
                        rowGapPx = rowGap.toPx(),
                        markPx = largeMarkSize.toPx(),
                        markGapPx = largeMarkGap.toPx(),
                        minPrefixWidthPx = textMeasurer.measureSingleLineWidth(shownName, type.largeTitle),
                        repoWidthPx = largeRepoWidthPx,
                    )
                }
                val slimMinPx = with(density) {
                    measureBannerRowMinWidthPx(
                        avatarPx = slimAvatarSize.toPx(),
                        leadingGapPx = leadingGap.toPx(),
                        rowGapPx = rowGap.toPx(),
                        markPx = slimMarkSize.toPx(),
                        markGapPx = slimMarkGap.toPx(),
                        minPrefixWidthPx = textMeasurer.measureSingleLineWidth(minPrefix, type.headline),
                        repoWidthPx = slimRepoWidthPx,
                    )
                }
                val slimFullPx = with(density) {
                    measureBannerRowMinWidthPx(
                        avatarPx = slimAvatarSize.toPx(),
                        leadingGapPx = leadingGap.toPx(),
                        rowGapPx = rowGap.toPx(),
                        markPx = slimMarkSize.toPx(),
                        markGapPx = slimMarkGap.toPx(),
                        minPrefixWidthPx = textMeasurer.measureSingleLineWidth(shownName, type.headline),
                        repoWidthPx = slimRepoWidthPx,
                    )
                }
                selectBannerRowVariant(
                    availableWidthPx = availableWidthPx,
                    largeMinWidthPx = largeMinPx,
                    slimMinWidthPx = slimMinPx,
                    largeFullWidthPx = largeFullPx,
                    slimFullWidthPx = slimFullPx,
                )
            }
        }
        PersonaBannerRow(
            name = shownName,
            slim = variant.slim,
            showsRepository = variant.showsRepository,
            avatar = avatar,
        )
    }
}

/**
 * Single-row layout for the chat screenshot brand banner (#10175; aligns with iOS `PersonaBannerRow`).
 * Purely decorative: never registers click/touch handlers or link semantics.
 */
@Composable
fun PersonaBannerRow(
    name: String,
    slim: Boolean,
    showsRepository: Boolean,
    modifier: Modifier = Modifier,
    avatar: (@Composable (Dp) -> Unit)? = null,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val shownName = remember(name) { PersonaBrandLockup.resolvedBannerName(name) }
    val avatarSize = if (slim) Tokens.Size.wellXS else ContentTokens.mediumAvatar
    val nameStyle = if (slim) type.headline else type.largeTitle
    val repoStyle = if (slim) type.labelSmall else type.title
    val markSize = if (slim) Tokens.Size.markS else Tokens.Size.iconS
    val markGap = if (slim) Tokens.Space.xs else Tokens.Space.sm

    Row(
        modifier = modifier
            .fillMaxWidth()
            .testTag("persona-banner-row"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        Row(
            modifier = Modifier.weight(1f),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (avatar != null) {
                avatar(avatarSize)
            } else {
                PersonaFace(PersonaState.Idle, size = avatarSize)
            }
            Text(
                text = shownName,
                style = nameStyle,
                color = palette.ink,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.testTag("persona-banner-name"),
            )
        }
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(markGap),
            modifier = Modifier.testTag("persona-banner-github-group"),
        ) {
            JBrandMark(
                brand = Brand.GitHub,
                size = markSize,
                modifier = Modifier.testTag("persona-banner-github-mark"),
                contentDescription = null,
                tint = palette.ink2,
            )
            if (showsRepository) {
                Text(
                    text = PersonaBrandLockup.REPOSITORY,
                    style = repoStyle,
                    color = palette.ink2,
                    maxLines = 1,
                    softWrap = false,
                    modifier = Modifier.testTag("persona-banner-repository"),
                )
            }
        }
    }
}

private fun androidx.compose.ui.text.TextMeasurer.measureSingleLineWidth(text: String, style: TextStyle): Int =
    measure(text = text, style = style, softWrap = false, maxLines = 1).size.width

private fun measureBannerRowMinWidthPx(
    avatarPx: Float,
    leadingGapPx: Float,
    rowGapPx: Float,
    markPx: Float,
    markGapPx: Float,
    minPrefixWidthPx: Int,
    repoWidthPx: Int,
): Int = ceil(avatarPx + leadingGapPx + rowGapPx + markPx + markGapPx).toInt() + minPrefixWidthPx + repoWidthPx + 1
