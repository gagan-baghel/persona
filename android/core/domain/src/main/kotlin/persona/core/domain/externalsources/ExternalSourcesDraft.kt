package persona.core.domain.externalsources

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.api.AssistantGovernanceBounds
import persona.core.contracts.api.DirectionEndedTask
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.ExternalBindingMatch
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBaseline
import persona.core.contracts.api.ExternalPolicyOrigin
import persona.core.contracts.api.ExternalPolicyProvenance
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryPage
import persona.core.contracts.api.ExternalSummaryRange
import java.time.Instant
import java.time.LocalDate
import java.time.OffsetDateTime
import java.time.ZoneOffset
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ExternalTargetStatus

/** Reference scope level in the binding editor (aligned with `web/src/features/external-sources/draft.ts`). */
enum class ExternalReferenceScope {
    Channel,
    Container,
    Item,
}

/** Editable reference draft matching `ReferenceDraft` in `draft.ts`. */
data class ExternalReferenceDraft(
    val provider: String = "",
    val channel: String = "",
    val scope: ExternalReferenceScope = ExternalReferenceScope.Channel,
    val container: ExternalNode = ExternalNode(kind = "", id = ""),
    val item: ExternalNode = ExternalNode(kind = "", id = ""),
)

/** Filter inheritance mode in `PolicyDraft`. */
enum class ExternalPolicyFilterMode {
    Inherit,
    Replace,
}

/** Editable policy draft matching `PolicyDraft` in `draft.ts`. */
data class ExternalPolicyDraft(
    val mode: String = "",
    val interval: String = "",
    val role: String = "",
    val newItem: String = "",
    val filter: ExternalPolicyFilterMode = ExternalPolicyFilterMode.Inherit,
    val keywords: String = "",
    val senders: String = "",
    val mentions: String = "",
) {
    fun fieldValue(field: String): String = when (field) {
        "keywords" -> keywords
        "senders" -> senders
        "mentions" -> mentions
        else -> ""
    }

    fun withField(field: String, value: String): ExternalPolicyDraft = when (field) {
        "keywords" -> copy(keywords = value)
        "senders" -> copy(senders = value)
        "mentions" -> copy(mentions = value)
        else -> this
    }
}

/** One channel choice offered in `ChannelDefaultsDialog`. */
data class ChannelChoice(
    val ref: ExternalRef,
    val label: String,
)

/** One source choice from Inbox offered in `ReferenceFields`. */
data class SourceChoice(
    val ref: ExternalRef,
    val label: String,
)

/** Normalized summary counters and pagination metadata matching `NormalizedBindingSummary` in `api.ts`. */
data class NormalizedBindingSummary(
    val bindings: List<ExternalBindingMatch>,
    val omittedDoneCount: Int,
    val totalCount: Int,
    val hasServerCounts: Boolean,
    val doneOnlySupported: Boolean,
    val page: ExternalSummaryPage?,
    val rawCount: Int,
    val nextOffset: Int,
)

object ExternalSourcesDraft {
    val PROVIDERS: List<String> = listOf("lark", "github", "mail", "subscription")
    val FORWARD_MODES: List<String> = listOf("off", "realtime", "digest", "on_demand")
    val ACTION_ROLES: List<String> = listOf("owner", "fyi")
    val NEW_ITEM_POLICIES: List<String> = listOf("ask_owner", "auto_todo")
    val FILTER_FIELDS: List<String> = listOf("keywords", "senders", "mentions")
    const val MIN_INTERVAL: Int = 1
    const val MAX_INTERVAL: Int = 365 * 24 * 60
    const val MAX_FILTER_TERMS: Int = 32
    const val MAX_FILTER_TERM_BYTES: Int = 256
    const val MAX_REF_TEXT_BYTES: Int = 512

    val EMPTY_POLICY_DRAFT: ExternalPolicyDraft = ExternalPolicyDraft()

    val CHANNEL_BASELINE: ExternalPolicyBaseline = ExternalPolicyBaseline(
        policy = ExternalPolicy(
            mode = "off",
            actionRole = "fyi",
            newItemPolicy = "ask_owner",
            preFilter = ExternalPreFilter(),
        ),
        provenance = ExternalPolicyProvenance(
            mode = ExternalPolicyOrigin(source = "default"),
            actionRole = ExternalPolicyOrigin(source = "default"),
            newItemPolicy = ExternalPolicyOrigin(source = "default"),
            preFilter = ExternalPolicyOrigin(source = "default"),
        ),
    )

    private val NAME_PATTERN = Regex("^[a-z0-9][a-z0-9._-]{0,63}$")
    private val DIGITS_PATTERN = Regex("^\\d+$")
    private val LINE_SPLIT = Regex("\\r?\\n")

    /** Normalizes provider aliases (`feishu` -> `lark`, `email` -> `mail`), trimmed & lowercased. */
    fun providerOf(input: String): String = when (val p = input.trim().lowercase()) {
        "feishu" -> "lark"
        "email" -> "mail"
        else -> p
    }

    /** Maps connector / channel IDs (`feishu`, `feishu-bot`, `larkcli`, `email`) to external-source provider IDs. */
    fun externalProviderForConnector(id: String): String = when (val normalized = id.trim().lowercase()) {
        "feishu", "feishu-bot", "larkcli" -> "lark"
        "email" -> "mail"
        else -> normalized
    }

    fun containerKinds(provider: String): List<String> = when (provider) {
        "github" -> listOf("repository")
        "lark" -> listOf("chat")
        "mail" -> listOf("mailbox", "label")
        else -> emptyList()
    }

    fun itemKinds(provider: String): List<String> = when (provider) {
        "github" -> listOf("pull_request", "issue")
        "lark", "mail" -> listOf("thread")
        else -> emptyList()
    }

    fun referenceDraft(ref: ExternalRef? = null): ExternalReferenceDraft {
        val provider = ref?.let { providerOf(it.provider) } ?: ""
        val scope = when {
            ref?.item != null -> ExternalReferenceScope.Item
            ref?.container != null -> ExternalReferenceScope.Container
            else -> ExternalReferenceScope.Channel
        }
        val container = ref?.container?.let {
            ExternalNode(kind = it.kind.trim().lowercase(), id = it.id)
        } ?: ExternalNode(
            kind = containerKinds(provider).firstOrNull() ?: if (provider == "subscription") "source" else "",
            id = "",
        )
        val item = ref?.item?.let {
            ExternalNode(kind = it.kind.trim().lowercase(), id = it.id)
        } ?: ExternalNode(
            kind = itemKinds(provider).firstOrNull() ?: if (provider == "subscription") "item" else "",
            id = "",
        )
        return ExternalReferenceDraft(
            provider = provider,
            channel = ref?.channel.orEmpty(),
            scope = scope,
            container = container,
            item = item,
        )
    }

    private fun hasControlChar(value: String): Boolean {
        var i = 0
        while (i < value.length) {
            val cp = value.codePointAt(i)
            if (Character.getType(cp) == Character.CONTROL.toInt()) return true
            i += Character.charCount(cp)
        }
        return false
    }

    private fun validText(value: String, maxBytes: Int): Boolean =
        value.isNotEmpty() && value.toByteArray(Charsets.UTF_8).size <= maxBytes && !hasControlChar(value)

    private fun validNode(node: ExternalNode, kinds: List<String>): ExternalNode? {
        val kind = node.kind.trim().lowercase()
        val id = node.id.trim()
        if (NAME_PATTERN.matches(kind) && validText(id, MAX_REF_TEXT_BYTES) && (kinds.isEmpty() || kind in kinds)) {
            return ExternalNode(kind = kind, id = id)
        }
        return null
    }

    fun channelInput(rawProvider: String, rawChannel: String): ExternalRef? {
        val provider = providerOf(rawProvider)
        val channel = rawChannel.trim()
        if (!NAME_PATTERN.matches(provider)) return null
        if (channel.isEmpty() && provider == "mail") return null
        if (channel.isNotEmpty() && !validText(channel, MAX_REF_TEXT_BYTES)) return null
        return if (channel.isNotEmpty()) ExternalRef(provider = provider, channel = channel)
        else ExternalRef(provider = provider)
    }

    fun referenceInput(draft: ExternalReferenceDraft): ExternalRef? {
        val base = channelInput(draft.provider, draft.channel) ?: return null
        if (draft.scope == ExternalReferenceScope.Channel) return base
        val container = validNode(draft.container, containerKinds(base.provider))
        if (container == null && (base.provider != "mail" || draft.scope == ExternalReferenceScope.Container || draft.container.id.trim().isNotEmpty())) {
            return null
        }
        val item = if (draft.scope == ExternalReferenceScope.Item) {
            validNode(draft.item, itemKinds(base.provider)) ?: return null
        } else {
            null
        }
        return base.copy(container = container, item = item)
    }

    /** Canonical comparison key for an [ExternalRef], independent of field ordering, aliases, or blank nodes. */
    fun refKey(ref: ExternalRef): String {
        val containerId = ref.container?.id?.trim().orEmpty()
        val itemId = ref.item?.id?.trim().orEmpty()
        val array = JsonArray(listOf(
            JsonPrimitive(providerOf(ref.provider)),
            JsonPrimitive(ref.channel.orEmpty().trim()),
            if (containerId.isNotEmpty()) JsonPrimitive(ref.container!!.kind.trim().lowercase()) else JsonNull,
            if (containerId.isNotEmpty()) JsonPrimitive(containerId) else JsonNull,
            if (itemId.isNotEmpty()) JsonPrimitive(ref.item!!.kind.trim().lowercase()) else JsonNull,
            if (itemId.isNotEmpty()) JsonPrimitive(itemId) else JsonNull,
        ))
        return array.toString()
    }

    fun policyDraft(policy: ExternalPolicy? = null): ExternalPolicyDraft = ExternalPolicyDraft(
        mode = policy?.mode.orEmpty(),
        interval = policy?.digestIntervalMinutes?.toString().orEmpty(),
        role = policy?.actionRole.orEmpty(),
        newItem = policy?.newItemPolicy.orEmpty(),
        filter = if (policy?.preFilter != null) ExternalPolicyFilterMode.Replace else ExternalPolicyFilterMode.Inherit,
        keywords = policy?.preFilter?.keywords?.joinToString("\n").orEmpty(),
        senders = policy?.preFilter?.senders?.joinToString("\n").orEmpty(),
        mentions = policy?.preFilter?.mentions?.joinToString("\n").orEmpty(),
    )

    fun allowsInterval(mode: String): Boolean = mode.isEmpty() || mode == "digest"

    fun policyInput(draft: ExternalPolicyDraft): ExternalPolicy? {
        val mode = draft.mode.takeIf { it.isNotEmpty() }
        val rawInterval = draft.interval.trim()
        var digestInterval: Int? = null
        if (allowsInterval(draft.mode) && rawInterval.isNotEmpty()) {
            if (!DIGITS_PATTERN.matches(rawInterval)) return null
            val parsed = rawInterval.toLongOrNull() ?: return null
            if (parsed < MIN_INTERVAL || parsed > MAX_INTERVAL) return null
            digestInterval = parsed.toInt()
        }
        val role = draft.role.takeIf { it.isNotEmpty() }
        val newItem = draft.newItem.takeIf { it.isNotEmpty() }
        var preFilter: ExternalPreFilter? = null
        if (draft.filter == ExternalPolicyFilterMode.Replace) {
            val collected = mutableMapOf<String, List<String>>()
            for (field in FILTER_FIELDS) {
                val terms = draft.fieldValue(field)
                    .split(LINE_SPLIT)
                    .map { it.trim() }
                    .filter { it.isNotEmpty() }
                    .distinct()
                if (terms.size > MAX_FILTER_TERMS || terms.any { !validText(it, MAX_FILTER_TERM_BYTES) }) {
                    return null
                }
                collected[field] = terms
            }
            preFilter = ExternalPreFilter(
                keywords = collected["keywords"].orEmpty(),
                mentions = collected["mentions"].orEmpty(),
                senders = collected["senders"].orEmpty(),
            )
        }
        return ExternalPolicy(
            mode = mode,
            digestIntervalMinutes = digestInterval,
            actionRole = role,
            newItemPolicy = newItem,
            preFilter = preFilter,
        )
    }

    private fun summaryRepoKey(binding: ExternalBindingMatch): String {
        val ref = binding.externalRef
        val array = JsonArray(listOf(
            JsonPrimitive(ref.provider),
            JsonPrimitive(ref.channel.orEmpty()),
            JsonPrimitive(ref.container?.kind.orEmpty()),
            JsonPrimitive(ref.container?.id.orEmpty()),
            JsonPrimitive(ref.item?.kind.orEmpty()),
            JsonPrimitive(ref.item?.id.orEmpty()),
            JsonPrimitive(binding.targetKind),
            JsonPrimitive(binding.targetId),
        ))
        return array.toString()
    }

    fun externalBindingSummaryKey(binding: ExternalBindingMatch): String =
        if (binding.source == "explicit") "explicit:${binding.bindingId.orEmpty()}" else "repo:${summaryRepoKey(binding)}"

    fun externalTargetStatus(binding: ExternalBindingMatch): ExternalTargetStatus? =
        ExternalTargetStatus.fromWire(binding.targetStatus, binding.targetDone)

    private fun normalizeSummaryPage(raw: ExternalSummaryPage?): ExternalSummaryPage? {
        if (raw == null || raw.limit <= 0 || raw.offset < 0 || raw.total < 0) return null
        return raw
    }

    /**
     * Deduplicates binding matches across pages/snapshots, keeping explicit bindings distinct by `bindingId`
     * and preferring `delivery` over `reference` for identical `(externalRef, targetKind, targetId)` repository links.
     */
    fun dedupeExternalBindings(rawBindings: List<ExternalBindingMatch>): List<ExternalBindingMatch> {
        val bindings = mutableListOf<ExternalBindingMatch>()
        val seenExplicit = HashSet<String>()
        val repoIndex = HashMap<String, Int>()
        for (binding in rawBindings) {
            if (binding.source == "explicit") {
                val id = binding.bindingId.orEmpty()
                if (!seenExplicit.add(id)) continue
                bindings.add(binding)
                continue
            }
            val key = summaryRepoKey(binding)
            val existingIdx = repoIndex[key]
            if (existingIdx == null) {
                repoIndex[key] = bindings.size
                bindings.add(binding)
                continue
            }
            val existing = bindings[existingIdx]
            if (existing.source == "repository_link" && existing.repositoryRole != "delivery" && binding.repositoryRole == "delivery") {
                bindings[existingIdx] = binding.copy(
                    targetTitle = binding.targetTitle?.trim()?.takeIf { it.isNotEmpty() } ?: existing.targetTitle,
                    targetDone = binding.targetDone ?: existing.targetDone,
                    targetStatus = binding.targetStatus ?: existing.targetStatus,
                )
            }
        }
        return bindings
    }

    fun normalizeExternalBindingSummary(raw: ExternalBindingSummary?): NormalizedBindingSummary {
        val rawBindings = raw?.bindings.orEmpty()
        val bindings = dedupeExternalBindings(rawBindings)
        val page = normalizeSummaryPage(raw?.page)
        val omittedDoneCount = raw?.omittedDoneCount?.takeIf { it > 0 } ?: 0
        val serverTotal = raw?.totalCount?.takeIf { it >= 0 }
        val hasServerCounts = page != null || serverTotal != null || raw?.omittedDoneCount != null
        val totalCount = when {
            page != null -> page.total
            serverTotal != null && bindings.size == rawBindings.size -> serverTotal
            else -> bindings.size
        }
        return NormalizedBindingSummary(
            bindings = bindings,
            omittedDoneCount = omittedDoneCount,
            totalCount = totalCount,
            hasServerCounts = hasServerCounts,
            doneOnlySupported = raw?.doneOnlySupported == true,
            page = page,
            rawCount = rawBindings.size,
            nextOffset = if (page != null) page.offset + rawBindings.size else bindings.size,
        )
    }

    /**
     * Maps a Lark connector account id to the hub's external-ref channel id
     * (`server/internal/assistant/inbox_external_ref.go`, `web/src/views/settings/Connectors.tsx`).
     * Only numeric account ids > 1 carry an explicit channel; the default account (`"1"`, `"0"`, `""`, etc.)
     * maps to `""`.
     */
    fun larkAccountChannel(accountId: String?): String {
        val numeric = accountId?.trim()?.toIntOrNull()
        return if (numeric != null && numeric > 1) numeric.toString() else ""
    }

    /** Maps `(accountId, displayName)` Lark accounts to deduplicated `(channel, name)` pairs. */
    fun larkAccountChannels(accounts: List<Pair<String, String>>): List<Pair<String, String>> {
        val seen = LinkedHashSet<String>()
        val mapped = ArrayList<Pair<String, String>>(accounts.size)
        for ((accountId, name) in accounts) {
            val channel = larkAccountChannel(accountId)
            if (seen.add(channel)) {
                mapped.add(channel to name)
            }
        }
        return mapped
    }

    /** Parses an RFC3339 / ISO-8601 instant (or UTC date-only `YYYY-MM-DD`) into epoch milliseconds. */
    fun parseIsoInstantMillis(raw: String?): Long? {
        val trimmed = raw?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        return runCatching { Instant.parse(trimmed).toEpochMilli() }.getOrNull()
            ?: runCatching { OffsetDateTime.parse(trimmed).toInstant().toEpochMilli() }.getOrNull()
            ?: runCatching { LocalDate.parse(trimmed).atStartOfDay(ZoneOffset.UTC).toInstant().toEpochMilli() }.getOrNull()
    }

    /**
     * True when [todo] is deferred to Someday (`view.section == "someday"` or `someday_until` parses after [nowMillis]),
     * matching `web/src/features/external-sources/DirectionDetail.tsx`.
     */
    fun isTodoDeferredToSomeday(
        todo: ExternalTodoInfo,
        nowMillis: Long = System.currentTimeMillis(),
    ): Boolean {
        if (todo.view?.section?.trim()?.lowercase() == "someday") return true
        val untilMillis = parseIsoInstantMillis(todo.somedayUntil) ?: return false
        return untilMillis > nowMillis
    }

    /** Active (non-done, non-cancelled, non-Someday) to-dos belonging to [directionId]. */
    fun activeTodosForDirection(
        todos: List<ExternalTodoInfo>,
        directionId: String,
        nowMillis: Long = System.currentTimeMillis(),
    ): List<ExternalTodoInfo> = todos.filter { todo ->
        !todo.isDone &&
            todo.resolvedDirectionId == directionId &&
            !isTodoDeferredToSomeday(todo, nowMillis)
    }

    /** Completed or cancelled to-dos belonging to [directionId], ordered newest completion first. */
    fun completedTodosForDirection(
        todos: List<ExternalTodoInfo>,
        directionId: String,
    ): List<DirectionEndedTask> = todos
        .asSequence()
        .filter { todo -> todo.isDone && todo.resolvedDirectionId == directionId }
        .map { todo ->
            DirectionEndedTask(
                id = todo.id,
                title = todo.title,
                state = if (todo.isCancelled) "cancelled" else "done",
                doneAt = todo.doneAt,
                cancelledAt = todo.cancelledAt,
            )
        }
        .sortedWith(
            compareByDescending<DirectionEndedTask> { task ->
                parseIsoInstantMillis(task.cancelledAt ?: task.doneAt) ?: Long.MIN_VALUE
            }.thenBy { it.id },
        )
        .toList()

    /**
     * Orders filed sessions identically to Web `orderFiledSessions` and iOS `DirectionPageLogic`:
     * `needs_you` first, `working` second, the rest third; newest `at` first within each bucket;
     * `"machine/session"` tiebreak.
     */
    fun orderFiledSessions(sessions: List<DirectionFiledSession>): List<DirectionFiledSession> =
        sessions.sortedWith(
            compareBy<DirectionFiledSession> { session ->
                when (session.state) {
                    "needs_you" -> 0
                    "working" -> 1
                    else -> 2
                }
            }.thenByDescending { session ->
                parseIsoInstantMillis(session.at) ?: Long.MIN_VALUE
            }.thenBy { it.key },
        )

    /** Normalizes a direction name onto one line (matching server `oneLine` trimming). */
    fun normalizeDirectionName(raw: String): String =
        raw.trim().replace(Regex("\\s+"), " ")

    /** True when [raw] normalizes to a non-empty name within `DIRECTION_NAME_MAX` code points. */
    fun isValidDirectionName(raw: String): Boolean {
        val clean = normalizeDirectionName(raw)
        if (clean.isEmpty()) return false
        return clean.codePointCount(0, clean.length) <= AssistantGovernanceBounds.DIRECTION_NAME_MAX
    }

    /** Builds ordered, deduplicated channel choices for `ChannelDefaultsDialog` (matching `ExternalSourceSettings.tsx`). */
    fun channelChoices(
        provider: String?,
        accounts: List<Pair<String, String>>,
        refs: List<ExternalRef>,
        labelFor: (ExternalRef) -> String,
    ): List<ChannelChoice> {
        val choices = LinkedHashMap<String, ChannelChoice>()
        fun add(ref: ExternalRef?, label: String? = null) {
            if (ref == null) return
            val key = refKey(ref)
            if (key !in choices) {
                choices[key] = ChannelChoice(ref = ref, label = label?.takeIf { it.isNotBlank() } ?: labelFor(ref))
            }
        }
        if (provider != null) {
            for ((channel, name) in accounts) add(channelInput(provider, channel), name)
        }
        for (name in if (provider != null) listOf(provider) else PROVIDERS) {
            add(channelInput(name, ""))
        }
        for (ref in refs) {
            add(channelInput(ref.provider, ref.channel.orEmpty()))
        }
        return choices.values.toList()
    }

    /** Fetch finished work on demand, falling back to `include_done=true` + client filter on older hubs. */
    suspend fun fetchFinishedBindingSummary(
        api: ExternalSourcesApi,
        provider: String?,
        channel: String?,
        doneOnlySupported: Boolean = true,
        window: ExternalSummaryWindow? = null,
    ): NormalizedBindingSummary {
        if (doneOnlySupported) {
            val finished = api.bindingSummary(
                provider = provider,
                channel = channel,
                range = ExternalSummaryRange.Finished,
                window = window,
            )
            if (finished.doneOnlySupported) return normalizeExternalBindingSummary(finished)
        }
        val summary = normalizeExternalBindingSummary(
            api.bindingSummary(
                provider = provider,
                channel = channel,
                range = ExternalSummaryRange.All,
            ),
        )
        val filtered = summary.bindings.filter { binding ->
            val status = externalTargetStatus(binding)
            status == ExternalTargetStatus.Completed || status == ExternalTargetStatus.Cancelled
        }
        return summary.copy(
            bindings = filtered,
            totalCount = filtered.size,
            page = null,
            rawCount = filtered.size,
            nextOffset = filtered.size,
        )
    }
}
