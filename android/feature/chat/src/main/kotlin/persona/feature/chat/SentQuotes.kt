package persona.feature.chat

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.ChatContextBodyMaxHeight
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.plainMarkdown

/**
 * A sent message's leading `> ` blocks and what was typed under them (web `splitQuotes`, `lib/drafts.ts`): each block is
 * one [quotes] entry without its `> ` marks, [rest] is the message after them. A `>` line with nothing after the mark
 * keeps a quote's paragraphs together; a nested `> >` keeps its inner mark.
 */
internal data class SentQuotes(val quotes: List<String>, val rest: String)

/** A collapsed quote shows this many lines of its words; a tap on the bar opens the whole passage. */
internal const val SENT_QUOTE_LINES = 2

internal const val SENT_QUOTE_TAG = "bubble-quote"

private val LeadingBlankLines = Regex("^\\s*\n")
private val QuoteLine = Regex("^ {0,3}>")
private val QuoteMark = Regex("^ {0,3}> ?")
// The first line web's taskQuoteLine writes into the message (lib/drafts.ts TASK_LINE), read back here.
private val TaskLine = Regex("^任务「(.*)」(?:（todo id: ([^）\\s]+)）)?$") // i18n-ignore: message data, not interface text

/** A message that starts with a `> ` block: the quoted words and what follows them; null when it does not. */
internal fun splitSentQuote(text: String): Pair<String, String>? {
    val lines = text.replace("\r\n", "\n").replaceFirst(LeadingBlankLines, "").split("\n")
    var n = 0
    while (n < lines.size && QuoteLine.containsMatchIn(lines[n])) n++
    if (n == 0) return null
    val quote = lines.take(n).joinToString("\n") { it.replaceFirst(QuoteMark, "") }.trim()
    if (quote.isEmpty()) return null
    return quote to lines.drop(n).joinToString("\n").trim()
}

/**
 * A message's leading quotes: its first `> ` block, then each `> ` block right after it (another quoted passage, or a
 * web comment block `Comment N`); null when the message does not start with one. Only the message's start: a `> ` block
 * after typed words stays in [SentQuotes.rest].
 */
internal fun splitSentQuotes(text: String): SentQuotes? {
    val first = splitSentQuote(text) ?: return null
    val quotes = mutableListOf(first.first)
    var rest = first.second
    while (true) {
        val next = splitSentQuote(rest) ?: break
        quotes += next.first
        rest = next.second
    }
    return SentQuotes(quotes, rest)
}

/** A task's quote: its title (the first line web's `taskQuoteLine` writes) and the words under it; else just the words. */
internal data class SentQuoteWords(val words: String, val task: String? = null)

internal fun sentQuoteWords(quote: String): SentQuoteWords {
    val first = quote.lineSequence().first()
    val match = TaskLine.matchEntire(first.trim()) ?: return SentQuoteWords(quote)
    return SentQuoteWords(quote.substringAfter('\n', "").trim(), match.groupValues[1])
}

/**
 * A sent message's leading quote at the top of its bubble (web `QuoteBlock`): a quiet well with a rule on its leading
 * edge and the first [SENT_QUOTE_LINES] lines of the passage as plain text. When there is more, a tap on the bar opens
 * the whole passage in place (scrolling past [ChatContextBodyMaxHeight]) and another closes it; the words typed under it
 * stay where they are. [id] keeps it open across scrolling.
 */
@Composable
internal fun SentQuoteBar(quote: String, id: String, modifier: Modifier = Modifier) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val parsed = remember(quote) { sentQuoteWords(quote) }
    val summary = remember(parsed) { plainMarkdown(parsed.words).ifBlank { parsed.words } }
    var open by rememberSaveable(id) { mutableStateOf(false) }
    var long by remember(summary) { mutableStateOf(false) }
    val state = stringResource(if (open) R.string.chat_content_quote_less else R.string.chat_content_quote_more)
    val rule = Tokens.Space.xs * 3 / 4
    val toggle = if (long || open) Modifier.clickable(role = Role.Button, onClickLabel = state) { open = !open }
        .semantics { stateDescription = state } else Modifier
    val motion = if (PersonaTheme.reduceMotion) Modifier else Modifier.animateContentSize(PersonaTheme.motion.size())
    Row(
        modifier.testTag(SENT_QUOTE_TAG).clip(PersonaTheme.shapes.controlShape).background(palette.sunken)
            .drawBehind { drawRect(palette.ink3, size = Size(rule.toPx(), size.height)) }
            .then(toggle).then(motion)
            .padding(start = Tokens.Space.m, end = Tokens.Space.s, top = Tokens.Space.xs, bottom = Tokens.Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Column(Modifier.weight(1f, fill = false), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            parsed.task?.let { title ->
                Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs), verticalAlignment = Alignment.CenterVertically) {
                    JIcon(PersonaIcons.done, decorative = true, size = Tokens.Size.markXS, tint = palette.ink3)
                    Text(stringResource(R.string.chat_sent_quote_task, title), style = type.micro, color = palette.ink3, maxLines = 1,
                        overflow = TextOverflow.Ellipsis)
                }
            }
            if (parsed.words.isNotBlank()) {
                if (open) Text(parsed.words, Modifier.heightIn(max = ChatContextBodyMaxHeight).verticalScroll(rememberScrollState())
                    .testTag("$SENT_QUOTE_TAG-open"), style = type.caption, color = palette.ink2)
                else Text(summary, style = type.caption, color = palette.ink2, maxLines = SENT_QUOTE_LINES,
                    overflow = TextOverflow.Ellipsis, onTextLayout = { if (it.hasVisualOverflow != long) long = it.hasVisualOverflow })
            }
        }
        if (long || open) JIcon(if (open) PersonaIcons.collapse else PersonaIcons.expand, decorative = true,
            size = Tokens.Size.markXS, tint = palette.ink3, modifier = Modifier.padding(top = Tokens.Space.xxs))
    }
}
