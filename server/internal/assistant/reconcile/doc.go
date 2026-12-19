// Package reconcile turns deterministic external facts into reviewable todo-close proposals. It never correlates
// conversational owner utterances (PR2b), never polls an external service, and never changes a todo for inconclusive
// evidence. The only writes are recipient_invalid observations, proposal decisions, and a narrowly gated close callback.
// Compatibility locks retain that existing decision order. A pre-lock binary cannot join this fence; serialization holds
// once every writer runs this release, and any later activation change must first drain every older writer.
//
//persona:layer application
package reconcile
