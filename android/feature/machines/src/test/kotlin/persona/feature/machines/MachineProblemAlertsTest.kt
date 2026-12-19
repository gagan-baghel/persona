package persona.feature.machines

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.MachineProblem
import persona.core.contracts.MachineProblemKind
import persona.core.contracts.MachineProblemSeverity
import persona.core.contracts.MetricSample

/** The node's machine problems as the card's alerts (#20496, docs/server/machines.md "Health problems"). */
class MachineProblemAlertsTest {
    /** A problem as the wire reads it: a kind or severity this app does not know is the unknown case. */
    private fun problem(kind: String, severity: String, used: Long, limit: Long, culprit: String? = null) =
        MachineProblem(MachineProblemKind.of(kind), MachineProblemSeverity.of(severity), used, limit, culprit = culprit,
            culpritCount = culprit?.let { 912 })

    private fun sample(vararg problems: MachineProblem, cpu: Double? = null, diskUsed: Long = 10) =
        MetricSample(0, cpu = cpu, memUsed = 10, memTotal = 100, diskUsed = diskUsed, diskTotal = 100, problems = problems.toList())

    /** The node's severity, not the app's thresholds: processes and open files first, then the percentages. */
    @Test fun problemsAreAlertsWithTheNodesSeverity() {
        val alerts = alerts(sample(problem("open_files", "warning", 9310, 10240),
            problem("processes", "critical", 2666, 2666, culprit = "ExampleHelper"), cpu = 95.0), cores = null)
        assertEquals(listOf(MetricAlertKind.Processes, MetricAlertKind.Cpu, MetricAlertKind.OpenFiles), alerts.map { it.kind })
        assertEquals(listOf(true, true, false), alerts.map { it.critical })
        assertEquals(R.string.machines_alert_processes, alerts[0].label)
        assertEquals("ExampleHelper", alerts[0].problem?.culprit)
        assertTrue(alerts[0].opensLimitSheet)
        assertFalse(alerts[1].opensLimitSheet)
        assertTrue(alerts[2].opensLimitSheet)
    }

    /** An unknown kind or severity, or no limit to measure against: nothing shows. Older hubs send none. */
    @Test fun unknownProblemsShowNothing() {
        assertTrue(alerts(sample(problem("inodes", "critical", 1, 2), problem("processes", "dire", 2666, 2666),
            problem("processes", "critical", 5, 0), MachineProblem()), cores = null).isEmpty())
        assertTrue(alerts(MetricSample(0, memUsed = 10, memTotal = 100), cores = null).isEmpty())
        assertNull(problemAlert(problem("gpu", "warning", 1, 2)))
    }

    /** One full disk among large empty ones: the node's problem stands in for the percentage of every disk added up. */
    @Test fun aDiskProblemReplacesTheDiskPercentage() {
        val full = alerts(sample(problem("disk", "critical", 459L shl 30, 460L shl 30)), cores = null).single()
        assertEquals(MetricAlertKind.Disk, full.kind)
        assertTrue(full.critical)
        assertEquals(1L shl 30, full.problem?.free)
        assertFalse(full.opensLimitSheet) // the disk keeps its own place: the usage map, not the limit sheet
        // A warning from the node wins over a critical percentage: the node knows the disk; the sum does not.
        val warned = alerts(sample(problem("disk", "warning", 400L shl 30, 460L shl 30), diskUsed = 95), cores = null).single()
        assertFalse(warned.critical)
        assertEquals(R.string.machines_alert_disk, warned.label)
        // Without one, the percentage as before.
        assertEquals(listOf(MetricAlert(R.string.machines_alert_disk, true)), alerts(sample(diskUsed = 95), cores = null))
    }

    /** Two problems of one kind (two disks): the worse one, by severity and then by the room left. */
    @Test fun theWorseOfAKind() {
        val disks = alerts(sample(problem("disk", "warning", 90L shl 30, 100L shl 30), problem("disk", "warning", 499L shl 30, 500L shl 30),
            problem("disk", "warning", 18L shl 30, 20L shl 30)), cores = null)
        assertEquals(listOf(1L shl 30), disks.map { it.problem?.free })
        val worse = alerts(sample(problem("disk", "warning", 499L shl 30, 500L shl 30), problem("disk", "critical", 19L shl 30, 20L shl 30)), cores = null)
        assertEquals(listOf(true), worse.map { it.critical })
    }

    /** A critical problem puts the computer with the critical ones, a warning with the warnings. */
    @Test fun problemsAreConcerns() {
        val lab = Machine("lab", online = true)
        assertEquals(MachineConcern.Critical, machineConcern(lab, true, alerts(sample(problem("processes", "critical", 2666, 2666)), null), 1))
        assertEquals(MachineConcern.Warning, machineConcern(lab, true, alerts(sample(problem("open_files", "warning", 9310, 10240)), null), 1))
        assertEquals(MachineConcern.NeedsYou, machineConcern(lab, true, alerts(sample(problem("processes", "dire", 2666, 2666)), null), 1))
    }

    /** The sheet follows the latest sample while it is open, and keeps what was tapped once the problem has gone. */
    @Test fun theSheetFollowsTheLatestSample() {
        val tapped = problemAlert(problem("processes", "warning", 2410, 2666))!!
        val live = liveLimitAlert(tapped, sample(problem("processes", "critical", 2666, 2666)), null)
        assertTrue(live.critical)
        assertEquals(2666L, live.problem?.used)
        assertSame(tapped, liveLimitAlert(tapped, sample(), null))
        assertSame(tapped, liveLimitAlert(tapped, null, null))
    }

    @Test fun whatToDo() {
        assertEquals(R.string.machines_limit_processes_do_culprit, limitAdvice(problemAlert(problem("processes", "critical", 2666, 2666, culprit = " ExampleHelper "))!!))
        assertEquals("ExampleHelper", limitCulprit(problemAlert(problem("processes", "critical", 2666, 2666, culprit = " ExampleHelper "))!!))
        assertEquals(R.string.machines_limit_processes_do, limitAdvice(problemAlert(problem("processes", "critical", 2666, 2666, culprit = " "))!!))
        assertEquals(R.string.machines_limit_open_files_do, limitAdvice(problemAlert(problem("open_files", "critical", 10040, 10240))!!))
    }
}
