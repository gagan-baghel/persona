package persona.core.contracts

import org.junit.Assert.*
import org.junit.Test

/** The node's machine problems in the latest metric sample (#20496, docs/protocol/protocol.md MetricSample). */
class MachineProblemContractTest {
    private fun sample(problems: String?): MetricSample {
        val tail = problems?.let { ""","problems":$it""" } ?: ""
        return JsonCodec.decodeFromString<MetricSample>("""{"t":1790003600,"cpu":42.5,"mem_used":50,"mem_total":100$tail}""")
    }

    @Test fun decodesTheNodesProblems() {
        val problems = sample("""[
          {"kind":"disk","severity":"critical","used":107000000000,"limit":107374182400,"mount":"/","holds":["persona","home","system"]},
          {"kind":"processes","severity":"warning","used":2410,"limit":2666,"culprit":"Helper","culprit_count":312},
          {"kind":"open_files","severity":"warning","used":9310,"limit":10240}
        ]""").problems!!
        assertEquals(listOf(MachineProblemKind.Disk, MachineProblemKind.Processes, MachineProblemKind.OpenFiles), problems.map { it.kind })
        assertEquals(listOf(MachineProblemSeverity.Critical, MachineProblemSeverity.Warning, MachineProblemSeverity.Warning), problems.map { it.severity })
        assertEquals("/", problems[0].mount)
        assertEquals(listOf("persona", "home", "system"), problems[0].holds)
        assertEquals(374_182_400L, problems[0].free)
        assertEquals("Helper", problems[1].culprit)
        assertEquals(312, problems[1].culpritCount)
        assertEquals(9310f / 10240f, problems[2].share, 0.0001f)
    }

    /** Older nodes and hubs send none; nothing new in a problem breaks the sample around it. */
    @Test fun olderHubsAndUnknownValuesStillDecode() {
        assertNull(sample(null).problems)
        assertNull(sample("null").problems)
        assertEquals(emptyList<MachineProblem>(), sample("[]").problems)
        val problems = sample("""[
          {"kind":"inodes","severity":"warning","used":1,"limit":2,"extra":{"a":1}},
          {"kind":"processes","severity":"dire","used":"many","limit":2666,"culprit":7,"culprit_count":"lots"},
          {"kind":7,"severity":{"level":"critical"},"used":1,"limit":2},
          {"used":1,"limit":2}
        ]""").problems!!
        // A kind or severity this app does not know, of the wrong type or missing is the explicit unknown case.
        assertEquals(MachineProblemKind.Unknown, problems[0].kind)
        assertEquals(MachineProblemSeverity.Warning, problems[0].severity)
        assertEquals(MachineProblemKind.Processes, problems[1].kind)
        assertEquals(MachineProblemSeverity.Unknown, problems[1].severity)
        assertEquals(listOf(MachineProblemKind.Unknown, MachineProblemKind.Unknown), problems.drop(2).map { it.kind })
        assertEquals(listOf(MachineProblemSeverity.Unknown, MachineProblemSeverity.Unknown), problems.drop(2).map { it.severity })
        assertEquals(0L, problems[1].used)
        assertEquals(2666L, problems[1].limit)
        assertNull(problems[1].culprit)
        assertNull(problems[1].culpritCount)
        // Not a problem at all: the list goes, the sample stays.
        val odd = sample("""["not a problem"]""")
        assertNull(odd.problems)
        assertEquals(42.5, odd.cpu!!, 0.0)
        assertEquals(50L, odd.memUsed)
    }

    @Test fun shareAndFreeStayInRange() {
        assertEquals(0f, MachineProblem(kind = MachineProblemKind.Processes, used = 5, limit = 0).share)
        assertEquals(1f, MachineProblem(kind = MachineProblemKind.Processes, used = 3000, limit = 2666).share)
        assertEquals(0L, MachineProblem(kind = MachineProblemKind.Disk, used = 120, limit = 100).free)
    }

    /** The wire keeps the plain strings, the server's `proto.MachineProblemKind` values. */
    @Test fun kindsAndSeveritiesKeepTheirWireStrings() {
        assertEquals(listOf("disk", "processes", "open_files", "unknown"), MachineProblemKind.entries.map { it.wire })
        assertEquals(listOf("warning", "critical", "unknown"), MachineProblemSeverity.entries.map { it.wire })
        val json = JsonCodec.encodeToString(MachineProblem.serializer(),
            MachineProblem(MachineProblemKind.OpenFiles, MachineProblemSeverity.Critical, used = 10040, limit = 10240))
        assertTrue(json, json.contains(""""kind":"open_files"""") && json.contains(""""severity":"critical""""))
    }
}
