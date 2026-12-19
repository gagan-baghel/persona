package persona.core.domain.views

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import java.io.File

class ViewExprTest {
    private fun json(raw: String): JsonElement = JsonCodec.parseToJsonElement(raw)

    private fun exampleFile(relPath: String): String =
        generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")).absoluteFile) { it.parentFile }
            .map { File(it, relPath) }.first { it.exists() }.readText()

    @Test fun evaluatesAll28AllowlistedOperators() {
        assertEquals(28, ViewExpr.AllowlistedOps.size)
        val model = (json(
            """
            {
              "a": 10,
              "b": 4,
              "ratio": 0.256,
              "flag": true,
              "name": "A100",
              "nested": { "k": "ok", "arr": [10, 20, 30] },
              "items": [1, 2, 3]
            }
            """.trimIndent(),
        ) as JsonObject)

        // Arithmetic (9): add, sub, mul, div, mod, round, clamp, min, max
        assertEquals(14.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["add",["get","a"],["get","b"]]}"""), model)!!, 1e-9)
        assertEquals(6.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["sub",["get","a"],["get","b"]]}"""), model)!!, 1e-9)
        assertEquals(-10.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["sub",["get","a"]]}"""), model)!!, 1e-9)
        assertEquals(40.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["mul",["get","a"],["get","b"]]}"""), model)!!, 1e-9)
        assertEquals(2.5, ViewExpr.evalNumber(json("""{"${'$'}expr":["div",["get","a"],["get","b"]]}"""), model)!!, 1e-9)
        assertEquals(JsonNull, ViewExpr.eval(json("""{"${'$'}expr":["div",10,0]}"""), model))
        assertEquals(2.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["mod",["get","a"],["get","b"]]}"""), model)!!, 1e-9)
        assertEquals(JsonNull, ViewExpr.eval(json("""{"${'$'}expr":["mod",10,0]}"""), model))
        assertEquals(0.26, ViewExpr.evalNumber(json("""{"${'$'}expr":["round",["get","ratio"],2]}"""), model)!!, 1e-9)
        assertEquals(1.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["clamp",5,0,1]}"""), model)!!, 1e-9)
        assertEquals(4.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["min",["get","a"],["get","b"],9]}"""), model)!!, 1e-9)
        assertEquals(10.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["max",["get","a"],["get","b"],9]}"""), model)!!, 1e-9)

        // Comparison & logic (10): eq, ne, lt, lte, gt, gte, and, or, not, if
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["eq",10,10.0]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["ne",10,4]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["lt",4,10]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["lte",4,4]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["gt",10,4]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["gte",10,10]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["and",["get","flag"],["gt",["get","a"],0]]}"""), model))
        assertTrue(ViewExpr.evalBoolean(json("""{"${'$'}expr":["or",false,["get","flag"]]}"""), model))
        assertFalse(ViewExpr.evalBoolean(json("""{"${'$'}expr":["not",["get","flag"]]}"""), model))
        assertEquals("yes", ViewExpr.evalString(json("""{"${'$'}expr":["if",["gt",["get","a"],5],"yes","no"]}"""), model))

        // Strings & formatting (4): fmt, concat, fixed, percent
        assertEquals("GPU A100 @ 10", ViewExpr.evalString(json("""{"${'$'}expr":["fmt","GPU {0} @ {1}",["get","name"],["get","a"]]}"""), model))
        assertEquals("A100-4", ViewExpr.evalString(json("""{"${'$'}expr":["concat",["get","name"],"-",["get","b"]]}"""), model))
        assertEquals("0.26", ViewExpr.evalString(json("""{"${'$'}expr":["fixed",["get","ratio"],2]}"""), model))
        assertEquals("25.6%", ViewExpr.evalString(json("""{"${'$'}expr":["percent",["get","ratio"],1]}"""), model))

        // Arrays & lookup (5): get, len, map, index, lookup
        assertEquals("ok", ViewExpr.evalString(json("""{"${'$'}expr":["get","nested.k"]}"""), model))
        assertEquals(20.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["get","nested","arr",1]}"""), model)!!, 1e-9)
        assertEquals(3.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["len",["get","items"]]}"""), model)!!, 1e-9)
        assertEquals(4.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["len",["get","name"]]}"""), model)!!, 1e-9)
        val mapped = ViewExpr.eval(json("""{"${'$'}expr":["map",["get","items"],["mul",["get","${'$'}item"],10]]}"""), model) as JsonArray
        assertEquals(listOf(JsonPrimitive(10L), JsonPrimitive(20L), JsonPrimitive(30L)), mapped.toList())
        assertEquals(20.0, ViewExpr.evalNumber(json("""{"${'$'}expr":["index",["get","nested","arr"],1]}"""), model)!!, 1e-9)
        assertEquals("high", ViewExpr.evalString(json("""{"${'$'}expr":["lookup",["get","name"],{"A100":"high","T4":"low"},"unknown"]}"""), model))
        assertEquals("unknown", ViewExpr.evalString(json("""{"${'$'}expr":["lookup","H20",{"A100":"high"},"unknown"]}"""), model))
    }

    @Test fun enforcesSecurityDepthNodesNestedMapProtoAndTimeBudget() {
        // Unknown operator rejected
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":["eval","1+1"]}""")))
        assertNull(ViewExpr.eval(json("""{"${'$'}expr":["eval","1+1"]}"""), emptyMap()))

        // Prototype-chain keys rejected everywhere
        assertFalse(ViewExpr.validateDataModel(json("""{"__proto__":1}""") as JsonObject))
        assertFalse(ViewExpr.validateDataModel(json("""{"a":{"constructor":"bad"}}""") as JsonObject))
        assertFalse(ViewExpr.validateDataModel(json("""{"a.prototype":1}""") as JsonObject))
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":["get","__proto__"]}""")))
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":["get","a.constructor.b"]}""")))
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":["lookup","x",{"prototype":1}]}""")))

        // Nested map rejected
        assertFalse(
            ViewExpr.validateExprCall(
                json("""{"${'$'}expr":["map",["get","a"],["map",["get","${'$'}item"],["get","${'$'}item"]]]}"""),
            ),
        )

        // Depth > 8 rejected
        var deep: String = "1"
        repeat(9) { deep = """["add",1,$deep]""" }
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":$deep}""")))

        // Nodes > 200 rejected
        val manyTerms = (1..15).joinToString(",") {
            """["add",1,2,3,4,5,6,7,8,9,10,11,12,13,14]"""
        }
        assertFalse(ViewExpr.validateExprCall(json("""{"${'$'}expr":["add",$manyTerms]}""")))

        // DataModel bounds: > 128 keys rejected, depth > 4 rejected, array > 256 rejected
        val tooManyKeys = JsonObject((1..129).associate { "k$it" to JsonPrimitive(it) })
        assertFalse(ViewExpr.validateDataModel(tooManyKeys))
        val tooDeep = json("""{"a":{"b":{"c":{"d":{"e":1}}}}}""") as JsonObject
        assertFalse(ViewExpr.validateDataModel(tooDeep))
        val tooLongArray = JsonObject(mapOf("arr" to JsonArray((1..257).map { JsonPrimitive(it) })))
        assertFalse(ViewExpr.validateDataModel(tooLongArray))

        // < 1 ms time budget guard returns null safely when clock jumps past deadline
        var ticks = 0L
        val timedOut = ViewExpr.eval(
            json("""{"${'$'}expr":["add",1,2,3,4,5,6,7,8,9,10,11,12,13,14,15]}"""),
            emptyMap(),
            timeBudgetNanos = 100L,
            nanoClock = {
                ticks += 500L
                ticks
            },
        )
        assertNull(timedOut)
    }

    @Test fun parsesAndEvaluatesRfc44LlmDecodeAndMatrixGridExamples() {
        val decodeRaw = exampleFile("schema/extension/examples/assistant/v14-llm-decode.json")
        val decodeCard = requireNotNull(AssistantCards.parse(decodeRaw)) { "v14-llm-decode.json must parse" }
        assertTrue(decodeCard.drawsInPicture)
        assertTrue(decodeCard.hasComplexVisual)
        assertEquals(JsonPrimitive(32), decodeCard.model["batch"])

        // B = 32 (initial)
        val at32 = decodeCard.resolvePage(null, decodeCard.model)
        val stats32 = at32.sections[1].items.single().stats!!
        assertEquals("30.87 FLOP/B", stats32[0].value)
        assertEquals("caution", stats32[0].tone)
        assertEquals("19.8%", stats32[1].value)

        // B = 256 (Compute-Bound!)
        val model256 = ViewExpr.applyControlBind(decodeCard.model, "batch", JsonPrimitive(256))
        val at256 = decodeCard.resolvePage(null, model256)
        val stats256 = at256.sections[1].items.single().stats!!
        assertEquals("198.05 FLOP/B", stats256[0].value)
        assertEquals("positive", stats256[0].tone)
        assertEquals("100.0%", stats256[1].value)
        assertEquals("22286", stats256[2].value)

        // Action.reply bound values evaluate against live model
        val replyAction = requireNotNull(decodeCard.actions["ask_selected_batch"])
        assertEquals(mapOf("selected_batch" to "256"), ViewExpr.evalActionValues(replyAction.boundValues, model256))

        // Matrix grid example + Action.set zero-roundtrip reset
        val matrixRaw = exampleFile("schema/extension/examples/View.v14-matrix-grid.json")
        val matrixCard = requireNotNull(AssistantCards.parse(matrixRaw)) { "View.v14-matrix-grid.json must parse" }
        assertEquals("side_panel", matrixCard.displayMode)
        val resetAction = requireNotNull(matrixCard.actions["reset_tile"])
        assertFalse("Action.set must not consume persistent reply", resetAction.answers)
        assertNotNull(resetAction.set)

        val tweaked = ViewExpr.applyControlBind(matrixCard.model, "tile", JsonPrimitive(64))
        assertEquals("Tile 64×64", matrixCard.resolvePage(null, tweaked).sections[1].items.single().title)
        val reset = ViewExpr.applySet(tweaked, resetAction.set!!)
        assertEquals("Tile 16×16", matrixCard.resolvePage(null, reset).sections[1].items.single().title)
    }

    @Test fun rejectsInvalidActionSetCombinations() {
        // set + confirm must fail
        assertNull(
            AssistantCards.parse(
                """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a","set":{"k":1},"confirm":"sure?"}}]}]}""",
            ),
        )
        // set + submit must fail
        assertNull(
            AssistantCards.parse(
                """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a","set":{"k":1},"submit":true}}]}]}""",
            ),
        )
        // set + reply must fail (mutually exclusive)
        assertNull(
            AssistantCards.parse(
                """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a","set":{"k":1},"reply":"hi"}}]}]}""",
            ),
        )
    }
}
