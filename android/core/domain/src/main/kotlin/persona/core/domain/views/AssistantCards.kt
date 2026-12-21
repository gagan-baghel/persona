package persona.core.domain.views

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import persona.core.contracts.JsonCodec
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.generated.ExtensionAction
import persona.core.contracts.generated.ExtensionButtonComponent
import persona.core.contracts.generated.ExtensionCellItem
import persona.core.contracts.generated.ExtensionCellStripComponent
import persona.core.contracts.generated.ExtensionControlBarComponent
import persona.core.contracts.generated.ExtensionDiagramComponent
import persona.core.contracts.generated.ExtensionDiagramNode
import persona.core.contracts.generated.ExtensionDiagramNodeKind
import persona.core.contracts.generated.ExtensionEmptyComponent
import persona.core.contracts.generated.ExtensionFieldComponent
import persona.core.contracts.generated.ExtensionFormulaComponent
import persona.core.contracts.generated.ExtensionFormulaTerm
import persona.core.contracts.generated.ExtensionFormulaTermKind
import persona.core.contracts.generated.ExtensionHtmlComponent
import persona.core.contracts.generated.ExtensionMatrixGridComponent
import persona.core.contracts.generated.ExtensionRowComponent
import persona.core.contracts.generated.ExtensionSegmentedComponent
import persona.core.contracts.generated.ExtensionView as WireView
import java.net.URI

// An assistant's card (docs/assistant/assistant-views.md "Cards reuse extension View" "Actions and multiple pages"): the extensions' View with the
// assistant's own fields. Read with the generated wire types and checked as `CheckAssistantView` does in
// `sdk/go/wire/assistantview.go` + `viewcheck14.go`; a card that fails is drawn as its fallback, never half.

/** What one of the card's actions does: exactly one of [reply], [open], [push], [pop], or [set]. */
data class AssistantAction(
    val id: String,
    /** The page the action is on; null: the root. */
    val page: String?,
    val reply: String? = null,
    val open: String? = null,
    val push: String? = null,
    val pop: Boolean = false,
    val confirm: String? = null,
    val submit: Boolean = false,
    /** UI version 14: zero-roundtrip local DataModel mutation map (`set`). */
    val set: Map<String, JsonElement>? = null,
    /** UI version 14: action `values` carrying raw `BindableString` (`$expr` or literal) evaluated at reply time. */
    val boundValues: Map<String, JsonElement>? = null,
) {
    /** A reply is the card's one answer; open, push, pop, and local set never lock the card. */
    val answers: Boolean get() = reply != null
}

/** An `html` component of the card: its [key] (none: no bridge), on [page] (null: the root). */
data class AssistantHtml(val key: String?, val page: String?, val html: String, val height: Int, val title: String?)

/** A card read and checked: its pages as the renderer draws them, its actions by id and its plain text. */
data class AssistantCard(
    val root: ExtensionView,
    val pages: Map<String, ExtensionView>,
    val fallback: String,
    val actions: Map<String, AssistantAction>,
    val html: List<AssistantHtml>,
    /** UI version 14: initial bounded client-local reactive DataModel. */
    val model: Map<String, JsonElement> = emptyMap(),
    /** UI version 14: preferred presentation mode (`inline` | `side_panel` | `fullscreen`). */
    val displayMode: String? = null,
    /** Raw root view JSON retained so `Bindable*` `$expr` fields re-evaluate cleanly on local model updates. */
    val rawRoot: JsonObject? = null,
    /** Raw named page JSON templates retained for reactive re-evaluation. */
    val rawPages: Map<String, JsonObject> = emptyMap(),
) {
    fun page(name: String?): ExtensionView? = if (name == null) root else pages[name]

    /** Resolve [pageName] against the live client-local [liveModel] (evaluating all `Bindable*` `$expr` fields). */
    fun resolvePage(pageName: String?, liveModel: Map<String, JsonElement>): ExtensionView {
        val raw = if (pageName == null) rawRoot else rawPages[pageName]
        val base = page(pageName) ?: root
        if (raw == null) return base
        val resolved = ViewExpr.resolveViewJson(raw, liveModel)
        return runCatching {
            JsonCodec.decodeFromJsonElement(ExtensionView.serializer(), JsonObject(resolved - "pages"))
        }.getOrDefault(base)
    }

    /** Whether this card contains visual primitives eligible for `compact` density folding. */
    val hasComplexVisual: Boolean
        get() = html.isNotEmpty() || root.sections.any { sec ->
            sec.items.any { it.type in ComplexVisualTypes }
        }

    /** Whether a picture of the reply draws it (Share as a picture, #7261): an HTML page on its first page only runs live; UI v14 native primitives draw directly. */
    val drawsInPicture: Boolean get() = html.none { it.page == null }

    /**
     * The field names [action] sends, as the hub's `viewReplyMessage` takes them: every field of its page when it
     * submits, a segmented's own name, and the page's search (`q`) and filter with a submit, the search's or the
     * filter's own action. A submit must send all of them.
     */
    fun fields(action: AssistantAction): List<String> {
        val page = page(action.page) ?: return emptyList()
        val search = page.search?.action?.id?.takeIf { it.isNotEmpty() }
        val filter = page.filter?.takeIf { it.name.isNotEmpty() }
        val filterId = filter?.action?.id?.takeIf { it.isNotEmpty() }
        return buildList {
            page.sections.flatMap { it.items }.filter { item ->
                (action.submit && item.type == "field" || item.type == "segmented" && item.action?.id == action.id) && !item.name.isNullOrEmpty()
            }.mapNotNullTo(this) { it.name }
            if (search != null && (action.submit || action.id == search || action.id == filterId)) add(SearchField)
            if (filter != null && (action.submit || action.id == filterId)) add(filter.name)
        }.distinct()
    }

    /** What the page's search box and filter hold before the user touches them, by field name. */
    fun searchValues(page: ExtensionView): Map<String, String> = buildMap {
        page.search?.let { put(SearchField, it.value.orEmpty()) }
        page.filter?.takeIf { it.name.isNotEmpty() }?.let { f -> put(f.name, f.value ?: f.choices.firstOrNull()?.value.orEmpty()) }
    }

    companion object {
        /** The search box's value goes under this name (as the hub reads it). */
        const val SearchField = "q"
        private val ComplexVisualTypes = setOf("html", "cell_strip", "matrix_grid", "diagram", "formula", "graph", "scene", "map")
    }
}

/** Evidence attached to a question, without the action scope of an assistant reply card. */
data class QuestionContextView(val fallback: String, val view: ExtensionView?)

object AssistantCards {
    const val MostBytes = 64 * 1024
    const val MostPages = 8
    /** How deep pushed pages may go. */
    const val MostDepth = 4
    const val HtmlMostBytes = 64 * 1024
    const val ReplyMost = 2000

    private val DisplayModes = setOf("inline", "side_panel", "fullscreen")

    private val pageName = Regex("^[\\p{L}\\p{N}_-]{1,64}$")

    /** Read the question's words even when its optional display payload cannot be drawn. */
    fun parseQuestionContext(raw: JsonElement?, includeView: Boolean = true): QuestionContextView? {
        val context = raw as? JsonObject ?: return null
        val fallback = (context["fallback"] as? JsonPrimitive)?.takeIf { it.isString }?.content
            ?.takeIf { it.isNotBlank() && it.codePointCount(0, it.length) <= ReplyMost } ?: return null
        if (!includeView) return QuestionContextView(fallback, null)
        val sections = context["sections"] as? JsonArray ?: return QuestionContextView(fallback, null)
        val view = JsonObject(context.filterKeys { it == "title" || it == "sections" })
        // The context contract has literal values only. Never pass a model or an expression into its renderer.
        val decoded = if (sections.isNotEmpty() && isLiteralEvidence(view)) {
            runCatching { JsonCodec.decodeFromJsonElement(ExtensionView.serializer(), view) }.getOrNull()
                ?.takeIf { candidate -> candidate.sections.any { it.items.isNotEmpty() } }
        } else null
        return QuestionContextView(fallback, decoded)
    }

    private fun isLiteralEvidence(node: JsonElement, depth: Int = 0): Boolean {
        if (depth > 32) return false
        return when (node) {
            is JsonObject -> node.none { (key, value) -> key.equals("\$expr", ignoreCase = true) || !isLiteralEvidence(value, depth + 1) }
            is JsonArray -> node.all { isLiteralEvidence(it, depth + 1) }
            else -> true
        }
    }

    /** A ```persona-view block's text as a card, or null (not JSON, not a card, or one the rules refuse). */
    fun parse(raw: String): AssistantCard? {
        if (raw.toByteArray(Charsets.UTF_8).size > MostBytes || !shallow(raw)) return null
        return parse(runCatching { JsonCodec.parseToJsonElement(raw) }.getOrNull() ?: return null)
    }

    /** A card from its JSON (a live card's `view`, a block's text). */
    fun parse(json: JsonElement): AssistantCard? {
        var obj = json as? JsonObject ?: return null
        val fallback = (obj["fallback"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.takeIf { it.isNotBlank() } ?: return null
        // One component on its own is a view of one section.
        if (obj["type"] != null) {
            obj = JsonObject(mapOf("fallback" to JsonPrimitive(fallback),
                "sections" to JsonArray(listOf(JsonObject(mapOf(
                    "items" to JsonArray(listOf(JsonObject(obj - "fallback")))))))))
        }
        val displayMode = (obj["display_mode"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        if (displayMode != null && displayMode !in DisplayModes) return null

        val modelObj = obj["model"]?.let { elem ->
            if (elem is JsonNull) null else (elem as? JsonObject ?: return null)
        }
        if (!ViewExpr.validateDataModel(modelObj)) return null
        val initialModel: Map<String, JsonElement> = modelObj ?: emptyMap()

        // Validate all $expr bindings on raw root & pages before resolving Bindable* fields for WireView decoding.
        val rawPageMap = LinkedHashMap<String, JsonObject>()
        val pageJson = obj["pages"]?.let { p ->
            if (p is JsonNull) null else (p as? JsonObject ?: return null)
        }
        if (pageJson != null) {
            if (pageJson.size > MostPages) return null
            for ((name, value) in pageJson) {
                val pObj = value as? JsonObject ?: return null
                if (!pageName.matches(name) || pObj["pages"] != null && pObj["pages"] !is JsonNull && (pObj["pages"] as? JsonObject)?.isNotEmpty() == true) {
                    return null
                }
                rawPageMap[name] = pObj
            }
        }

        val rawRootNoPages = JsonObject(obj - "pages")
        val boundActionValues = HashMap<String, Map<String, JsonElement>>()
        if (!validateRawPageBindings(rawRootNoPages, boundActionValues)) return null
        for ((_, pObj) in rawPageMap) {
            if (!validateRawPageBindings(pObj, boundActionValues)) return null
        }

        // Resolve Bindable* expressions on existing components with the initial model so generated WireView decodes cleanly.
        val resolvedRootJson = ViewExpr.resolveViewJson(rawRootNoPages, initialModel)
        val resolvedPagesJson = rawPageMap.mapValues { (_, pObj) -> ViewExpr.resolveViewJson(pObj, initialModel) }
        val resolvedFull = if (resolvedPagesJson.isEmpty()) resolvedRootJson
        else JsonObject(resolvedRootJson + ("pages" to JsonObject(resolvedPagesJson)))

        val wire = runCatching { JsonCodec.decodeFromJsonElement(WireView.serializer(), resolvedFull) }.getOrNull() ?: return null
        val pages = wire.pages.orEmpty()
        if (pages.size > MostPages || pages.any { (name, page) -> !pageName.matches(name) || !page.pages.isNullOrEmpty() }) return null
        val actions = LinkedHashMap<String, AssistantAction>()
        val html = ArrayList<AssistantHtml>()
        fun check(page: WireView, name: String?): Boolean {
            for (section in page.sections) for (item in section.items) {
                if (item is ExtensionFieldComponent && item.kind == "secret") return false
                if (item is ExtensionHtmlComponent) {
                    if (item.html.isBlank() || item.html.toByteArray(Charsets.UTF_8).size > HtmlMostBytes) return false
                    html += AssistantHtml(item.key?.takeIf { it.isNotBlank() }, name, item.html, (item.height ?: 320).coerceIn(44, 640),
                        item.title?.takeIf { it.isNotBlank() })
                }
                if (!checkV14Component(item)) return false
            }
            for (a in actionsOf(page)) {
                if (a.id.isEmpty() || a.id in actions) return false
                actions[a.id] = action(a, name, pages.keys, boundActionValues[a.id]) ?: return false
            }
            return true
        }
        if (!check(wire, null)) return null
        for (name in pages.keys.sorted()) if (!check(pages.getValue(name), name)) return null
        fun view(page: JsonObject): ExtensionView? =
            runCatching { JsonCodec.decodeFromJsonElement(ExtensionView.serializer(), JsonObject(page - "pages")) }.getOrNull()
        val root = view(resolvedRootJson) ?: return null
        val drawn = pages.keys.associateWith { name -> view(resolvedPagesJson[name] ?: return null) ?: return null }
        return AssistantCard(
            root = root,
            pages = drawn,
            fallback = fallback.take(ReplyMost),
            actions = actions,
            html = html,
            model = initialModel,
            displayMode = displayMode,
            rawRoot = rawRootNoPages,
            rawPages = rawPageMap,
        )
    }

    /** Validate `$expr` bindings on existing components and extract raw `action.values` maps for runtime evaluation. */
    private fun validateRawPageBindings(
        pageObj: JsonObject,
        boundActionValues: MutableMap<String, Map<String, JsonElement>>,
    ): Boolean {
        val sections = pageObj["sections"] as? JsonArray ?: return true
        for (secElem in sections) {
            val sec = secElem as? JsonObject ?: continue
            val items = sec["items"] as? JsonArray ?: continue
            for (itemElem in items) {
                val item = itemElem as? JsonObject ?: continue
                if (!validateRawItemBindings(item, boundActionValues)) return false
            }
            (sec["more"] as? JsonObject)?.get("action")?.let { a ->
                if (a is JsonObject && !collectActionValues(a, boundActionValues)) return false
            }
        }
        (pageObj["search"] as? JsonObject)?.get("action")?.let { a ->
            if (a is JsonObject && !collectActionValues(a, boundActionValues)) return false
        }
        (pageObj["filter"] as? JsonObject)?.get("action")?.let { a ->
            if (a is JsonObject && !collectActionValues(a, boundActionValues)) return false
        }
        return true
    }

    private fun validateRawItemBindings(
        item: JsonObject,
        boundActionValues: MutableMap<String, Map<String, JsonElement>>,
    ): Boolean {
        for ((k, v) in item) {
            if (ViewExpr.isExprObject(v) && !ViewExpr.validateExprCall(v)) return false
            when (k) {
                "badge" -> if (v is JsonObject && !validateObjectExprs(v)) return false
                "badges", "stats" -> if (v is JsonArray) {
                    for (entry in v) if (entry is JsonObject && !validateObjectExprs(entry)) return false
                }
                "action" -> if (v is JsonObject && !collectActionValues(v, boundActionValues)) return false
                "actions" -> if (v is JsonArray) {
                    for (entry in v) {
                        val a = (entry as? JsonObject)?.get("action") as? JsonObject ?: continue
                        if (!collectActionValues(a, boundActionValues)) return false
                    }
                }
                "button" -> ((v as? JsonObject)?.get("action") as? JsonObject)?.let { a ->
                    if (!collectActionValues(a, boundActionValues)) return false
                }
            }
        }
        return true
    }

    private fun validateObjectExprs(obj: JsonObject): Boolean {
        for ((_, v) in obj) {
            if (ViewExpr.isExprObject(v) && !ViewExpr.validateExprCall(v)) return false
        }
        return true
    }

    private fun collectActionValues(
        actionObj: JsonObject,
        out: MutableMap<String, Map<String, JsonElement>>,
    ): Boolean {
        val id = (actionObj["id"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull.orEmpty()
        val valuesObj = actionObj["values"] as? JsonObject ?: return true
        if (valuesObj.size > 8) return false
        val collected = LinkedHashMap<String, JsonElement>(valuesObj.size)
        for ((k, v) in valuesObj) {
            if (ViewExpr.isExprObject(v)) {
                if (!ViewExpr.validateExprCall(v)) return false
                collected[k] = v
            } else if (v is JsonPrimitive && v.isString) {
                collected[k] = v
            } else {
                return false
            }
        }
        if (id.isNotEmpty() && collected.isNotEmpty()) out[id] = collected
        return true
    }

    private fun checkV14Component(item: persona.core.contracts.generated.ExtensionComponent): Boolean = when (item) {
        is ExtensionCellStripComponent -> checkCellStrip(item)
        is ExtensionMatrixGridComponent -> checkMatrixGrid(item)
        is ExtensionDiagramComponent -> checkDiagram(item)
        is ExtensionFormulaComponent -> checkFormula(item)
        is ExtensionControlBarComponent -> checkControlBar(item)
        else -> true
    }

    private fun checkCellStrip(c: ExtensionCellStripComponent): Boolean {
        if (c.cells.isEmpty() || c.cells.size > 64) return false
        return c.cells.all(::checkCellItem)
    }

    private fun checkMatrixGrid(c: ExtensionMatrixGridComponent): Boolean {
        if (c.columns !in 1..16 || c.cells.isEmpty() || c.cells.size > 256) return false
        if ((c.rowLabels?.size ?: 0) > 16 || (c.colLabels?.size ?: 0) > 16) return false
        if (c.rowLabels?.any { !checkBindableString(it, required = false) } == true) return false
        if (c.colLabels?.any { !checkBindableString(it, required = false) } == true) return false
        return c.cells.all(::checkCellItem)
    }

    private fun checkCellItem(c: ExtensionCellItem): Boolean {
        val id = c.id?.raw
        if (id != null && id.codePointCount(0, id.length) > 64) return false
        if (!checkBindableString(c.label, required = true)) return false
        if (c.value?.let { !checkBindableString(it, required = false) } == true) return false
        if (c.tone?.let { !checkBindableEnum(it, ViewExpr.AllowedTones) } == true) return false
        if (c.color?.let { !checkBindableEnum(it, ViewExpr.AllowedColors) } == true) return false
        if (c.active?.let { !checkBindableBoolean(it) } == true) return false
        if (c.widthRatio?.let { !checkBindableNumber(it) } == true) return false
        return true
    }

    private fun checkDiagram(c: ExtensionDiagramComponent): Boolean {
        if (c.alt.isBlank() || c.alt.codePointCount(0, c.alt.length) > 300) return false
        if (c.viewBox.size != 4 || c.viewBox.any { !it.isFinite() } || c.viewBox[2] <= 0.0 || c.viewBox[3] <= 0.0) return false
        if (c.nodes.isEmpty() || c.nodes.size > 128) return false
        return c.nodes.all { checkDiagramNode(it, depth = 1) }
    }

    private fun checkDiagramNode(n: ExtensionDiagramNode, depth: Int): Boolean {
        if (depth > 16 || n.kind is ExtensionDiagramNodeKind.Unknown) return false
        val pathData = n.d
        if (pathData != null && pathData.length > 4096) return false
        val nums = listOf(n.x, n.y, n.x2, n.y2, n.w, n.h, n.r, n.rx, n.strokeWidth, n.opacity)
        if (nums.any { it != null && !checkBindableNumber(it) }) return false
        if (n.text?.let { !checkBindableString(it, required = false) } == true) return false
        if (n.fillTone?.let { !checkBindableEnum(it, ViewExpr.AllowedTones) } == true) return false
        if (n.fillColor?.let { !checkBindableEnum(it, ViewExpr.AllowedColors) } == true) return false
        if (n.strokeTone?.let { !checkBindableEnum(it, ViewExpr.AllowedTones) } == true) return false
        if (n.strokeColor?.let { !checkBindableEnum(it, ViewExpr.AllowedColors) } == true) return false
        val children = n.children
        if (children != null) {
            if (children.size > 64) return false
            if (!children.all { checkDiagramNode(it, depth + 1) }) return false
        }
        return true
    }

    private fun checkFormula(c: ExtensionFormulaComponent): Boolean {
        if (c.terms.isEmpty() || c.terms.size > 32) return false
        return c.terms.all { checkFormulaTerm(it, depth = 1) }
    }

    private fun checkFormulaTerm(t: ExtensionFormulaTerm, depth: Int): Boolean {
        if (depth > 8 || t.kind is ExtensionFormulaTermKind.Unknown) return false
        if (t.text?.let { !checkBindableString(it, required = false) } == true) return false
        if (t.sub?.let { !checkBindableString(it, required = false) } == true) return false
        if (t.sup?.let { !checkBindableString(it, required = false) } == true) return false
        if (t.tone?.let { !checkBindableEnum(it, ViewExpr.AllowedTones) } == true) return false
        if (t.color?.let { !checkBindableEnum(it, ViewExpr.AllowedColors) } == true) return false
        val lists = listOf(t.num, t.den, t.children)
        for (list in lists) {
            if (list != null) {
                if (list.size > 16) return false
                if (!list.all { checkFormulaTerm(it, depth + 1) }) return false
            }
        }
        return true
    }

    private fun checkControlBar(c: ExtensionControlBarComponent): Boolean {
        val bindLen = c.bind.codePointCount(0, c.bind.length)
        if (bindLen !in 1..64 || ViewExpr.isForbiddenProtoKey(c.bind)) return false
        return when (c.kind) {
            "pills" -> {
                val opts = c.options ?: return false
                opts.size in 2..8 && opts.all { o ->
                    o.label.isNotBlank() && o.label.length <= 40 && o.value is JsonPrimitive && o.value !is JsonNull
                }
            }
            "slider" -> {
                val lo = c.min ?: return false
                val hi = c.max ?: return false
                val step = c.step
                lo.isFinite() && hi.isFinite() && lo < hi && (step == null || (step.isFinite() && step > 0.0))
            }
            else -> false
        }
    }

    private fun checkBindableString(el: JsonElement, required: Boolean): Boolean {
        if (ViewExpr.isExprObject(el)) return ViewExpr.validateExprCall(el)
        val p = el as? JsonPrimitive ?: return false
        if (!p.isString) return false
        val len = p.content.codePointCount(0, p.content.length)
        return len <= ViewExpr.DataModelStringMost && (!required || len > 0)
    }

    private fun checkBindableNumber(el: JsonElement): Boolean {
        if (ViewExpr.isExprObject(el)) return ViewExpr.validateExprCall(el)
        val p = el as? JsonPrimitive ?: return false
        if (p.isString || p.booleanOrNull != null) return false
        return p.doubleOrNull?.isFinite() == true
    }

    private fun checkBindableBoolean(el: JsonElement): Boolean {
        if (ViewExpr.isExprObject(el)) return ViewExpr.validateExprCall(el)
        val p = el as? JsonPrimitive ?: return false
        return !p.isString && p.booleanOrNull != null
    }

    private fun checkBindableEnum(el: JsonElement, allowed: Set<String>): Boolean {
        if (ViewExpr.isExprObject(el)) return ViewExpr.validateExprCall(el)
        val p = el as? JsonPrimitive ?: return false
        return p.isString && p.content in allowed
    }

    /** Every action a page declares: rows' (and their menu actions), buttons', segmented controls', an empty state's, the search, filter and "Load more". */
    private fun actionsOf(page: WireView): List<ExtensionAction> = buildList {
        page.search?.action?.let(::add)
        page.filter?.action?.let(::add)
        for (section in page.sections) {
            for (item in section.items) when (item) {
                is ExtensionRowComponent -> {
                    item.action?.let(::add)
                    item.actions?.forEach { add(it.action) }
                }
                is ExtensionButtonComponent -> add(item.action)
                is ExtensionSegmentedComponent -> add(item.action)
                is ExtensionEmptyComponent -> item.button?.action?.let(::add)
                else -> Unit
            }
            section.more?.action?.let(::add)
        }
    }

    private fun action(
        a: ExtensionAction,
        page: String?,
        pages: Set<String>,
        boundValues: Map<String, JsonElement>?,
    ): AssistantAction? {
        val reply = a.reply?.takeIf { it.isNotEmpty() }
        val open = a.open?.takeIf { it.isNotEmpty() }
        val push = a.push
        val pop = a.pop == true
        val setProps = a.set?.additionalProperties?.takeIf { it.isNotEmpty() }
        if (listOf(reply != null, open != null, push != null, pop, setProps != null).count { it } != 1) return null
        if (setProps != null) {
            if (a.confirm != null || a.submit == true) return null
            if (setProps.size > ViewExpr.SetActionKeysMost) return null
            for ((k, v) in setProps) {
                val len = k.codePointCount(0, k.length)
                if (len !in 1..64 || ViewExpr.isForbiddenProtoKey(k) || !ViewExpr.validateExprNode(v)) return null
            }
            return AssistantAction(a.id, page, set = setProps)
        }
        if (a.submit == true && reply == null) return null
        if (reply != null && reply.isBlank()) return null
        if (open != null && AssistantOpen.target(open) == null) return null
        if (push != null && (push.page.isNullOrEmpty() || !push.ui.isNullOrEmpty() || !push.state.isNullOrEmpty() || push.page !in pages)) return null
        val fallbackValues = a.values?.mapValues { (_, v) -> JsonPrimitive(v) }
        return AssistantAction(
            id = a.id,
            page = page,
            reply = reply,
            open = open,
            push = push?.page,
            pop = pop,
            confirm = a.confirm?.takeIf { it.isNotBlank() },
            submit = a.submit == true,
            boundValues = boundValues ?: fallbackValues,
        )
    }

    /** JSON nested at most 32 deep (the hub's limit): a deeper block is refused before it is parsed. */
    private fun shallow(raw: String): Boolean {
        var depth = 0
        var quoted = false
        var escaped = false
        for (c in raw) {
            if (quoted) {
                when {
                    escaped -> escaped = false
                    c == '\\' -> escaped = true
                    c == '"' -> quoted = false
                }
                continue
            }
            when (c) {
                '"' -> quoted = true
                '{', '[' -> if (++depth > 32) return false
                '}', ']' -> depth--
            }
        }
        return true
    }
}

/** Where a card's `open` goes: a web page, or one of the app's own targets (`CheckAssistantOpen`). */
sealed interface AssistantOpenTarget {
    data class Web(val url: String) : AssistantOpenTarget
    data class Session(val machine: String, val session: String) : AssistantOpenTarget
    data class Task(val id: String) : AssistantOpenTarget
    data class Knowledge(val path: String) : AssistantOpenTarget
    data class File(val machine: String, val path: String) : AssistantOpenTarget
    data class Terminal(val machine: String) : AssistantOpenTarget
    data class ExtensionTerminal(val extension: String, val target: String) : AssistantOpenTarget
}

object AssistantOpen {
    /** Schema cap on declarative `Action.open` URLs (`schema/extension/view.schema.json`). */
    const val MaxUrlLength = 4096
    /** Schema cap on HTML bridge `persona.open` URLs (`AssistantHTMLActionInput.url`). */
    const val HtmlMaxUrlLength = 2048
    private val extIdPattern = Regex("^[a-z0-9][a-z0-9_-]{0,31}$")

    private fun validTerminalSegment(s: String): Boolean =
        s.isNotEmpty() && s.length <= 128 && s != "." && s != ".." &&
            s.none { it.isISOControl() || it.isWhitespace() || it == '/' || it == '\\' || it == '?' || it == '#' }

    /** Terminal targets always require explicit owner confirmation before navigation. */
    fun requiresConfirmation(value: String?): Boolean {
        if (value == null) return false
        return when (target(value)) {
            is AssistantOpenTarget.Terminal, is AssistantOpenTarget.ExtensionTerminal -> true
            else -> false
        }
    }

    /**
     * [value] as a target, or null: https without credentials, or `persona://`
     * `session/<machine>/<session>`, `task/<id>`, `kb/<relative path>`, `file/<machine>/<absolute path>`,
     * `terminal/<machine_id>`, or `ext-terminal/<ext_id>/<target_id>` with each
     * segment escaped once and nothing else. Never anything to hand to another app.
     */
    fun target(value: String): AssistantOpenTarget? {
        if (value.isEmpty() || value.length > MaxUrlLength || value.any { it.isISOControl() } || value.contains('\\')) return null
        val decodedWhole = unescape(value) ?: return null
        if (decodedWhole.any { it.isISOControl() }) return null
        val uri = runCatching { URI(value) }.getOrNull() ?: return null
        if (uri.isOpaque || uri.rawUserInfo != null || uri.host.isNullOrEmpty()) return null
        val scheme = uri.scheme?.lowercase() ?: return null
        if (scheme == "https") return AssistantOpenTarget.Web(value)
        if (scheme !in ProtocolCompatibility.appSchemes || uri.rawQuery != null || uri.rawFragment != null || uri.port != -1) return null
        val host = uri.host.lowercase()
        val parts = uri.rawPath.orEmpty().removePrefix("/").split('/')
        val decoded = parts.map { part ->
            val v = unescape(part) ?: return null
            if (v.isEmpty() || v.any { it.isISOControl() } || v.contains('\\')) return null
            if (host != "file" && v.contains('/')) return null
            v
        }
        return when (host) {
            "session" -> if (decoded.size == 2) AssistantOpenTarget.Session(decoded[0], decoded[1]) else null
            "task" -> if (decoded.size == 1) AssistantOpenTarget.Task(decoded[0]) else null
            "kb" -> if (decoded.none { it == "." || it == ".." }) AssistantOpenTarget.Knowledge(decoded.joinToString("/")) else null
            "file" -> if (decoded.size == 2 && !decoded[0].contains('/') && decoded[1].startsWith("/")) AssistantOpenTarget.File(decoded[0], decoded[1]) else null
            "terminal" -> if (decoded.size == 1 && validTerminalSegment(decoded[0])) AssistantOpenTarget.Terminal(decoded[0]) else null
            "ext-terminal" -> if (decoded.size == 2 && extIdPattern.matches(decoded[0]) && validTerminalSegment(decoded[1]))
                AssistantOpenTarget.ExtensionTerminal(decoded[0], decoded[1]) else null
            else -> null
        }
    }

    /** One path segment's escapes undone (UTF-8), or null for a broken escape; `+` stays a plus. */
    private fun unescape(part: String): String? {
        val bytes = java.io.ByteArrayOutputStream()
        var i = 0
        while (i < part.length) {
            val c = part[i]
            if (c == '%') {
                val hex = part.substring(i + 1, minOf(i + 3, part.length))
                if (hex.length != 2 || !hex.all { it in '0'..'9' || it.lowercaseChar() in 'a'..'f' }) return null
                bytes.write(hex.toInt(16))
                i += 3
            } else {
                bytes.write(c.toString().toByteArray(Charsets.UTF_8))
                i++
            }
        }
        val out = bytes.toByteArray()
        val decoder = Charsets.UTF_8.newDecoder()
        return runCatching { decoder.decode(java.nio.ByteBuffer.wrap(out)).toString() }.getOrNull()
    }
}
