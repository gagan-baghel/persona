import Foundation
import PersonaAgentSwitch
import PersonaWire

func leg(_ id: SessionID, _ engine: AgentSwitchEngine, _ second: Int) -> AgentEngineLegFields {
    .init(sessionId: id, agent: engine, until: Date(timeIntervalSince1970: Double(second)).ISO8601Format())
}

func snapshot(
    _ id: SessionID, _ engine: AgentSwitchEngine, _ launcher: String,
    pending: AgentPendingSwitchFields? = nil, history: [AgentEngineLegFields] = [],
    machine: MachineID = MachineID("box"), starting: Bool = false
) -> SwitchSession {
    SwitchSession(machineID: machine, fields: .init(
        sessionId: id, agent: engine, launcher: launcher, starting: starting,
        pendingSwitch: pending, engineHistory: history, paneId: "herdr:pane"
    ))
}
