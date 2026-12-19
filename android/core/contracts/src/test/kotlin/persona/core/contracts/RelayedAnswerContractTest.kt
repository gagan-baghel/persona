package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Hub-relayed decision/conclusion/acceptance answers (`kind == "routed"` with `body.relay == "answer"`, #19825):
 * wire decoding, tolerant handling of legacy/malformed payloads, and language-agnostic fallback summaries matching
 * `web/src/lib/feed.ts` (`relayedAnswer` / `relayedAnswerSummary`).
 */
class RelayedAnswerContractTest {
    private fun routed(id: String, vararg fields: Pair<String, String>) = FeedItem(
        id = id,
        conversation = "c1",
        at = "2026-11-21T12:00:00Z",
        kind = "routed",
        ref = "t1",
        body = buildJsonObject { fields.forEach { (k, v) -> put(k, JsonPrimitive(v)) } },
    )

    @Test fun matchesOnlyRoutedWithRelayAnswerAndWithoutAssistantFrom() {
        val decoded = JsonCodec.decodeFromString<List<FeedItem>>(
            """
            [
              {"id":"with-answer","conversation":"c1","at":"2026-11-21T12:00:00Z","kind":"routed","ref":"t1",
               "body":{"relay":"answer","answer":"Ship PR 1 first","text":"The user chose this option:\nShip PR 1 first\n\nGo on with it."}},
              {"id":"legacy","conversation":"c1","at":"2026-11-21T12:01:00Z","kind":"routed","ref":"t1",
               "body":{"relay":"answer","text":"用户选了这个做法：\n先灰度 10%\n\n照这个接着做。"}},
              {"id":"user-typed","conversation":"c1","at":"2026-11-21T12:02:00Z","kind":"routed","ref":"t1",
               "body":{"text":"Check the timeout retries"}},
              {"id":"assistant","conversation":"c1","at":"2026-11-21T12:03:00Z","kind":"routed","ref":"t1",
               "body":{"from":"assistant","text":"Add unit tests"}},
              {"id":"assistant-relay","conversation":"c1","at":"2026-11-21T12:04:00Z","kind":"routed","ref":"t1",
               "body":{"from":"assistant","relay":"answer","text":"Rework"}},
              {"id":"answered-card","conversation":"c1","at":"2026-11-21T12:05:00Z","kind":"answered","ref":"t1",
               "body":{"relay":"answer","answer":"OK"}}
            ]
            """.trimIndent(),
        )
        assertEquals(listOf(true, true, false, false, false, false), decoded.map { it.relayedAnswer })
        assertEquals("Ship PR 1 first", decoded[0].relayedAnswerSummary())
        assertEquals("The user chose this option:\nShip PR 1 first\n\nGo on with it.", decoded[0].relayedAnswerDetail())
        assertEquals("先灰度 10%", decoded[1].relayedAnswerSummary())
        assertNull(decoded[2].relayedAnswerDetail())
        assertNull(decoded[3].relayedAnswerDetail())
    }

    @Test fun decodesTolerantlyWhenRelayOrAnswerHasUnexpectedJsonTypes() {
        val decoded = JsonCodec.decodeFromString<List<FeedItem>>(
            """
            [
              {"id":"num-relay","conversation":"c1","at":"2026-11-21T12:00:00Z","kind":"routed","ref":"t1",
               "body":{"relay":123,"text":"hello"}},
              {"id":"bool-relay","conversation":"c1","at":"2026-11-21T12:01:00Z","kind":"routed","ref":"t1",
               "body":{"relay":true,"text":"hello"}},
              {"id":"non-string-answer","conversation":"c1","at":"2026-11-21T12:02:00Z","kind":"routed","ref":"t1",
               "body":{"relay":"answer","answer":42,"text":"The user chose this option:\nFallback choice\n\nGo on with it."}},
              {"id":"null-body","conversation":"c1","at":"2026-11-21T12:03:00Z","kind":"routed","ref":"t1","body":null}
            ]
            """.trimIndent(),
        )
        assertFalse(decoded[0].relayedAnswer)
        assertFalse(decoded[1].relayedAnswer)
        assertTrue(decoded[2].relayedAnswer)
        assertEquals("Fallback choice", decoded[2].relayedAnswerSummary())
        assertFalse(decoded[3].relayedAnswer)
        assertNull(decoded[3].relayedAnswerSummary())

        val arrayBody = FeedItem("arr", "c1", "2026-11-21T12:04:00Z", "routed", "t1", body = JsonArray(emptyList()))
        assertFalse(arrayBody.relayedAnswer)
        assertNull(arrayBody.relayedAnswerSummary())
        assertNull(arrayBody.relayedAnswerDetail())
    }

    @Test fun prefersStructuredAnswerAndFallsBackWhenAnswerIsBlank() {
        val structured = routed(
            "r1",
            "relay" to "answer",
            "answer" to "  Use strategy A: retry with backoff  ",
            "text" to "The user chose this option:\nSomething else\n(what it leads to: fast)\n\nGo on with it.",
        )
        assertEquals("Use strategy A: retry with backoff", structured.relayedAnswerSummary())

        val blankStructured = routed(
            "r2",
            "relay" to "answer",
            "answer" to "   \n\t  ",
            "text" to "The user chose this option:\nOption B\n\nGo on with it.",
        )
        assertEquals("Option B", blankStructured.relayedAnswerSummary())
    }

    @Test fun extractsFallbackSummariesAcrossZhEnJaRelayTemplates() {
        val cases = listOf(
            "zh decision_chosen" to ("用户选了这个做法：\n直接全量\n（会带来：全部上线）\n\n照这个接着做。" to "直接全量"),
            "zh verdict_take" to ("用户选了推荐的做法：\n先灰度 10%\n\n照这个接着做。" to "先灰度 10%"),
            "zh verdict_default" to ("截止前用户没有回复，按推荐的做法执行（可撤回，用户之后可能改主意）：\n保留重试\n\n照这个接着做。" to "保留重试"),
            "zh verdict_decided" to ("用户的决定（从飞书回的）：\n先发 Web 端\n\n照这个接着做。" to "先发 Web 端"),
            "zh verdict_to_agent" to ("用户看了你的结论后的意见（从飞书回的）：\n补一条迁移说明\n\n照这个接着做，最后的回复里重新给结论。" to "补一条迁移说明"),
            "zh accept_to_agent" to ("用户验收时的意见（从飞书回的）：\n移动端按钮对齐有偏移\n顺便看下暗色模式\n\n照这个改。" to "移动端按钮对齐有偏移"),
            "en decision_chosen" to ("The user chose this option:\nShip PR 1 first\n(what it leads to: clean contract)\n\nGo on with it." to "Ship PR 1 first"),
            "en verdict_take" to ("The user took the recommended option:\nRoll out to 10%\n\nGo on with it." to "Roll out to 10%"),
            "en verdict_default" to ("The user did not answer by the deadline, so the recommended option is taken by default (it can be undone; they may still change their mind):\nKeep retries\n\nGo on with it." to "Keep retries"),
            "en verdict_decided" to ("The user's decision (a reply in Lark):\nSplit into two PRs\n\nGo on with it." to "Split into two PRs"),
            "en verdict_to_agent" to ("What the user said about your conclusion (a reply in Lark):\nAdd regression tests\n\nWork on it." to "Add regression tests"),
            "en accept_to_agent" to ("What the user said when checking it (a reply in Lark):\nFix header spacing\n\nChange it so." to "Fix header spacing"),
            "ja decision_chosen" to ("ユーザーはこの選択肢を選びました：\n案Aで進める\n（結果：コンパクト表示）\n\nこのとおり進めてください。" to "案Aで進める"),
            "ja verdict_take" to ("ユーザーはおすすめを選びました：\n10%から段階公開\n\nこのとおり進めてください。" to "10%から段階公開"),
            "ja verdict_default" to ("期限までにユーザーから返信がなかったため、おすすめの方法で進めます（取り消し可能。あとで変更される場合があります）：\nリトライを残す\n\nこれで進めてください。" to "リトライを残す"),
            "ja verdict_decided" to ("ユーザーの決定（Lark から）：\nServer と Web を先に出す\n\nこのとおり進めてください。" to "Server と Web を先に出す"),
            "ja verdict_to_agent" to ("ユーザーがあなたの結論に返した意見（Lark から）：\nテストを追加してください\n\nこのとおり続けて。" to "テストを追加してください"),
            "ja accept_to_agent" to ("ユーザーが確認時に返した意見（Lark から）：\nモバイルの余白を修正\n\nこのとおり直して。" to "モバイルの余白を修正"),
            "crlf with blank line" to ("The user chose this option:\r\n\r\n  Option C  \r\n\r\nGo on." to "Option C"),
            "header only ending in colon" to ("The user chose this option:\n   \n" to "The user chose this option:"),
            "plain single line" to ("  Go with option B  " to "Go with option B"),
        )
        for ((name, pair) in cases) {
            val (text, want) = pair
            assertEquals(name, want, routed(name, "relay" to "answer", "text" to text).relayedAnswerSummary())
        }
        assertNull(routed("empty-text", "relay" to "answer", "text" to "  \n  ").relayedAnswerSummary())
        assertNull(routed("empty-text", "relay" to "answer", "text" to "  \n  ").relayedAnswerDetail())
        assertNull(routed("missing-text", "relay" to "answer").relayedAnswerSummary())
        assertNull(routed("missing-text", "relay" to "answer").relayedAnswerDetail())
    }
}
