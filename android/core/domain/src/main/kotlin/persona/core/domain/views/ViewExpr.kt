package persona.core.domain.views

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import java.math.BigDecimal
import java.math.RoundingMode
import java.util.Locale
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.round
import kotlin.math.truncate

/**
 * Pure Kotlin UI v14 `$expr` evaluator and bounded `View.model` validator/resolver.
 *
 * Parity with `sdk/go/wire/expr.go` and RFC Section 4.2:
 * - Exact 28 allowlisted pure operators
 * - Zero loops, zero recursion calls, zero reflection/eval, prototype-chain key rejection
 * - Max AST depth 8, max 200 AST nodes, single-level `map` only, `< 1 ms` time budget guard + safe fallback
 * - Bounded DataModel: max 32 KB UTF-8, max 128 keys recursively, max depth 4, max array length 256
 */
object ViewExpr {
    const val DataModelBytesMost = 32 * 1024
    const val DataModelKeysMost = 128
    const val DataModelDepthMost = 4
    const val DataModelArrayMost = 256
    const val DataModelStringMost = 2000

    const val ExprDepthMost = 8
    const val ExprNodesMost = 200
    const val ExprArgsMost = 16
    const val SetActionKeysMost = 16

    /** Default per-evaluation time budget guard: 1 ms (RFC Section 4.2). */
    const val EvalTimeBudgetNanos = 1_000_000L

    val AllowlistedOps: Set<String> = setOf(
        "add", "sub", "mul", "div", "mod", "round", "clamp", "min", "max",
        "eq", "ne", "lt", "lte", "gt", "gte", "and", "or", "not", "if",
        "fmt", "concat", "fixed", "percent",
        "get", "len", "map", "index", "lookup",
    )

    val AllowedTones: Set<String> = setOf("neutral", "positive", "caution", "danger")

    val AllowedColors: Set<String> = setOf(
        "red", "orange", "amber", "yellow", "green", "teal", "cyan", "blue", "indigo", "purple", "pink", "gray",
    )

    private val ForbiddenProtoKeys: Set<String> = setOf("__proto__", "constructor", "prototype")

    fun isForbiddenProtoKey(key: String): Boolean {
        if (key in ForbiddenProtoKeys) return true
        if ('.' in key) {
            return key.split('.').any { it in ForbiddenProtoKeys }
        }
        return false
    }

    /** True when [element] is a `{"$expr": [...]}` call object. */
    fun isExprObject(element: JsonElement?): Boolean {
        val obj = element as? JsonObject ?: return false
        return obj.size == 1 && obj["\$expr"] is JsonArray
    }

    /** Validate a UI v14 bounded `View.model` object against all size, key, depth, array, and prototype rules. */
    fun validateDataModel(model: JsonObject?): Boolean {
        if (model == null) return true
        if (model.toString().toByteArray(Charsets.UTF_8).size > DataModelBytesMost) return false
        val totalKeys = IntArray(1)
        return checkDataModelObject(model, depth = 1, totalKeys = totalKeys)
    }

    private fun checkDataModelObject(obj: JsonObject, depth: Int, totalKeys: IntArray): Boolean {
        if (depth > DataModelDepthMost) return false
        for ((k, v) in obj) {
            val len = k.codePointCount(0, k.length)
            if (len < 1 || len > 128 || isForbiddenProtoKey(k)) return false
            totalKeys[0]++
            if (totalKeys[0] > DataModelKeysMost) return false
            if (!checkDataModelValue(v, depth, totalKeys)) return false
        }
        return true
    }

    private fun checkDataModelValue(v: JsonElement, parentDepth: Int, totalKeys: IntArray): Boolean = when (v) {
        is JsonNull -> true
        is JsonPrimitive -> {
            if (v.isString) {
                v.content.codePointCount(0, v.content.length) <= DataModelStringMost
            } else if (v.booleanOrNull != null) {
                true
            } else {
                val num = v.doubleOrNull
                num != null && num.isFinite()
            }
        }
        is JsonObject -> checkDataModelObject(v, parentDepth + 1, totalKeys)
        is JsonArray -> {
            if (parentDepth + 1 > DataModelDepthMost || v.size > DataModelArrayMost) false
            else v.all { checkDataModelValue(it, parentDepth + 1, totalKeys) }
        }
    }

    /** Validate a `{"$expr": [op, ...args]}` call object. */
    fun validateExprCall(element: JsonElement?): Boolean {
        val obj = element as? JsonObject ?: return false
        if (obj.size != 1) return false
        val arr = obj["\$expr"] as? JsonArray ?: return false
        val nodes = IntArray(1)
        return checkExprArray(arr, depth = 1, nodes = nodes, inMap = false)
    }

    /** Validate an `ExprNode` (either `{"$expr": [...]}` or a finite JSON scalar). */
    fun validateExprNode(element: JsonElement?): Boolean {
        if (element == null) return false
        val nodes = IntArray(1)
        return checkExprValue(element, depth = 0, nodes = nodes, inMap = false, allowLookupObj = false)
    }

    private fun checkExprValue(
        v: JsonElement,
        depth: Int,
        nodes: IntArray,
        inMap: Boolean,
        allowLookupObj: Boolean,
    ): Boolean {
        if (depth > ExprDepthMost) return false
        nodes[0]++
        if (nodes[0] > ExprNodesMost) return false
        return when (v) {
            is JsonNull -> true
            is JsonPrimitive -> {
                if (v.isString) v.content.codePointCount(0, v.content.length) <= DataModelStringMost
                else if (v.booleanOrNull != null) true
                else v.doubleOrNull?.isFinite() == true
            }
            is JsonArray -> checkExprArray(v, depth + 1, nodes, inMap)
            is JsonObject -> {
                if (v.size == 1 && v["\$expr"] is JsonArray) {
                    checkExprArray(v["\$expr"] as JsonArray, depth + 1, nodes, inMap)
                } else if (allowLookupObj) {
                    if (v.size > DataModelKeysMost) return false
                    for ((k, child) in v) {
                        if (isForbiddenProtoKey(k)) return false
                        if (!checkExprValue(child, depth + 1, nodes, inMap, allowLookupObj = false)) return false
                    }
                    true
                } else {
                    false
                }
            }
        }
    }

    private fun checkExprArray(arr: JsonArray, depth: Int, nodes: IntArray, inMap: Boolean): Boolean {
        if (depth > ExprDepthMost || arr.isEmpty() || arr.size > ExprArgsMost) return false
        nodes[0]++
        if (nodes[0] > ExprNodesMost) return false
        val opPrim = arr[0] as? JsonPrimitive ?: return false
        if (!opPrim.isString) return false
        val op = opPrim.content
        if (op !in AllowlistedOps) return false
        val nextInMap = if (op == "map") {
            if (inMap) return false
            true
        } else {
            inMap
        }
        if (op == "get") {
            if (arr.size < 2) return false
            for (i in 1 until arr.size) {
                val seg = arr[i] as? JsonPrimitive
                if (seg != null && seg.isString && isForbiddenProtoKey(seg.content)) return false
            }
        }
        for (i in 1 until arr.size) {
            val argIndex = i - 1
            val allowLookup = op == "lookup" && argIndex == 1
            if (op == "lookup" && argIndex == 0) {
                val keyPrim = arr[i] as? JsonPrimitive
                if (keyPrim != null && keyPrim.isString && isForbiddenProtoKey(keyPrim.content)) return false
            }
            if (!checkExprValue(arr[i], depth, nodes, nextInMap, allowLookup)) return false
        }
        return true
    }

    /**
     * Evaluate a validated `$expr` node or scalar against [model].
     * Never throws; returns `null` safely on invalid AST, division by zero, budget exceeded, or `< 1 ms` timeout.
     */
    fun eval(
        node: JsonElement?,
        model: Map<String, JsonElement>,
        item: JsonElement? = null,
        timeBudgetNanos: Long = EvalTimeBudgetNanos,
        nanoClock: () -> Long = System::nanoTime,
    ): JsonElement? {
        if (node == null || !validateExprNode(node)) return null
        val budget = IntArray(1) { ExprNodesMost * 4 }
        val deadline = nanoClock() + timeBudgetNanos.coerceAtLeast(1L)
        return runCatching {
            evalAst(node, model, item, depth = 0, budget = budget, deadline = deadline, nanoClock = nanoClock)
        }.getOrNull()
    }

    fun evalString(node: JsonElement?, model: Map<String, JsonElement>, fallback: String = ""): String {
        val result = eval(node, model) ?: return fallback
        if (result is JsonNull) return fallback
        return toExprString(result)
    }

    fun evalNumber(node: JsonElement?, model: Map<String, JsonElement>, fallback: Double? = null): Double? {
        val result = eval(node, model) ?: return fallback
        return toNumber(result) ?: fallback
    }

    fun evalBoolean(node: JsonElement?, model: Map<String, JsonElement>, fallback: Boolean = false): Boolean {
        val result = eval(node, model) ?: return fallback
        if (result is JsonNull) return fallback
        return truthy(result)
    }

    fun evalTone(node: JsonElement?, model: Map<String, JsonElement>): String? {
        val s = evalString(node, model, "").takeIf { it.isNotEmpty() } ?: return null
        return s.takeIf { it in AllowedTones }
    }

    fun evalColor(node: JsonElement?, model: Map<String, JsonElement>): String? {
        val s = evalString(node, model, "").takeIf { it.isNotEmpty() } ?: return null
        return s.takeIf { it in AllowedColors }
    }

    /**
     * Apply a local `Action.set` mutation map against [currentModel] with zero Hub roundtrip.
     * Validates all mutations and final bounded `DataModel` limits; returns [currentModel] unchanged if invalid.
     */
    fun applySet(
        currentModel: Map<String, JsonElement>,
        mutations: Map<String, JsonElement>,
    ): Map<String, JsonElement> {
        if (mutations.isEmpty() || mutations.size > SetActionKeysMost) return currentModel
        val next = LinkedHashMap(currentModel)
        for ((key, expr) in mutations) {
            val keyLen = key.codePointCount(0, key.length)
            if (keyLen !in 1..64 || isForbiddenProtoKey(key)) return currentModel
            if (!validateExprNode(expr)) return currentModel
            val evaluated = eval(expr, currentModel) ?: JsonNull
            next[key] = evaluated
        }
        val candidate = JsonObject(next)
        return if (validateDataModel(candidate)) next else currentModel
    }

    /**
     * Apply a single `control_bar` value update to [bind] in [currentModel] with zero Hub roundtrip.
     */
    fun applyControlBind(
        currentModel: Map<String, JsonElement>,
        bind: String,
        value: JsonElement,
    ): Map<String, JsonElement> {
        val len = bind.codePointCount(0, bind.length)
        if (len !in 1..64 || isForbiddenProtoKey(bind)) return currentModel
        val next = LinkedHashMap(currentModel)
        next[bind] = value
        return if (validateDataModel(JsonObject(next))) next else currentModel
    }

    /**
     * Resolve `Bindable*` `$expr` nodes in a raw View JSON object (for existing v1-v13 components and v14
     * `title`/`caption` fields) so the standard Compose renderer draws reactive values cleanly.
     * Preserves raw `$expr` nodes inside v14 component sub-trees (`cells`, `row_labels`, `col_labels`,
     * `nodes`, `terms`) and inside `action.set` / `action.values` where dedicated resolvers handle them.
     */
    fun resolveViewJson(viewJson: JsonObject, model: Map<String, JsonElement>): JsonObject {
        val sections = viewJson["sections"] as? JsonArray ?: return viewJson
        val resolvedSections = JsonArray(sections.map { secElem ->
            val sec = secElem as? JsonObject ?: return@map secElem
            val items = sec["items"] as? JsonArray ?: return@map sec
            JsonObject(sec + ("items" to JsonArray(items.map { itemElem ->
                val item = itemElem as? JsonObject ?: return@map itemElem
                resolveItemJson(item, model)
            })))
        })
        return JsonObject(viewJson + ("sections" to resolvedSections))
    }

    private fun resolveItemJson(item: JsonObject, model: Map<String, JsonElement>): JsonObject {
        val type = (item["type"] as? JsonPrimitive)?.contentOrNull.orEmpty()
        val out = LinkedHashMap<String, JsonElement>(item.size)
        for ((k, v) in item) {
            out[k] = when {
                // Keep v14 internal bindable subtrees intact for v14 renderers to resolve directly.
                type in V14Types && k in setOf("cells", "row_labels", "col_labels", "nodes", "terms", "options") -> v
                k == "visible" -> v
                k == "badge" && v is JsonObject -> resolveBadgeJson(v, model)
                k == "badges" && v is JsonArray -> JsonArray(v.map { if (it is JsonObject) resolveBadgeJson(it, model) else it })
                k == "stats" && v is JsonArray -> JsonArray(v.map { if (it is JsonObject) resolveStatJson(it, model) else it })
                k == "action" && v is JsonObject -> resolveActionJson(v, model)
                k == "ratio" && isExprObject(v) -> {
                    val n = evalNumber(v, model, 0.0) ?: 0.0
                    JsonPrimitive(n.coerceIn(0.0, 1.0))
                }
                isExprObject(v) -> when (k) {
                    "tone" -> evalTone(v, model)?.let(::JsonPrimitive) ?: JsonPrimitive("neutral")
                    "icon_color", "color" -> evalColor(v, model)?.let(::JsonPrimitive) ?: JsonNull
                    else -> JsonPrimitive(evalString(v, model, ""))
                }
                else -> v
            }
        }
        return JsonObject(out)
    }

    private fun resolveBadgeJson(badge: JsonObject, model: Map<String, JsonElement>): JsonObject = JsonObject(
        badge.mapValues { (k, v) ->
            if (!isExprObject(v)) v
            else when (k) {
                "tone" -> evalTone(v, model)?.let(::JsonPrimitive) ?: JsonPrimitive("neutral")
                "color" -> evalColor(v, model)?.let(::JsonPrimitive) ?: JsonNull
                else -> JsonPrimitive(evalString(v, model, ""))
            }
        },
    )

    private fun resolveStatJson(stat: JsonObject, model: Map<String, JsonElement>): JsonObject = JsonObject(
        stat.mapValues { (k, v) ->
            if (!isExprObject(v)) v
            else when (k) {
                "tone" -> evalTone(v, model)?.let(::JsonPrimitive) ?: JsonPrimitive("neutral")
                else -> JsonPrimitive(evalString(v, model, ""))
            }
        },
    )

    private fun resolveActionJson(action: JsonObject, model: Map<String, JsonElement>): JsonObject {
        val rawValues = action["values"] as? JsonObject ?: return action
        val resolvedValues = JsonObject(rawValues.mapValues { (_, v) ->
            if (isExprObject(v)) JsonPrimitive(evalString(v, model, ""))
            else if (v is JsonPrimitive && v.isString) v
            else JsonPrimitive(toExprString(v))
        })
        return JsonObject(action + ("values" to resolvedValues))
    }

    /** Evaluate an action's bound values map (`Map<String, BindableString>`) against [model]. */
    fun evalActionValues(
        boundValues: Map<String, JsonElement>?,
        model: Map<String, JsonElement>,
    ): Map<String, String> {
        if (boundValues.isNullOrEmpty()) return emptyMap()
        return boundValues.mapValues { (_, expr) ->
            if (isExprObject(expr)) evalString(expr, model, "")
            else (expr as? JsonPrimitive)?.takeIf { it.isString }?.content ?: toExprString(expr)
        }
    }

    /** Compare two JSON scalar values (matching numeric equality like `32 == 32.0`). */
    fun valuesEqual(a: JsonElement?, b: JsonElement?): Boolean {
        if (a == null && b == null) return true
        if (a == null || b == null) return false
        val na = toNumber(a)
        val nb = toNumber(b)
        if (na != null && nb != null) return na == nb
        return a == b
    }

    private val V14Types = setOf("cell_strip", "matrix_grid", "diagram", "formula", "control_bar")

    // ── Core AST Evaluator ──

    private fun evalAst(
        node: JsonElement,
        model: Map<String, JsonElement>,
        item: JsonElement?,
        depth: Int,
        budget: IntArray,
        deadline: Long,
        nanoClock: () -> Long,
    ): JsonElement? {
        if (depth > ExprDepthMost + 2) return null
        budget[0]--
        if (budget[0] < 0) return null
        if ((budget[0] and 15) == 0 && nanoClock() > deadline) return null

        return when (node) {
            is JsonNull -> JsonNull
            is JsonPrimitive -> {
                if (node.isString || node.booleanOrNull != null) node
                else node.doubleOrNull?.takeIf { it.isFinite() }?.let(::numberPrimitive) ?: JsonNull
            }
            is JsonObject -> {
                if (node.size == 1 && node["\$expr"] is JsonArray) {
                    evalCall(node["\$expr"] as JsonArray, model, item, depth + 1, budget, deadline, nanoClock)
                } else {
                    node
                }
            }
            is JsonArray -> evalCall(node, model, item, depth + 1, budget, deadline, nanoClock)
        }
    }

    private fun evalCall(
        arr: JsonArray,
        model: Map<String, JsonElement>,
        item: JsonElement?,
        depth: Int,
        budget: IntArray,
        deadline: Long,
        nanoClock: () -> Long,
    ): JsonElement? {
        if (arr.isEmpty()) return null
        val op = (arr[0] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return null
        val args = arr.subList(1, arr.size)

        fun evalArg(i: Int): JsonElement? {
            if (i >= args.size) return JsonNull
            return evalAst(args[i], model, item, depth, budget, deadline, nanoClock)
        }

        // Short-circuiting and higher-order operators
        when (op) {
            "if" -> {
                if (args.size < 2) return JsonNull
                val cond = evalArg(0) ?: return null
                return if (truthy(cond)) evalArg(1)
                else if (args.size >= 3) evalArg(2)
                else JsonNull
            }
            "and" -> {
                for (i in args.indices) {
                    val v = evalArg(i) ?: return null
                    if (!truthy(v)) return JsonPrimitive(false)
                }
                return JsonPrimitive(true)
            }
            "or" -> {
                for (i in args.indices) {
                    val v = evalArg(i) ?: return null
                    if (truthy(v)) return JsonPrimitive(true)
                }
                return JsonPrimitive(false)
            }
            "not" -> {
                val v = evalArg(0) ?: return null
                return JsonPrimitive(!truthy(v))
            }
            "map" -> {
                if (args.size < 2) return JsonArray(emptyList())
                val listVal = evalArg(0) as? JsonArray ?: return JsonArray(emptyList())
                if (listVal.size > DataModelArrayMost) return null
                val out = ArrayList<JsonElement>(listVal.size)
                for (elem in listVal) {
                    val mapped = evalAst(args[1], model, elem, depth, budget, deadline, nanoClock) ?: return null
                    out.add(mapped)
                }
                return JsonArray(out)
            }
        }

        val vals = ArrayList<JsonElement>(args.size)
        for (i in args.indices) {
            val v = evalArg(i) ?: return null
            vals.add(v)
        }

        return when (op) {
            "add" -> {
                var sum = 0.0
                for (v in vals) {
                    val n = toNumber(v) ?: return JsonNull
                    sum += n
                }
                finitePrimitive(sum)
            }
            "sub" -> {
                if (vals.isEmpty()) return JsonNull
                var a = toNumber(vals[0]) ?: return JsonNull
                if (vals.size == 1) return finitePrimitive(-a)
                for (i in 1 until vals.size) {
                    val b = toNumber(vals[i]) ?: return JsonNull
                    a -= b
                }
                finitePrimitive(a)
            }
            "mul" -> {
                var prod = 1.0
                for (v in vals) {
                    val n = toNumber(v) ?: return JsonNull
                    prod *= n
                }
                finitePrimitive(prod)
            }
            "div" -> {
                if (vals.size < 2) return JsonNull
                val a = toNumber(vals[0]) ?: return JsonNull
                val b = toNumber(vals[1]) ?: return JsonNull
                if (b == 0.0) JsonNull else finitePrimitive(a / b)
            }
            "mod" -> {
                if (vals.size < 2) return JsonNull
                val a = toNumber(vals[0]) ?: return JsonNull
                val b = toNumber(vals[1]) ?: return JsonNull
                if (b == 0.0) JsonNull else finitePrimitive(a % b)
            }
            "round" -> {
                if (vals.isEmpty()) return JsonNull
                val a = toNumber(vals[0]) ?: return JsonNull
                val digits = if (vals.size >= 2) {
                    toNumber(vals[1])?.let { truncate(it).toInt().coerceIn(0, 10) } ?: 0
                } else 0
                val pow = 10.0.pow(digits)
                finitePrimitive(roundHalfAwayFromZero(a * pow) / pow)
            }
            "clamp" -> {
                if (vals.size < 3) return JsonNull
                val v = toNumber(vals[0]) ?: return JsonNull
                val lo = toNumber(vals[1]) ?: return JsonNull
                val hi = toNumber(vals[2]) ?: return JsonNull
                finitePrimitive(max(lo, min(hi, v)))
            }
            "min" -> {
                if (vals.isEmpty()) return JsonNull
                var best = toNumber(vals[0]) ?: return JsonNull
                for (i in 1 until vals.size) {
                    val n = toNumber(vals[i]) ?: return JsonNull
                    if (n < best) best = n
                }
                finitePrimitive(best)
            }
            "max" -> {
                if (vals.isEmpty()) return JsonNull
                var best = toNumber(vals[0]) ?: return JsonNull
                for (i in 1 until vals.size) {
                    val n = toNumber(vals[i]) ?: return JsonNull
                    if (n > best) best = n
                }
                finitePrimitive(best)
            }
            "eq" -> JsonPrimitive(vals.size >= 2 && valuesEqual(vals[0], vals[1]))
            "ne" -> JsonPrimitive(vals.size >= 2 && !valuesEqual(vals[0], vals[1]))
            "lt", "lte", "gt", "gte" -> {
                if (vals.size < 2) return JsonPrimitive(false)
                val a = toNumber(vals[0]) ?: return JsonPrimitive(false)
                val b = toNumber(vals[1]) ?: return JsonPrimitive(false)
                JsonPrimitive(
                    when (op) {
                        "lt" -> a < b
                        "lte" -> a <= b
                        "gt" -> a > b
                        else -> a >= b
                    },
                )
            }
            "fmt" -> {
                if (vals.isEmpty()) return JsonPrimitive("")
                var tpl = toExprString(vals[0])
                for (i in 1 until vals.size) {
                    tpl = tpl.replace("{${i - 1}}", toExprString(vals[i]))
                }
                JsonPrimitive(tpl)
            }
            "concat" -> JsonPrimitive(vals.joinToString("") { toExprString(it) })
            "fixed" -> {
                if (vals.isEmpty()) return JsonPrimitive("")
                val n = toNumber(vals[0]) ?: return JsonPrimitive("")
                val digits = if (vals.size >= 2) {
                    toNumber(vals[1])?.let { truncate(it).toInt().coerceIn(0, 10) } ?: 0
                } else 0
                JsonPrimitive(formatFixed(n, digits))
            }
            "percent" -> {
                if (vals.isEmpty()) return JsonPrimitive("")
                val n = toNumber(vals[0]) ?: return JsonPrimitive("")
                val digits = if (vals.size >= 2) {
                    toNumber(vals[1])?.let { truncate(it).toInt().coerceIn(0, 10) } ?: 0
                } else 0
                JsonPrimitive(formatFixed(n * 100.0, digits) + "%")
            }
            "get" -> evalGet(vals, model, item)
            "len" -> {
                if (vals.isEmpty()) return JsonPrimitive(0)
                val count = when (val first = vals[0]) {
                    is JsonPrimitive -> if (first.isString) first.content.codePointCount(0, first.content.length) else 0
                    is JsonArray -> first.size
                    is JsonObject -> first.size
                }
                JsonPrimitive(count)
            }
            "index" -> {
                if (vals.size < 2) return JsonNull
                val idxNum = toNumber(vals[1]) ?: return JsonNull
                val idx = truncate(idxNum).toInt()
                val list = vals[0] as? JsonArray ?: return JsonNull
                if (idx in list.indices) list[idx] else JsonNull
            }
            "lookup" -> {
                if (vals.size < 2) return JsonNull
                val key = toExprString(vals[0])
                if (isForbiddenProtoKey(key)) return JsonNull
                val tbl = vals[1] as? JsonObject ?: return JsonNull
                tbl[key] ?: if (vals.size >= 3) vals[2] else JsonNull
            }
            else -> null
        }
    }

    private fun evalGet(
        vals: List<JsonElement>,
        model: Map<String, JsonElement>,
        item: JsonElement?,
    ): JsonElement {
        if (vals.isEmpty()) return JsonNull
        val firstStr = (vals[0] as? JsonPrimitive)?.takeIf { it.isString }?.content
        if (vals.size == 1 && firstStr == "\$item") {
            return item ?: JsonNull
        }
        var cur: JsonElement = if (firstStr == "\$item") item ?: return JsonNull else JsonObject(model)
        val start = if (firstStr == "\$item") 1 else 0
        for (i in start until vals.size) {
            val seg = vals[i] as? JsonPrimitive ?: return JsonNull
            if (seg.isString) {
                val raw = seg.content
                if (isForbiddenProtoKey(raw)) return JsonNull
                for (part in raw.split('.')) {
                    if (isForbiddenProtoKey(part)) return JsonNull
                    val obj = cur as? JsonObject ?: return JsonNull
                    cur = obj[part] ?: return JsonNull
                }
            } else {
                val num = seg.doubleOrNull ?: return JsonNull
                val idx = truncate(num).toInt()
                val list = cur as? JsonArray ?: return JsonNull
                if (idx !in list.indices) return JsonNull
                cur = list[idx]
            }
        }
        return cur
    }

    private fun truthy(v: JsonElement): Boolean = when (v) {
        is JsonNull -> false
        is JsonPrimitive -> {
            if (v.isString) v.content.isNotEmpty()
            else v.booleanOrNull ?: (v.doubleOrNull?.let { it != 0.0 && it.isFinite() } == true)
        }
        is JsonArray -> v.isNotEmpty()
        is JsonObject -> v.isNotEmpty()
    }

    private fun toNumber(v: JsonElement): Double? {
        val p = v as? JsonPrimitive ?: return null
        if (p.isString || p.booleanOrNull != null) return null
        return p.doubleOrNull?.takeIf { it.isFinite() }
    }

    private fun finitePrimitive(f: Double): JsonElement =
        if (!f.isFinite()) JsonNull else numberPrimitive(f)

    private fun numberPrimitive(f: Double): JsonPrimitive {
        val clean = if (f == -0.0) 0.0 else f
        val asLong = clean.toLong()
        return if (clean == asLong.toDouble() && clean >= Long.MIN_VALUE.toDouble() && clean <= Long.MAX_VALUE.toDouble()) {
            JsonPrimitive(asLong)
        } else {
            JsonPrimitive(clean)
        }
    }

    private fun roundHalfAwayFromZero(x: Double): Double =
        if (x >= 0.0) floor(x + 0.5) else -floor(-x + 0.5)

    private fun formatFixed(value: Double, digits: Int): String {
        val clean = if (value == -0.0) 0.0 else value
        return runCatching {
            val bd = BigDecimal.valueOf(clean).setScale(digits, RoundingMode.HALF_UP)
            val s = bd.toPlainString()
            if (s == "-0" || s == "-0." + "0".repeat(digits)) s.removePrefix("-") else s
        }.getOrElse {
            String.format(Locale.US, "%.${digits}f", clean)
        }
    }

    private fun toExprString(v: JsonElement): String = when (v) {
        is JsonNull -> ""
        is JsonPrimitive -> {
            if (v.isString) v.content
            else if (v.booleanOrNull != null) v.booleanOrNull.toString()
            else {
                val n = v.doubleOrNull
                if (n == null || !n.isFinite()) ""
                else {
                    val clean = if (n == -0.0) 0.0 else n
                    val asLong = clean.toLong()
                    if (clean == asLong.toDouble()) asLong.toString()
                    else BigDecimal.valueOf(clean).stripTrailingZeros().toPlainString()
                }
            }
        }
        else -> v.toString()
    }
}
