// Package progress is the progress conversation (docs/assistant/owner-utterances.md "Progress", #22923; the design is
// docs/design/proposals/owner-utterances.md, section 8): when the owner comes back after a while, or asks how things are
// going, a run tells them what became of what they asked, in one live card at the top of the main chat.
//
// Code only collects, stores, keeps cursors, triggers, delivers and checks who calls. A run lists the open tasks with
// new activity by cursors alone (a session with turns no run has read, a line of the owner's with no response yet),
// starts a new assistant conversation with a brief and the state note the last run left, and serves that conversation's
// tools: Read reads a task's sessions within a budget and asks a mid-tier reading model for its findings; Write records
// what the conversation's model judged (per line a response, per task its progress, the decisions it put to the owner;
// report checks the shape, never the meaning); Finish ends the run. Whether a line was answered, how far a task got,
// whether it is done, stuck or waiting is the models' judgment from the original text, never a rule here. The card is
// drawn from what is stored, in a fixed order, each task's row where the hub's to-do view of it puts it (#23246), the
// models' words its line; between runs the loop keeps it current, and whether it still needs the owner's look is the
// hub's (an app's opened action clears it). Its confirm page applies the owner's own choices about the triage at once
// (Apply).
//
// It runs only while a loaded module runs its loop (Run, the Task Workspace's background job); the core reaches it
// through modapi.OwnerUtterancePort.
//
//persona:layer application
package progress
