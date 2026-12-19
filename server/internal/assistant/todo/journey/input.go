package journey

import "github.com/nwverse/persona/server/internal/assistantwire"

// Aliases keep the projection readable; their record definitions and named identities live in the pure wire contract.
type Input = assistantwire.TodoJourneyInput
type Todo = assistantwire.TodoJourneyTodo
type Agent = assistantwire.TodoJourneyAgent
type Supervision = assistantwire.TodoJourneySupervision
type Parked = assistantwire.TodoJourneyParked
type Review = assistantwire.TodoJourneyReview
type PRStatus = assistantwire.TodoJourneyPRStatus
type QueueItem = assistantwire.TodoJourneyQueueItem
type Queue = assistantwire.TodoJourneyQueue
type Blocker = assistantwire.TodoJourneyBlocker
type Recovery = assistantwire.TodoJourneyRecovery
type Decision = assistantwire.TodoJourneyDecision
type TraceEvent = assistantwire.TodoCausalTraceEvent
