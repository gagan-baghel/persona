package persona.core.hub

import persona.core.contracts.api.ASSISTANT_CONFIGURATION_CONFLICT_CODE
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.api.isAssistantConfigurationConflict
import persona.core.contracts.api.AutoSupervisionMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.contracts.api.StandingMemoryBytes
import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.*
import org.junit.Test

/** Settings › Assistant: where the assistant runs, read and written through GET / PUT /api/v1/assistant. */
class AssistantConfigTest {
    @Test fun readsWhereTheAssistantRunsAndIgnoresTheConversations() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("""{"machine_id":"laptop","launcher":"claude","cwd":"/home/me/.persona/assistant",
                "timezone":"Asia/Shanghai","timezone_picked":true,"notes_effective":"from hub.json","main":"main-id",
                "conversations":[{"machine_id":"laptop","session_id":"main-id","assistant":true}]}"""))
            val config = api.config()
            val get = server.takeRequest()
            assertEquals("GET", (get.method).zhAny())
            assertEquals("/api/v1/assistant", (get.path).zhAny())
            assertEquals("Bearer test-token", (get.getHeader("Authorization")).zhAny())
            assertEquals("laptop", (config.machineId).zhAny())
            assertEquals("claude", (config.launcher).zhAny())
            assertEquals("/home/me/.persona/assistant", (config.cwd).zhAny())
            assertEquals("Asia/Shanghai", (config.timezone).zhAny())
            assertEquals(true, config.timezonePicked)
            assertNull("never edited in the app", config.notes)
            assertEquals("from hub.json", (config.notesEffective).zhAny())
            assertEquals("main-id", (config.main).zhAny())
        }
    }

    @Test fun writesOnlyWhatChanges() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            val answer = """{"machine_id":"server","launcher":"claude","cwd":"","notes":"","notes_effective":""}"""
            repeat(5) { server.enqueue(MockResponse().setBody(answer)) }

            // Moving machines also drops the main conversation: it stays on the machine it ran on.
            val moved = api.updateConfig(AssistantConfigUpdate(machineId = "server", main = AssistantConfigUpdate.CLEAR_MAIN))
            val move = server.takeRequest()
            assertEquals("PUT", (move.method).zhAny())
            assertEquals("/api/v1/assistant", (move.path).zhAny())
            assertEquals("""{"machine_id":"server","main":"-"}""", (move.body.readUtf8()).zhAny())
            assertEquals("server", (moved.machineId).zhAny())
            assertEquals("", (moved.notes).zhAny())

            api.updateConfig(AssistantConfigUpdate(launcher = "example_launcher"))
            assertEquals("""{"launcher":"example_launcher"}""", (server.takeRequest().body.readUtf8()).zhAny())
            api.updateConfig(AssistantConfigUpdate(timezone = "Europe/Paris"))
            assertEquals("""{"timezone":"Europe/Paris"}""", (server.takeRequest().body.readUtf8()).zhAny())
            // A zone picked by hand says so (#1855); a phone's own sync above does not.
            api.updateConfig(AssistantConfigUpdate(timezone = "Europe/Berlin", timezonePicked = true))
            assertEquals("""{"timezone":"Europe/Berlin","timezone_picked":true}""", (server.takeRequest().body.readUtf8()).zhAny())
            // An empty "About me" is a choice (tell the assistant nothing), not a missing field.
            api.updateConfig(AssistantConfigUpdate(notes = ""))
            assertEquals("""{"notes":""}""", (server.takeRequest().body.readUtf8()).zhAny())
        }
    }

    @Test fun conversationOrderWritesSavedIdsAndAnExplicitReset() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("""{"conversation_order":["b","unknown","a"]}"""))
            val saved = api.updateConfig(AssistantConfigUpdate(conversationOrder = listOf("b", "unknown", "a")))
            assertEquals("""{"conversation_order":["b","unknown","a"]}""", server.takeRequest().body.readUtf8())
            assertEquals(listOf("b", "unknown", "a"), saved.conversationOrder)
            server.enqueue(MockResponse().setBody("{}"))
            val reset = api.updateConfig(AssistantConfigUpdate(conversationOrder = emptyList()))
            assertEquals("""{"conversation_order":[]}""", server.takeRequest().body.readUtf8())
            assertNull(reset.conversationOrder)
        }
    }

    @Test fun permissionDefaultsNameBothOwnersAndSendOnlyTheNewField() = runBlocking {
        MockWebServer().use { server ->
            val source = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            for ((owner, mode) in listOf("assistant" to "plan", "work" to "bypassPermissions")) {
                val api = source.forManager(owner)
                server.enqueue(MockResponse().setBody("""{"manager":"$owner","default_permission_mode":"$mode","main":"kept"}"""))
                val config = api.updateConfig(AssistantConfigUpdate(defaultPermissionMode = mode))
                val write = server.takeRequest()
                assertEquals(owner, write.getHeader(ManagerHeader))
                assertEquals(owner, write.requestUrl?.queryParameter(ManagerQuery))
                assertEquals("""{"default_permission_mode":"$mode"}""", write.body.readUtf8())
                assertEquals(owner, config.manager)
                assertEquals(mode, config.defaultPermissionMode)
                assertEquals("kept", config.main)
                server.enqueue(MockResponse().setBody("""{"manager":"$owner","default_permission_mode":"$mode"}"""))
                assertEquals(mode, source.forManager(owner).config().defaultPermissionMode)
                assertEquals(owner, server.takeRequest().getHeader(ManagerHeader))
            }
        }
    }

    @Test fun managerContractIsDecodedWithoutGuessingFromHubOrSavedValue() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            val modes = "[\"default\",\"acceptEdits\",\"plan\",\"auto\",\"bypassPermissions\"]"
            for (backend in listOf("claude", "codex")) {
                server.enqueue(MockResponse().setBody("""{"manager":"work","launcher":"$backend",
                    "permission_defaults":{"version":1,"manager":"work","modes":$modes}}"""))
                val config = api.config()
                assertTrue(config.permissionDefaults?.supports(config.manager) == true)
                assertEquals("work", server.takeRequest().getHeader(ManagerHeader))
            }
            server.enqueue(MockResponse().setBody("""{"manager":"work","default_permission_mode":"plan"}"""))
            assertNull(api.config().permissionDefaults)
        }
    }

    @Test fun mainChatUsesTheHubsAssistantListAndReadsModels() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("""{"launchers":[
                {"name":"messages","agent_type":"api","assistant":true},
                {"name":"runtime","agent_type":"runtime","assistant":true,"model":"默认"}]}"""))
            val launchers = api.assistantLaunchers("laptop")
            assertEquals("/api/v1/machines/laptop/launchers?purpose=assistant", server.takeRequest().path)
            assertEquals(listOf("messages", "runtime"), launchers.map { it.name })
            assertTrue(launchers.all { it.assistant })

            server.enqueue(MockResponse().setBody("""{"agent":"claude","models":[
                {"id":"opus","name":"Opus"},{"id":"default","default":true}]}"""))
            val models = api.launcherModels("laptop", "runtime")
            assertEquals("/api/v1/machines/laptop/launchers/runtime/models?purpose=assistant", server.takeRequest().path)
            assertEquals(listOf("opus", "default"), models?.models?.map { it.id })
            assertEquals(true, models?.models?.last()?.isDefault)
        }
    }

    @Test fun listsTheLaunchersOfTheChosenMachine() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("""{"launchers":[{"name":"claude","model":"opus"},
                {"name":"example_wrapper","agent_type":"codex"}]}"""))
            val launchers = api.launchers("laptop")
            assertEquals("/api/v1/machines/laptop/launchers", (server.takeRequest().path).zhAny())
            assertEquals(listOf("claude", "example_wrapper"), (launchers.map { it.name }).zhAny())
            assertEquals("claude", (launchers.first().agentType).zhAny())
            assertEquals("codex", (launchers.last().agentType).zhAny())

            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"laptop: machine is offline"}"""))
            val failure = runCatching { api.launchers("laptop") }.exceptionOrNull()
            assertTrue(failure is HubFailure)
            assertEquals(503, (failure as HubFailure).status)
        }
    }

    @Test fun autoSupervisionModeAndLegacySwitchRoundTripOverHttp(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("assistant")

            server.enqueue(MockResponse().setBody(
                """{"manager":"assistant","auto_supervision_mode":"all","auto_supervision_messages":true}""",
            ))
            val initial = api.config()
            assertEquals(AutoSupervisionMode.All, initial.effectiveSupervisionMode)
            assertTrue(initial.supportsSupervisionOutcomes)
            server.takeRequest()

            server.enqueue(MockResponse().setBody(
                """{"manager":"assistant","auto_supervision_mode":"outcomes","auto_supervision_messages":true}""",
            ))
            val updated = api.updateConfig(AssistantConfigUpdate(autoSupervisionMode = AutoSupervisionMode.Outcomes))
            val req = server.takeRequest()
            assertEquals("PUT", req.method)
            assertEquals("assistant", req.getHeader(ManagerHeader))
            assertEquals("""{"auto_supervision_mode":"outcomes"}""", req.body.readUtf8())
            assertEquals(AutoSupervisionMode.Outcomes, updated.effectiveSupervisionMode)

            // Legacy hub: reports only boolean switch and accepts only boolean switch.
            server.enqueue(MockResponse().setBody("""{"auto_supervision_messages":true}"""))
            val legacy = api.config()
            assertEquals(AutoSupervisionMode.All, legacy.effectiveSupervisionMode)
            assertFalse(legacy.supportsSupervisionOutcomes)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"auto_supervision_messages":false}"""))
            val legacyOff = api.updateConfig(AssistantConfigUpdate(autoSupervisionMessages = false))
            val legacyReq = server.takeRequest()
            assertEquals("""{"auto_supervision_messages":false}""", legacyReq.body.readUtf8())
            assertEquals(AutoSupervisionMode.Off, legacyOff.effectiveSupervisionMode)

            // Older hub omitting both fields.
            server.enqueue(MockResponse().setBody("""{"machine_id":"laptop"}"""))
            val absent = api.config()
            assertNull(absent.effectiveSupervisionMode)
            server.takeRequest()
            Unit
        }
    }

    @Test fun standingMemoryBytesRoundTripsInBytesWithScopedManager(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")

            server.enqueue(MockResponse().setBody(
                """{"manager":"work","memory_extension_standing_bytes":4096}""",
            ))
            val initial = api.config()
            assertEquals(StandingMemoryBytes.Kb4, initial.memoryExtensionStandingBytes)
            assertEquals("work", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody(
                """{"manager":"work","memory_extension_standing_bytes":16384}""",
            ))
            val saved = api.updateConfig(AssistantConfigUpdate(memoryExtensionStandingBytes = StandingMemoryBytes.Kb16))
            val req = server.takeRequest()
            assertEquals("PUT", req.method)
            assertEquals("work", req.getHeader(ManagerHeader))
            assertEquals("work", req.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("""{"memory_extension_standing_bytes":16384}""", req.body.readUtf8())
            assertEquals(StandingMemoryBytes.Kb16, saved.memoryExtensionStandingBytes)

            server.enqueue(MockResponse().setBody("""{"manager":"work"}"""))
            assertNull(api.config().memoryExtensionStandingBytes)
            server.takeRequest()
            Unit
        }
    }

    @Test fun memoryDreamingRoundTripsWithScopedManager(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")

            server.enqueue(MockResponse().setBody("""{"manager":"work","memory_dreaming":false}"""))
            val initial = api.config()
            assertEquals(false, initial.memoryDreaming)
            assertEquals("work", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody("""{"manager":"work","memory_dreaming":true}"""))
            val saved = api.updateConfig(AssistantConfigUpdate(memoryDreaming = true))
            val req = server.takeRequest()
            assertEquals("PUT", req.method)
            assertEquals("work", req.getHeader(ManagerHeader))
            assertEquals("work", req.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("""{"memory_dreaming":true}""", req.body.readUtf8())
            assertEquals(true, saved.memoryDreaming)

            server.enqueue(MockResponse().setBody("""{"manager":"work"}"""))
            assertNull(api.config().memoryDreaming)
            server.takeRequest()
            Unit
        }
    }

    @Test fun orchestrationPolicyRoundTripsWithScopedManager(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            server.enqueue(MockResponse().setBody("""{"manager":"work","orchestration_policy":"guided"}"""))
            val initial = api.config()
            assertEquals(OrchestrationPolicy.Guided, initial.effectiveOrchestrationPolicy)
            val getReq = server.takeRequest()
            assertEquals("work", getReq.getHeader(ManagerHeader))
            assertEquals("work", getReq.requestUrl?.queryParameter(ManagerQuery))

            // A hub that retired model_led answers guided with a one-time notice.
            server.enqueue(MockResponse().setBody(
                """{"manager":"work","orchestration_policy":"guided","orchestration_policy_notice":"model_led_retired"}""",
            ))
            val saved = api.updateConfig(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Guided))
            val req = server.takeRequest()
            assertEquals("PUT", req.method)
            assertEquals("work", req.getHeader(ManagerHeader))
            assertEquals("work", req.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("""{"orchestration_policy":"guided"}""", req.body.readUtf8())
            assertEquals(OrchestrationPolicy.Guided, saved.effectiveOrchestrationPolicy)
            assertEquals("model_led_retired", saved.orchestrationPolicyNotice)

            server.enqueue(MockResponse().setBody("""{"manager":"work","orchestration_policy":"autonomous"}"""))
            val autoSaved = api.updateConfig(
                AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true),
            )
            val autoReq = server.takeRequest()
            assertEquals("PUT", autoReq.method)
            assertEquals("work", autoReq.getHeader(ManagerHeader))
            assertEquals("""{"orchestration_policy":"autonomous","confirm_autonomous":true}""", autoReq.body.readUtf8())
            assertEquals(OrchestrationPolicy.Autonomous, autoSaved.effectiveOrchestrationPolicy)

            server.enqueue(MockResponse().setBody("""{"manager":"work"}"""))
            assertNull(api.config().effectiveOrchestrationPolicy)
            server.takeRequest()
            Unit
        }
    }

    @Test fun promptSlimSwitchesRoundTripOneFieldAtATimeWithScopedManager(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            server.enqueue(MockResponse().setBody(
                """{"manager":"work","orchestration_policy":"guided","prompt_runtime_slim":false,"prompt_context_dedup":true,"prompt_worker_slim":false}""",
            ))
            val initial = api.config()
            assertEquals(OrchestrationPolicy.Guided, initial.effectiveOrchestrationPolicy)
            assertEquals(false, initial.promptRuntimeSlim)
            assertEquals(true, initial.promptContextDedup)
            assertEquals(false, initial.promptWorkerSlim)
            server.takeRequest()

            val cases = listOf(
                AssistantConfigUpdate(promptRuntimeSlim = true) to """{"prompt_runtime_slim":true}""",
                AssistantConfigUpdate(promptContextDedup = false) to """{"prompt_context_dedup":false}""",
                AssistantConfigUpdate(promptWorkerSlim = true) to """{"prompt_worker_slim":true}""",
            )
            for ((update, body) in cases) {
                server.enqueue(MockResponse().setBody(
                    """{"manager":"work","orchestration_policy":"guided","prompt_runtime_slim":true,"prompt_context_dedup":false,"prompt_worker_slim":true}""",
                ))
                val saved = api.updateConfig(update)
                val req = server.takeRequest()
                assertEquals("PUT", req.method)
                assertEquals("work", req.getHeader(ManagerHeader))
                assertEquals(body, req.body.readUtf8())
                assertEquals(true, saved.promptRuntimeSlim)
                assertEquals(false, saved.promptContextDedup)
                assertEquals(true, saved.promptWorkerSlim)
            }

            server.enqueue(MockResponse().setBody("""{"manager":"work"}"""))
            val older = api.config()
            assertNull(older.promptRuntimeSlim)
            assertNull(older.promptContextDedup)
            assertNull(older.promptWorkerSlim)
            server.takeRequest()
            Unit
        }
    }

    @Test fun labsFlagsCasRoundTripAndPropagate409ConfigurationConflict(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("assistant")

            server.enqueue(MockResponse().setBody(
                """{"manager":"assistant","integrations_v2":true,"todos_v2":true,"timeline_highlights":false,"agents_highlights":false}""",
            ))
            val initial = api.config()
            assertEquals(false, initial.timelineHighlights)
            assertEquals(false, initial.agentsHighlights)
            val getReq = server.takeRequest()
            assertEquals("assistant", getReq.getHeader(ManagerHeader))
            assertEquals("assistant", getReq.requestUrl?.queryParameter(ManagerQuery))

            server.enqueue(MockResponse().setBody(
                """{"manager":"assistant","integrations_v2":true,"todos_v2":true,"timeline_highlights":true,"agents_highlights":false}""",
            ))
            val saved = api.updateConfig(
                AssistantConfigUpdate(timelineHighlights = true, expectedTimelineHighlights = false),
            )
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("assistant", putReq.getHeader(ManagerHeader))
            assertEquals("assistant", putReq.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("""{"timeline_highlights":true,"expected_timeline_highlights":false}""", putReq.body.readUtf8())
            assertEquals(true, saved.timelineHighlights)

            // 409 configuration_conflict from concurrent write on another device propagates HubCodedFailure cleanly.
            server.enqueue(
                MockResponse()
                    .setResponseCode(409)
                    .setBody("""{"code":"configuration_conflict","error":"agents_highlights setting changed"}"""),
            )
            val failure = runCatching {
                api.updateConfig(AssistantConfigUpdate(agentsHighlights = true, expectedAgentsHighlights = false))
            }.exceptionOrNull()
            assertNotNull(failure)
            val coded = hubCodedFailure(failure!!)
            assertEquals(409, coded?.status)
            assertEquals(ASSISTANT_CONFIGURATION_CONFLICT_CODE, coded?.code)
            assertTrue(isAssistantConfigurationConflict(failure))
            val conflictReq = server.takeRequest()
            assertEquals("""{"agents_highlights":true,"expected_agents_highlights":false}""", conflictReq.body.readUtf8())
            Unit
        }
    }

    @Test fun interjectBackgroundRoundTripsAndOmitsWhenAbsent(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("assistant")

            server.enqueue(MockResponse().setBody("""{"manager":"assistant"}"""))
            assertNull(api.config().interjectBackground)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"manager":"assistant","interject_background":false}"""))
            assertEquals(false, api.config().interjectBackground)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"manager":"assistant","interject_background":true}"""))
            val saved = api.updateConfig(AssistantConfigUpdate(interjectBackground = true))
            val putReq = server.takeRequest()
            assertEquals("""{"interject_background":true}""", putReq.body.readUtf8())
            assertEquals(true, saved.interjectBackground)
        }
    }

    @Test fun autoCompactSettingsRoundTripSparselyIncludingZeroResetAndLegacyHub(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")

            // 1. Full GET decodes all 8 fields and manager identity.
            server.enqueue(
                MockResponse().setBody(
                    """{"manager":"work","main_compact_window":500000,"idle_auto_compact":true,"idle_auto_compact_minutes":30,"idle_auto_compact_tokens":300000,"agy_idle_auto_compact":true,"agy_idle_auto_compact_minutes":10,"agy_idle_auto_compact_tokens":200000,"idle_release_minutes":20}""",
                ),
            )
            val full = api.config()
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("work", getReq.getHeader(ManagerHeader))
            assertEquals("work", getReq.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("work", full.manager)
            assertEquals(500_000, full.mainCompactWindow)
            assertEquals(true, full.idleAutoCompact)
            assertEquals(30, full.idleAutoCompactMinutes)
            assertEquals(300_000, full.idleAutoCompactTokens)
            assertEquals(true, full.agyIdleAutoCompact)
            assertEquals(10, full.agyIdleAutoCompactMinutes)
            assertEquals(200_000, full.agyIdleAutoCompactTokens)
            assertEquals(20, full.idleReleaseMinutes)
            assertTrue(full.hasAutoCompactSettings)

            // 2. Legacy hub omitting all 8 fields decodes safely without error.
            server.enqueue(MockResponse().setBody("""{"manager":"work","machine_id":"laptop"}"""))
            val legacy = api.config()
            server.takeRequest()
            assertFalse(legacy.hasAutoCompactSettings)
            assertNull(legacy.mainCompactWindow)
            assertNull(legacy.idleAutoCompact)
            assertNull(legacy.idleReleaseMinutes)

            // 3. Sparse PUT sends only modified fields and decodes echoed response.
            server.enqueue(
                MockResponse().setBody(
                    """{"manager":"work","idle_auto_compact":false,"idle_auto_compact_minutes":30,"idle_auto_compact_tokens":300000,"agy_idle_auto_compact":true,"agy_idle_auto_compact_minutes":15,"agy_idle_auto_compact_tokens":250000,"idle_release_minutes":35}""",
                ),
            )
            val updated = api.updateConfig(
                AssistantConfigUpdate(
                    idleAutoCompact = false,
                    agyIdleAutoCompactMinutes = 15,
                    agyIdleAutoCompactTokens = 250_000,
                    idleReleaseMinutes = 35,
                ),
            )
            val sparseReq = server.takeRequest()
            assertEquals("PUT", sparseReq.method)
            assertEquals("work", sparseReq.getHeader(ManagerHeader))
            assertEquals(
                """{"idle_auto_compact":false,"agy_idle_auto_compact_minutes":15,"agy_idle_auto_compact_tokens":250000,"idle_release_minutes":35}""",
                sparseReq.body.readUtf8(),
            )
            assertEquals(false, updated.idleAutoCompact)
            assertEquals(15, updated.agyIdleAutoCompactMinutes)
            assertEquals(250_000, updated.agyIdleAutoCompactTokens)
            assertEquals(35, updated.idleReleaseMinutes)

            // 4. Explicit main_compact_window = 0 is serialized on wire (never skipped) and decoded back as 0.
            server.enqueue(MockResponse().setBody("""{"manager":"work","main_compact_window":0,"idle_release_minutes":35}"""))
            val zeroed = api.updateConfig(AssistantConfigUpdate(mainCompactWindow = 0))
            val zeroReq = server.takeRequest()
            assertEquals("""{"main_compact_window":0}""", zeroReq.body.readUtf8())
            assertEquals(0, zeroed.mainCompactWindow)

            // 5. Incomplete echo (main_compact_window omitted) and wrong manager identity decode accurately for caller rejection.
            server.enqueue(MockResponse().setBody("""{"manager":"assistant","idle_release_minutes":20}"""))
            val mismatched = api.updateConfig(AssistantConfigUpdate(mainCompactWindow = 600_000, idleReleaseMinutes = 40))
            val mismatchReq = server.takeRequest()
            assertEquals("""{"main_compact_window":600000,"idle_release_minutes":40}""", mismatchReq.body.readUtf8())
            assertEquals("assistant", mismatched.manager)
            assertNull(mismatched.mainCompactWindow)
            assertEquals(20, mismatched.idleReleaseMinutes)
        }
    }

    @Test fun acceptLandingGuardsRoundTripSparselyWithScopedManagerAndLegacyHub(): Unit = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")

            // 1. Modern hub reports all three guards default-off alongside other assistant settings.
            server.enqueue(
                MockResponse().setBody(
                    """{"manager":"work","machine_id":"laptop","delivery_gate":"merged","accept_goal_landing_check":false,"accept_unlanded_followup_required":false,"handoff_requires_structure":false}""",
                ),
            )
            val initial = api.config()
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("work", getReq.getHeader(ManagerHeader))
            assertEquals("work", getReq.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("merged", initial.deliveryGate)
            assertEquals(false, initial.acceptGoalLandingCheck)
            assertEquals(false, initial.acceptUnlandedFollowupRequired)
            assertEquals(false, initial.handoffRequiresStructure)

            // 2. Toggling each guard sends ONLY that single field and preserves every other setting.
            val cases = listOf(
                Triple(
                    AssistantConfigUpdate(acceptGoalLandingCheck = true),
                    """{"accept_goal_landing_check":true}""",
                    """{"manager":"work","delivery_gate":"merged","accept_goal_landing_check":true,"accept_unlanded_followup_required":false,"handoff_requires_structure":false}""",
                ),
                Triple(
                    AssistantConfigUpdate(acceptUnlandedFollowupRequired = true),
                    """{"accept_unlanded_followup_required":true}""",
                    """{"manager":"work","delivery_gate":"merged","accept_goal_landing_check":true,"accept_unlanded_followup_required":true,"handoff_requires_structure":false}""",
                ),
                Triple(
                    AssistantConfigUpdate(handoffRequiresStructure = true),
                    """{"handoff_requires_structure":true}""",
                    """{"manager":"work","delivery_gate":"merged","accept_goal_landing_check":true,"accept_unlanded_followup_required":true,"handoff_requires_structure":true}""",
                ),
                Triple(
                    AssistantConfigUpdate(acceptGoalLandingCheck = false),
                    """{"accept_goal_landing_check":false}""",
                    """{"manager":"work","delivery_gate":"merged","accept_goal_landing_check":false,"accept_unlanded_followup_required":true,"handoff_requires_structure":true}""",
                ),
            )
            for ((update, expectedWire, responseBody) in cases) {
                server.enqueue(MockResponse().setBody(responseBody))
                val saved = api.updateConfig(update)
                val putReq = server.takeRequest()
                assertEquals("PUT", putReq.method)
                assertEquals("/api/v1/assistant?manager=work", putReq.path)
                assertEquals("work", putReq.getHeader(ManagerHeader))
                assertEquals(expectedWire, putReq.body.readUtf8())
                assertEquals("merged", saved.deliveryGate)
                update.acceptGoalLandingCheck?.let { assertEquals(it, saved.acceptGoalLandingCheck) }
                update.acceptUnlandedFollowupRequired?.let { assertEquals(it, saved.acceptUnlandedFollowupRequired) }
                update.handoffRequiresStructure?.let { assertEquals(it, saved.handoffRequiresStructure) }
            }

            // 3. Server refusal surfaces cleanly as HubFailure so the settings controller can roll back.
            server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":"database busy"}"""))
            val failure = runCatching {
                api.updateConfig(AssistantConfigUpdate(handoffRequiresStructure = false))
            }.exceptionOrNull()
            assertTrue(failure is HubFailure)
            assertEquals(500, (failure as HubFailure).status)
            assertEquals("""{"handoff_requires_structure":false}""", server.takeRequest().body.readUtf8())

            // 4. Older hub omitting the three fields decodes safely to null with effective default false.
            server.enqueue(MockResponse().setBody("""{"manager":"work","delivery_gate":"merged"}"""))
            val older = api.config()
            server.takeRequest()
            assertNull(older.acceptGoalLandingCheck)
            assertNull(older.acceptUnlandedFollowupRequired)
            assertNull(older.handoffRequiresStructure)
            assertFalse(older.acceptGoalLandingCheckEnabled)
            assertFalse(older.acceptUnlandedFollowupRequiredEnabled)
            assertFalse(older.handoffRequiresStructureEnabled)
            Unit
        }
    }
}
