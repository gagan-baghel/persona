package persona.core.contracts

import kotlinx.serialization.SerializationException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.generated.TodoDecisionOption

class CrossModelReviewContractTest {

    @Test
    fun goldenSha256PlanWithSpecialCharsDefaultPermissionAndTwoTasksMatchesGoHash() {
        val tasks = listOf(
            PlanTask(
                title = "  Fix <auth> & /api/v1 > check  ",
                machine = " mac-1 ",
                cwd = " /repo/app ",
                prompt = "  Check `a < b && c > d` in /etc/hosts\nline2  ",
                launcher = " codex ",
                model = " gpt-5 ",
                effort = " high ",
                permission = " default ",
                readonly = false,
            ),
            PlanTask(
                title = "Audit",
                machine = "mac-2",
                cwd = "/repo/lib",
                prompt = "Inspect diff",
                launcher = "claude",
                model = "opus",
                effort = "",
                permission = "plan",
                readonly = true,
            ),
        )
        assertEquals(
            "sha256:b73b808fc22c7ccaaf6b5cf83e82f6928a9adeea3e2997885a685044756b1ada",
            SecondOpinionHash.planContentHash("plan_golden_1", tasks),
        )
    }

    @Test
    fun goldenSha256PlanEmptyTasksArrayMatchesGoHash() {
        assertEquals(
            "sha256:2891bcd2e216c6e84879be1f7dfdcbd89dc3938643b8b0f10525897b19e1a7eb",
            SecondOpinionHash.planContentHash("plan_empty", emptyList()),
        )
    }

    @Test
    fun goldenSha256PlanWithCjkQuotesBackslashTabAndAngleBracketsMatchesGoHash() {
        val draft = listOf(
            SecondOpinionDraftTask(
                title = "方案二审：\"回滚\"\\路径\t<ok>",
                prompt = "日本語 & 中文 / test",
                permission = "default",
                readonly = true,
            ),
        )
        assertEquals(
            "sha256:4c1ea626fd9e2bbd0d8c4601593ea363f313779063fa23970171b2b15681be59",
            SecondOpinionHash.planDraftContentHash("plan_cjk", draft),
        )
    }

    @Test
    fun goldenSha256DecisionWithFractionalOffsetTimestampAndSpecialCharsMatchesGoHash() {
        val ask = TodoAsk(
            verdict = "ignored-for-hash",
            askedAt = "2026-12-06T22:10:55.987654321+08:00",
            question = " Should we enable <beta> & /v2 > v1? ",
            headline = " Rollout gate ",
            detail = " Impact: a < b && c > d / 2 ",
            recommend = " Canary 10% ",
            whyOwner = " External user impact ",
            costOfWaiting = " Delays release by 1 day ",
            options = listOf(
                TodoDecisionOption(label = " Canary 10% ", leadsTo = " Low risk & fast feedback "),
                TodoDecisionOption(label = " Full rollout ", leadsTo = " Immediate > 100% traffic "),
            ),
        )
        assertEquals(
            "2026-12-06T14:10:55Z",
            SecondOpinionHash.canonicalAskedAt(ask.askedAt),
        )
        assertEquals(
            "sha256:eb34b61bdcdf27694a26dede4c256b0167efd017fcdbd43f9d6c59d3aca61651",
            SecondOpinionHash.decisionContentHash("todo_golden_1", "  Ship <v2> & /rollout? ", ask),
        )
    }

    @Test
    fun goldenSha256DecisionZeroTimeAndEmptyOptionsMatchesGoHash() {
        val zeroTimeAsk = TodoAsk(
            verdict = "v",
            askedAt = "0001-01-01T00:00:00Z",
            options = emptyList(),
        )
        val blankTimeAsk = TodoAsk(
            verdict = "v",
            askedAt = "",
            options = null,
        )
        assertEquals("", SecondOpinionHash.canonicalAskedAt("0001-01-01T00:00:00Z"))
        assertEquals("", SecondOpinionHash.canonicalAskedAt(""))
        val expected = "sha256:04efea7a177072516d2279a427e1b8b9aa2bf4f4130bd83be5760f5b666e597b"
        assertEquals(expected, SecondOpinionHash.decisionContentHash("todo_zero", "Empty decision", zeroTimeAsk))
        assertEquals(expected, SecondOpinionHash.decisionContentHash("todo_zero", "Empty decision", blankTimeAsk))
        assertEquals(expected, SecondOpinionHash.decisionContentHash("todo_zero", "Empty decision", null))
    }

    @Test
    fun goldenSha256UnicodeWhitespaceControlCharsAndLineSeparatorsMatchGoHash() {
        // Golden hashes verified against Go stdlib strings.TrimSpace + encoding/json (SetEscapeHTML(false)):
        // - trims Unicode Zs/U+3000/U+00A0/U+2028/U+2029/U+0085/U+1680/U+2000..U+200A/U+202F/U+205F/VT/FF
        // - preserves non-space control characters U+0001 and escapes \b, \f, \u2028, \u2029 like Go encoding/json
        val unicodePlan = listOf(
            PlanTask(
                title = "\u3000\u00a0方案🚀审查\u2028行二\u2029行三\u3000",
                prompt = "\u0001keep-ctrl\b\u000c and 🚀👨‍👩‍👧‍👦 \u2028\u2029\u00a0",
                machine = "\u3000mac-1\u00a0",
                cwd = "\u2003/repo/中文\u205f",
                launcher = "\u0085codex\u1680",
                model = "\u202fgpt-5\u200a",
                effort = "\u000bhigh\u000c",
                permission = "\u3000default\u00a0",
                readonly = true,
            ),
        )
        assertEquals(
            "sha256:35a768e3dbb51ae355329646c2f8cf589053a85afaf75b709208650ca7c5b7ce",
            SecondOpinionHash.planContentHash("plan_unicode_edge", unicodePlan),
        )

        val unicodeDecision = TodoAsk(
            verdict = "ignored",
            askedAt = "2026-12-06T23:45:12.500+08:00",
            question = "\u00a0是否包含\u2028换行与\u2029分隔？\u3000",
            headline = "\u0001ctrl-head\b\u000c",
            detail = "\u2000detail 👨‍👩‍👧‍👦 <a & b>\u200a",
            recommend = "\u3000方案A\u3000",
            whyOwner = "\u0085外部可见\u202f",
            costOfWaiting = "\u1680延误一天\u205f",
            options = listOf(
                TodoDecisionOption(
                    label = "\u3000选项🚀1\u00a0",
                    leadsTo = "\u0001保留控制符\u2028继续\u00a0",
                ),
            ),
        )
        assertEquals(
            "sha256:a53e00905295862ef5793fe8fdf0287abb8dcf185be0b4dc0d8b325fd7f16625",
            SecondOpinionHash.decisionContentHash("todo_unicode_edge", "\u3000发布🚀评审\u00a0", unicodeDecision),
        )

        // Leading/trailing CJK ideographic space (U+3000) and NBSP (U+00A0) must hash identically to trimmed text.
        val padded = listOf(PlanTask(title = "\u3000方案\u00a0", prompt = "\u00a0内容\u3000", permission = "\u3000default\u00a0"))
        val clean = listOf(PlanTask(title = "方案", prompt = "内容", permission = ""))
        assertEquals(
            SecondOpinionHash.planContentHash("plan_trim_eq", clean),
            SecondOpinionHash.planContentHash("plan_trim_eq", padded),
        )
    }

    @Test
    fun planHashNormalizesDefaultPermissionAndDetectsEditsImmediately() {
        val base = listOf(
            PlanTask(title = "Task", machine = "m1", cwd = "/app", prompt = "Do work", permission = "default"),
        )
        val blankPerm = listOf(
            PlanTask(title = "Task", machine = "m1", cwd = "/app", prompt = "Do work", permission = ""),
        )
        val edited = listOf(
            PlanTask(title = "Task edited", machine = "m1", cwd = "/app", prompt = "Do work", permission = "default"),
        )
        assertEquals(
            SecondOpinionHash.planContentHash("p1", base),
            SecondOpinionHash.planContentHash("p1", blankPerm),
        )
        assertNotEquals(
            SecondOpinionHash.planContentHash("p1", base),
            SecondOpinionHash.planContentHash("p1", edited),
        )
    }

    @Test
    fun secondOpinionOutcomeStrictlyRejectsApproveAndPassValues() {
        assertEquals(
            SecondOpinionOutcome.BlockingFound,
            JsonCodec.decodeFromString(SecondOpinionOutcome.serializer(), "\"blocking_found\""),
        )
        assertEquals(
            SecondOpinionOutcome.NoBlockingFound,
            JsonCodec.decodeFromString(SecondOpinionOutcome.serializer(), "\"no_blocking_found\""),
        )
        for (forbidden in listOf("\"approve\"", "\"pass\"", "\"approved\"", "\"ok\"")) {
            try {
                val unexpected = JsonCodec.decodeFromString(SecondOpinionOutcome.serializer(), forbidden)
                fail("SecondOpinionOutcome must strictly reject $forbidden, got $unexpected")
            } catch (_: SerializationException) {
                // Expected anti-rubber-stamp rejection
            }
        }
    }

    @Test
    fun autoReviewOutcomeAndReviewKindTolerateUnknownFutureWireValues() {
        val allTen = listOf(
            "clean" to AutoReviewOutcome.Clean,
            "blocking" to AutoReviewOutcome.Blocking,
            "rework_cap_reached" to AutoReviewOutcome.ReworkCapReached,
            "timed_out" to AutoReviewOutcome.TimedOut,
            "budget_exceeded" to AutoReviewOutcome.BudgetExceeded,
            "permission_blocked" to AutoReviewOutcome.PermissionBlocked,
            "unavailable" to AutoReviewOutcome.Unavailable,
            "skipped" to AutoReviewOutcome.Skipped,
            "failed" to AutoReviewOutcome.Failed,
            "cancelled" to AutoReviewOutcome.Cancelled,
        )
        for ((wire, expected) in allTen) {
            assertEquals(expected, JsonCodec.decodeFromString(AutoReviewOutcome.serializer(), "\"$wire\""))
        }
        assertEquals(
            AutoReviewOutcome.Unknown,
            JsonCodec.decodeFromString(AutoReviewOutcome.serializer(), "\"future_v2_outcome\""),
        )
        assertEquals(ReviewKind.Code, JsonCodec.decodeFromString(ReviewKind.serializer(), "\"code\""))
        assertEquals(ReviewKind.Plan, JsonCodec.decodeFromString(ReviewKind.serializer(), "\"plan\""))
        assertEquals(ReviewKind.Decision, JsonCodec.decodeFromString(ReviewKind.serializer(), "\"decision\""))
        assertEquals(ReviewKind.Unknown, JsonCodec.decodeFromString(ReviewKind.serializer(), "\"future_kind\""))
    }

    @Test
    fun existingModelsDecodeNewReviewAndAutoReviewFieldsWithoutBreakingCustomSerializers() {
        val taskJson = """
            {"title":"Audit","machine":"m1","cwd":"/repo","prompt":"Check","effort":"high","future_field":true}
        """.trimIndent()
        val task = JsonCodec.decodeFromString(PlanTask.serializer(), taskJson)
        assertEquals("high", task.effort)

        val todoJson = """
            {
              "id":"todo-1",
              "title":"Ship PR",
              "ask":{"verdict":"Decide","headline":"Rollout gate","detail":"More detail","asked_at":"2026-12-06T00:00:00Z"},
              "supervision":{
                "supervisor":"main",
                "state":"rework",
                "round":1,
                "auto_review_running":true,
                "auto_review":{
                  "id":"ar-1",
                  "state":"completed",
                  "outcome":"rework_cap_reached",
                  "launcher":"codex",
                  "model":"gpt-5",
                  "count":3,
                  "blocking":2,
                  "rework_round":2,
                  "turns":8,
                  "tool_calls":14,
                  "dedup_joined":true,
                  "findings":"## Findings\n- Fix race condition",
                  "unknown_extra":123
                }
              }
            }
        """.trimIndent()
        val todo = JsonCodec.decodeFromString(Todo.serializer(), todoJson)
        assertEquals("Rollout gate", todo.ask?.headline)
        assertEquals("More detail", todo.ask?.detail)
        assertEquals("rework", todo.supervision?.state)
        assertTrue(todo.supervision?.autoReviewRunning == true)
        assertTrue(todo.supervision?.isAutoReviewRunning == true)
        val ar = todo.supervision?.autoReview!!
        assertEquals(AutoReviewOutcome.ReworkCapReached, ar.outcome)
        assertEquals("codex", ar.launcher)
        assertEquals("gpt-5", ar.model)
        assertEquals(3, ar.count)
        assertEquals(2, ar.blocking)
        assertEquals(2, ar.reworkRound)
        assertEquals(8, ar.turns)
        assertEquals(14, ar.toolCalls)
        assertTrue(ar.dedupJoined)
        assertEquals("## Findings\n- Fix race condition", ar.findings)

        val interactionJson = """
            {
              "id":"ix-rev-1",
              "kind":"question",
              "machine_id":"m1",
              "session_id":"s1",
              "tool_name":"persona_session_review",
              "summary":"2 findings · 1 blocking",
              "format":"markdown",
              "review_report":"- Blocking bug",
              "review_count":2,
              "blocking_count":1,
              "reviewer_session_id":"rev-s9",
              "reviewer_launcher":"codex",
              "reviewer_model":"gpt-5",
              "review_kind":"plan",
              "review_content_hash":"sha256:abc",
              "questions":[{"question":"Send findings?","header":"Review","options":[{"label":"Send"},{"label":"Dismiss","action":"defer"}]}]
            }
        """.trimIndent()
        val ix = JsonCodec.decodeFromString(Interaction.serializer(), interactionJson)
        assertTrue(ix.isSessionReview)
        assertEquals("markdown", ix.format)
        assertEquals("- Blocking bug", ix.reviewReport)
        assertEquals(2, ix.reviewCount)
        assertEquals(1, ix.blockingCount)
        assertEquals("rev-s9", ix.reviewerSessionId)
        assertEquals("codex", ix.reviewerLauncher)
        assertEquals("gpt-5", ix.reviewerModel)
        assertEquals(ReviewKind.Plan, ix.reviewKind)
        assertEquals("sha256:abc", ix.reviewContentHash)
    }

    @Test
    fun secondOpinionResponseAndSessionReviewStateRoundTrip() {
        val stateJson = """
            {
              "running":false,
              "has_changes":true,
              "default_launcher":"codex",
              "default_model":"gpt-5",
              "default_effort":"high",
              "reviewers":[{"launcher":"codex","label":"Codex","agent":"codex"},{"launcher":"claude","label":"Claude"}],
              "unknown_key":"ignored"
            }
        """.trimIndent()
        val state = JsonCodec.decodeFromString(SessionReviewStateResponse.serializer(), stateJson)
        assertFalse(state.running)
        assertTrue(state.hasChanges)
        assertEquals("codex", state.defaultLauncher)
        assertEquals(2, state.reviewers.size)

        val opinionJson = """
            {
              "opinion_id":"op-1",
              "kind":"plan",
              "plan_id":"plan-1",
              "outcome":"no_blocking_found",
              "summary":"Looks sound overall.",
              "findings":[{"severity":"concern","title":"Retry loop","detail":"Cap retries","evidence_ref":"a.kt:12","what_would_change_decision":"If retries are unbounded"}],
              "uncovered_scope":["Did not inspect prod flags"],
              "content_hash":"sha256:deadbeef",
              "provider":"openai",
              "model":"o3",
              "cached":true,
              "advisory_only":true,
              "context_files":[{"path":"README.md","sha256":"0123456789abcdef","bytes_read":512,"truncated":false}],
              "quota":{"direction_id":"dir-1","used":2,"limit":10,"resets_at":"2026-12-07T00:00:00Z"}
            }
        """.trimIndent()
        val opinion = JsonCodec.decodeFromString(SecondOpinionResponse.serializer(), opinionJson)
        assertEquals(SecondOpinionOutcome.NoBlockingFound, opinion.outcome)
        assertEquals(SecondOpinionFindingSeverity.Concern, opinion.findings.single().severity)
        assertEquals(listOf("Did not inspect prod flags"), opinion.uncoveredScope)
        assertTrue(opinion.cached)
        assertTrue(opinion.advisoryOnly)
        assertEquals(2, opinion.quota.used)
        assertEquals(10, opinion.quota.limit)
        assertNull(opinion.todoId)
    }
}
