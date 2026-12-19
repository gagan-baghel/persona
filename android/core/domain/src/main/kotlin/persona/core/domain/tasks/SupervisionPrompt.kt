package persona.core.domain.tasks

import java.net.URI
import persona.core.contracts.ProtocolCompatibility
import persona.core.domain.sourceMetadata

data class SupervisionTask(
    val title: String,
    val id: String?,
    val url: String?,
    val signal: String,
    val estimatedMinutes: Int?,
    val machine: String?,
    val session: String?,
    val origin: Origin?,
    val sections: List<Section>,
) {
    data class Origin(val id: String, val title: String?, val url: String?)
    data class Section(val kind: SectionKind, val text: String)
    enum class SectionKind { Report, Latest, Question, Evidence }
}

// These are persisted wire literals from the hub's supervision prompt.
private val header = Regex("""^📋 督办：你派出去的任务有 (\d+) 个要你处理$""") // i18n-ignore
private const val intro = "（这是 Persona 的督办消息，不是用户发的。" // i18n-ignore
private val marker = Regex("""^<persona-supervision level="(?:info|triage|user)"\s*/>$""")
private val entry = Regex("""^(?<index>\d+)\. (?:任务)?「(?<title>.+?)」（(?:(?<id>[\w:-]+)，)?signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?(?:，链接 (?<url>[^\s，]+?))?(?:，来源对话：(?:「(?<originTitle>.*?)」（(?<namedOrigin>[\w.:-]+)）|(?<origin>[\w.:-]+))(?:，链接 (?<originUrl>[^\s，]+?))?)?）：(?<reason>.*)$""") // i18n-ignore
private val agentTail = Regex("""(?:；在 (?<machine>[^；\n]+?))?(?: session_id=(?<session>[\w.:-]+))?(?:；已返工 \d+ 轮)?$""") // i18n-ignore
private val estimate = Regex("""预估 (\d+) 分钟|\bexpected (\d+) minutes?\b|見積もりは (\d+) 分""") // i18n-ignore
private val prLink = Regex("""https?://[^\s、，（）()<>]+/pull/\d+\b""", RegexOption.IGNORE_CASE) // i18n-ignore: punctuation delimiting evidence URLs
private val roundMarker = Regex("""^<persona-supervision(?:-round)?(?: [^>\n]+)?\s*/>$""", RegexOption.MULTILINE)

private data class SectionMarker(
    val prefix: Regex,
    val kind: SupervisionTask.SectionKind? = null,
    val indent: Int = 3,
)

// Omitted sections still bound the sections shown to the user.
private val sectionMarkers = listOf(
    SectionMarker(Regex("""^最初的要求（[^）]* 用户原话）：""")), // i18n-ignore
    SectionMarker(Regex("^它说："), SupervisionTask.SectionKind.Report), // i18n-ignore
    SectionMarker(Regex("^Agent 最后说的："), SupervisionTask.SectionKind.Latest), // i18n-ignore
    SectionMarker(Regex("^它在问："), SupervisionTask.SectionKind.Question), // i18n-ignore
    SectionMarker(Regex("""^- 卡片 interaction_id=[^\s（]+（.*）："""), SupervisionTask.SectionKind.Question, 5), // i18n-ignore
    SectionMarker(Regex("^它给的证据："), SupervisionTask.SectionKind.Evidence), // i18n-ignore
    SectionMarker(Regex("""^它交回的文件（.*）：""")), // i18n-ignore
    SectionMarker(Regex("""^它自己填的收尾记录（.*?）："""), SupervisionTask.SectionKind.Report), // i18n-ignore
    SectionMarker(Regex("""^(?:验收标准用 todo_get|验收标准：|所属需求：|已满足前置：|待办备注|这件事的由来|范围调整时已去掉的标准|上次结论|收件箱事件|后台督办对话推荐|leader 推荐|当时发给用户的决定|这个任务已经定下的事|启动标签最后几行|还能重试|独立评审|只读漂移检查参考)""")), // i18n-ignore
)

private data class SectionStart(val index: Int, val marker: SectionMarker, val first: String)

private fun sectionStarts(lines: List<String>): List<SectionStart> = lines.mapIndexedNotNull { index, line ->
    if (!line.startsWith("   ")) return@mapIndexedNotNull null
    val content = line.drop(3)
    sectionMarkers.firstNotNullOfOrNull { marker ->
        marker.prefix.find(content)?.let { SectionStart(index, marker, content.drop(it.value.length).trimStart()) }
    }
}

private fun webUrl(raw: String?): String? {
    if (raw == null) return null
    val uri = runCatching { URI(raw) }.getOrNull() ?: return null
    return raw.takeIf { uri.scheme?.lowercase() in setOf("http", "https") && uri.host != null && uri.rawUserInfo == null }
}

/** Incomplete and unfamiliar wire frames are displayed as their original text. */
fun parseSupervisionPrompt(raw: String): List<SupervisionTask>? {
    val metadata = sourceMetadata(raw)
    if (metadata.found && metadata.source?.kind != "supervision") return null
    val lines = ProtocolCompatibility.stripLeadingContextBlocks(raw).trim().lines()
    val count = header.matchEntire(lines.first())?.groupValues?.get(1)?.toIntOrNull() ?: return null
    if (count <= 0 || lines.getOrNull(1)?.startsWith(intro) != true) return null
    val entries = lines.mapIndexedNotNull { index, line -> entry.matchEntire(line)?.let { index to it.groups } }
    if (entries.size != count || entries.withIndex().any { (i, row) -> row.second["index"]?.value?.toIntOrNull() != i + 1 }) return null
    if (lines.subList(2, entries.first().first).none(marker::matches)) return null

    return entries.mapIndexed { index, (start, fields) ->
        val body = lines.subList(start + 1, entries.getOrNull(index + 1)?.first ?: lines.size)
        val starts = sectionStarts(body)
        val reason = (listOf(fields["reason"]?.value.orEmpty()) + body.take(starts.firstOrNull()?.index ?: body.size))
            .joinToString("\n").trimEnd()
        val agent = agentTail.find(reason)?.groups
        val signal = fields["signal"]!!.value
        val minutes = if (signal == "estimate_due") estimate.find(reason)?.groupValues?.drop(1)?.firstNotNullOfOrNull(String::toIntOrNull) else null
        val sections = starts.mapIndexedNotNull { position, section ->
            val kind = section.marker.kind ?: return@mapIndexedNotNull null
            val end = starts.getOrNull(position + 1)?.index ?: body.size
            val indent = " ".repeat(section.marker.indent)
            val text = (listOf(section.first) + body.subList(section.index + 1, end).map { it.removePrefix(indent) }).joinToString("\n")
            ProtocolCompatibility.stripContextBlocks(text).replace(roundMarker, "").trim().takeIf(String::isNotEmpty)
                ?.let { SupervisionTask.Section(kind, it) }
        }.toMutableList()
        if (signal == "pr_merged") {
            val prs = prLink.findAll(reason).mapNotNull { webUrl(it.value) }.distinct().joinToString("\n") { "- $it" }
            if (prs.isNotEmpty()) sections += SupervisionTask.Section(SupervisionTask.SectionKind.Evidence, prs)
        }
        SupervisionTask(
            title = fields["title"]!!.value,
            id = fields["id"]?.value,
            url = webUrl(fields["url"]?.value),
            signal = signal,
            estimatedMinutes = minutes,
            machine = agent?.get("machine")?.value,
            session = agent?.get("session")?.value,
            origin = (fields["namedOrigin"] ?: fields["origin"])?.value?.let {
                SupervisionTask.Origin(it, fields["originTitle"]?.value, webUrl(fields["originUrl"]?.value))
            },
            sections = sections,
        )
    }
}
