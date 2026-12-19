# Persona Spatial Cockpit: 3-minute demo script

## 0:00–0:30 · The problem: half an hour lost to a dialog

- **Open with a question**: "If you run four or five Agents in parallel, you know this moment: you step away for a
  message or a coffee, come back half an hour later, and the one Agent that mattered has been sitting on 'Allow the
  database migration?' the whole time."
- **The idea**: stacked terminal tabs on a 2D desktop work against parallel work. Three-dimensional space, directional
  hearing and gaze plus gestures make a natural cockpit for many Agents.

## 0:30–1:20 · Windows in space: everything at a glance

- **Overview ahead**: the `DefaultWindowContainer` groups three projects (core engine, spatial client, automated QA) and
  shows five Agents' live steps and progress.
- **Agent windows and the orb volume**: open two Agent windows, which slide out to either side with their own
  conversation and tool streams, then the `Form.Volumetric` orb volume above the desk: orange orbs breathe while Agents
  code, a blue orb pulses gently when an Agent needs a decision.

## 1:20–2:15 · The highlight: hear it, look, pinch, speak

- **Directional alert**: enter the mixed-reality stage (or trigger a new request). A two-tone pulse comes from the right,
  +26°: without searching windows, you already know `Cipher-DB` is blocked on a high-risk table migration.
- **Look and pinch to allow**: turn toward the blue orb and its ring locks on; a light right-hand pinch plays a chord,
  the migration runs, and the "time saved" counter rises by 25 minutes. (A plain tap on a high-risk orb only focuses
  it; that is deliberate.)
- **Decline and redirect**: `Atlas-API` at −52° asks to delete a cache. Look, pinch with the left hand (or twist with
  both hands) to decline, then say "Run the incremental tests first and back up before cleaning". The conversation
  shows the voice message and the steps are replanned.

## 2:15–3:00 · Built to extend, and the closing line

- **Clean separation**: the `AgentGateway` interface. The demo runs on `MockAgentGateway`, offline and with adjustable
  speed; `HttpAgentGateway` is the contract for a Persona hub, with no built-in address or token.
- **Closing line**: "We used to work for our Agents, checking a dozen overlapping windows. In the spatial cockpit the
  Agents sit around your real desk: hear, look, pinch, done. This is the native workbench for coding with Agents in
  spatial computing."
