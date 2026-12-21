package persona.core.domain.sort

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.BackgroundTask
import persona.core.contracts.Session
import persona.core.contracts.Workflow
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonBackground
import persona.core.contracts.generated.ReasonTurn
import persona.core.domain.zh

class AgentSessionBackgroundWorkingTest {
    private val assistantBase = Session(
        machineId = "m1",
        sessionId = "conv-1",
        title = "Persona",
        assistant = true,
        status = "idle",
        state = "working",
    )
    private val task = BackgroundTask(id = "bg-1", kind = "shell", description = "sleep 4200")
    private val workflow = Workflow(taskId = "t1", runId = "wf-1", name = "audit", status = "running", running = true)

    @Test fun assistantSessionHonorsBackgroundWorkingAndView() {
        val bgWorking = AgentSession(
            assistantBase.copy(backgroundWorking = true, background = listOf(task)),
        )
        assertTrue(bgWorking.isBackgroundWorking)
        assertFalse(bgWorking.waitsInBackground)
        assertEquals("Working (Background)", bgWorking.stateLabel.english())
        assertEquals("进行中（后台）", bgWorking.stateLabel.zh())
        assertEquals("Working (Background)", bgWorking.stateWord(muted = false).english())

        // Server-computed AgentView(Working, ReasonBackground()) also surfaces background working.
        val viewOnly = AgentSession(
            assistantBase.copy(
                state = null,
                backgroundWorking = null,
                view = AgentView(AgentPhase.Working, ReasonBackground(), rank = 31),
            ),
        )
        assertTrue(viewOnly.isBackgroundWorking)
        assertEquals("Working (Background)", viewOnly.stateLabel.english())

        // Waiting in the background takes precedence over background working.
        val waiting = AgentSession(
            assistantBase.copy(backgroundWorking = true, backgroundWaiting = true, background = listOf(task)),
        )
        assertFalse(waiting.isBackgroundWorking)
        assertTrue(waiting.waitsInBackground)
        assertEquals("Waiting in the background", waiting.stateLabel.english())

        // Older hub with idle turn + live background task list (without background_working/view).
        val legacyBg = AgentSession(
            assistantBase.copy(status = "idle", state = "working", backgroundWorking = null, view = null, background = listOf(task)),
        )
        assertTrue(legacyBg.isBackgroundWorking)
        assertEquals("Working (Background)", legacyBg.stateLabel.english())
    }

    @Test fun ordinaryAssistantForegroundOrIdleSessionsStayUnchanged() {
        val plainWorking = AgentSession(assistantBase.copy(status = "working", state = "working"))
        assertFalse(plainWorking.isBackgroundWorking)
        assertEquals("Working", plainWorking.stateLabel.english())

        // Foreground turn running alongside a background task stays foreground Working.
        val foregroundWithBg = AgentSession(
            assistantBase.copy(
                status = "working",
                state = "working",
                backgroundWorking = false,
                background = listOf(task),
                view = AgentView(AgentPhase.Working, ReasonTurn(), rank = 30),
            ),
        )
        assertFalse(foregroundWithBg.isBackgroundWorking)
        assertEquals("Working", foregroundWithBg.stateLabel.english())

        // Idle assistant session never reports background working even if flag lingers.
        val idle = AgentSession(assistantBase.copy(status = "idle", state = "idle", backgroundWorking = true))
        assertFalse(idle.isBackgroundWorking)
        assertEquals("Seen", idle.stateLabel.english())
    }

    @Test fun computerAgentSessionsPreserveExistingBehavior() {
        val agentBase = Session(machineId = "m1", sessionId = "agent-1", assistant = false, status = "idle", state = "working")
        assertTrue(AgentSession(agentBase.copy(workflows = listOf(workflow))).isBackgroundWorking)
        assertFalse(AgentSession(agentBase.copy(backgroundWorking = true, background = listOf(task))).isBackgroundWorking)
        assertFalse(AgentSession(agentBase).isBackgroundWorking)
    }
}
