package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.selection.DisableSelection
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.isSpecified
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.icons.PhIcons
import java.util.Locale

/** Display segments of an inline file chip: an optional muted folder [prefix], the emphasized [name], and optional `:line`. */
@Immutable
data class FileChipParts(
    val prefix: String,
    val name: String,
    val lineSuffix: String,
) {
    val displayText: String get() = prefix + name + lineSuffix
}

private val CODE_EXTENSIONS = setOf(
    "kt", "kts", "java", "swift", "go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "pyi", "rs",
    "c", "h", "cpp", "hpp", "cc", "cxx", "cs", "m", "mm", "rb", "php", "scala", "dart", "lua", "zig",
    "sol", "sh", "bash", "zsh", "fish", "ps1", "json", "jsonc", "json5", "yaml", "yml", "toml", "xml",
    "html", "htm", "css", "scss", "sass", "less", "sql", "graphql", "gql", "proto", "gradle", "cmake",
    "ini", "conf", "cfg", "env", "plist", "vue", "svelte",
)

private val DOC_EXTENSIONS = setOf(
    "pdf", "md", "markdown", "mdx", "txt", "rst", "adoc", "doc", "docx", "rtf", "odt", "pages",
    "csv", "tsv", "xlsx", "xls", "ods", "numbers", "ppt", "pptx", "key", "log",
)

private val IMAGE_EXTENSIONS = setOf(
    "png", "jpg", "jpeg", "webp", "svg", "gif", "heic", "heif", "bmp", "avif", "ico", "tiff", "tif",
)

private val VIDEO_EXTENSIONS = setOf(
    "mp4", "mov", "m4v", "webm", "mkv", "avi", "mpeg", "mpg",
)

private val AUDIO_EXTENSIONS = setOf(
    "mp3", "m4a", "wav", "flac", "ogg", "aac", "opus",
)

private val ARCHIVE_EXTENSIONS = setOf(
    "zip", "tar", "gz", "tgz", "bz2", "xz", "zst", "7z", "rar", "jar", "apk", "ipa",
)

private val CODE_FILENAMES = setOf(
    "dockerfile", "makefile", "cmakelists.txt", "podfile", "gemfile", "cargo.lock",
)

/** Semantic Phosphor icon for a file or folder path in an inline file chip or attachment strip. */
fun fileChipIcon(path: String): PhIcon {
    val clean = path.trim()
    if (clean.endsWith("/") || clean.endsWith("\\")) return PhIcons.Folder
    val leaf = clean.substringAfterLast('/').substringAfterLast('\\')
    val lowerLeaf = leaf.lowercase(Locale.ROOT)
    if (lowerLeaf in CODE_FILENAMES) return PhIcons.Code
    if (lowerLeaf.endsWith(".tar.gz") || lowerLeaf.endsWith(".tar.bz2") ||
        lowerLeaf.endsWith(".tar.xz") || lowerLeaf.endsWith(".tar.zst")
    ) {
        return PhIcons.Archive
    }
    val dot = lowerLeaf.lastIndexOf('.')
    val ext = if (dot > 0 && dot + 1 < lowerLeaf.length) lowerLeaf.substring(dot + 1) else ""
    return when (ext) {
        in CODE_EXTENSIONS -> PhIcons.Code
        in DOC_EXTENSIONS -> PhIcons.FileText
        in IMAGE_EXTENSIONS -> PhIcons.Image
        in VIDEO_EXTENSIONS -> PhIcons.VideoCamera
        in AUDIO_EXTENSIONS -> PhIcons.MusicNote
        in ARCHIVE_EXTENSIONS -> PhIcons.Archive
        else -> PhIcons.File
    }
}

/**
 * Formats [path] and optional [line] into compact inline-chip parts, folding deep parent directories
 * (for example `~/Documents/specs/design-spec.md` -> `prefix = "~/…/"`, `name = "design-spec.md"`) while keeping
 * short single-folder paths readable (`src/a.ts` -> `prefix = "src/"`, `name = "a.ts"`).
 */
fun formatFileChipParts(path: String, line: Int?, maxPathChars: Int = 22): FileChipParts {
    val trimmed = path.trim()
    val lineSuffix = line?.takeIf { it > 0 }?.let { ":$it" }.orEmpty()
    if (trimmed.isEmpty()) return FileChipParts("", path, lineSuffix)
    val isDir = trimmed.endsWith("/") || trimmed.endsWith("\\")
    val body = trimmed.trimEnd('/', '\\')
    if (body.isEmpty() || body == "~") return FileChipParts("", trimmed, lineSuffix)

    val slash = maxOf(body.lastIndexOf('/'), body.lastIndexOf('\\'))
    if (slash < 0) {
        val name = if (isDir) "$body/" else body
        return FileChipParts("", name, lineSuffix)
    }

    val rawDir = body.substring(0, slash)
    val leaf = body.substring(slash + 1) + if (isDir) "/" else ""
    if (rawDir.isEmpty()) return FileChipParts("/", leaf, lineSuffix)
    if (rawDir == "~") return FileChipParts("~/", leaf, lineSuffix)
    if (rawDir.startsWith("~/")) return FileChipParts("~/…/", leaf, lineSuffix)
    if (rawDir.startsWith("/")) {
        val segs = rawDir.split('/').filter { it.isNotEmpty() }
        val prefix = if (segs.size == 1 && rawDir.length + 1 + leaf.length <= 18) "$rawDir/" else "/…/"
        return FileChipParts(prefix, leaf, lineSuffix)
    }
    if (rawDir.length >= 2 && rawDir[1] == ':' && rawDir[0].isLetter()) {
        val drive = rawDir.substring(0, 2)
        val segs = rawDir.substring(2).split('/', '\\').filter { it.isNotEmpty() }
        val prefix = if (segs.isEmpty()) "$drive/" else "$drive/…/"
        return FileChipParts(prefix, leaf, lineSuffix)
    }

    val relSegs = rawDir.split('/', '\\').filter { it.isNotEmpty() && it != "." }
    val prefix = when {
        relSegs.isEmpty() -> "./"
        relSegs.size == 1 && relSegs[0].length + 1 + leaf.length <= 18 -> "${relSegs[0]}/"
        else -> {
            val lastDir = relSegs.last()
            if (lastDir != ".." && ("…/$lastDir/$leaf".length <= maxPathChars)) "…/$lastDir/" else "…/"
        }
    }
    return FileChipParts(prefix, leaf, lineSuffix)
}

/** Builds a measured [InlineTextContent] for an inline file reference chip (`persona-path:` destination). */
fun buildInlineFileChipContent(
    path: String,
    line: Int?,
    baseStyle: TextStyle,
    fallbackStyle: TextStyle,
    palette: PersonaPalette,
    textMeasurer: TextMeasurer,
    density: Density,
    maxChipWidthPx: Int,
): InlineTextContent {
    val parts = formatFileChipParts(path, line)
    val baseSize = if (baseStyle.fontSize.isSpecified) baseStyle.fontSize else fallbackStyle.fontSize
    val nameStyle = baseStyle.copy(
        fontSize = baseSize * 0.90f,
        lineHeight = TextUnit.Unspecified,
        fontWeight = FontWeight.Medium,
        color = palette.ink,
    )
    val prefixSpan = baseStyle.toSpanStyle().copy(
        fontSize = baseSize * 0.86f,
        fontWeight = FontWeight.Normal,
        color = palette.fileChipMeta,
    )
    val lineSpan = baseStyle.toSpanStyle().copy(
        fontFamily = FontFamily.Monospace,
        fontSize = baseSize * 0.84f,
        fontWeight = FontWeight.Normal,
        color = palette.fileChipMeta,
    )
    val label = buildAnnotatedString {
        if (parts.prefix.isNotEmpty()) withStyle(prefixSpan) { append(parts.prefix) }
        withStyle(nameStyle.toSpanStyle()) { append(parts.name) }
        if (parts.lineSuffix.isNotEmpty()) withStyle(lineSpan) { append(parts.lineSuffix) }
    }
    val iconDp = with(density) { (baseSize.toDp() * 0.86f).coerceAtLeast(RichTextTokens.fileChipIcon) }
    val measured = textMeasurer.measure(label, style = nameStyle, maxLines = 1, softWrap = false)
    val chromeWidthPx = with(density) {
        (RichTextTokens.fileChipPadH * 2 + iconDp + RichTextTokens.fileChipGap + RichTextTokens.fileChipBorder * 2).roundToPx()
    }
    val verticalChromePx = with(density) {
        (RichTextTokens.fileChipPadV * 2 + RichTextTokens.fileChipBorder * 2).roundToPx()
    }
    val widthPx = (measured.size.width + chromeWidthPx + 2).coerceAtMost(maxChipWidthPx.coerceAtLeast(chromeWidthPx + 24))
    val heightPx = maxOf(measured.size.height, with(density) { iconDp.roundToPx() }) + verticalChromePx
    val placeholder = with(density) {
        Placeholder(
            width = widthPx.toSp(),
            height = heightPx.toSp(),
            placeholderVerticalAlign = PlaceholderVerticalAlign.TextCenter,
        )
    }
    val icon = fileChipIcon(path)
    return InlineTextContent(placeholder) {
        DisableSelection {
            val currentPalette = PersonaTheme.palette
            val shape = RoundedCornerShape(RichTextTokens.fileChipRadius)
            Row(
                modifier = Modifier
                    .fillMaxSize()
                    .clip(shape)
                    .background(currentPalette.fileChipFill)
                    .border(RichTextTokens.fileChipBorder, currentPalette.fileChipBorder, shape)
                    .padding(horizontal = RichTextTokens.fileChipPadH)
                    .clearAndSetSemantics {},
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(RichTextTokens.fileChipGap),
            ) {
                JIcon(icon, contentDescription = null, size = iconDp, tint = currentPalette.link, decorative = true)
                Text(
                    text = label,
                    style = nameStyle,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.MiddleEllipsis,
                )
            }
        }
    }
}

/**
 * Builds an atomic [InlineTextContent] pairing the final grapheme cluster [lastCluster] of an external web link
 * with a lightweight [PhIcons.ArrowUpRight] micro-arrow so the arrow can never wrap onto a new line alone and
 * `AnnotatedString.text` stays character-for-character identical to the original link label.
 */
fun buildExternalLinkTailContent(
    lastCluster: String,
    baseStyle: TextStyle,
    fallbackStyle: TextStyle,
    palette: PersonaPalette,
    textMeasurer: TextMeasurer,
    density: Density,
): Pair<InlineTextContent, Int> {
    val baseSize = if (baseStyle.fontSize.isSpecified) baseStyle.fontSize else fallbackStyle.fontSize
    val linkStyle = baseStyle.copy(
        fontSize = baseSize,
        lineHeight = TextUnit.Unspecified,
        fontWeight = baseStyle.fontWeight ?: FontWeight.Medium,
        color = palette.link,
    )
    val arrowDp: Dp = with(density) { (baseSize.toDp() * 0.74f).coerceAtLeast(RichTextTokens.externalLinkIcon) }
    val gapDp: Dp = RichTextTokens.externalLinkGap
    val measured = textMeasurer.measure(lastCluster, style = linkStyle, maxLines = 1, softWrap = false)
    val extraArrowWidthPx = with(density) { (gapDp + arrowDp).roundToPx() }
    val widthPx = measured.size.width + extraArrowWidthPx + 1
    val heightPx = maxOf(measured.size.height, with(density) { arrowDp.roundToPx() })
    val placeholder = with(density) {
        Placeholder(
            width = widthPx.toSp(),
            height = heightPx.toSp(),
            placeholderVerticalAlign = PlaceholderVerticalAlign.TextCenter,
        )
    }
    val content = InlineTextContent(placeholder) {
        DisableSelection {
            val currentPalette = PersonaTheme.palette
            Row(
                modifier = Modifier.fillMaxSize().clearAndSetSemantics {},
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(gapDp),
            ) {
                Text(
                    text = lastCluster,
                    style = linkStyle.copy(color = currentPalette.link),
                    maxLines = 1,
                    softWrap = false,
                )
                JIcon(
                    PhIcons.ArrowUpRight,
                    contentDescription = null,
                    size = arrowDp,
                    tint = currentPalette.link.copy(alpha = 0.65f),
                    decorative = true,
                )
            }
        }
    }
    return content to extraArrowWidthPx
}
