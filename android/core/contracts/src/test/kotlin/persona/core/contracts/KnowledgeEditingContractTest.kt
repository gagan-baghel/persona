package persona.core.contracts

import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*

class KnowledgeEditingContractTest {
    @Test fun closedSetEnumsDecodeKnownValuesAndFallbackToUnknown() {
        assertEquals(KnowledgeMilestoneState.Open, JsonCodec.decodeFromString<KnowledgeMilestoneState>("\"open\""))
        assertEquals(KnowledgeMilestoneState.Accepted, JsonCodec.decodeFromString<KnowledgeMilestoneState>("\"accepted\""))
        assertEquals(KnowledgeMilestoneState.NotAccepted, JsonCodec.decodeFromString<KnowledgeMilestoneState>("\"not_accepted\""))
        assertEquals(KnowledgeMilestoneState.Unknown, JsonCodec.decodeFromString<KnowledgeMilestoneState>("\"future_milestone_state\""))

        assertEquals(ProjectLessonKind.RepeatedMistake, JsonCodec.decodeFromString<ProjectLessonKind>("\"repeated_mistake\""))
        assertEquals(ProjectLessonKind.MissingContext, JsonCodec.decodeFromString<ProjectLessonKind>("\"missing_context\""))
        assertEquals(ProjectLessonKind.WastedStep, JsonCodec.decodeFromString<ProjectLessonKind>("\"wasted_step\""))
        assertEquals(ProjectLessonKind.Improvement, JsonCodec.decodeFromString<ProjectLessonKind>("\"improvement\""))
        assertEquals(ProjectLessonKind.Unknown, JsonCodec.decodeFromString<ProjectLessonKind>("\"brand_new_kind\""))

        assertEquals(KnowledgeChatInboxStatus.Action, JsonCodec.decodeFromString<KnowledgeChatInboxStatus>("\"action\""))
        assertEquals(KnowledgeChatInboxStatus.Working, JsonCodec.decodeFromString<KnowledgeChatInboxStatus>("\"working\""))
        assertEquals(KnowledgeChatInboxStatus.Fyi, JsonCodec.decodeFromString<KnowledgeChatInboxStatus>("\"fyi\""))
        assertEquals(KnowledgeChatInboxStatus.Noise, JsonCodec.decodeFromString<KnowledgeChatInboxStatus>("\"noise\""))
        assertEquals(KnowledgeChatInboxStatus.Unknown, JsonCodec.decodeFromString<KnowledgeChatInboxStatus>("\"queued_future\""))

        assertEquals(KnowledgeChatInboxTier.Action, JsonCodec.decodeFromString<KnowledgeChatInboxTier>("\"action\""))
        assertEquals(KnowledgeChatInboxTier.Working, JsonCodec.decodeFromString<KnowledgeChatInboxTier>("\"working\""))
        assertEquals(KnowledgeChatInboxTier.Fyi, JsonCodec.decodeFromString<KnowledgeChatInboxTier>("\"fyi\""))
        assertEquals(KnowledgeChatInboxTier.Noise, JsonCodec.decodeFromString<KnowledgeChatInboxTier>("\"noise\""))
        assertEquals(KnowledgeChatInboxTier.Unknown, JsonCodec.decodeFromString<KnowledgeChatInboxTier>("\"vip_future\""))
    }

    @Test fun knowledgeUpdatePreservesExplicitClearsAndOmitsUnsetFields() {
        assertEquals("""{"pinned":""}""", JsonCodec.encodeToString(KnowledgeUpdate(pinned = "")))
        assertEquals("""{"pinned":"Ships on Friday"}""", JsonCodec.encodeToString(KnowledgeUpdate(pinned = "Ships on Friday")))
        assertEquals("""{"parent":""}""", JsonCodec.encodeToString(KnowledgeUpdate(parent = "")))
        assertEquals("""{"milestones":[]}""", JsonCodec.encodeToString(KnowledgeUpdate(milestones = emptyList())))
        assertEquals(
            """{"remove_people":["alex"],"lock_lists":false}""",
            JsonCodec.encodeToString(KnowledgeUpdate(removePeople = listOf("alex"), lockLists = false)),
        )
        assertEquals(
            """{"allow_projects":["weather"]}""",
            JsonCodec.encodeToString(KnowledgeUpdate(allowProjects = listOf("weather"))),
        )
        assertEquals(
            """{"milestone":{"id":"m1","remove":true}}""",
            JsonCodec.encodeToString(KnowledgeUpdate(milestone = KnowledgeMilestoneEdit(id = "m1", remove = true))),
        )
        assertEquals(
            """{"milestone":{"title":"Beta","target":"2026-12-20","state":"accepted"}}""",
            JsonCodec.encodeToString(
                KnowledgeUpdate(
                    milestone = KnowledgeMilestoneEdit(
                        title = "Beta",
                        target = "2026-12-20",
                        state = KnowledgeMilestoneState.Accepted,
                    ),
                ),
            ),
        )
    }

    @Test fun detailResponseDecodesRemovedLinksMatchesInboxAndLockedTree() {
        val raw = """
            {
              "detail": {
                "kind": "chats",
                "id": "team-chat",
                "path": "data/chats/team-chat",
                "removed": [{"kind": "people", "id": "sam", "name": "Sam", "relevance": 20}]
              },
              "matches": [
                {
                  "path": "chats/team-chat/messages/2026-12-10.md",
                  "n": 14,
                  "line": "10:15 Alex: Ship the release",
                  "day": "2026-12-10",
                  "before": ["10:14 Sam: Ready?"],
                  "after": ["10:16 Alex: Starting now"]
                }
              ],
              "inbox": [
                {
                  "id": "in-1",
                  "title": "Approve release checklist",
                  "tier": "action",
                  "status": "working",
                  "summary": "Waiting on final sign-off",
                  "updated_at": "2026-12-10T10:20:00Z",
                  "messages": [{"day": "2026-12-10", "line": "- 10:15 Alex: Ship the release"}]
                },
                {
                  "id": "in-2",
                  "title": "Old notice",
                  "tier": "future_tier",
                  "status": "future_status",
                  "updated_at": "2026-12-09T09:00:00Z",
                  "done_at": "2026-12-09T10:00:00Z"
                }
              ],
              "tree": {
                "parent": {"id": "root-proj", "name": "Root"},
                "ancestors": [{"id": "root-proj", "name": "Root"}],
                "children": [{"id": "sub-1", "name": "Sub"}],
                "milestones": [{"id": "m1", "title": "GA", "target": "2026-12-30", "state": "not_accepted"}],
                "parent_locked": true,
                "depth": 2
              }
            }
        """.trimIndent()
        val decoded = JsonCodec.decodeFromString<KnowledgeDetailResponse>(raw)
        assertEquals(listOf("sam"), decoded.detail.removed.orEmpty().map { it.id })
        assertEquals(1, decoded.matches?.size)
        assertEquals("2026-12-10", decoded.matches?.single()?.day)
        assertEquals(listOf("10:14 Sam: Ready?"), decoded.matches?.single()?.before)
        assertEquals(2, decoded.inbox?.size)
        assertEquals(KnowledgeChatInboxStatus.Working, decoded.inbox?.get(0)?.status)
        assertEquals(KnowledgeChatInboxTier.Action, decoded.inbox?.get(0)?.tier)
        assertEquals(KnowledgeChatInboxTier.Unknown, decoded.inbox?.get(1)?.tier)
        assertEquals(KnowledgeChatInboxStatus.Unknown, decoded.inbox?.get(1)?.status)
        assertTrue(decoded.tree?.parentLocked == true)
        assertEquals(KnowledgeMilestoneState.NotAccepted, decoded.tree?.milestones?.single()?.state)
    }

    @Test fun projectLessonsListDecodesSourcesAndUnknownKind() {
        val raw = """
            {
              "enabled": true,
              "lessons": [
                {
                  "id": "l1",
                  "kind": "repeated_mistake",
                  "text": "Run narrow tests before opening PR",
                  "seen": 3,
                  "last_seen_at": "2026-12-14T08:00:00Z",
                  "stale": false,
                  "edited": true,
                  "sources": [{"todo_id": "t1", "title": "Fix layout"}]
                },
                {
                  "id": "l2",
                  "kind": "future_category",
                  "text": "Keep logs concise",
                  "seen": 1,
                  "stale": true,
                  "edited": false,
                  "sources": []
                }
              ]
            }
        """.trimIndent()
        val list = JsonCodec.decodeFromString<ProjectLessonsList>(raw)
        assertTrue(list.enabled)
        assertEquals(2, list.lessons.size)
        assertEquals(ProjectLessonKind.RepeatedMistake, list.lessons[0].kind)
        assertEquals("Fix layout", list.lessons[0].sources.single().title)
        assertEquals(ProjectLessonKind.Unknown, list.lessons[1].kind)
        assertTrue(list.lessons[1].stale)
    }
}
